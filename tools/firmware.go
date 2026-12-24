package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// outputTail is the most lines of a build's output an answer keeps: a full build runs to thousands, and a client needs the end, where a failure
// says why. failureTail is the fewer lines put into a failure's own message, so the reason is read without opening the structured output.
const (
	outputTail  = 60
	failureTail = 15
	// memoryTail is the lines a memory analysis keeps: its tables are long, and the whole of them is the answer
	memoryTail = 200
)

func registerFirmwareTools(r *registry) {
	registerFirmwareInstall(r)
	registerFirmwareJobs(r)
	registerFirmwareCancel(r)
	registerFirmwareClean(r)
	registerFirmwareResetBuildEnv(r)
	registerFirmwareAnalyzeMemory(r)
}

func registerFirmwareAnalyzeMemory(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"          jsonschema:"the firmware was built to measure it; nothing was flashed"`
		Changes []string `json:"changes"`
		Status  string   `json:"status,omitempty" jsonschema:"how the job ended: completed, failed or cancelled"`
		Output  []string `json:"output,omitempty" jsonschema:"the analysis: how much flash and memory each part of the firmware takes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "firmware_analyze_memory",
		Description: "Build a device's firmware and say how much flash and memory each part of it takes, to find what to cut when a build no longer fits. Nothing is flashed; the device is not touched. It runs to completion, which for a first build is minutes.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if !done.did("built the firmware for %s to measure it", in.Configuration) {
			o.Changed, o.Changes = true, done.list()

			return nil, o, nil
		}

		job, err := r.db.Firmware.AnalyzeMemory(ctx, devicebuilder.FirmwareAnalyzeMemoryFields{Configuration: in.Configuration})
		if err != nil {
			return nil, out{}, fmt.Errorf("starting the memory analysis of %s: %w", in.Configuration, err)
		}
		if job.Answer == nil || job.Answer.JobId == "" {
			return nil, out{}, fmt.Errorf("the dashboard started no job to analyse %s", in.Configuration)
		}

		final, lines, err := r.followJob(ctx, job.Answer.JobId)
		if err != nil {
			return nil, out{}, fmt.Errorf("following the memory analysis of %s: %w", in.Configuration, err)
		}
		o.Output = tail(lines, memoryTail)
		if final != nil {
			o.Status = string(final.Status)
		}
		if final != nil && final.Status != devicebuilder.FirmwareJobStatusCompleted {
			why := firstNonEmpty(strings.Join(tail(lines, failureTail), "\n"), final.Error)
			text := fmt.Sprintf("the memory analysis of %s ended %s:\n%s", in.Configuration, final.Status, why)

			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, o, nil
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

// jobRow is one build or flash job as firmware_jobs gives it. The dashboard keeps no output for a finished job, so that is not here: the build
// and flash lines come live from firmware_install as it runs.
type jobRow struct {
	JobID         string `json:"job_id"`
	Configuration string `json:"configuration,omitempty"`
	Type          string `json:"type,omitempty"          jsonschema:"what the job does: compile, upload, install, clean, reset_build_env"`
	Status        string `json:"status,omitempty"        jsonschema:"queued, running, completed, failed or cancelled"`
	DependsOn     string `json:"depends_on,omitempty"    jsonschema:"the job this one waits for, as an upload waits on the compile before it"`
	Device        string `json:"device,omitempty"`
	Progress      int    `json:"progress,omitempty"`
	ExitCode      int    `json:"exit_code,omitempty"`
	Error         string `json:"error,omitempty"`
}

func registerFirmwareJobs(r *registry) {
	type in struct {
		Configuration string `json:"configuration,omitempty" jsonschema:"only this device's jobs, as device_list gives it (plug.yaml)"`
		Status        string `json:"status,omitempty"        jsonschema:"only jobs in this state: queued, running, completed, failed or cancelled"`
	}
	type out struct {
		Jobs []jobRow `json:"jobs"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "firmware_jobs",
		Description: "List the dashboard's build and flash jobs: each job's type (compile, upload, install), its state, and the job it waits for. An install is a compile and then an upload that waits on it, so this shows whether a flash has really finished. The dashboard keeps no output for a finished job; the build and flash lines come from firmware_install as it runs. Narrow to one device with configuration, or one state with status.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Firmware.GetJobs(ctx, devicebuilder.FirmwareGetJobsFields{Configuration: in.Configuration, Status: in.Status})
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the jobs: %w", err)
		}

		o := out{Jobs: []jobRow{}}
		for i := range got.Answer {
			j := &got.Answer[i]
			o.Jobs = append(o.Jobs, jobRow{JobID: j.JobId, Configuration: j.Configuration, Type: string(j.JobType), Status: string(j.Status), DependsOn: j.DependsOn, Device: j.DeviceName, Progress: j.Progress, ExitCode: j.ExitCode, Error: j.Error})
		}

		return nil, o, nil
	})
}

func registerFirmwareCancel(r *registry) {
	type in struct {
		JobID string `json:"job_id" jsonschema:"the job to stop, as firmware_jobs gives it"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "firmware_cancel",
		Description: "Stop a running or queued build or flash job, by its id from firmware_jobs. A job that has already finished is left as it is.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("stopped the job %s", in.JobID) {
			if _, err := r.db.Firmware.Cancel(ctx, devicebuilder.FirmwareCancelFields{JobId: in.JobID}); err != nil {
				return nil, out{}, fmt.Errorf("stopping the job %s: %w", in.JobID, err)
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerFirmwareClean(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
		JobID   string   `json:"job_id,omitempty" jsonschema:"the clean's own job, to watch with firmware_jobs"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "firmware_clean",
		Description: "Delete a device's build files so its next build starts from scratch. Nothing on the device changes; the next firmware_install rebuilds. Use it when a build is stuck on stale files.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("cleaned the build files for %s", in.Configuration) {
			got, err := r.db.Firmware.Clean(ctx, devicebuilder.FirmwareCleanFields{Configuration: in.Configuration})
			if err != nil {
				return nil, out{}, fmt.Errorf("cleaning the build files for %s: %w", in.Configuration, err)
			}
			if got.Answer != nil {
				o.JobID = got.Answer.JobId
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

func registerFirmwareResetBuildEnv(r *registry) {
	type in struct {
		dryRunIn
	}
	type out struct {
		Changed bool     `json:"changed"`
		Changes []string `json:"changes"`
		JobID   string   `json:"job_id,omitempty" jsonschema:"the reset's own job, to watch with firmware_jobs"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "firmware_reset_build_env",
		Description: "Reset the whole build environment the dashboard shares across devices. Nothing on any device changes; the next firmware_install rebuilds. Heavier than firmware_clean, for when builds fail across devices.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		o := out{Changes: []string{}}
		done := &changes{dry: in.DryRun}
		if done.did("reset the build environment") {
			got, err := r.db.Firmware.ResetBuildEnv(ctx)
			if err != nil {
				return nil, out{}, fmt.Errorf("resetting the build environment: %w", err)
			}
			if got.Answer != nil {
				o.JobID = got.Answer.JobId
			}
		}
		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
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
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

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

		// the job the install starts is the compile; a compile that worked is followed by an upload that waits on it and does the real
		// flashing, so follow that too and answer with it. A compile that failed has no upload to wait for.
		if final != nil && final.Status == devicebuilder.FirmwareJobStatusCompleted {
			upload, uerr := r.dependentUpload(ctx, in.Configuration, job.Answer.JobId)
			if uerr != nil {
				return nil, out{}, fmt.Errorf("finding the upload that flashes %s: %w", in.Configuration, uerr)
			}
			if upload == "" {
				return nil, out{}, fmt.Errorf("built the firmware for %s but found no upload job flashing it: check firmware_jobs", in.Configuration)
			}

			ufinal, ulines, ferr := r.followJob(ctx, upload)
			if ferr != nil {
				return nil, out{}, fmt.Errorf("following the flash of %s: %w", in.Configuration, ferr)
			}
			final, lines = ufinal, append(lines, ulines...)
		}

		o.Output = tail(lines, outputTail)
		if final != nil {
			o.Status, o.ExitCode, o.Error = string(final.Status), final.ExitCode, final.Error
		}

		// a job that did not end completed is a failed install: answer with the last output lines, which say why it failed, as an error result
		// the client reads beside the structured output, not a bare Go error that would throw the output away. Nothing reached the device, so it
		// is not a change.
		if final != nil && final.Status != devicebuilder.FirmwareJobStatusCompleted {
			why := firstNonEmpty(strings.Join(tail(lines, failureTail), "\n"), final.Error)
			text := fmt.Sprintf("the build and flash of %s ended %s:\n%s", in.Configuration, final.Status, why)

			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, o, nil
		}

		o.Changed, o.Changes = true, done.list()

		return nil, o, nil
	})
}

// dependentUpload is the id of the upload job the dashboard queued to flash a device after its compile, found by its depends_on, or "" when
// none is there. The install makes a compile and then this upload that waits on it, and the upload is where the device is really flashed. The
// upload is queued when the install starts, so by the time its compile ends it is listed; it is given a few tries in case it is not yet.
func (r *registry) dependentUpload(ctx context.Context, configuration, compileJobID string) (string, error) {
	for try := 0; ; try++ {
		got, err := r.db.Firmware.GetJobs(ctx, devicebuilder.FirmwareGetJobsFields{Configuration: configuration})
		if err != nil {
			return "", err
		}
		for i := range got.Answer {
			if j := &got.Answer[i]; j.JobType == devicebuilder.FirmwareJobJobTypeUpload && j.DependsOn == compileJobID {
				return j.JobId, nil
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

// followJob follows a firmware job to its end, answering the job as it ended and the lines it printed.
func (r *registry) followJob(ctx context.Context, id string) (*devicebuilder.FirmwareJob, []string, error) {
	var lines []string
	var final *devicebuilder.FirmwareJob
	onEvent := func(e devicebuilderws.Event) error {
		switch e.Name {
		case "output":
			var line string
			if json.Unmarshal(e.Data, &line) == nil {
				lines = append(lines, strings.TrimRight(colour.ReplaceAllString(line, ""), "\r\n"))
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

// firstNonEmpty is the first of the texts that is not empty, or "".
func firstNonEmpty(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}

	return ""
}
