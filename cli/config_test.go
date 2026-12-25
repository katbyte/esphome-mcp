package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/esphome-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// viper is global, so none of these can run in parallel and each resets it.
const (
	testUse = "esphome-mcp"
	// on is how a boolean is switched on from the environment or a file
	on = "true"
	// a pattern for tools
	deviceGlob = "device_*"
)

// load drives the real flag wiring against a temporary home and working directory, with command-line arguments parsed as well.
func load(t *testing.T, home, wd string, args ...string) *FlagData {
	t.Helper()

	isolate(t)
	t.Setenv("HOME", home)
	t.Chdir(wd)

	root := &cobra.Command{Use: testUse}
	if err := configureFlags(root); err != nil {
		t.Fatalf("configureFlags: %v", err)
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	return GetFlags()
}

func write(t *testing.T, dir, body string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, configName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ~/.esphome-mcp holds the global settings and a project's own file changes the ones it names: the two are merged key by key, so a project file
// that sets one thing keeps the address and password from home.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestConfigFiles(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	write(t, home, "SERVER="+testServer+"\nUSERNAME="+testUsername+"\nPASSWORD=from-home\nTOOLSETS=all\n")

	t.Run("home alone", func(t *testing.T) {
		f := load(t, home, t.TempDir())
		if f.Server != testServer || f.Username != testUsername || f.Password != "from-home" || !slices.Equal(f.Toolsets, []string{"all"}) {
			t.Errorf("flags = %+v", f)
		}
	})

	t.Run("a project file changes what it names", func(t *testing.T) {
		write(t, project, "TOOLSETS=core\nENABLE_WRITE=true\nAPP=esphome-dev\n")
		f := load(t, home, project)
		if !slices.Equal(f.Toolsets, []string{"core"}) || !f.EnableWrite || f.App != "esphome-dev" {
			t.Errorf("the project's settings were not read: %+v", f)
		}
		if f.Server != testServer || f.Password != "from-home" {
			t.Errorf("the project file lost the address and password from home: %+v", f)
		}
	})

	t.Run("no config at all is not an error", func(t *testing.T) {
		if f := load(t, t.TempDir(), t.TempDir()); f.Server != "" || f.Password != "" || f.EnableWrite {
			t.Errorf("flags = %+v, want nothing set", f)
		}
	})

	t.Run("home is the working directory", func(t *testing.T) {
		if f := load(t, home, home); f.Server != testServer {
			t.Errorf("one file read as both = %+v", f)
		}
	})
}

// A flag beats the environment, and the environment a config file, so a container can override what is baked into an image.
func TestPrecedence(t *testing.T) {
	home := t.TempDir()
	write(t, home, "SERVER=https://from-file\nPASSWORD=from-file\nLISTEN=:1\n")

	f := load(t, home, t.TempDir())
	if f.Server != "https://from-file" || f.Listen != ":1" {
		t.Errorf("from the file alone = %+v", f)
	}

	isolate(t)
	t.Setenv("ESPHOME_SERVER", "https://from-env")
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	root := &cobra.Command{Use: testUse}
	if err := configureFlags(root); err != nil {
		t.Fatal(err)
	}
	f = GetFlags()
	if f.Server != "https://from-env" {
		t.Errorf("server = %v, want the environment's", f.Server)
	}
	// and a password the environment did not set still comes from the file
	if f.Password != "from-file" {
		t.Errorf("password = %v, want the config file's", f.Password)
	}

	if err := root.ParseFlags([]string{flagServer, "https://from-flag"}); err != nil {
		t.Fatal(err)
	}
	if f = GetFlags(); f.Server != "https://from-flag" {
		t.Errorf("server = %v, want the flag's", f.Server)
	}
}

// A config file names a setting the way the environment does, with or without the prefix, or the way the flag does, with dashes: HA_SERVER,
// ESPHOME_HA_SERVER or ha-server for --ha-server. Each still loses to the environment.
func TestConfigFileTwoWordKeys(t *testing.T) {
	const ha = "https://homeassistant.example.net"

	for name, body := range map[string]string{
		"without the prefix": "HA_SERVER=" + ha + "\nHA_TOKEN=a-token\nENABLE_WRITE=true\nENABLE_DELETE=true\nALLOW_TOOLS=device_*,board_list\nDENY_TOOLS=*_get\nAUTH_TOKEN=s3cret\nALLOW_NO_AUTH=true\nUNDO_DIR=/tmp/undos\n",
		"with the prefix":    "ESPHOME_HA_SERVER=" + ha + "\nESPHOME_HA_TOKEN=a-token\nESPHOME_ENABLE_WRITE=true\nESPHOME_ENABLE_DELETE=true\nESPHOME_ALLOW_TOOLS=device_*,board_list\nESPHOME_DENY_TOOLS=*_get\nESPHOME_AUTH_TOKEN=s3cret\nESPHOME_ALLOW_NO_AUTH=true\nESPHOME_UNDO_DIR=/tmp/undos\n",
		"as the flags are":   "ha-server=" + ha + "\nha-token=a-token\nenable-write=true\nenable-delete=true\nallow-tools=device_*,board_list\ndeny-tools=*_get\nauth-token=s3cret\nallow-no-auth=true\nundo-dir=/tmp/undos\n",
	} {
		home := t.TempDir()
		write(t, home, body)
		f := load(t, home, t.TempDir())
		if f.HAServer != ha || f.HAToken != "a-token" || !f.EnableWrite || !f.EnableDelete || !f.AllowNoAuth || f.AuthToken != "s3cret" || f.UndoDir != "/tmp/undos" || !slices.Equal(f.AllowTools, []string{deviceGlob, "board_list"}) || !slices.Equal(f.DenyTools, []string{"*_get"}) {
			t.Errorf("%s: flags = %+v", name, f)
		}
	}

	home := t.TempDir()
	write(t, home, "AUTH_TOKEN=from-file\n")
	isolate(t)
	t.Setenv("ESPHOME_AUTH_TOKEN", "from-env")
	t.Setenv("ESPHOME_ENABLE_WRITE", on)
	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())
	if err := configureFlags(&cobra.Command{Use: testUse}); err != nil {
		t.Fatal(err)
	}
	if f := GetFlags(); f.AuthToken != "from-env" || !f.EnableWrite {
		t.Errorf("flags = %+v, want the environment's", f)
	}
}

// Every flag has its environment variable, named for it with the tool's prefix, so a setting can be given either way and neither is forgotten.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestEnvironmentBindings(t *testing.T) {
	isolate(t)

	root := &cobra.Command{Use: testUse}
	if err := configureFlags(root); err != nil {
		t.Fatal(err)
	}

	bound := 0
	root.PersistentFlags().VisitAll(func(flag *pflag.Flag) {
		bound++
		want := "ESPHOME_" + strings.ToUpper(strings.ReplaceAll(flag.Name, "-", "_"))
		if envNames[flag.Name] != want {
			t.Errorf("--%s is bound to %q, want %s", flag.Name, envNames[flag.Name], want)
		}
	})
	if bound != len(envNames) {
		t.Errorf("%d flags and %d environment variables: each flag has one and no variable is left over", bound, len(envNames))
	}
}

// The binary registers core and config unless told otherwise, with nothing that changes anything, and an allow list given with no toolsets chooses
// from every tool.
//
//nolint:paralleltest // viper is global state; these mutate it
func TestToolOptions(t *testing.T) {
	options := func(args ...string) tools.Options {
		opts, err := load(t, t.TempDir(), t.TempDir(), args...).ToolOptions()
		if err != nil {
			t.Fatalf("ToolOptions with %v: %v", args, err)
		}

		return opts
	}

	opts := options()
	if !slices.Equal(opts.Toolsets, DefaultToolsets) || !slices.Equal(DefaultToolsets, []string{"core", "config"}) || opts.EnableWrite || opts.EnableDelete || opts.Ask || opts.Undo || len(opts.Allow) != 0 {
		t.Errorf("with nothing asked for = %+v", opts)
	}

	opts = options("--allow-tools", deviceGlob)
	if len(opts.Toolsets) != 0 || !slices.Equal(opts.Allow, []string{deviceGlob}) {
		t.Errorf("an allow list alone = %+v, want it to choose from every tool", opts)
	}

	opts = options("--toolsets", "live,all", "--allow-tools", deviceGlob, "--deny-tools", "*_get", "--enable-write", "--enable-delete", "--ask", "--undo", "--undo-dir", "/tmp/undos")
	if !slices.Equal(opts.Toolsets, []string{"live", "all"}) || !slices.Equal(opts.Allow, []string{deviceGlob}) || !slices.Equal(opts.Deny, []string{"*_get"}) || !opts.EnableWrite || !opts.EnableDelete || !opts.Ask || !opts.Undo || opts.UndoDir != "/tmp/undos" {
		t.Errorf("everything asked for = %+v", opts)
	}

	// --read-only says what is already so
	if opts = options("--read-only"); opts.EnableWrite || opts.EnableDelete {
		t.Errorf("--read-only = %+v", opts)
	}
	for _, beside := range []string{"--enable-write", "--ask"} {
		if _, err := load(t, t.TempDir(), t.TempDir(), "--read-only", beside).ToolOptions(); err == nil || !strings.Contains(err.Error(), "contradict") {
			t.Errorf("--read-only beside %s = %v", beside, err)
		}
	}
}
