package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fixture is a checkout in testdata with one of everything the reader handles.
const fixture = "testdata/checkout"

// fixtureFixes reshapes the fixture's record that changes itself on the way out, as reshaped does the real one.
var fixtureFixes = map[string]func(c *class) error{
	"Runtime": func(c *class) error { return renameField(c, "offline_since", "offline_seconds", "float | None") },
}

// written runs spec over the fixture and answers the list it wrote and what it printed.
func written(t *testing.T) (got map[string]map[string]any, unread string) {
	t.Helper()

	s, err := readSource(fixture, fixtureFixes)
	if err != nil {
		t.Fatal(err)
	}
	sh := &shaper{src: s, unread: map[string]int{}}
	dir := t.TempDir()
	file, err := s.write(dir, s.methods(sh))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(file) != "devicebuilder-methods-9.9.9.json" {
		t.Errorf("wrote %s", file)
	}

	b, err := os.ReadFile(file) //nolint:gosec // G304: the file the test just wrote
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}

	return got, strings.Join(slices.Sorted(maps.Keys(sh.unread)), ",")
}

// at walks into a decoded JSON value by keys, and by "0" into the first of a list.
func at(v any, path ...string) any {
	for _, k := range path {
		switch c := v.(type) {
		case map[string]any:
			v = c[k]
		case []any:
			if k != "0" || len(c) == 0 {
				return nil
			}
			v = c[0]
		default:
			return nil
		}
	}

	return v
}

// count is how many values a list or record decoded from JSON holds, or -1 for anything else.
func count(v any) int {
	switch c := v.(type) {
	case []any:
		return len(c)
	case map[string]any:
		return len(c)
	default:
		return -1
	}
}

// is reports whether a decoded JSON value is the boolean want.
func is(v any, want bool) bool {
	b, ok := v.(bool)

	return ok && b == want
}

func TestCommandsFound(t *testing.T) {
	t.Parallel()

	got, unread := written(t)
	names, want := slices.Sorted(maps.Keys(got)), []string{"devices/get", "devices/logs", "devices/partial", "devices/raw", "devices/stop", "ping"}
	if !slices.Equal(names, want) {
		t.Errorf("commands %v, want %v", names, want)
	}
	if unread != "" {
		t.Errorf("not read: %s", unread)
	}
}

func TestFields(t *testing.T) {
	t.Parallel()

	got, _ := written(t)
	fields := at(got["devices/get"], "accepts", "0")
	if at(fields, "title") != "DevicesGetFields" || !is(at(fields, "_required_"), true) {
		t.Errorf("fields %v", fields)
	}
	if at(fields, "properties", "configuration", "type") != "string" || !is(at(fields, "properties", "configuration", "_required_"), true) {
		t.Errorf("configuration %v", at(fields, "properties", "configuration"))
	}
	// Platform | str | None: an enum also taken as text is the text, or nothing
	platform := at(fields, "properties", "platform")
	if !is(at(platform, "_required_"), false) || count(at(platform, "anyOf")) != 2 {
		t.Errorf("platform %v", platform)
	}
	// what the socket hands the method itself is never a field
	logs := at(got["devices/logs"], "accepts", "0", "properties")
	if count(logs) != 1 || at(logs, "configuration") == nil {
		t.Errorf("logs fields %v", logs)
	}
}

func TestRecords(t *testing.T) {
	t.Parallel()

	got, _ := written(t)
	device := at(got["devices/get"], "returns", "0")
	if at(device, "title") != "Device" {
		t.Fatalf("answer %v", device)
	}

	// a base's fields come first and are in every subclass
	if !is(at(device, "properties", "name", "_required_"), true) {
		t.Errorf("name %v", at(device, "properties", "name"))
	}
	if at(device, "properties", "platform", "enum") == nil {
		t.Errorf("a Literal named at the top of a file: %v", at(device, "properties", "platform"))
	}
	if at(device, "properties", "labels", "items", "type") != "string" || at(device, "properties", "extra", "additionalProperties", "type") != "integer" {
		t.Errorf("list and map %v %v", at(device, "properties", "labels"), at(device, "properties", "extra"))
	}
	// a record that holds itself is named the second time, not written out again
	if at(device, "properties", "parent", "anyOf") == nil {
		t.Errorf("parent %v", at(device, "properties", "parent"))
	}

	runtime := at(device, "properties", "runtime")
	if at(runtime, "properties", "state", "title") != "DeviceState" || count(at(runtime, "properties", "state", "enum")) != 3 {
		t.Errorf("enum %v", at(runtime, "properties", "state"))
	}
	// renamed on the way out, and left out when None
	if !is(at(runtime, "properties", "offline_seconds", "_required_"), false) || at(runtime, "properties", "offline_since") != nil {
		t.Errorf("reshaped %v", at(runtime, "properties"))
	}
	// never sent, and private
	if at(runtime, "properties", "hidden") != nil || at(runtime, "properties", "_private") != nil {
		t.Errorf("fields never sent are listed: %v", at(runtime, "properties"))
	}

	partial := at(got["devices/partial"], "returns", "0")
	if at(partial, "anyOf") == nil {
		t.Errorf("partial %v", partial)
	}
}

func TestStreamsAndUntyped(t *testing.T) {
	t.Parallel()

	got, _ := written(t)
	if at(got["devices/logs"], "description") != streamNote || at(got["devices/logs"], "returns", "0", "type") != "null" {
		t.Errorf("logs %v", got["devices/logs"])
	}
	// it takes the connection, as sign-in and stop do, but answers once
	if at(got["devices/stop"], "description") == streamNote || at(got["devices/stop"], "accepts", "0", "properties", "stream_id") == nil {
		t.Errorf("stop %v", got["devices/stop"])
	}
	if r := at(got["devices/raw"], "returns", "0"); at(r, "type") != "object" || at(r, "properties") != nil {
		t.Errorf("raw %v", r)
	}
	if r := at(got["ping"], "returns", "0"); at(r, "additionalProperties", "type") != "boolean" {
		t.Errorf("ping %v", r)
	}
}

func TestReshapedKeptHonest(t *testing.T) {
	t.Parallel()

	// a record that reshapes itself with no fix named fails, as does a fix for a record that is not there
	if _, err := readSource(fixture, nil); err == nil || !strings.Contains(err.Error(), "Runtime") {
		t.Errorf("no fix: %v", err)
	}
	if _, err := readSource(fixture, map[string]func(c *class) error{"Runtime": fixtureFixes["Runtime"], "Gone": func(*class) error { return nil }}); err == nil || !strings.Contains(err.Error(), "Gone") {
		t.Errorf("a stale fix: %v", err)
	}
}

func TestSpecRefusesWhatIsNotACheckout(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	if err := spec(nil, t.TempDir(), &out); err == nil {
		t.Error("spec with no checkout ran")
	}
	if err := spec([]string{t.TempDir()}, t.TempDir(), &out); err == nil || !strings.Contains(err.Error(), "not a checkout") {
		t.Errorf("spec of an empty folder: %v", err)
	}
}
