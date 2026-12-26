package cli

import (
	"context"
	"strings"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/ingress"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant/homeassistantclient"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistantws"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "esphome-mcp"
	// envPrefix starts every environment variable the tool reads: ESPHOME_SERVER for --server
	envPrefix = "ESPHOME"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Server   string
	Username string
	Password string

	HAServer string
	HAToken  string
	App      string

	Undo    bool
	UndoDir string

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Server, "server", "s", "", "the ESPHome dashboard's address as a browser takes it, e.g. http://esphome.local:6052")
	pflags.StringVarP(&f.Username, "username", "u", "", "the dashboard's username, for a dashboard started with a username and password")
	pflags.StringVarP(&f.Password, "password", "p", "", "the dashboard's password (consider exporting to ESPHOME_PASSWORD instead)")

	pflags.StringVar(&f.HAServer, "ha-server", "", "reach the ESPHome app through this Home Assistant's app proxy instead, as http://homeassistant.local:8123")
	pflags.StringVar(&f.HAToken, "ha-token", "", "a Home Assistant long-lived access token, for --ha-server (consider exporting to ESPHOME_HA_TOKEN instead)")
	pflags.StringVar(&f.App, "app", "", "the ESPHome app's slug on Home Assistant, when more than one is installed; the one found by default")

	pflags.BoolVar(&f.Undo, "undo", false, "have each change keep what it changed in a file first and answer the file, which the undo tool takes to put it back; needs --enable-write")
	pflags.StringVar(&f.UndoDir, "undo-dir", "", "where the undo files are kept (default ~/.local/state/esphome-mcp/undos)")

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, "+strings.Join(tools.ToolsetOrder, ", ")+" (core and config by default; core is always included), or a resource family like config")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting
// calls it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no
// list of every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// NewConn is a connection to the configured dashboard: straight to it with a username and password, or through a Home Assistant's app proxy
// with --ha-server. Nothing is dialled until the connection is first called on, except that the proxy path finds the app now, since its page's
// address is needed to open the socket. Without --enable-write the connection itself refuses every command that changes something.
func (f *FlagData) NewConn(ctx context.Context) (*devicebuilderws.Conn, error) {
	opts := []devicebuilderws.Option{}
	if !f.Tools.EnableWrite {
		opts = append(opts, devicebuilderws.ReadsOnly(devicebuilder.IsRead))
	}

	if f.HAServer == "" {
		opts = append(opts, devicebuilderws.Password(f.Username, f.Password))

		return devicebuilderws.New(f.Server, opts...)
	}

	ha, err := f.haClient()
	if err != nil {
		return nil, err
	}
	app, err := ingress.Find(ctx, ha, f.App)
	if err != nil {
		return nil, err
	}
	opts = append(opts, devicebuilderws.Headers(app.Headers(ha)))

	return devicebuilderws.New(app.Address(f.HAServer), opts...)
}

// haClient is a read-only client of the Home Assistant whose app proxy reaches the dashboard: it only reads the home, with the proxy's own
// session commands let through.
func (f *FlagData) haClient() (*homeassistantclient.Client, error) {
	conn, err := homeassistantws.New(f.HAServer, f.HAToken, homeassistantws.ReadsOnly(ingress.IsRead))
	if err != nil {
		return nil, err
	}

	return homeassistantclient.New(conn)
}

// ensure the HA read-gating list is referenced even when the proxy path is unused in a build, so a rename there is caught here.
var _ = homeassistant.IsRead

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to find a device, read its
// configuration and check it; nothing that writes until --enable-write.
var DefaultToolsets = []string{"core", "config"}

// ToolOptions maps the flags onto the tool registration options. An allow list with no --toolsets is the whole choice: it already says which
// tools to load, so the default set is not added to it.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
		Undo:         f.Undo,
		UndoDir:      f.UndoDir,
	}, nil
}
