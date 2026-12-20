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
	want := []string{"config_create", "config_read", "config_validate", "config_write", "device_list", "firmware_cancel", "firmware_clean", "firmware_install", "firmware_jobs", "firmware_reset_build_env", "undo"}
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
