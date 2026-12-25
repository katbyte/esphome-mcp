//go:build acceptance

// The binary, not the package. Everything else in this suite drives tools.RegisterAll in process, which is every line of tool code the binary
// runs; what it never touches is the thin layer around it: stdio framing, the flags and environment reaching the server, and what a bad start
// says. Those break silently: a stray line on stdout corrupts the protocol and a client simply fails to connect.
//
// So this is a smoke test: the real binary, built from this checkout, spoken to the way a client speaks to it, against the same dashboard.
package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/esphome-mcp/cli"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// binary is esphome-mcp built from this checkout, once for the run.
var binary = &acctest.Binary{Root: "../..", Name: "esphome-mcp", CoverPkg: "./tools/...,./cli/...,./sdk/..."}

// dashboardEnv is the environment a client would give the binary: the dashboard under test and its sign-in, and nothing else of ours.
func dashboardEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return acctest.BareEnv(t, append([]string{"ESPHOME_SERVER=" + os.Getenv("ESPHOME_SERVER"), "ESPHOME_USERNAME=" + os.Getenv("ESPHOME_USERNAME"), "ESPHOME_PASSWORD=" + os.Getenv("ESPHOME_PASSWORD")}, extra...)...)
}

// run runs the binary to its end and answers what it wrote and whether it failed.
func run(t *testing.T, environment []string, args ...string) (stdout, stderr string, err error) {
	t.Helper()

	if !suite.Ready {
		t.Skip(suite.NotReady)
	}
	stdout, stderr, err = binary.Run(t, "", environment, args...)

	for _, text := range []string{stdout, stderr} {
		if password := os.Getenv("ESPHOME_PASSWORD"); strings.Contains(text, password) {
			t.Errorf("the binary wrote the password: %s", strings.ReplaceAll(text, password, "<the password>"))
		}
	}

	return stdout, stderr, err
}

// stdio starts "esphome-mcp serve" as a client does, connects an MCP session over its stdin and stdout, and keeps what it wrote to stderr.
func stdio(t *testing.T, environment []string, args ...string) (*mcp.ClientSession, *acctest.Output) {
	t.Helper()

	if !suite.Ready {
		t.Skip(suite.NotReady)
	}
	session, _, stderr := binary.Stdio(t, "", environment, append([]string{"serve"}, args...)...)

	return session, stderr
}

// described is the names of the tools the options give, as the package says them.
func described(t *testing.T, opts tools.Options) []string {
	t.Helper()

	all, err := tools.Describe(opts)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(all))
	for _, d := range all {
		names = append(names, d.Name)
	}
	slices.Sort(names)

	return names
}

func TestTheBinaryServesTheDefaultToolsOverStdio(t *testing.T) {
	session, stderr := stdio(t, dashboardEnv(t))

	// the tools of core and config that read, as the ones that change something load only with writes on
	want := described(t, tools.Options{Toolsets: cli.DefaultToolsets})
	if got := acctest.ToolNamesOf(t, session); !slices.Equal(got, want) || !slices.Contains(want, "device_list") || slices.Contains(want, "config_write") {
		t.Errorf("the binary told nothing about its tools serves %v, want the reads of core and config: %v", got, want)
	}

	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "device_list", Arguments: map[string]any{"query": "desk"}})
	if err != nil {
		t.Fatal(err)
	}
	answer, isObject := acctest.Answer(res.StructuredContent)
	if res.IsError || !isObject || len(acctest.RowsOf(answer["devices"])) != 1 {
		t.Errorf("device_list through the binary answered %v", res.StructuredContent)
	}

	if strings.Contains(stderr.String(), os.Getenv("ESPHOME_PASSWORD")) {
		t.Error("the binary wrote the password to stderr")
	}
}

func TestTheBinaryServesEveryToolWhenAsked(t *testing.T) {
	reads, _ := stdio(t, dashboardEnv(t, "ESPHOME_TOOLSETS=all"))
	if got, want := acctest.ToolNamesOf(t, reads), described(t, tools.Options{Toolsets: []string{"all"}}); !slices.Equal(got, want) || slices.Contains(got, "device_delete") || slices.Contains(got, "config_write") {
		t.Errorf("the binary asked for every toolset serves %v, want every read: %v", got, want)
	}

	// the environment turns the writes, the deletes and the way back on, as a client's settings do
	everything, _ := stdio(t, dashboardEnv(t, "ESPHOME_TOOLSETS=all", "ESPHOME_ENABLE_WRITE=true", "ESPHOME_ENABLE_DELETE=true", "ESPHOME_UNDO=true", "ESPHOME_UNDO_DIR="+t.TempDir()))
	got := acctest.ToolNamesOf(t, everything)
	if want := suite.ToolNames(t); !slices.Equal(got, slices.Sorted(slices.Values(want))) || !slices.Contains(got, "device_delete") || !slices.Contains(got, "undo") {
		t.Errorf("the binary told to write and delete serves %v, want what the suite has: %v", got, want)
	}

	// and a write through it is the same write: a dry run says what it would do
	res, err := everything.CallTool(t.Context(), &mcp.CallToolParams{Name: "firmware_clean", Arguments: map[string]any{"configuration": deskConfig, "dry_run": true}})
	if err != nil {
		t.Fatal(err)
	}
	if answer, _ := acctest.Answer(res.StructuredContent); res.IsError || !acctest.IsBool(answer["changed"], true) {
		t.Errorf("a dry run of firmware_clean through the binary answered %v", res.StructuredContent)
	}
}

func TestTheBinarySaysWhichDashboardItReached(t *testing.T) {
	out, _, err := run(t, dashboardEnv(t), "info")
	if err != nil || !strings.HasPrefix(out, "ESPHome ") || !strings.Contains(out, "(Device Builder ") || !strings.Contains(out, " at ws://") {
		t.Errorf("info wrote %q and ended %v", out, err)
	}
}

// The settings file is the one in the home folder, or the one --config names. One in the folder the binary is started in is not read.
func TestTheBinaryReadsItsSettingsFile(t *testing.T) {
	dir := t.TempDir()
	named := filepath.Join(dir, "settings")
	if err := os.WriteFile(named, []byte("SERVER="+os.Getenv("ESPHOME_SERVER")+"\nUSERNAME="+os.Getenv("ESPHOME_USERNAME")+"\nPASSWORD="+os.Getenv("ESPHOME_PASSWORD")+"\n"), 0o600); err != nil { //nolint:gosec // G703: a file in the test's own temporary folder
		t.Fatal(err)
	}

	out, _, err := run(t, acctest.BareEnv(t), "info", "--config", named)
	if err != nil || !strings.HasPrefix(out, "ESPHome ") {
		t.Errorf("info with only a settings file wrote %q and ended %v", out, err)
	}

	// the same file as the home folder's
	home := t.TempDir()
	if err := os.Rename(named, filepath.Join(home, ".esphome-mcp")); err != nil {
		t.Fatal(err)
	}
	if out, _, err = run(t, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}, "info"); err != nil || !strings.HasPrefix(out, "ESPHome ") {
		t.Errorf("info with only the home folder's settings file wrote %q and ended %v", out, err)
	}

	// and as one in the folder started in, which is left alone
	if _, stderr, err := binary.Run(t, home, acctest.BareEnv(t), "info"); err == nil || !strings.Contains(stderr, "no dashboard to reach") {
		t.Errorf("info started beside a settings file, with none in home, ended %v having written %q; want it to have no dashboard", err, stderr)
	}
}

func TestTheBinaryListsItsToolsWithNoDashboard(t *testing.T) {
	out, _, err := run(t, acctest.BareEnv(t), "tools", "-q", "--toolsets", "all", "--enable-write", "--enable-delete", "--undo")
	if err != nil {
		t.Fatalf("tools ended %v", err)
	}
	if got, want := strings.Fields(out), suite.ToolNames(t); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Errorf("tools lists %v, want what the suite has: %v", got, want)
	}
}

func TestTheBinaryRefusesAStartItCannotMake(t *testing.T) {
	for name, c := range map[string]struct {
		env  []string
		args []string
		want string
	}{
		"no dashboard":          {acctest.BareEnv(t), []string{"serve"}, "no dashboard to reach"},
		"a wrong password":      {acctest.BareEnv(t, "ESPHOME_SERVER="+os.Getenv("ESPHOME_SERVER"), "ESPHOME_USERNAME="+os.Getenv("ESPHOME_USERNAME"), "ESPHOME_PASSWORD=not-the-password"), []string{"info"}, "Invalid credentials"},
		"delete without write":  {dashboardEnv(t), []string{"serve", "--enable-delete"}, "--enable-delete needs --enable-write"},
		"undo without write":    {dashboardEnv(t), []string{"serve", "--undo"}, "--undo needs --enable-write"},
		"a setting long gone":   {dashboardEnv(t), []string{"serve", "--read-only"}, "unknown flag: --read-only"},
		"a toolset not there":   {dashboardEnv(t), []string{"serve", "--toolsets", "nosuchset"}, "nosuchset"},
		"an open port, no auth": {dashboardEnv(t), []string{"serve", "--listen", "127.0.0.1:0"}, "--auth-token"},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := run(t, c.env, c.args...)
			if err == nil || !strings.Contains(stderr, c.want) {
				t.Errorf("ended %v having written %q to stderr, want a refusal saying %q", err, stderr, c.want)
			}
			if out != "" {
				t.Errorf("a refused start wrote to stdout, which carries the protocol: %q", out)
			}
		})
	}
}
