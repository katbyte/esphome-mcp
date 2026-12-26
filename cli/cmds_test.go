package cli

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/esphome-mcp/sdk/devicebuildertest"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	coreTool     = "device_list"
	cmdServe     = "serve"
	flagServer   = "--server"
	flagUsername = "--username"
	flagPassword = "--password"
	testServer   = "https://esphome.example.net"
	testUsername = "admin"
	testPassword = "a-passw0rd-no-answer-may-hold"
)

// isolate keeps a developer's own settings out of a run: with a real dashboard configured in ~/.esphome-mcp or the environment, info would connect
// to it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{cmdServe, "info", "version", "tools"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "esphome-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "esphome-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A version from a checkout names its commit already; a release's has its commit added.
func TestVersionOf(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ version, commit, want string }{
		{"v0.1.0+6@gbfa4166", "bfa4166", "v0.1.0+6@gbfa4166"},
		{"v0.1.0", "bfa4166", "v0.1.0 (commit bfa4166)"},
		{"dev", "", "dev"},
		{"ci", "unknown", "ci"},
	} {
		if got := versionOf(c.version, c.commit); got != c.want {
			t.Errorf("versionOf(%q, %q) = %q, want %q", c.version, c.commit, got, c.want)
		}
	}
}

// A command that talks to the dashboard refuses to start without one, before any connection is attempted, and says what is missing; and one that
// could only serve what it should not is refused as well. No refusal repeats the password.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsNeedADashboard(t *testing.T) {
	signIn := []string{flagServer, testServer, flagUsername, testUsername, flagPassword, testPassword}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"info with nothing":              {[]string{"info"}, "no dashboard to reach"},
		"serve with nothing":             {[]string{cmdServe}, "no dashboard to reach"},
		"serve with half a sign-in":      {[]string{cmdServe, flagServer, testServer, flagPassword, testPassword}, "give both or neither"},
		"serve over http with no bearer": {slices.Concat([]string{cmdServe}, signIn, []string{"--listen", "127.0.0.1:0"}), "ESPHOME_AUTH_TOKEN"},
		"serve with an unknown toolset":  {slices.Concat([]string{cmdServe}, signIn, []string{"--toolsets", "nope"}), `unknown toolset "nope"`},
		"serve deleting without writing": {slices.Concat([]string{cmdServe}, signIn, []string{"--enable-delete"}), "--enable-delete needs --enable-write"},
		"serve undoing without writing":  {slices.Concat([]string{cmdServe}, signIn, []string{"--undo"}), "--undo needs --enable-write"},
		"serve asking without writing":   {slices.Concat([]string{cmdServe}, signIn, []string{"--ask"}), "--ask needs --enable-write"},
		"serve with a flag long gone":    {slices.Concat([]string{cmdServe}, signIn, []string{"--read-only"}), "unknown flag: --read-only"},
	} {
		_, err := run(t, tc.args...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s = %v, want an error saying %q", name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), testPassword) {
			t.Errorf("%s repeats the password given: %v", name, err)
		}
	}
}

// info signs in and prints what the dashboard runs, and tells a dashboard that will not take the sign-in from one that is not there.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestInfoCommand(t *testing.T) {
	dashboard := devicebuildertest.New(t)
	dashboard.Password(testUsername, testPassword)
	dashboard.Answer("config/version", map[string]any{"esphome_version": "2026.11.3", "server_version": "1.28.2"})

	out, err := run(t, "info", flagServer, dashboard.URL, flagUsername, testUsername, flagPassword, testPassword)
	if err != nil {
		t.Fatalf("info: %v\n%s", err, out)
	}
	// the address is the socket's, as the connection says it
	if want := "ESPHome 2026.11.3 (Device Builder 1.28.2) at ws://" + strings.TrimPrefix(dashboard.URL, "http://"); !strings.Contains(out, want) {
		t.Errorf("%q missing from info:\n%s", want, out)
	}
	if strings.Contains(out, testPassword) {
		t.Errorf("info printed the password:\n%s", out)
	}

	if _, err = run(t, "info", flagServer, dashboard.URL, flagUsername, testUsername, flagPassword, "not-the-password"); err == nil || strings.Contains(err.Error(), "not-the-password") {
		t.Errorf("info with the wrong password = %v, want it refused without the password repeated", err)
	}
	if _, err = run(t, "info", flagServer, dashboard.URL); err == nil || !strings.Contains(err.Error(), "asks for a username and password") {
		t.Errorf("info with no sign-in = %v", err)
	}
	if _, err = run(t, "info", flagServer, "http://127.0.0.1:1"); err == nil {
		t.Error("info of a dashboard that is not there said nothing was wrong")
	}
}

// `esphome-mcp tools` needs no dashboard, so it has to work with nothing configured.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommand(t *testing.T) {
	out, err := run(t, "tools")
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// the default is core and config, and only what reads of them
	for _, want := range []string{"core (2)", "config (2)", "4 tools: 4 read, 0 write, 0 delete", coreTool, "config_read", "config_validate", "firmware_jobs"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"config_write", "firmware_install", "device_delete", "undo "} {
		if strings.Contains(out, unwanted) {
			t.Errorf("%q is listed with nothing enabled:\n%s", unwanted, out)
		}
	}
	// and it says how to get more
	for _, want := range []string{"toolsets: all, ", "families: ", "--toolsets all", "only tools that read are listed; --enable-write registers the ones that change something", "--enable-delete", "ESPHOME_TOOLSETS", "Default is core,config"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.HasPrefix(line, "families: ") && (!strings.Contains(line, "firmware") || !strings.Contains(line, "device")) {
			t.Errorf("the families listed = %q", line)
		}
		// one line a tool: its name, its kind and its first sentence
		if strings.Contains(line, coreTool) && (!strings.Contains(line, " read ") || strings.Count(line, ". ") > 0) {
			t.Errorf("the line for %s is not its name, kind and one sentence: %q", coreTool, line)
		}
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandSelections(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "live", "-q")
	if err != nil {
		t.Fatalf("tools --toolsets live: %v", err)
	}
	// -q prints names only: the set asked for, and core beside it
	listed := strings.Fields(out)
	for _, name := range listed {
		if !slices.Contains(tools.Toolsets["live"], name) && !slices.Contains(tools.Toolsets["core"], name) {
			t.Errorf("tools --toolsets live -q lists %s, which is neither a live tool nor core's", name)
		}
	}
	if !slices.Contains(listed, coreTool) || !slices.Contains(listed, "device_states") || strings.Contains(out, " read ") {
		t.Errorf("tools --toolsets live -q = %q", out)
	}

	// an allow list with no toolsets chooses from every tool
	out, err = run(t, "tools", "--allow-tools", "device_l*,board_list", "--deny-tools", "board_*,device_logs", "-q")
	if err != nil || strings.TrimSpace(out) != coreTool {
		t.Errorf("tools --allow-tools device_l*,board_list --deny-tools board_*,device_logs -q = %q, %v", out, err)
	}
	if out, err = run(t, "tools", "--allow-tools", "essential", "-q"); err != nil || !slices.Equal(strings.Fields(out), []string{"config_read", coreTool}) {
		t.Errorf("tools --allow-tools essential -q = %q, %v", out, err)
	}

	// beside a toolset it adds what it names to the set, and core comes with the set
	out, err = run(t, "tools", "--toolsets", "live", "--allow-tools", "board_list", "-q")
	if listed = strings.Fields(out); err != nil || !slices.Contains(listed, "board_list") || !slices.Contains(listed, "device_states") || !slices.Contains(listed, coreTool) || slices.Contains(listed, "board_get") {
		t.Errorf("tools --toolsets live --allow-tools board_list -q = %q, %v", out, err)
	}

	// what the listing says is held back follows what was enabled
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write")
	if err != nil || !strings.Contains(out, "delete tools are hidden; --enable-delete registers them") || strings.Contains(out, "only tools that read") || !strings.Contains(out, "config_write") || strings.Contains(out, "device_delete") {
		t.Errorf("with --enable-write: %v\n%s", err, out)
	}
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--enable-delete")
	if err != nil || strings.Contains(out, "tools are hidden") || strings.Contains(out, "only tools that read") || !strings.Contains(out, "device_delete") {
		t.Errorf("with everything enabled the listing still says something is held back: %v\n%s", err, out)
	}
	all, err := tools.Describe(tools.Options{Toolsets: []string{"all"}, EnableWrite: true, EnableDelete: true})
	if err != nil || !strings.Contains(out, fmt.Sprintf("%d tools: ", len(all))) {
		t.Errorf("with everything enabled the listing does not count all %d tools: %v\n%s", len(all), err, out)
	}

	// --ask marks each tool that changes as asking first, and loads none itself
	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--ask")
	if err != nil || !strings.Contains(out, "write, asks") || strings.Contains(out, "read, asks") || strings.Contains(out, "device_delete") || !strings.Contains(out, "ask the person at the client before each call (--ask)") {
		t.Errorf("--ask did not mark the tools that change, and those alone: %v\n%s", err, out)
	}
	if out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--enable-delete", "--ask"); err != nil || !strings.Contains(out, "delete, asks") {
		t.Errorf("--ask --enable-delete did not mark the deletes: %v\n%s", err, out)
	}

	// what cannot be meant is refused
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"asking with no writes":    {[]string{"--ask"}, "--ask needs --enable-write"},
		"deleting with no writes":  {[]string{"--enable-delete"}, "--enable-delete needs --enable-write"},
		"undoing with no writes":   {[]string{"--undo"}, "--undo needs --enable-write"},
		"a toolset there is not":   {[]string{"--toolsets", "nope"}, "catalog"},
		"a tool no pattern names":  {[]string{"--allow-tools", "nope_*"}, "nope_*"},
		"a tool no denial matches": {[]string{"--deny-tools", "nope_*"}, "nope_*"},
	} {
		if _, err := run(t, slices.Concat([]string{"tools"}, tc.args)...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s = %v, want an error saying %q", name, err, tc.want)
		}
	}
}

// Every command that reads a setting reads the settings file, and stops on one that is wrong. One that reads none still runs beside it.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsReadTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".esphome-mcp", "TOOLSETS=catalog\n")
	out, err := runAt(t, home, "tools", "-q")
	if listed := strings.Fields(out); err != nil || !slices.Contains(listed, "board_list") || slices.Contains(listed, "config_validate") {
		t.Errorf("tools beside a file naming the catalog set listed %v, %v", listed, err)
	}

	// a file in the folder the tool is started in is not read: runAt starts it in an empty one, so write one there
	home = t.TempDir()
	isolate(t, home)
	write(t, ".", ".esphome-mcp", "TOOLSETS=catalog\n")
	root := Make()
	var here bytes.Buffer
	root.SetOut(&here)
	root.SetArgs([]string{"tools", "-q"})
	if err := root.Execute(); err != nil || slices.Contains(strings.Fields(here.String()), "board_list") {
		t.Errorf("a settings file in the folder started in was read: %v\n%s", err, here.String())
	}

	wrong := t.TempDir()
	path := write(t, wrong, ".esphome-mcp", "SERVER="+testServer+"\nENABLE_WRITES=true\n")
	for _, args := range [][]string{{"tools"}, {"info"}, {cmdServe}} {
		out, err := runAt(t, wrong, args...)
		if err == nil || !strings.Contains(err.Error(), "ENABLE_WRITES in "+path+" names no setting") {
			t.Errorf("%v beside a file with a name that is no setting = %v, want the start stopped", args, err)
		}
		if strings.Contains(out, "--enable-write") {
			t.Errorf("%v beside a wrong settings file listed every flag:\n%s", args, out)
		}
	}
	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, "esphome-mcp ") {
		t.Errorf("version beside a wrong settings file = %q, %v", out, err)
	}
}
