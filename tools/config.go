package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// deviceRow is one configured device as device_list gives it.
type deviceRow struct {
	Configuration  string   `json:"configuration"           jsonschema:"the device's configuration file, as config_read, config_write, config_validate and firmware_install take it"`
	Name           string   `json:"name"`
	FriendlyName   string   `json:"friendly_name,omitempty"`
	Area           string   `json:"area,omitempty"`
	Platform       string   `json:"platform,omitempty"      jsonschema:"the chip family it builds for, as esp32 or esp8266"`
	Board          string   `json:"board,omitempty"`
	Version        string   `json:"version,omitempty"       jsonschema:"the ESPHome version its firmware was built with"`
	Address        string   `json:"address,omitempty"       jsonschema:"where the dashboard reaches it"`
	Online         bool     `json:"online"                  jsonschema:"the dashboard reports it online; a device it has not heard from reads false"`
	UpdateWaiting  bool     `json:"update_waiting"          jsonschema:"newer firmware is waiting to be built and installed"`
	PendingChanges bool     `json:"pending_changes"         jsonschema:"its configuration was changed since its firmware was built, so a build and install would change the device"`
	Encrypted      bool     `json:"encrypted"               jsonschema:"the dashboard talks to it with an encryption key"`
	Labels         []string `json:"labels,omitempty"        jsonschema:"the labels it has, by name"`
}

// adoptableRow is one device the dashboard found that has no configuration yet, as device_list gives it: config_create makes one for it.
type adoptableRow struct {
	Name         string `json:"name"`
	FriendlyName string `json:"friendly_name,omitempty"`
	Network      string `json:"network,omitempty"`
	Project      string `json:"project,omitempty"`
	ImportURL    string `json:"import_url,omitempty"    jsonschema:"the package the device was built from, for config_create to adopt it"`
}

func registerDeviceTools(r *registry) {
	type in struct {
		Query string `json:"query,omitempty" jsonschema:"only devices with this in their configuration, name, friendly name, area or a label, whatever its case"`
		mcpregistry.PageIn
	}
	type out struct {
		Devices   []deviceRow    `json:"devices"`
		Adoptable []adoptableRow `json:"adoptable,omitempty" jsonschema:"devices the dashboard found with no configuration yet"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_list",
		Description: "List the devices the dashboard has a configuration for: whether each is online, the ESPHome version its firmware was built with, whether newer firmware or unbuilt changes are waiting, and whether the dashboard talks to it with an encryption key. The key itself is never given. Devices the dashboard found with no configuration yet are listed apart, which config_create makes one for. Sorted by configuration.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Devices.List(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the devices: %w", err)
		}

		// labels are named only when a device has one, so a dashboard without them is asked nothing more
		var labels []devicebuilder.Label
		if slices.ContainsFunc(got.Configured, func(d devicebuilder.Device) bool { return len(d.Labels) > 0 }) {
			if labels, err = r.labels(ctx); err != nil {
				return nil, out{}, err
			}
		}

		rows := []deviceRow{}
		for i := range got.Configured {
			d := &got.Configured[i]
			var named []string
			for _, id := range d.Labels {
				named = append(named, labelNames(labels, []string{id}))
			}
			if !has(in.Query, append([]string{d.Configuration, d.Name, d.FriendlyName, d.Area}, named...)...) {
				continue
			}
			row := deviceRow{
				Configuration: d.Configuration, Name: d.Name, FriendlyName: d.FriendlyName, Area: d.Area,
				Platform: d.TargetPlatform, Board: d.BoardId, Version: d.CurrentVersion, Address: cmp.Or(d.Ip, d.Address),
				UpdateWaiting: d.UpdateAvailable, PendingChanges: d.HasPendingChanges, Encrypted: d.ApiEncrypted, Labels: named,
			}
			if rs := d.RuntimeState; rs != nil {
				row.Online = rs.State == devicebuilder.DeviceRuntimeStateStateOnline
			}
			rows = append(rows, row)
		}
		slices.SortFunc(rows, func(a, b deviceRow) int {
			return cmp.Compare(strings.ToLower(a.Configuration), strings.ToLower(b.Configuration))
		})

		var o out
		o.Devices, o.PageOut = mcpregistry.Page(rows, in.PageIn)
		for i := range got.Importable {
			a := &got.Importable[i]
			if a.Ignored || !has(in.Query, a.Name, a.FriendlyName, a.Network) {
				continue
			}
			o.Adoptable = append(o.Adoptable, adoptableRow{Name: a.Name, FriendlyName: a.FriendlyName, Network: a.Network, Project: a.ProjectName, ImportURL: a.PackageImportUrl})
		}

		return nil, o, nil
	})
}

// configUndo is the one kind undo knows: a device's configuration, read whole and written back whole.
var configUndo = undoable(&undoKind{
	name: "configuration",
	read: func(ctx context.Context, r *registry, id string) (json.RawMessage, error) {
		content, err := r.readConfig(ctx, id)
		if err != nil {
			return nil, err
		}

		return json.Marshal(content)
	},
	put: func(ctx context.Context, r *registry, id string, was, _ json.RawMessage) error {
		if was == nil {
			return fmt.Errorf("the configuration %s was made, so putting it back means removing it: do that in the dashboard", id)
		}
		content, err := fromJSON[string](was)
		if err != nil {
			return err
		}

		return r.writeConfig(ctx, id, content)
	},
})

// readConfig is a configuration's content, or "" when the dashboard has none for it.
func (r *registry) readConfig(ctx context.Context, name string) (string, error) {
	got, err := r.db.Devices.GetConfig(ctx, devicebuilder.DevicesGetConfigFields{Configuration: name})
	if err != nil {
		return "", err
	}
	if got.Answer == nil {
		return "", nil
	}

	return *got.Answer, nil
}

// writeConfig writes a configuration's content whole.
func (r *registry) writeConfig(ctx context.Context, name, content string) error {
	_, err := r.db.Devices.UpdateConfig(ctx, devicebuilder.DevicesUpdateConfigFields{Configuration: name, Content: content})

	return err
}

func registerConfigTools(r *registry) {
	registerConfigRead(r)
	registerConfigValidate(r)
	registerConfigCreate(r)
	registerConfigWrite(r)
}

func registerConfigRead(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
	}
	type out struct {
		Configuration string `json:"configuration"`
		Content       string `json:"content"       jsonschema:"the configuration's YAML, with !secret references left as they are; no secret value is read here"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "config_read",
		Description: "Read a device's configuration: its YAML as the dashboard's editor shows it, with !secret references left as they are. config_write sends it back changed.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		content, err := r.readConfig(ctx, in.Configuration)
		if err != nil {
			return nil, out{}, fmt.Errorf("reading the configuration %s: %w", in.Configuration, err)
		}
		if content == "" {
			return nil, out{}, fmt.Errorf("the dashboard has no configuration named %s: device_list shows the ones it has", in.Configuration)
		}

		return nil, out{Configuration: in.Configuration, Content: content}, nil
	})
}

func registerConfigValidate(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
	}
	type out struct {
		Valid  bool     `json:"valid"  jsonschema:"the configuration compiles"`
		Output []string `json:"output" jsonschema:"the validator's lines, with secret values hidden"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "config_validate",
		Description: "Check a device's configuration without building firmware: whether it compiles, and the validator's lines. Secret values stay hidden. Run it after config_write, before firmware_install.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Output: []string{}}
		var result struct {
			Success bool `json:"success"`
			Code    int  `json:"code"`
		}
		onEvent := func(e devicebuilderws.Event) error {
			switch e.Name {
			case "output":
				var line string
				if json.Unmarshal(e.Data, &line) == nil {
					o.Output = append(o.Output, strings.TrimRight(colour.ReplaceAllString(line, ""), "\r\n"))
				}
			case "result":
				_ = json.Unmarshal(e.Data, &result)
			}

			return nil
		}
		fields := devicebuilder.DevicesValidateFields{Configuration: in.Configuration}
		if err := r.conn.Stream(ctx, "devices/validate", callParams(fields), onEvent, nil); err != nil {
			return nil, out{}, fmt.Errorf("validating the configuration %s: %w", in.Configuration, err)
		}
		o.Valid = result.Success && result.Code == 0

		return nil, o, nil
	})
}

func registerConfigCreate(r *registry) {
	type in struct {
		Configuration string `json:"configuration"           jsonschema:"the file to make, ending .yaml (plug.yaml)"`
		Content       string `json:"content"                 jsonschema:"the configuration's YAML"`
		FriendlyName  string `json:"friendly_name,omitempty" jsonschema:"a name to show for the device"`
		Overwrite     bool   `json:"overwrite,omitempty"     jsonschema:"replace a configuration of that name if one is already there"`
		dryRunIn
	}
	type out struct {
		Changed       bool     `json:"changed"`
		Changes       []string `json:"changes"`
		Configuration string   `json:"configuration,omitempty" jsonschema:"the configuration made, as the other tools take it"`
		Warning       string   `json:"warning,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "config_create",
		Description: "Make a configuration for a device that has none, from a name and its YAML: for a device flashed elsewhere that device_list shows as adoptable, or a new one. Validate it with config_validate and build it with firmware_install. Undo does not remove it; delete it in the dashboard.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		name := strings.TrimSpace(strings.TrimSuffix(in.Configuration, ".yaml"))
		if name == "" {
			return nil, o, errors.New("a configuration needs a name ending .yaml, such as plug.yaml")
		}
		if done.did("made the configuration %s", in.Configuration) {
			got, err := r.db.Devices.Create(ctx, devicebuilder.DevicesCreateFields{Name: name, FriendlyName: in.FriendlyName, FileContent: in.Content, Overwrite: &in.Overwrite})
			if err != nil {
				return nil, out{}, fmt.Errorf("making the configuration %s: %w", in.Configuration, err)
			}
			if got.Answer != nil {
				o.Configuration, o.Warning = got.Answer.Configuration, got.Answer.Warning
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerConfigWrite(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Content       string `json:"content"       jsonschema:"the whole configuration's YAML, as config_read gives it, changed"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
		undoOut
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "config_write",
		Description: "Write a device's configuration whole, replacing what is there with the content given. Read it first with config_read, change it, and send it all back. Check it with config_validate and flash it with firmware_install. Nothing is built or flashed here, so the device runs the old firmware until then.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		was, err := r.readConfig(ctx, in.Configuration)
		if err != nil {
			return nil, out{}, fmt.Errorf("reading the configuration %s: %w", in.Configuration, err)
		}
		if was == "" {
			return nil, out{}, fmt.Errorf("the dashboard has no configuration named %s: config_create makes one, and device_list shows the ones it has", in.Configuration)
		}
		if was == in.Content {
			return nil, o, nil
		}

		done := &changes{dry: in.DryRun}
		if done.did("wrote the configuration %s", in.Configuration) {
			if err := r.keep(ctx, configUndo.name, in.Configuration, in.Configuration); err != nil {
				return nil, out{}, err
			}
			if err := r.writeConfig(ctx, in.Configuration, in.Content); err != nil {
				return nil, out{}, fmt.Errorf("writing the configuration %s: %w", in.Configuration, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

// callParams is the positional arguments a command takes, as the generated client sends them: the one record it requires.
func callParams(fields any) []any {
	return client.CallParams(1, fields)
}
