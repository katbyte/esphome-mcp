package tools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerHistoryTools(r *registry) {
	registerConfigHistory(r)
	registerConfigVersion(r)
	registerConfigDeleted(r)
	registerConfigRestore(r)
}

// versionRow is one saved version of a configuration, as config_history gives it.
type versionRow struct {
	Sha     string `json:"sha"               jsonschema:"the version, as config_version and config_restore take it"`
	Message string `json:"message,omitempty" jsonschema:"what the dashboard said of the change"`
	Author  string `json:"author,omitempty"`
	Time    string `json:"time,omitempty"`
}

func registerConfigHistory(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		mcpregistry.PageIn
	}
	type out struct {
		Versions []versionRow `json:"versions"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "config_history",
		Description: "List the saved versions of a device's configuration, newest first: the dashboard keeps one each time it is changed. config_version shows one or how it differs from now, and config_restore puts one back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		got, err := r.db.VersionHistory.ListVersions(ctx, devicebuilder.VersionHistoryListVersionsFields{Configuration: in.Configuration})
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the versions of %s: %w", in.Configuration, err)
		}

		rows := make([]versionRow, 0, len(got.Answer))
		for _, v := range got.Answer {
			row := versionRow{Sha: v.Sha, Message: v.Message, Author: v.Author}
			if v.Timestamp > 0 {
				row.Time = time.Unix(int64(v.Timestamp), 0).UTC().Format(time.RFC3339)
			}
			rows = append(rows, row)
		}

		var o out
		o.Versions, o.PageOut = mcpregistry.Page(rows, in.PageIn)

		return nil, o, nil
	})
}

func registerConfigVersion(r *registry) {
	type in struct {
		Configuration string `json:"configuration"  jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Sha           string `json:"sha"            jsonschema:"the version, as config_history gives it"`
		Diff          bool   `json:"diff,omitempty" jsonschema:"answer how that version differs from the configuration now, rather than the whole of it"`
	}
	type out struct {
		Configuration string `json:"configuration"`
		Sha           string `json:"sha"`
		Content       string `json:"content,omitempty" jsonschema:"the configuration's YAML as it was then"`
		Diff          string `json:"diff,omitempty"    jsonschema:"how that version differs from the configuration now, as a unified diff; empty when they are the same"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "config_version",
		Description: "Show one saved version of a device's configuration, by its sha from config_history: the whole YAML as it was then, or with diff how it differs from the configuration now. A password or key written in place is hidden; config_restore puts the version back whole.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Configuration: in.Configuration, Sha: in.Sha}
		if in.Diff {
			got, err := r.db.VersionHistory.GetDiff(ctx, devicebuilder.VersionHistoryGetDiffFields{Configuration: in.Configuration, Sha: in.Sha})
			if err != nil {
				return nil, out{}, fmt.Errorf("comparing %s of %s with now: %w", in.Sha, in.Configuration, err)
			}
			if got.Answer != nil {
				o.Diff = hideValuesIn(got.Answer.Diff)
			}

			return nil, o, nil
		}

		got, err := r.db.VersionHistory.GetVersion(ctx, devicebuilder.VersionHistoryGetVersionFields{Configuration: in.Configuration, Sha: in.Sha})
		if err != nil {
			return nil, out{}, fmt.Errorf("reading %s of %s: %w", in.Sha, in.Configuration, err)
		}
		if got.Answer != nil {
			o.Content = hideValuesIn(got.Answer.Content)
		}

		return nil, o, nil
	})
}

func registerConfigDeleted(r *registry) {
	type out struct {
		Configurations []string `json:"configurations" jsonschema:"each deleted configuration whose history is kept, as config_history and config_restore take it"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "config_deleted",
		Description: "List the configurations that were deleted but whose saved versions the dashboard still keeps. config_restore brings one back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, out, error) {
		got, err := r.db.VersionHistory.ListDeleted(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the deleted configurations: %w", err)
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

func registerConfigRestore(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the configuration to put back, as config_history or config_deleted gives it (plug.yaml)"`
		Sha           string `json:"sha,omitempty" jsonschema:"the version to put back, as config_history gives it; the last saved one unless given"`
		dryRunIn
	}
	type out struct {
		Changed      bool     `json:"changed"`
		Changes      []string `json:"changes"`
		RestoredFrom string   `json:"restored_from,omitempty" jsonschema:"the version put back"`
		undoOut
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "config_restore",
		Description: "Put back a saved version of a device's configuration, or bring back a deleted one. Nothing is built or flashed: run firmware_install for the device to run it. Undo puts back what was there before; a configuration brought back from deleted is removed with device_delete.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if !done.did("restored the configuration %s to %s", in.Configuration, cmp.Or(in.Sha, "its last saved version")) {
			o.Changed, o.Changes = true, done.list()

			return nil, o, nil
		}

		// a configuration that is there now is kept to undo; one brought back from deleted has nothing to keep
		_, err := r.readConfig(ctx, in.Configuration)
		switch {
		case err == nil:
			if err := r.keep(ctx, configUndo.name, in.Configuration, in.Configuration); err != nil {
				return nil, out{}, err
			}
		case !client.IsRefusedCall(err, "not_found"):
			return nil, out{}, fmt.Errorf("reading the configuration %s: %w", in.Configuration, err)
		}

		fields := devicebuilder.VersionHistoryRestoreFields{Configuration: in.Configuration, Sha: in.Sha}
		got, err := r.db.VersionHistory.Restore(ctx, fields)
		if err != nil {
			return nil, out{}, fmt.Errorf("restoring the configuration %s: %w", in.Configuration, err)
		}
		o.RestoredFrom = field(got.Answer, "restored_from")
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}
