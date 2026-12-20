package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerManageTools(r *registry) {
	registerDeviceRename(r)
	registerDeviceClone(r)
	registerDeviceArchive(r)
	registerDeviceArchived(r)
	registerDeviceDelete(r)
	registerDeviceIgnore(r)
	registerDeviceSetLabels(r)
	registerLabelTools(r)
}

func registerDeviceRename(r *registry) {
	type in struct {
		Configuration string `json:"configuration"           jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Name          string `json:"name,omitempty"          jsonschema:"the device's new name, which its configuration file and its address on the network take too; leave it out to change only the friendly name"`
		FriendlyName  string `json:"friendly_name,omitempty" jsonschema:"the name to show for the device"`
		ConfigOnly    bool   `json:"config_only,omitempty"   jsonschema:"rename the configuration but do not flash the device; it keeps its old name until the next firmware_install"`
		dryRunIn
	}
	type out struct {
		Changed       bool     `json:"changed"`
		Changes       []string `json:"changes"`
		Configuration string   `json:"configuration,omitempty" jsonschema:"the configuration's name now"`
		Status        string   `json:"status,omitempty"        jsonschema:"how the flash that renames the device ended: completed, failed or cancelled"`
		Output        []string `json:"output,omitempty"        jsonschema:"the last lines of the build and flash"`
		undoOut
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "device_rename",
		Description: "Rename a device, or change only the name shown for it. A new name renames its configuration file and, unless config_only, builds and flashes the device so it answers to the new name on the network; that runs to completion and the device restarts. If the flash fails the dashboard puts the old name back. Home Assistant may need the device set up again after. Undo puts back a friendly name; a rename is undone by renaming it back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}
		if in.Name == "" && in.FriendlyName == "" {
			return nil, out{}, errors.New("give a new name, a new friendly_name, or both")
		}

		o := out{Changes: []string{}, Configuration: in.Configuration}
		done := &changes{dry: in.DryRun}

		// a friendly name alone is a change to the configuration's content, which undo can put back
		if in.Name == "" {
			if done.did("changed the friendly name of %s to %s", in.Configuration, in.FriendlyName) {
				if err := r.keep(ctx, configUndo.name, in.Configuration, in.Configuration); err != nil {
					return nil, out{}, err
				}
				if _, err := r.db.Devices.EditFriendlyName(ctx, devicebuilder.DevicesEditFriendlyNameFields{Configuration: in.Configuration, NewFriendlyName: in.FriendlyName}); err != nil {
					return nil, out{}, fmt.Errorf("changing the friendly name of %s: %w", in.Configuration, err)
				}
			}
			o.Changed, o.Changes = true, done.list()

			return nil, o, nil
		}

		said := "renamed %s to %s and flashed it"
		if in.ConfigOnly {
			said = "renamed %s to %s without flashing it"
		}
		if !done.did(said, in.Configuration, in.Name) {
			o.Changed, o.Changes = true, done.list()

			return nil, o, nil
		}

		fields := devicebuilder.DevicesRenameFields{Configuration: in.Configuration, NewName: in.Name, NewFriendlyName: in.FriendlyName, ConfigOnly: &in.ConfigOnly}
		got, err := r.db.Devices.Rename(ctx, fields)
		if err != nil {
			return nil, out{}, fmt.Errorf("renaming %s: %w", in.Configuration, err)
		}
		o.Configuration = cmp.Or(field(got.Answer, "configuration"), in.Name+".yaml")
		o.Changed, o.Changes = true, done.list()

		// the configuration is renamed; what is left is the build and the flash that has the device answer to the new name
		if in.ConfigOnly {
			return nil, o, nil
		}
		why := "the dashboard started no build to flash it"
		if job, ok := got.Answer["job"].(map[string]any); ok && field(job, "job_id") != "" {
			final, lines, flashed, err := r.followFlash(ctx, field(job, "job_id"))
			o.Output = tail(lines, outputTail)
			if final != nil {
				o.Status = string(final.Status)
			}
			switch {
			case err != nil || final == nil || final.Status != devicebuilder.FirmwareJobStatusCompleted:
				why = firstNonEmpty(strings.Join(tail(lines, failureTail), "\n"), errText(err), "the build did not finish")
			case !flashed:
				why = "the build finished, but no flash was queued after it"
			default:
				return nil, o, nil
			}
		}

		// a flash that fails has the dashboard put the old name back, a moment after; one that never ran leaves the new name on the configuration
		if r.putBack(ctx, o.Configuration) {
			o.Changed, o.Changes, o.Configuration = false, []string{}, in.Configuration
			text := fmt.Sprintf("the flash that renames %s failed, so the dashboard put its old name back; nothing changed:\n%s", in.Configuration, why)

			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, o, nil
		}
		o.Changes = []string{fmt.Sprintf("renamed %s to %s, but did not flash it: the device answers to its old name until it is", in.Configuration, o.Configuration)}
		text := fmt.Sprintf("renamed %s to %s, but the device was not flashed: firmware_install with port set to its old address flashes it.\n%s", in.Configuration, o.Configuration, why)

		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, o, nil
	})
}

// putBack reports whether a renamed configuration is gone again within a few seconds, as the dashboard takes a rename back when its flash fails.
func (r *registry) putBack(ctx context.Context, renamed string) bool {
	for range 5 {
		if _, err := r.readConfig(ctx, renamed); client.IsRefusedCall(err, "not_found") {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}

	return false
}

// followFlash follows a rename's build to its end and then the job queued to wait on it, which flashes the device under its new name. It answers
// the job as it ended, the lines of both, and whether a flash was found to follow at all.
func (r *registry) followFlash(ctx context.Context, id string) (final *devicebuilder.FirmwareJob, lines []string, flashed bool, err error) {
	final, lines, err = r.followJob(ctx, id)
	if err != nil || final == nil || final.Status != devicebuilder.FirmwareJobStatusCompleted {
		return final, lines, false, err
	}

	next, err := r.dependentJob(ctx, id)
	if err != nil || next == "" {
		return final, lines, false, err
	}
	final, more, err := r.followJob(ctx, next)

	return final, append(lines, more...), true, err
}

// dependentJob is the id of the job queued to wait on another, under whatever configuration, or "" when none is there after a few tries. A rename
// queues its flash under the device's old name, waiting on the build under its new one.
func (r *registry) dependentJob(ctx context.Context, id string) (string, error) {
	for try := 0; ; try++ {
		got, err := r.db.Firmware.GetJobs(ctx, devicebuilder.FirmwareGetJobsFields{})
		if err != nil {
			return "", err
		}
		for i := range got.Answer {
			if got.Answer[i].DependsOn == id {
				return got.Answer[i].JobId, nil
			}
		}

		if try == 4 {
			return "", nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// errText is an error's text, "" for none.
func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

func registerDeviceClone(r *registry) {
	type in struct {
		Configuration string `json:"configuration"           jsonschema:"the configuration to copy, as device_list gives it (plug.yaml)"`
		Name          string `json:"name"                    jsonschema:"the new device's name, which its configuration file takes too"`
		FriendlyName  string `json:"friendly_name,omitempty" jsonschema:"the name to show for the new device"`
		dryRunIn
	}
	type out struct {
		Changed       bool     `json:"changed"`
		Changes       []string `json:"changes"`
		Configuration string   `json:"configuration,omitempty" jsonschema:"the new configuration, as the other tools take it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "device_clone",
		Description: "Copy a device's configuration to make another device like it, under a new name. Nothing is built or flashed; firmware_install does that for the new device. Undo does not remove the copy; device_delete does.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("copied %s to make %s", in.Configuration, in.Name) {
			got, err := r.db.Devices.Clone(ctx, devicebuilder.DevicesCloneFields{Configuration: in.Configuration, NewName: in.Name, NewFriendlyName: in.FriendlyName})
			if err != nil {
				return nil, out{}, fmt.Errorf("copying %s: %w", in.Configuration, err)
			}
			o.Configuration = got.Answer["configuration"]
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerDeviceArchive(r *registry) {
	type in struct {
		Configuration string `json:"configuration"       jsonschema:"the device's configuration file, as device_list or device_archived gives it (plug.yaml)"`
		Unarchive     bool   `json:"unarchive,omitempty" jsonschema:"bring an archived device back instead"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "device_archive",
		Description: "Archive a device the dashboard should stop showing, keeping its configuration aside, or with unarchive bring one back. Nothing on the device changes. device_archived lists the archived ones.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if in.Unarchive {
			if done.did("brought %s back from the archive", in.Configuration) {
				if _, err := r.db.Devices.Unarchive(ctx, devicebuilder.DevicesUnarchiveFields{Configuration: in.Configuration}); err != nil {
					return nil, out{}, fmt.Errorf("bringing %s back from the archive: %w", in.Configuration, err)
				}
			}
		} else if done.did("archived %s", in.Configuration) {
			if _, err := r.db.Devices.Archive(ctx, devicebuilder.DevicesArchiveFields{Configuration: in.Configuration}); err != nil {
				return nil, out{}, fmt.Errorf("archiving %s: %w", in.Configuration, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerDeviceArchived(r *registry) {
	type out struct {
		Configurations []string `json:"configurations" jsonschema:"each archived configuration, as device_archive and device_delete take it"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_archived",
		Description: "List the devices that were archived: put aside, no longer shown, their configuration kept. device_archive with unarchive brings one back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Devices.ListArchived(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the archived devices: %w", err)
		}

		o := out{Configurations: []string{}}
		for _, d := range got.Answer {
			if name := field(d, "configuration"); name != "" && !isPrivate(name) {
				o.Configurations = append(o.Configurations, name)
			}
		}
		slices.Sort(o.Configurations)

		return nil, o, nil
	})
}

func registerDeviceDelete(r *registry) {
	type in struct {
		Configuration string `json:"configuration"      jsonschema:"the device's configuration file, as device_list or device_archived gives it (plug.yaml)"`
		Archived      bool   `json:"archived,omitempty" jsonschema:"delete an archived device, as device_archived lists it"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "device_delete",
		Description: "Delete a device's configuration and its build files from the dashboard. Nothing on the device changes; it keeps running its firmware. Undo cannot bring it back, but config_restore can while config_deleted lists it. device_archive is the gentler way to put one aside.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if in.Archived {
			if done.did("deleted the archived %s", in.Configuration) {
				if _, err := r.db.Devices.DeleteArchived(ctx, devicebuilder.DevicesDeleteArchivedFields{Configuration: in.Configuration}); err != nil {
					return nil, out{}, fmt.Errorf("deleting the archived %s: %w", in.Configuration, err)
				}
			}
		} else if done.did("deleted %s", in.Configuration) {
			if _, err := r.db.Devices.Delete(ctx, devicebuilder.DevicesDeleteFields{Configuration: in.Configuration}); err != nil {
				return nil, out{}, fmt.Errorf("deleting %s: %w", in.Configuration, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerDeviceIgnore(r *registry) {
	type in struct {
		Name     string `json:"name"               jsonschema:"the found device's name, as device_list gives it under adoptable"`
		Unignore bool   `json:"unignore,omitempty" jsonschema:"list it again instead"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "device_ignore",
		Description: "Stop listing a device the dashboard found on the network but has no configuration for, as a neighbour's, or with unignore list it again. Nothing on the device changes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		said := "ignored %s"
		if in.Unignore {
			said = "listed %s again"
		}
		if done.did(said, in.Name) {
			if _, err := r.db.Devices.Ignore(ctx, devicebuilder.DevicesIgnoreFields{Name: in.Name, Ignore: new(!in.Unignore)}); err != nil {
				return nil, out{}, fmt.Errorf("changing whether %s is listed: %w", in.Name, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerDeviceSetLabels(r *registry) {
	type in struct {
		Configuration string   `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Labels        []string `json:"labels"        jsonschema:"every label the device is to have, by name or id; an empty list takes them all off"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "device_set_labels",
		Description: "Set the labels a device has, replacing the ones it had: the dashboard's way of grouping devices. label_list shows the labels there are and label_create makes one. The change says the labels it had, to put them back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		labels, err := r.labels(ctx)
		if err != nil {
			return nil, out{}, err
		}
		ids := []string{}
		for _, want := range in.Labels {
			l := findLabel(labels, want)
			if l == nil {
				return nil, out{}, fmt.Errorf("there is no label %s: label_list shows the ones there are, and label_create makes one", want)
			}
			ids = append(ids, l.Id)
		}

		devices, err := r.db.Devices.List(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the devices: %w", err)
		}
		var had []string
		found := false
		for i := range devices.Configured {
			if d := &devices.Configured[i]; d.Configuration == in.Configuration {
				found, had = true, d.Labels
			}
		}
		if !found {
			return nil, out{}, fmt.Errorf("the dashboard has no device %s: device_list shows the ones it has", in.Configuration)
		}

		o := out{Changes: []string{}}
		if slices.Equal(slices.Sorted(slices.Values(had)), slices.Sorted(slices.Values(ids))) {
			return nil, o, nil
		}
		done := &changes{dry: in.DryRun}
		if done.did("set the labels of %s to %s (they were %s)", in.Configuration, labelNames(labels, ids), labelNames(labels, had)) {
			if _, err := r.db.Devices.SetLabels(ctx, devicebuilder.DevicesSetLabelsFields{Configuration: in.Configuration, LabelIds: ids}); err != nil {
				return nil, out{}, fmt.Errorf("setting the labels of %s: %w", in.Configuration, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

// labels is every label the dashboard has.
func (r *registry) labels(ctx context.Context) ([]devicebuilder.Label, error) {
	got, err := r.db.Labels.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the labels: %w", err)
	}

	return got.Answer, nil
}

// findLabel is the label with this id, or else this name whatever its case, or nil.
func findLabel(labels []devicebuilder.Label, idOrName string) *devicebuilder.Label {
	for i := range labels {
		if labels[i].Id == idOrName {
			return &labels[i]
		}
	}
	for i := range labels {
		if strings.EqualFold(labels[i].Name, idOrName) {
			return &labels[i]
		}
	}

	return nil
}

// labelNames is the labels' names for their ids, said as a list, or "none".
func labelNames(labels []devicebuilder.Label, ids []string) string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		name := id
		if l := findLabel(labels, id); l != nil {
			name = l.Name
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "none"
	}

	return strings.Join(names, ", ")
}

// labelRow is one label as the label tools give it.
type labelRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

func registerLabelTools(r *registry) {
	type listOut struct {
		Labels []labelRow `json:"labels"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "label_list",
		Description: "List the labels the dashboard groups devices with. device_list shows each device's labels, and device_set_labels sets them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, listOut, error) {
		labels, err := r.labels(ctx)
		if err != nil {
			return nil, listOut{}, err
		}

		o := listOut{Labels: []labelRow{}}
		for _, l := range labels {
			o.Labels = append(o.Labels, labelRow{ID: l.Id, Name: l.Name, Color: l.Color})
		}
		slices.SortFunc(o.Labels, func(a, b labelRow) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })

		return nil, o, nil
	})

	type changeOut struct {
		Changed bool      `json:"changed"`
		Changes []string  `json:"changes"`
		Label   *labelRow `json:"label,omitempty"`
	}

	type createIn struct {
		Name  string `json:"name"`
		Color string `json:"color,omitempty" jsonschema:"its colour, as the dashboard shows it (#ff8800)"`
		dryRunIn
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "label_create",
		Description: "Make a label to group devices with, which device_set_labels then puts on them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in createIn) (*mcp.CallToolResult, changeOut, error) {
		o := changeOut{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("made the label %s", in.Name) {
			got, err := r.db.Labels.Create(ctx, devicebuilder.LabelsCreateFields{Name: in.Name, Color: in.Color})
			if err != nil {
				return nil, changeOut{}, fmt.Errorf("making the label %s: %w", in.Name, err)
			}
			if l := got.Answer; l != nil {
				o.Label = &labelRow{ID: l.Id, Name: l.Name, Color: l.Color}
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})

	type updateIn struct {
		Label string `json:"label"           jsonschema:"the label to change, by name or id"`
		Name  string `json:"name,omitempty"  jsonschema:"its new name"`
		Color string `json:"color,omitempty" jsonschema:"its new colour (#ff8800)"`
		dryRunIn
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "label_update",
		Description: "Rename a label or change its colour. The devices that have it keep it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in updateIn) (*mcp.CallToolResult, changeOut, error) {
		l, err := r.label(ctx, in.Label)
		if err != nil {
			return nil, changeOut{}, err
		}

		o := changeOut{Changes: []string{}}
		if (in.Name == "" || in.Name == l.Name) && (in.Color == "" || in.Color == l.Color) {
			return nil, o, nil
		}
		done := &changes{dry: in.DryRun}
		if done.did("changed the label %s (it was named %s, coloured %s)", cmp.Or(in.Name, l.Name), l.Name, cmp.Or(l.Color, "none")) {
			fields := devicebuilder.LabelsUpdateFields{LabelId: l.Id, Name: in.Name}
			if in.Color != "" {
				fields.Color = in.Color
			}
			if _, err := r.db.Labels.Update(ctx, fields); err != nil {
				return nil, changeOut{}, fmt.Errorf("changing the label %s: %w", l.Name, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})

	type deleteIn struct {
		Label string `json:"label" jsonschema:"the label to delete, by name or id"`
		dryRunIn
	}
	add(r, deleteTool, &mcp.Tool{
		Name:        "label_delete",
		Description: "Delete a label, taking it off every device that has it. The devices themselves are not changed. Undo cannot bring it back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in deleteIn) (*mcp.CallToolResult, changeOut, error) {
		l, err := r.label(ctx, in.Label)
		if err != nil {
			return nil, changeOut{}, err
		}

		o := changeOut{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("deleted the label %s", l.Name) {
			if _, err := r.db.Labels.Delete(ctx, devicebuilder.LabelsDeleteFields{LabelId: l.Id}); err != nil {
				return nil, changeOut{}, fmt.Errorf("deleting the label %s: %w", l.Name, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

// label is the one label named by id or name, or an error saying where the labels are listed.
func (r *registry) label(ctx context.Context, idOrName string) (*devicebuilder.Label, error) {
	labels, err := r.labels(ctx)
	if err != nil {
		return nil, err
	}
	l := findLabel(labels, idOrName)
	if l == nil {
		return nil, fmt.Errorf("there is no label %s: label_list shows the ones there are", idOrName)
	}

	return l, nil
}
