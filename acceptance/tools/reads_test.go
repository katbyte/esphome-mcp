//go:build acceptance

package tools_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/mcp/acctest"
)

// The devices the dashboard starts with are listed as they are: desk and porch are programs, desk encrypts, shed and broken are for a chip and
// have never been built. A query narrows the list by any of a device's names, whatever its case.
func TestDeviceList(t *testing.T) {
	got := call(t, "device_list", nil)
	devices := acctest.Rows(t, got["devices"], "devices")
	for _, want := range []string{deskConfig, porchConfig, shedConfig, brokenConfig} {
		if row(devices, "configuration", want) == nil {
			t.Fatalf("device_list has no %s: %v", want, devices)
		}
	}
	if total := acctest.Num(t, got["total"], "total"); total != len(devices) {
		t.Errorf("device_list says there are %d devices and lists %d", total, len(devices))
	}

	if d := row(devices, "configuration", deskConfig); acctest.Str(d["name"]) != "desk" || acctest.Str(d["friendly_name"]) != "Desk" || acctest.Str(d["platform"]) != "host" || !acctest.IsBool(d["encrypted"], true) || acctest.Str(d["address"]) == "" {
		t.Errorf("desk = %v", d)
	}
	if d := row(devices, "configuration", porchConfig); !acctest.IsBool(d["encrypted"], false) {
		t.Errorf("porch = %v, want it not encrypted", d)
	}
	if d := row(devices, "configuration", shedConfig); acctest.Str(d["platform"]) != "esp32" || acctest.Str(d["board"]) != "esp32dev" || !acctest.IsBool(d["pending_changes"], true) || !acctest.IsBool(d["online"], false) {
		t.Errorf("shed = %v, want an esp32 never built and not online", d)
	}

	only := acctest.Rows(t, call(t, "device_list", map[string]any{"query": "DESK"})["devices"], "devices")
	if len(only) != 1 || acctest.Str(only[0]["configuration"]) != deskConfig {
		t.Errorf("device_list for DESK = %v, want desk alone", only)
	}
	if none := acctest.Rows(t, call(t, "device_list", map[string]any{"query": "no device is called this"})["devices"], "devices"); len(none) != 0 {
		t.Errorf("device_list for a name nothing has = %v", none)
	}
}

// A configuration is read as the dashboard's editor shows it, a secret left as its name; secrets.yaml and the dashboard's own files are refused
// however they are asked for, and a configuration that is not there is said to be missing.
func TestConfigRead(t *testing.T) {
	got := call(t, "config_read", map[string]any{"configuration": deskConfig})
	if yaml := acctest.Str(got["content"]); acctest.Str(got["configuration"]) != deskConfig || !strings.Contains(yaml, "name: desk") || !strings.Contains(yaml, "key: !secret desk_api_key") {
		t.Errorf("config_read desk = %v", got)
	}

	for _, private := range []string{"secrets.yaml", "./secrets.yaml", "../config/secrets.yaml", ".esphome/storage/desk.yaml.json"} {
		for _, tool := range []string{"config_read", "config_validate", "config_history"} {
			if said := refused(t, tool, map[string]any{"configuration": private}); !strings.Contains(said, "out of reach") {
				t.Errorf("%s %s said %q, want it refused as out of reach", tool, private, said)
			}
		}
	}
	if said := refused(t, "config_read", map[string]any{"configuration": "nothing-here.yaml"}); !strings.Contains(said, "not found") {
		t.Errorf("config_read of a configuration that is not there said %q", said)
	}
}

// A configuration is checked without building it: a sound one is valid, and one that is not says the line that is wrong. The validator's colour
// codes are left out.
func TestConfigValidate(t *testing.T) {
	sound := call(t, "config_validate", map[string]any{"configuration": deskConfig})
	if lines := acctest.Strs(t, sound["output"], "output"); !acctest.IsBool(sound["valid"], true) || len(lines) == 0 {
		t.Errorf("config_validate desk = %v", sound)
	}

	wrong := call(t, "config_validate", map[string]any{"configuration": brokenConfig})
	said := strings.Join(acctest.Strs(t, wrong["output"], "output"), "\n")
	if !acctest.IsBool(wrong["valid"], false) || !strings.Contains(said, "NOT_A_LEVEL") || !strings.Contains(said, "broken.yaml") {
		t.Errorf("config_validate broken = %v, want it not valid and the level named", wrong)
	}
	if strings.Contains(said, "\x1b") || strings.Contains(said, `\033`) {
		t.Errorf("config_validate left colour codes in: %q", said)
	}
}

// A device is asked itself what it is and what it reads, with the key the dashboard holds for one that encrypts; one that is not there is said to
// be unreachable, with where it was looked for.
func TestADeviceItself(t *testing.T) {
	info := call(t, "device_info", map[string]any{"configuration": deskConfig, "address": desk})
	if acctest.Str(info["name"]) != "desk" || acctest.Str(info["friendly_name"]) != "Desk" || acctest.Str(info["mac_address"]) != "02:00:00:00:0D:01" || !acctest.IsBool(info["encrypted"], true) || !acctest.IsBool(info["encryption_supported"], true) || acctest.Str(info["esphome_version"]) == "" {
		t.Errorf("device_info desk = %v", info)
	}
	if info = call(t, "device_info", map[string]any{"configuration": porchConfig, "address": porch}); acctest.Str(info["name"]) != "porch" || !acctest.IsBool(info["encrypted"], false) {
		t.Errorf("device_info porch = %v, want it reached with no encryption", info)
	}

	// desk reads its sensor every ten seconds, so one that has only just started has no reading yet, and it is waited for
	var entities []map[string]any
	if !acctest.Eventually(func() bool {
		entities = acctest.Rows(t, call(t, "device_states", map[string]any{"configuration": deskConfig, "address": desk})["entities"], "entities")
		e := row(entities, "name", "Temperature")

		return acctest.Str(e["kind"]) == "sensor" && acctest.DecimalOr0(e["state"]) == 21.5
	}) {
		t.Errorf("desk's Temperature = %v, want a sensor reading 21.5", row(entities, "name", "Temperature"))
	}
	// Status says whether something is connected to the device, which turns on a moment after this call connects, so its state is either
	if e := row(entities, "name", "Status"); acctest.Str(e["kind"]) != "binary_sensor" || acctest.Str(e["device_class"]) != "connectivity" || acctest.Str(e["category"]) != "diagnostic" {
		t.Errorf("desk's Status = %v, want a diagnostic binary sensor for connectivity", e)
	}
	if only := acctest.Rows(t, call(t, "device_states", map[string]any{"configuration": deskConfig, "address": desk, "query": "TEMP"})["entities"], "entities"); len(only) != 1 {
		t.Errorf("device_states for TEMP = %v, want Temperature alone", only)
	}
	if door := row(acctest.Rows(t, call(t, "device_states", map[string]any{"configuration": porchConfig, "address": porch})["entities"], "entities"), "name", "Door"); !acctest.IsBool(door["state"], true) {
		t.Errorf("porch's Door = %v, want it on", door)
	}

	// shed was never flashed, so nothing answers at its address
	if said := refused(t, "device_info", map[string]any{"configuration": shedConfig}); !strings.Contains(said, "shed") {
		t.Errorf("device_info shed said %q, want where it was looked for", said)
	}
	if said := refused(t, "device_states", map[string]any{"configuration": "secrets.yaml"}); !strings.Contains(said, "out of reach") {
		t.Errorf("device_states secrets.yaml said %q", said)
	}
}

// A device's log is read through the dashboard for as long or as many lines as asked, only the lines that match when asked, without the colour
// codes the lines carry.
func TestDeviceLogs(t *testing.T) {
	got := call(t, "device_logs", map[string]any{"configuration": porchConfig, "seconds": 20, "lines": 5})
	lines := acctest.Strs(t, got["lines"], "lines")
	if len(lines) != 5 || acctest.Str(got["ended"]) != "lines" {
		t.Errorf("device_logs porch for 5 lines = %d lines, ended %q", len(lines), acctest.Str(got["ended"]))
	}
	if said := strings.Join(lines, "\n"); strings.Contains(said, "\x1b") || strings.Contains(said, `\033`) {
		t.Errorf("device_logs left colour codes in: %q", said)
	}

	// what a device is set up with is said as a log starts, so desk's sensor is named in the first seconds
	got = call(t, "device_logs", map[string]any{"configuration": deskConfig, "seconds": 5, "match": "TEMPERATURE"})
	lines = acctest.Strs(t, got["lines"], "lines")
	if len(lines) == 0 || acctest.Str(got["ended"]) != "time" {
		t.Errorf("device_logs desk for Temperature = %v", got)
	}
	for _, line := range lines {
		if !strings.Contains(strings.ToLower(line), "temperature") {
			t.Errorf("device_logs matching Temperature answered %q", line)
		}
	}
}

// Why a device cannot be reached is found by looking its name up and pinging it: desk is found and answers, shed is neither.
func TestDeviceTroubleshoot(t *testing.T) {
	there := call(t, "device_troubleshoot", map[string]any{"configuration": deskConfig})
	if !acctest.IsBool(there["name_found"], true) || !acctest.IsBool(there["pinged"], true) || len(acctest.Strs(t, there["name_addresses"], "name_addresses")) == 0 {
		t.Errorf("device_troubleshoot desk = %v, want it found and answering", there)
	}

	gone := call(t, "device_troubleshoot", map[string]any{"configuration": shedConfig})
	if acctest.Str(gone["address"]) != "shed.local" || !acctest.IsBool(gone["name_found"], false) || !acctest.IsBool(gone["pinged"], false) {
		t.Errorf("device_troubleshoot shed = %v, want it not found and not answering", gone)
	}
}

// A crash's lines are turned into places in the code from the firmware the dashboard built, and one it never built says so.
func TestDeviceBacktrace(t *testing.T) {
	got := call(t, "device_backtrace", map[string]any{"configuration": shedConfig, "backtrace": "Backtrace: 0x400d1234:0x3ffb1f50 0x400d5678:0x3ffb1f70"})
	if acctest.Str(got["unavailable"]) != "no_build" || len(acctest.RowsOfAny(got["decoded"])) != 0 {
		t.Errorf("device_backtrace shed = %v, want it to say there is no build", got)
	}
	if got = call(t, "device_backtrace", map[string]any{"configuration": shedConfig, "backtrace": "nothing like a crash"}); acctest.Str(got["unavailable"]) != "no_backtrace" {
		t.Errorf("device_backtrace of lines with no address in them = %v, want it to say there is no backtrace", got)
	}
}

// The catalog says what a configuration can be written from: components and their settings, boards and their pins.
func TestCatalog(t *testing.T) {
	found := call(t, "component_list", map[string]any{"query": "dht"})
	if dht := row(acctest.Rows(t, found["components"], "components"), "id", "sensor.dht"); acctest.Str(dht["category"]) != "sensor" || acctest.Str(dht["docs"]) == "" {
		t.Errorf("component_list for dht = %v", found)
	}
	if len(acctest.RowsOf(found["categories"])) == 0 {
		t.Errorf("component_list named no categories: %v", found["categories"])
	}

	docs := acctest.Rows(t, call(t, "component_get", map[string]any{"components": []string{"sensor.dht"}})["components"], "components")
	if len(docs) != 1 {
		t.Fatalf("component_get sensor.dht = %v", docs)
	}
	if pin := row(acctest.Rows(t, docs[0]["options"], "options"), "key", "pin"); !acctest.IsBool(pin["required"], true) {
		t.Errorf("sensor.dht's pin = %v, want it required", pin)
	}

	boards := acctest.Rows(t, call(t, "board_list", map[string]any{"query": "esp32dev"})["boards"], "boards")
	if b := row(boards, "id", "esp32dev"); acctest.Str(b["platform"]) != "esp32" || acctest.Str(b["board"]) != "esp32dev" {
		t.Errorf("board_list for esp32dev = %v", boards)
	}
	if all := acctest.Rows(t, call(t, "board_list", map[string]any{"platform": "esp8266"})["boards"], "boards"); len(all) == 0 || slices.ContainsFunc(all, func(b map[string]any) bool { return acctest.Str(b["platform"]) != "esp8266" }) {
		t.Errorf("board_list for esp8266 answered %d boards, not all of that chip", len(all))
	}

	board := call(t, "board_get", map[string]any{"board": "esp32dev"})
	pins := acctest.Rows(t, board["pins"], "pins")
	if len(pins) < 20 || acctest.Str(board["platform"]) != "esp32" {
		t.Errorf("board_get esp32dev = %d pins on %q", len(pins), acctest.Str(board["platform"]))
	}
	if said := refused(t, "board_get", map[string]any{"board": "no-such-board"}); said == "" {
		t.Error("board_get took a board there is not")
	}

	version := call(t, "dashboard_version", nil)
	actual, err := checking.Config.Version(t.Context())
	if err != nil || actual.Answer == nil {
		t.Fatalf("asking the dashboard its version: %v", err)
	}
	if acctest.Str(version["esphome_version"]) != actual.Answer.EsphomeVersion || acctest.Str(version["dashboard_version"]) != actual.Answer.ServerVersion {
		t.Errorf("dashboard_version = %v, and the dashboard says %s and %s", version, actual.Answer.EsphomeVersion, actual.Answer.ServerVersion)
	}
}

// A search reads every device's configuration and never secrets.yaml, and a password written into a configuration is hidden in what it shows.
func TestYamlSearch(t *testing.T) {
	results := acctest.Rows(t, call(t, "yaml_search", map[string]any{"query": "password", "context": 1})["results"], "results")
	shed := row(results, "configuration", shedConfig)
	if shed == nil || row(results, "configuration", "secrets.yaml") != nil {
		t.Fatalf("yaml_search for password = %v, want shed and never secrets.yaml", results)
	}
	matches := acctest.Rows(t, shed["matches"], "matches")
	if len(matches) != 1 || acctest.Str(matches[0]["text"]) != "  password: <hidden>" || acctest.Num(t, matches[0]["line"], "line") != 11 || len(acctest.Strs(t, matches[0]["before"], "before")) != 1 {
		t.Errorf("yaml_search's match in shed = %v, want line 11 with the password hidden and a line before", matches)
	}

	both := acctest.Rows(t, call(t, "yaml_search", map[string]any{"query": "USE_ADDRESS"})["results"], "results")
	if row(both, "configuration", deskConfig) == nil || row(both, "configuration", porchConfig) == nil || row(both, "configuration", shedConfig) != nil {
		t.Errorf("yaml_search for USE_ADDRESS = %v, want desk and porch", both)
	}
	if none := acctest.Rows(t, call(t, "yaml_search", map[string]any{"query": "USE_ADDRESS", "case_sensitive": true})["results"], "results"); len(none) != 0 {
		t.Errorf("yaml_search for USE_ADDRESS in that case = %v, want nothing", none)
	}
}
