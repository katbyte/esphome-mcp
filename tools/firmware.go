package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// outputTail is the most lines of a build's output an answer keeps: a full build runs to thousands, and a client needs the end, where a failure
// says why.
const outputTail = 60

func registerFirmwareTools(r *registry) {
	registerFirmwareInstall(r)
}

func registerFirmwareInstall(r *registry) {
	type in struct {
		Configuration string `json:"configuration"  jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Port          string `json:"port,omitempty" jsonschema:"flash over this serial port instead of over the network; the device's own address over the air by default"`
		dryRunIn
	}
	type out struct {
		Changed  bool     `json:"changed"             jsonschema:"the firmware was built and flashed; with a dry run, it would be"`
		Changes  []string `json:"changes"`
		Status   string   `json:"status,omitempty"    jsonschema:"how the job ended: completed, failed or cancelled"`
		ExitCode int      `json:"exit_code,omitempty"`
		Error    string   `json:"error,omitempty"`
		Output   []string `json:"output,omitempty"    jsonschema:"the last lines of the build and flash, where a failure says why"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "firmware_install",
		Description: "Build a device's firmware from its configuration and flash it, over the air by default or over a serial port. This is what makes a config_write or config_create take effect on the device. The device restarts when it is done. It runs to completion, which for a first build is minutes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if !done.did("built the firmware for %s and flashed it", in.Configuration) {
			o.Changed, o.Changes = true, done.list()

			return nil, o, nil
		}

		job, err := r.db.Firmware.Install(ctx, devicebuilder.FirmwareInstallFields{Configuration: in.Configuration, Port: in.Port})
		if err != nil {
			return nil, out{}, fmt.Errorf("starting the build and flash of %s: %w", in.Configuration, err)
		}
		if job.Answer == nil || job.Answer.JobId == "" {
			return nil, out{}, fmt.Errorf("the dashboard started no job to build and flash %s", in.Configuration)
		}

		final, lines, err := r.followJob(ctx, job.Answer.JobId)
		if err != nil {
			return nil, out{}, fmt.Errorf("following the build and flash of %s: %w", in.Configuration, err)
		}

		o.Changed, o.Changes = true, done.list()
		o.Output = tail(lines, outputTail)
		if final != nil {
			o.Status, o.ExitCode, o.Error = string(final.Status), final.ExitCode, final.Error
		}
		if final != nil && final.Status != devicebuilder.FirmwareJobStatusCompleted {
			return nil, o, fmt.Errorf("the build and flash of %s ended %s: %s", in.Configuration, final.Status, firstNonEmpty(final.Error, lastLine(lines)))
		}

		return nil, o, nil
	})
}

// followJob follows a firmware job to its end, answering the job as it ended and the lines it printed.
func (r *registry) followJob(ctx context.Context, id string) (*devicebuilder.FirmwareJob, []string, error) {
	var lines []string
	var final *devicebuilder.FirmwareJob
	onEvent := func(e devicebuilderws.Event) error {
		switch e.Name {
		case "output":
			var line string
			if json.Unmarshal(e.Data, &line) == nil {
				lines = append(lines, line)
			}
		case "result":
			var job devicebuilder.FirmwareJob
			if json.Unmarshal(e.Data, &job) == nil {
				final = &job
			}
		}

		return nil
	}
	err := r.conn.Stream(ctx, "firmware/follow_job", callParams(devicebuilder.FirmwareFollowJobFields{JobId: id}), onEvent, nil)

	return final, lines, err
}

// tail is the last n of the lines, all of them when there are fewer.
func tail(lines []string, n int) []string {
	if len(lines) <= n {
		return lines
	}

	return lines[len(lines)-n:]
}

// lastLine is the last of the lines, or "".
func lastLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}

	return lines[len(lines)-1]
}

// firstNonEmpty is the first of the texts that is not empty, or "".
func firstNonEmpty(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}

	return ""
}
