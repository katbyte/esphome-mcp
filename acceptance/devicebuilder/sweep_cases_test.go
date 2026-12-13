//go:build acceptance

package devicebuilder_test

import (
	"testing"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/pandorest/sweep"
)

// What the sweep asks about: the pretend devices .scripts/testenv.sh writes, and a board and component every dashboard knows.
const (
	sweepDevice    = "desk.yaml"
	sweepBoard     = "esp32dev"
	sweepComponent = "sensor.template"
)

// with is a case that asks a command with the fields given, of the command's own type.
func with(fields any) sweep.Case {
	return asking(sweep.Case{}, fields)
}

// asking is case c, asked with the fields given.
func asking(c sweep.Case, fields any) sweep.Case {
	c.Arguments = map[string]any{"fields": fields}

	return c
}

// stream is the case of a command that answers with events, which the sweep does not read: stream_test.go does.
func stream() sweep.Case {
	return sweep.Case{Skip: "answers with events, which TestStreams reads"}
}

// sweepCases are how the sweep treats each read that cannot simply be called with nothing.
func sweepCases(t *testing.T, db *devicebuilderclient.Client) map[string]sweep.Case {
	t.Helper()

	// the dashboard keeps its configs in git, and the sweep's device has a version from the start
	versions, err := db.VersionHistory.ListVersions(t.Context(), devicebuilder.VersionHistoryListVersionsFields{Configuration: sweepDevice})
	if err != nil || len(versions.Answer) == 0 {
		t.Fatalf("no version of %s to sweep the history with: %v", sweepDevice, err)
	}
	sha := versions.Answer[0].Sha
	if sha == "" {
		t.Fatalf("the newest version of %s has no sha: %v", sweepDevice, versions.Answer[0])
	}

	return map[string]sweep.Case{
		"VersionHistoryGetDiff":        with(devicebuilder.VersionHistoryGetDiffFields{Configuration: sweepDevice, Sha: sha}),
		"VersionHistoryGetVersion":     with(devicebuilder.VersionHistoryGetVersionFields{Configuration: sweepDevice, Sha: sha}),
		"AutomationsGetAvailable":      with(devicebuilder.AutomationsGetAvailableFields{Configuration: sweepDevice}),
		"AutomationsParse":             with(devicebuilder.AutomationsParseFields{Configuration: sweepDevice}),
		"AutomationsGetBodies":         with(devicebuilder.AutomationsGetBodiesFields{Refs: []devicebuilder.AutomationBodyRef{{Type: "actions", Id: "logger.log"}}}),
		"BoardsGetBoard":               with(devicebuilder.BoardsGetBoardFields{BoardId: sweepBoard}),
		"BoardsGetCompatibleBoards":    with(devicebuilder.BoardsGetCompatibleBoardsFields{BoardId: sweepBoard}),
		"ComponentsGetComponentBodies": with(devicebuilder.ComponentsGetComponentBodiesFields{ComponentIds: []string{sweepComponent}}),
		// a fault of the dashboard's: it answers the firmware's file path as deployed_version, as a path it cannot send
		"ConfigGetInfo":              asking(sweep.Case{Refused: "internal_error", Why: "Device Builder 1.28.2 fails for any device it has built"}, devicebuilder.ConfigGetInfoFields{Configuration: sweepDevice}),
		"DevicesDecodeBacktrace":     with(devicebuilder.DevicesDecodeBacktraceFields{Configuration: sweepDevice, Lines: []string{"Backtrace: 0x400d1234:0x3ffb1f50"}}),
		"DevicesGetConfig":           with(devicebuilder.DevicesGetConfigFields{Configuration: sweepDevice}),
		"DevicesGetEncryptionKey":    with(devicebuilder.DevicesGetEncryptionKeyFields{Configuration: sweepDevice}),
		"DevicesTroubleshoot":        with(devicebuilder.DevicesTroubleshootFields{Configuration: sweepDevice}),
		"DevicesStopStream":          asking(sweep.Case{Empty: "it answers nothing, whether there was a stream to stop or not"}, devicebuilder.DevicesStopStreamFields{StreamId: "no-such-stream"}),
		"EditorMigrateConfig":        asking(sweep.Case{Empty: "a config written for this release has nothing to move"}, devicebuilder.EditorMigrateConfigFields{Content: "esphome:\n  name: desk\n"}),
		"FirmwareGetBinaries":        with(devicebuilder.FirmwareGetBinariesFields{Configuration: sweepDevice}),
		"FirmwareGetJob":             asking(sweep.Case{Empty: "a new dashboard has run no job, and one it never ran is answered as nothing"}, devicebuilder.FirmwareGetJobFields{JobId: "no-such-job"}),
		"VersionHistoryListVersions": with(devicebuilder.VersionHistoryListVersionsFields{Configuration: sweepDevice}),
		"YamlSearch":                 with(devicebuilder.YamlSearchFields{Query: "esphome"}),

		"ConfigSerialPorts":         {Empty: "the dashboard runs in a container with no serial ports"},
		"DevicesListArchived":       {Empty: "a new dashboard has archived nothing"},
		"FirmwareGetJobs":           {Empty: "a new dashboard has run no job"},
		"LabelsList":                {Empty: "a new dashboard has no labels"},
		"VersionHistoryListDeleted": {Empty: "a new dashboard has deleted nothing"},

		"DevicesLogs":                  stream(),
		"DevicesValidate":              stream(),
		"DevicesSubscribeReachability": stream(),
		"EditorValidateYaml":           stream(),
		"FirmwareFollowJob":            stream(),
		"FirmwareFollowJobs":           stream(),
	}
}
