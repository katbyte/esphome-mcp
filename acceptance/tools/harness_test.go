//go:build acceptance

package tools_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// longBuild is how long a build, a clean or a reset is waited for: a first build after a reset compiles everything again.
const longBuild = 5 * time.Minute

// The devices the throwaway dashboard starts with, as .scripts/testenv.sh writes them.
const (
	deskConfig   = "desk.yaml"
	porchConfig  = "porch.yaml"
	shedConfig   = "shed.yaml"
	brokenConfig = "broken.yaml"
)

var (
	// suite is the one client session every test calls the tools through, with every tool registered, and the record of what was called
	suite = &acctest.Suite{NotReady: "the live tests need the throwaway dashboard: make testacc-tools"}
	// checking is a client of the suite's own, for looking at what a tool said it did, apart from the tools' connection
	checking *devicebuilderclient.Client
	// desk and porch are where the pretend devices are reached from this machine; the dashboard reaches them by names only it can look up
	desk, porch string
	// undos is the folder the suite's changes keep their undo files in, removed when it ends
	undos string
)

// runSuite connects to the dashboard, runs the tests and holds the run to having called every tool and shown no secret, returning the code to
// exit with.
func runSuite(m *testing.M) int {
	desk, porch = os.Getenv("ESPHOME_TEST_DESK"), os.Getenv("ESPHOME_TEST_PORCH")
	if os.Getenv("ESPHOME_SERVER") == "" || os.Getenv("ESPHOME_TEST_CONTAINER") == "" || desk == "" || porch == "" {
		fmt.Fprintln(os.Stderr, `no test dashboard: run eval "$(.scripts/testenv.sh up)" first, or make testacc-tools`)

		return 1
	}

	closeAll, err := start(context.Background())
	if err != nil {
		fmt.Fprintln(os.Stderr, "acceptance setup:", err)

		return 1
	}
	defer closeAll()

	code := m.Run()
	binary.Remove()
	_ = os.RemoveAll(undos)

	// every registered tool must have answered something above, not only refused it. Only a whole run can say that, so a -run or -skip filter
	// skips the check
	if acctest.WholeRun() {
		report, err := suite.CoverageReport()
		if err != nil {
			fmt.Fprintln(os.Stderr, "\n"+err.Error())
			code = 1
		}
		if report != "" {
			fmt.Fprint(os.Stderr, report)
			code = 1
		}
	}
	if report := suite.LeakReport(); report != "" {
		fmt.Fprint(os.Stderr, report)
		code = 1
	}

	return code
}

// connect is a connection to the throwaway dashboard, signed in.
func connect() (*devicebuilderws.Conn, error) {
	return devicebuilderws.New(os.Getenv("ESPHOME_SERVER"), devicebuilderws.Password(os.Getenv("ESPHOME_USERNAME"), os.Getenv("ESPHOME_PASSWORD")))
}

// start connects the suite to an MCP server registering every tool on the dashboard, and makes the suite's own client.
func start(ctx context.Context) (func(), error) {
	conn, err := connect()
	if err != nil {
		return nil, err
	}
	own, err := connect()
	if err != nil {
		return nil, err
	}
	if checking, err = devicebuilderclient.New(own); err != nil {
		return nil, err
	}

	// every change keeps an undo file, so every journey also holds keeping them to never getting in a change's way
	if undos, err = os.MkdirTemp("", "esphome-mcp-undos-"); err != nil {
		return nil, err
	}
	connected, err := served(ctx, conn, tools.Options{Toolsets: []string{registry.All}, EnableWrite: true, EnableDelete: true, Undo: true, UndoDir: undos})
	if err != nil {
		return nil, err
	}
	suite = connected
	// a pretend device is a program, with nothing to flash over the air, so an install builds its firmware and then fails at the upload
	suite.CannotAnswer = map[string]string{"firmware_install": "the pretend devices take no firmware over the air"}

	// no answer may hold the dashboard's password, a value from secrets.yaml, or the key desk encrypts with
	for _, secret := range []string{os.Getenv("ESPHOME_PASSWORD"), os.Getenv("ESPHOME_TEST_DESK_KEY"), "suite-wifi-passw0rd", "never-used"} {
		suite.Secret(secret)
	}

	return func() { _, _ = conn.Close(), own.Close() }, nil
}

// served is a client session to an MCP server registering the tools the options ask for on a connection.
func served(ctx context.Context, conn *devicebuilderws.Conn, opts tools.Options) (*acctest.Suite, error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "esphome-mcp-acceptance", Version: "test"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
	if _, err := tools.RegisterAll(srv, conn, opts); err != nil {
		return nil, err
	}

	return acctest.Connect(ctx, srv)
}

// call calls a tool that is expected to answer.
func call(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()

	return suite.Call(t, tool, args)
}

// refused calls a tool that is expected to refuse, and answers what it said.
func refused(t *testing.T, tool string, args map[string]any) string {
	t.Helper()

	return suite.CallErr(t, tool, args)
}

// mustInvoke calls a tool from inside a wait, where a refusal fails the test at once.
func mustInvoke(t *testing.T, tool string, args map[string]any) map[string]any {
	t.Helper()

	got, err := suite.Invoke(tool, args)
	if err != nil {
		t.Fatalf("%s %v: %v", tool, args, err)
	}

	return got
}

// changed calls a tool that is expected to change something, and answers what it said it changed, as one text.
func changed(t *testing.T, tool string, args map[string]any) (got map[string]any, said string) {
	t.Helper()

	got = call(t, tool, args)
	said = strings.Join(acctest.Strs(t, got["changes"], "changes"), "\n")
	if !acctest.IsBool(got["changed"], true) || said == "" {
		t.Fatalf("%s %v changed nothing: %v", tool, args, got)
	}

	return got, said
}

// configurations is every configuration the dashboard has a device for, asked through the suite's own client.
func configurations(t *testing.T) []string {
	t.Helper()

	got, err := checking.Devices.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer == nil {
		t.Fatal(errors.New("the dashboard listed no devices at all"))
	}
	names := make([]string, 0, len(got.Answer.Configured))
	for _, d := range got.Answer.Configured {
		names = append(names, d.Configuration)
	}
	slices.Sort(names)

	return names
}

// content is a configuration's YAML, as config_read gives it.
func content(t *testing.T, configuration string) string {
	t.Helper()

	return acctest.Str(call(t, "config_read", map[string]any{"configuration": configuration})["content"])
}

// row is the first row whose field says value, or nil.
func row(rows []map[string]any, field, value string) map[string]any {
	for _, r := range rows {
		if acctest.Str(r[field]) == value {
			return r
		}
	}

	return nil
}

// aDevice makes a configuration for a pretend device of the suite's own, a program like desk that is never started, and deletes it when the
// test ends unless the test already did.
func aDevice(t *testing.T, name string) (configuration, yaml string) {
	t.Helper()

	configuration = name + ".yaml"
	yaml = "esphome:\n  name: " + name + "\n  friendly_name: " + strings.ToUpper(name[:1]) + name[1:] + "\n\nhost:\n  mac_address: \"02:00:00:00:0d:" + fmt.Sprintf("%02x", len(name)+0x20) + "\"\n\nlogger:\n\napi:\n"
	suite.DeleteLaterIfThere(t, "device_delete", map[string]any{"configuration": configuration}, "not found")
	if _, said := changed(t, "config_create", map[string]any{"configuration": configuration, "content": yaml}); !strings.Contains(said, "made the configuration "+configuration) {
		t.Fatalf("config_create said %q", said)
	}

	return configuration, yaml
}
