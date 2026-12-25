// Package tools defines the MCP tools esphome-mcp serves, split by the job they do (config.go, device.go, manage.go, history.go, catalog.go,
// firmware.go). Tools are named resource first (device_*, config_*, firmware_*, label_*) so they group by what they act on.
//
// Every tool is registered through add with a kind: read tools never change what the dashboard holds, write tools do and are only registered
// with --enable-write, and delete tools remove what cannot be put back and are only registered with --enable-delete as well. A session reads
// until it is told it may do more. --toolsets picks the groups a session needs, and --allow-tools and --deny-tools narrow them.
package tools

import (
	"errors"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Options controls which tools are registered.
type Options struct {
	// EnableWrite registers the tools that change something. Off unless the operator opts in: with nothing said, a session can only read.
	EnableWrite bool
	// EnableDelete registers the tools that delete. A delete is a change, so it needs EnableWrite too, and is refused without it.
	EnableDelete bool
	// Ask has each call of a tool that changes or deletes, as EnableWrite and EnableDelete load them, wait for the person at the client to say yes
	// first. It needs EnableWrite: with nothing loaded that changes, there is nothing to ask about. A client that cannot ask its user is refused.
	Ask bool
	// Toolsets, when set, limits registration to the named groups (see Toolsets). Core is always included.
	Toolsets []string
	// Allow asks for tools by name: exact names, a pattern with one "*" at either end (config_*, *_read), or the essential preset. Beside
	// Toolsets it adds to them; on its own it is only the tools it names. It lets nothing past EnableWrite or EnableDelete.
	Allow []string
	// Deny takes matching tools out of whatever Toolsets and Allow asked for.
	Deny []string
	// Undo has each change keep what it changed in a file in UndoDir first, and answer the file, which the undo tool takes to put it back.
	Undo bool
	// UndoDir is where the undo files are kept; esphome-mcp/undos under $XDG_STATE_HOME or ~/.local/state unless set.
	UndoDir string
}

// Toolsets group the tools by the job someone is doing, so a client loads the part it needs and not all of them: every tool's definition is
// spent from a client's context before anyone asks a question. Core comes along with whatever else is asked for.
var Toolsets = map[string][]string{
	// enough to find a device and read its configuration: the base every other set assumes
	mcpregistry.Core: {
		"device_list", "config_read",
		// registered with --enable-write, to put back what a change made with --undo changed
		"undo",
	},
	// read, check, make, change and flash a device's configuration, as the dashboard's editor does: validate it, make one for a device that
	// has none, change one with --enable-write (dry_run and --undo throughout), and build and install the firmware
	"config": {"config_validate", "config_create", "config_write", "firmware_install", "firmware_jobs", "firmware_cancel", "firmware_clean", "firmware_reset_build_env", "firmware_analyze_memory"},
	// ask a device itself what it is and what it is doing, read its log, and find out why it cannot be reached or why it crashed
	"live": {"device_info", "device_states", "device_logs", "device_troubleshoot", "device_backtrace"},
	// the versions the dashboard keeps of each configuration: read one, see what changed, put one back, bring back a deleted one
	"history": {"config_history", "config_version", "config_deleted", "config_restore"},
	// rename, copy, archive, delete and label devices, and hide found ones that are not yours
	"manage": {"device_rename", "device_clone", "device_archive", "device_archived", "device_delete", "device_ignore", "device_set_labels", "label_list", "label_create", "label_update", "label_delete"},
	// what a configuration can be written from: the components and boards ESPHome supports, the configurations there are, and the version
	"catalog": {"component_list", "component_get", "board_list", "board_get", "yaml_search", "dashboard_version"},
}

// ToolsetOrder is the order a listing shows the sets in: the base first.
var ToolsetOrder = []string{mcpregistry.Core, "config", "live", "history", "manage", "catalog"}

// EssentialTools is the preset --allow-tools essential asks for: enough to find a device and read its configuration.
var EssentialTools = []string{"device_list", "config_read"}

// The kinds a tool is added with, in go-kt's registry's terms.
const (
	readTool   = mcpregistry.Read
	writeTool  = mcpregistry.Write
	deleteTool = mcpregistry.Delete
)

// toolHints are what a write tool tells a client about itself beyond its kind: idempotent when calling it again with the same arguments
// changes nothing more, installs when it brings firmware in and runs it. Every write tool has an entry.
var toolHints = map[string]mcpregistry.Hints{
	// makes a configuration for a device that has none, or refuses a name already taken
	"config_create": {},
	// writes the content given, which a second time changes nothing more
	"config_write": {Idempotent: true},
	// builds the firmware and flashes it, really, each time
	"firmware_install": {Installs: true},
	// stops a job; stopping one already stopped changes nothing more
	"firmware_cancel": {Idempotent: true},
	// deletes a device's build files; a second time changes nothing more
	"firmware_clean": {Idempotent: true},
	// resets the shared build environment; a second time changes nothing more
	"firmware_reset_build_env": {Idempotent: true},
	// builds to measure; nothing is flashed, and a second time changes nothing more
	"firmware_analyze_memory": {Idempotent: true},
	// puts back a saved version; a second time changes nothing more
	"config_restore": {Idempotent: true},
	// renames, and unless told not to builds and flashes the device under its new name
	"device_rename": {Installs: true},
	// makes a new configuration and changes none that was there
	"device_clone": {Additive: true},
	// puts a device aside or brings it back; a second time changes nothing more
	"device_archive": {Idempotent: true},
	// deletes a configuration; a second time changes nothing more
	"device_delete": {Idempotent: true},
	// hides or lists a found device; a second time changes nothing more
	"device_ignore": {Idempotent: true},
	// sets a device's labels whole; a second time changes nothing more
	"device_set_labels": {Idempotent: true},
	// makes a new label and changes none that was there
	"label_create": {Additive: true},
	// changes a label to what is given; a second time changes nothing more
	"label_update": {Idempotent: true},
	// deletes a label; a second time changes nothing more
	"label_delete": {Idempotent: true},
	// puts back what was, or is refused once it has
	"undo": {Idempotent: true},
}

// registry is this application's tools and what they share. Which of them a session gets, and what each tells a client about itself, is
// go-kt's registry's work.
type registry struct {
	// conn is the connection to the one dashboard this process works on, and db the generated client, which calls through it.
	conn *devicebuilderws.Conn
	db   *devicebuilderclient.Client
	opts Options
	// tools holds every tool queued, made when the first is (see queued)
	tools *mcpregistry.Registry
	// errorLog is where a handler's panic is logged; nil is the process's log
	errorLog func(format string, args ...any)
}

// queued is every tool queued so far, in go-kt's registry, which is made when the first tool is.
func (r *registry) queued() *mcpregistry.Registry {
	if r.tools == nil {
		r.tools = mcpregistry.New(mcpregistry.Config{
			Toolsets:  Toolsets,
			Essential: EssentialTools,
			Hints:     toolHints,
			LogError:  r.errorLog,
			// the schema of each tool is built on its first call, not at start: nothing heavy is spent until a tool is used (the server is made with server.FixedTools so the tool list is still fixed)
			SchemasOnFirstCall: true,
			// a dry run changes nothing, so with --ask it is run without asking
			DryRun: "dry_run",
		})
	}

	return r.tools
}

// add queues a typed tool. go-kt's registry sets its annotations from its kind and hints, turns a panic into an error, and sends an empty
// list as [] rather than null, which a client would read as "not fetched".
func add[In, Out any](r *registry, kind mcpregistry.Kind, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	if kind != readTool && r.opts.Undo {
		h = undoing(r, t.Name, h)
	}
	mcpregistry.Add(r.queued(), kind, t, h)
}

// queueTools queues every tool there is; which of them a session gets is decided after.
func queueTools(r *registry) {
	registerDeviceTools(r)
	registerConfigTools(r)
	registerFirmwareTools(r)
	registerLiveTools(r)
	registerHistoryTools(r)
	registerManageTools(r)
	registerCatalogTools(r)
	registerUndoTools(r)
}

// check refuses options that contradict each other.
func (o *Options) check() error {
	if o.Undo && !o.EnableWrite {
		return errors.New("--undo needs --enable-write (ESPHOME_ENABLE_WRITE=true) beside it: with nothing changed there is nothing to undo")
	}
	if o.EnableDelete && !o.EnableWrite {
		return errors.New("--enable-delete needs --enable-write (ESPHOME_ENABLE_WRITE=true) beside it: a delete is a change, and no change is made without that")
	}
	if o.Ask && !o.EnableWrite {
		return errors.New("--ask needs --enable-write (ESPHOME_ENABLE_WRITE=true) beside it: it asks before each change that loads, and with none there is nothing to ask about")
	}

	return nil
}

// selection is the options in go-kt's registry's terms.
func (o *Options) selection() mcpregistry.Selection {
	return mcpregistry.Selection{EnableWrite: o.EnableWrite, EnableDelete: o.EnableDelete, Ask: o.Ask, Toolsets: o.Toolsets, Allow: o.Allow, Deny: o.Deny}
}

// RegisterAll adds every tool the options permit to the MCP server and returns the names registered, the tools calling the dashboard over
// conn. A toolset or pattern that names no tool is refused, so a typo cannot quietly hide one. The dashboard is not called: one that is down
// is something the tools report.
func RegisterAll(server *mcp.Server, conn *devicebuilderws.Conn, opts Options) ([]string, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}

	db, err := devicebuilderclient.New(conn)
	if err != nil {
		return nil, err
	}
	r := &registry{conn: conn, db: db, opts: opts}
	queueTools(r)

	return r.queued().Register(server, opts.selection())
}

// ToolInfo describes a tool the options would register.
type ToolInfo = mcpregistry.Info

// described is every tool queued with no dashboard behind it, for the answers that need none.
func described(opts Options) *mcpregistry.Registry {
	r := &registry{opts: opts}
	queueTools(r)

	return r.queued()
}

// Describe lists the tools the options would register, for `esphome-mcp tools`. It needs no dashboard.
func Describe(opts Options) ([]ToolInfo, error) {
	if err := opts.check(); err != nil {
		return nil, err
	}

	return described(opts).Describe(opts.selection())
}

// ToolsetNames lists the curated toolsets, for help output.
func ToolsetNames() []string {
	return mcpregistry.New(mcpregistry.Config{Toolsets: Toolsets}).ToolsetNames()
}

// FamilyNames lists the resource prefixes --toolsets takes, for help output.
func FamilyNames() []string {
	return described(Options{}).FamilyNames()
}
