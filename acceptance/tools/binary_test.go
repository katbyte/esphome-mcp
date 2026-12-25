//go:build acceptance

// The binary, not the package. Everything else in this suite drives tools.RegisterAll in process, which is every line of tool code the binary
// runs; what it never touches is the thin layer around it: stdio framing, the flags and environment reaching the server, and what a bad start
// says. Those break silently: a stray line on stdout corrupts the protocol and a client simply fails to connect.
//
// So this is a smoke test: the real binary, built from this checkout, spoken to the way a client speaks to it, against the same dashboard.
package tools_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/esphome-mcp/cli"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	binOnce   sync.Once
	binPath   string
	binDir    string
	errBinary error
)

// removeBinary deletes the binary the smoke test built, at the end of the run: it is built once for the suite, so no one test can.
func removeBinary() {
	if binDir != "" {
		_ = os.RemoveAll(binDir)
	}
}

// builtBinary builds esphome-mcp from this checkout, once per run, so the test speaks to the code in the tree.
func builtBinary(t *testing.T) string {
	t.Helper()

	if !suite.Ready {
		t.Skip(suite.NotReady)
	}
	binOnce.Do(func() {
		// not t.TempDir: the binary is built once and outlives the test that built it
		binDir, errBinary = os.MkdirTemp("", "esphome-mcp-binary") //nolint:usetesting // removed by removeBinary at the end of the run
		if errBinary != nil {
			return
		}
		binPath = filepath.Join(binDir, "esphome-mcp")
		build := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, ".") //nolint:gosec // G204: go build, with the arguments the test wrote
		build.Dir = "../.."
		if out, err := build.CombinedOutput(); err != nil {
			errBinary = fmt.Errorf("building esphome-mcp: %w\n%s", err, out)
		}
	})
	if errBinary != nil {
		t.Fatal(errBinary)
	}

	return binPath
}

// bareEnv is an environment with nothing of ours in it: a stray ESPHOME_* in the shell running the tests cannot change what is registered, and
// HOME is an empty directory, so a real ~/.esphome-mcp cannot either.
func bareEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, extra...)
}

// dashboardEnv is the environment a client would give the binary: the dashboard under test and its sign-in.
func dashboardEnv(t *testing.T, extra ...string) []string {
	t.Helper()

	return bareEnv(t, append([]string{"ESPHOME_SERVER=" + os.Getenv("ESPHOME_SERVER"), "ESPHOME_USERNAME=" + os.Getenv("ESPHOME_USERNAME"), "ESPHOME_PASSWORD=" + os.Getenv("ESPHOME_PASSWORD")}, extra...)...)
}

// run runs the binary to its end and answers what it wrote and whether it failed.
func run(t *testing.T, dir string, environment []string, args ...string) (stdout, stderr string, err error) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), builtBinary(t), args...) //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
	cmd.Env, cmd.Dir = environment, dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()

	for _, text := range []string{out.String(), errOut.String()} {
		if password := os.Getenv("ESPHOME_PASSWORD"); strings.Contains(text, password) {
			t.Errorf("the binary wrote the password: %s", strings.ReplaceAll(text, password, "<the password>"))
		}
	}

	return out.String(), errOut.String(), err
}

// syncBuffer collects output a process writes while a test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// teeReadCloser is a reader that also closes the process's stdout.
type teeReadCloser struct {
	io.Reader
	io.Closer
}

// stdio starts "esphome-mcp serve" as a client does, connects an MCP session over its stdin and stdout, and keeps what it wrote to stderr.
func stdio(t *testing.T, environment []string, args ...string) (*mcp.ClientSession, *syncBuffer) {
	t.Helper()

	// the test's own context is over before its clean-up runs, and the session is closed there
	ctx := context.WithoutCancel(t.Context())
	cmd := exec.CommandContext(ctx, builtBinary(t), append([]string{"serve"}, args...)...) //nolint:gosec // G204: the binary this test built itself, run with the arguments the test wrote
	cmd.Env, cmd.Dir = environment, t.TempDir()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	errOut := &syncBuffer{}
	cmd.Stderr = errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	session, err := mcp.NewClient(&mcp.Implementation{Name: "binary-test", Version: "0"}, nil).Connect(ctx, &mcp.IOTransport{Reader: teeReadCloser{Reader: stdout, Closer: stdout}, Writer: stdin}, nil)
	if err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("connecting to the binary over stdio: %v\nstderr: %s", err, errOut)
	}
	t.Cleanup(func() {
		_ = session.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	return session, errOut
}

// toolNamesOf lists the tools a session's server registered.
func toolNamesOf(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()

	res, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	listed := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		listed = append(listed, tool.Name)
	}
	slices.Sort(listed)

	return listed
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
	if got := toolNamesOf(t, session); !slices.Equal(got, want) || !slices.Contains(want, "device_list") || slices.Contains(want, "config_write") {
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
	if got, want := toolNamesOf(t, reads), described(t, tools.Options{Toolsets: []string{"all"}}); !slices.Equal(got, want) || slices.Contains(got, "device_delete") || slices.Contains(got, "config_write") {
		t.Errorf("the binary asked for every toolset serves %v, want every read: %v", got, want)
	}

	// the environment turns the writes, the deletes and the way back on, as a client's settings do
	everything, _ := stdio(t, dashboardEnv(t, "ESPHOME_TOOLSETS=all", "ESPHOME_ENABLE_WRITE=true", "ESPHOME_ENABLE_DELETE=true", "ESPHOME_UNDO=true", "ESPHOME_UNDO_DIR="+t.TempDir()))
	got := toolNamesOf(t, everything)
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
	out, _, err := run(t, t.TempDir(), dashboardEnv(t), "info")
	if err != nil || !strings.HasPrefix(out, "ESPHome ") || !strings.Contains(out, "(Device Builder ") || !strings.Contains(out, " at ws://") {
		t.Errorf("info wrote %q and ended %v", out, err)
	}
}

func TestTheBinaryReadsItsConfigFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".esphome-mcp"), []byte("SERVER="+os.Getenv("ESPHOME_SERVER")+"\nUSERNAME="+os.Getenv("ESPHOME_USERNAME")+"\nPASSWORD="+os.Getenv("ESPHOME_PASSWORD")+"\n"), 0o600); err != nil { //nolint:gosec // G703: a file in the test's own temporary folder
		t.Fatal(err)
	}

	out, _, err := run(t, dir, bareEnv(t), "info")
	if err != nil || !strings.HasPrefix(out, "ESPHome ") {
		t.Errorf("info with only a config file wrote %q and ended %v", out, err)
	}
}

func TestTheBinaryListsItsToolsWithNoDashboard(t *testing.T) {
	out, _, err := run(t, t.TempDir(), bareEnv(t), "tools", "-q", "--toolsets", "all", "--enable-write", "--enable-delete", "--undo")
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
		"no dashboard":          {bareEnv(t), []string{"serve"}, "no dashboard to reach"},
		"a wrong password":      {bareEnv(t, "ESPHOME_SERVER="+os.Getenv("ESPHOME_SERVER"), "ESPHOME_USERNAME="+os.Getenv("ESPHOME_USERNAME"), "ESPHOME_PASSWORD=not-the-password"), []string{"info"}, "Invalid credentials"},
		"delete without write":  {dashboardEnv(t), []string{"serve", "--enable-delete"}, "--enable-delete needs --enable-write"},
		"undo without write":    {dashboardEnv(t), []string{"serve", "--undo"}, "--undo needs --enable-write"},
		"read-only and write":   {dashboardEnv(t), []string{"serve", "--read-only", "--enable-write"}, "contradict each other"},
		"a toolset not there":   {dashboardEnv(t), []string{"serve", "--toolsets", "nosuchset"}, "nosuchset"},
		"an open port, no auth": {dashboardEnv(t), []string{"serve", "--listen", "127.0.0.1:0"}, "--auth-token"},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, err := run(t, t.TempDir(), c.env, c.args...)
			if err == nil || !strings.Contains(stderr, c.want) {
				t.Errorf("ended %v having written %q to stderr, want a refusal saying %q", err, stderr, c.want)
			}
			if out != "" {
				t.Errorf("a refused start wrote to stdout, which carries the protocol: %q", out)
			}
		})
	}
}
