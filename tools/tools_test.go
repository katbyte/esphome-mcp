package tools

import (
	"slices"
	"testing"
)

// names is the tools a selection would register, by name.
func names(t *testing.T, opts Options) []string {
	t.Helper()

	infos, err := Describe(opts)
	if err != nil {
		t.Fatalf("describing the tools: %v", err)
	}
	got := make([]string, len(infos))
	for i, info := range infos {
		got[i] = info.Name
	}
	slices.Sort(got)

	return got
}

// TestReadOnlyRegistersOnlyReads proves a session with nothing turned on gets the read tools alone: no configuration is changed, and no
// firmware built, until the operator opts in.
func TestReadOnlyRegistersOnlyReads(t *testing.T) {
	t.Parallel()

	got := names(t, Options{Toolsets: []string{"core", "config"}})
	want := []string{"config_read", "config_validate", "device_list", "firmware_jobs"}
	if !slices.Equal(got, want) {
		t.Errorf("read-only tools\n got %q\nwant %q", got, want)
	}
}

// TestEnableWriteAddsTheWrites proves the tools that change something are there with --enable-write, and the undo tool with them.
func TestEnableWriteAddsTheWrites(t *testing.T) {
	t.Parallel()

	got := names(t, Options{Toolsets: []string{"core", "config"}, EnableWrite: true})
	want := []string{"config_create", "config_read", "config_validate", "config_write", "device_list", "firmware_analyze_memory", "firmware_cancel", "firmware_clean", "firmware_install", "firmware_jobs", "firmware_reset_build_env", "undo"}
	if !slices.Equal(got, want) {
		t.Errorf("write tools\n got %q\nwant %q", got, want)
	}
}

// TestEveryToolsetToolIsRegistered proves no toolset names a tool that was never queued: a typo there would quietly hide a tool, so the
// registry refuses one, and asking for every set proves each name is real.
func TestEveryToolsetToolIsRegistered(t *testing.T) {
	t.Parallel()

	for set := range Toolsets {
		if _, err := Describe(Options{Toolsets: []string{set}, EnableWrite: true, EnableDelete: true}); err != nil {
			t.Errorf("toolset %q: %v", set, err)
		}
	}
}

// TestSchemasBuild proves every tool's schemas build whole. The server builds them on the first call that needs one, not at start, so a schema with
// a fault would fail that call rather than the start; CheckSchemas is what catches it here instead.
func TestSchemasBuild(t *testing.T) {
	t.Parallel()

	if err := described(Options{EnableWrite: true, EnableDelete: true}).CheckSchemas(); err != nil {
		t.Errorf("building the tool schemas: %v", err)
	}
}

// TestUndoNeedsWrite proves --undo is refused without --enable-write: with nothing changed there is nothing to undo.
func TestUndoNeedsWrite(t *testing.T) {
	t.Parallel()

	if _, err := Describe(Options{Undo: true}); err == nil {
		t.Error("--undo without --enable-write was allowed")
	}
}

// TestEveryToolIsInASet proves each tool queued is in a toolset, so --toolsets can reach every one, and that the delete tools come only with
// --enable-delete.
func TestEveryToolIsInASet(t *testing.T) {
	t.Parallel()

	inSets := map[string]bool{}
	for _, tools := range Toolsets {
		for _, name := range tools {
			inSets[name] = true
		}
	}
	for _, name := range described(Options{EnableWrite: true, EnableDelete: true}).Names() {
		if !inSets[name] {
			t.Errorf("%s is in no toolset", name)
		}
	}

	all := []string{"all"}
	writes := names(t, Options{Toolsets: all, EnableWrite: true})
	deletes := names(t, Options{Toolsets: all, EnableWrite: true, EnableDelete: true})
	for _, name := range []string{"device_delete", "label_delete"} {
		if slices.Contains(writes, name) || !slices.Contains(deletes, name) {
			t.Errorf("%s should come with --enable-delete alone", name)
		}
	}
}

// TestPrivateNames proves secrets.yaml and the dashboard's hidden files are refused however they are written, and a device's configuration is
// not.
func TestPrivateNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"secrets.yaml", "SECRETS.YAML", "./secrets.yaml", "../config/secrets.yaml", "/config/secrets.yaml", "secrets.yml", " secrets.yaml", ".esphome/storage/plug.yaml.json", "x\\.esphome\\a.json"} {
		if checkName(name) == nil {
			t.Errorf("%q was allowed", name)
		}
	}
	for _, name := range []string{"plug.yaml", "packages/common.yaml", "./plug.yaml", "../config/plug.yaml", "my-secrets-sensor.yaml"} {
		if err := checkName(name); err != nil {
			t.Errorf("%q was refused: %v", name, err)
		}
	}
}

// TestHideValues proves a password or key written in place is hidden in a search or an old version, and one taken from secrets.yaml, or any
// other setting, is left as it is.
func TestHideValues(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]string{
		"  password: shed-inline-passw0rd":  "  password: <hidden>",
		"+  key: \"abc=\"":                  "+  key: <hidden>",
		"-    ota_password: x":              "-    ota_password: <hidden>",
		"  - platform: esphome":             "  - platform: esphome",
		"  password: !secret wifi_password": "  password: !secret wifi_password",
		"  ssid: home":                      "  ssid: home",
		"api:":                              "api:",
	} {
		if got := hideValues(line)[0]; got != want {
			t.Errorf("%q\n got %q\nwant %q", line, got, want)
		}
	}
	if got := colour.ReplaceAllString("\\033[32mINFO ok\\033[0m \x1b[1;31mE\x1b[0m", ""); got != "INFO ok E" {
		t.Errorf("colour left in: %q", got)
	}
}
