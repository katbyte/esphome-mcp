package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/esphome-mcp/tools"
	"github.com/spf13/cobra"
)

// a pattern for tools
const deviceGlob = "device_*"

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home.
// Reading the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, for this tool's own settings and the ones every server shares.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".esphome-mcp", "SERVER=https://from-file\nUSERNAME="+testUsername+"\nPASSWORD=from-file\nha-token=a-token\nESPHOME_APP=esphome-dev\nUNDO=true\nUNDO_DIR=/tmp/undos\nENABLE_WRITE=true\nTOOLSETS=live, catalog\nLISTEN=:1\nAUTH_TOKEN=from-file\n")

	f, err := load(t, home, map[string]string{"ESPHOME_SERVER": "https://from-env", "ESPHOME_HA_SERVER": "https://homeassistant.example.net", "ESPHOME_AUTH_TOKEN": "from-env", "ESPHOME_ENABLE_DELETE": "true", "ESPHOME_DENY_TOOLS": "*_get"}, flagServer, testServer, "--allow-tools", deviceGlob)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != testServer || f.Username != testUsername || f.Password != "from-file" || f.HAServer != "https://homeassistant.example.net" || f.HAToken != "a-token" || f.App != "esphome-dev" || !f.Undo || f.UndoDir != "/tmp/undos" {
		t.Errorf("this tool's settings = %+v", f)
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || f.Tools.Ask || !slices.Equal(f.Tools.Toolsets, []string{"live", "catalog"}) || !slices.Equal(f.Tools.Allow, []string{deviceGlob}) || !slices.Equal(f.Tools.Deny, []string{"*_get"}) {
		t.Errorf("which tools = %+v", f.Tools)
	}
	if f.Serve.Listen != ":1" || f.Serve.AuthToken != "from-env" || f.Serve.AllowNoAuth || f.Serve.Name != "esphome-mcp" || f.Serve.EnvPrefix != "ESPHOME" {
		t.Errorf("how it serves = %+v", f.Serve)
	}
}

// With no settings file and nothing in the environment, nothing is set: the tool only reads, over stdio.
func TestNothingIsSetByDefault(t *testing.T) {
	t.Parallel()

	f, err := load(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Server != "" || f.Password != "" || f.HAServer != "" || f.Undo || f.Tools.EnableWrite || f.Tools.EnableDelete || f.Tools.Ask || f.Serve.Listen != "" || f.Serve.AllowNoAuth {
		t.Errorf("flags = %+v, want nothing set", f)
	}
}

// --config names a settings file to read in place of the one in home, and a name in either that is no setting stops the start. --read-only was
// a setting once: a file that still holds it is told so, and not quietly left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".esphome-mcp", "SERVER=https://from-home\nPASSWORD=from-home\n")
	named := write(t, elsewhere, "work", "SERVER=https://from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"ESPHOME_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "https://from-named" || f.Password != "" {
			t.Errorf("a file named by %s: server %q, password set %t, %v; want the named file alone", name, f.Server, f.Password != "", err)
		}
	}

	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nPASSWORD=" + testPassword + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".esphome-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), testPassword) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}
}

// The binary registers core and config unless told otherwise, with nothing that changes anything, and an allow list given with no toolsets chooses
// from every tool.
func TestToolOptions(t *testing.T) {
	t.Parallel()

	options := func(args ...string) (tools.Options, error) {
		f, err := load(t, t.TempDir(), nil, args...)
		if err != nil {
			t.Fatalf("load with %v: %v", args, err)
		}

		return f.ToolOptions()
	}

	opts, err := options()
	if err != nil || !slices.Equal(opts.Toolsets, DefaultToolsets) || !slices.Equal(DefaultToolsets, []string{"core", "config"}) || opts.EnableWrite || opts.EnableDelete || opts.Ask || opts.Undo || len(opts.Allow) != 0 {
		t.Errorf("with nothing asked for = %+v, %v", opts, err)
	}

	opts, err = options("--allow-tools", deviceGlob)
	if err != nil || len(opts.Toolsets) != 0 || !slices.Equal(opts.Allow, []string{deviceGlob}) {
		t.Errorf("an allow list alone = %+v, %v, want it to choose from every tool", opts, err)
	}

	opts, err = options("--toolsets", "live,all", "--allow-tools", deviceGlob, "--deny-tools", "*_get", "--enable-write", "--enable-delete", "--ask", "--undo", "--undo-dir", "/tmp/undos")
	if err != nil || !slices.Equal(opts.Toolsets, []string{"live", "all"}) || !slices.Equal(opts.Allow, []string{deviceGlob}) || !slices.Equal(opts.Deny, []string{"*_get"}) || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || !opts.Undo || opts.UndoDir != "/tmp/undos" {
		t.Errorf("everything asked for = %+v, %v", opts, err)
	}

	// deletes and asking are changes, so each is refused with writes off, naming this tool's variable
	for _, alone := range []string{"--enable-delete", "--ask"} {
		if _, err := options(alone); err == nil || !strings.Contains(err.Error(), alone+" needs --enable-write (ESPHOME_ENABLE_WRITE=true)") {
			t.Errorf("%s with writes off = %v", alone, err)
		}
	}
}
