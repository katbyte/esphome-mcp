package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/ingress"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant/homeassistantclient"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistantws"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type FlagData struct {
	Server   string `mapstructure:"server"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`

	HAServer string `mapstructure:"ha-server"`
	HAToken  string `mapstructure:"ha-token"`
	App      string `mapstructure:"app"`

	ReadOnly     bool     `mapstructure:"read-only"`
	EnableWrite  bool     `mapstructure:"enable-write"`
	EnableDelete bool     `mapstructure:"enable-delete"`
	Ask          bool     `mapstructure:"ask"`
	Toolsets     []string `mapstructure:"toolsets"`
	AllowTools   []string `mapstructure:"allow-tools"`
	DenyTools    []string `mapstructure:"deny-tools"`
	Listen       string   `mapstructure:"listen"`
	AuthToken    string   `mapstructure:"auth-token"`
	AllowNoAuth  bool     `mapstructure:"allow-no-auth"`
	Undo         bool     `mapstructure:"undo"`
	UndoDir      string   `mapstructure:"undo-dir"`
}

// configName is the settings file read from $HOME and from the working directory.
const configName = ".esphome-mcp"

// envNames binds each flag to its environment variable.
var envNames = map[string]string{ //nolint:gosec // G101: these are the names of environment variables, not secrets
	"server":        "ESPHOME_SERVER",
	"username":      "ESPHOME_USERNAME",
	"password":      "ESPHOME_PASSWORD",
	"ha-server":     "ESPHOME_HA_SERVER",
	"ha-token":      "ESPHOME_HA_TOKEN",
	"app":           "ESPHOME_APP",
	"read-only":     "ESPHOME_READ_ONLY",
	"enable-write":  "ESPHOME_ENABLE_WRITE",
	"enable-delete": "ESPHOME_ENABLE_DELETE",
	"ask":           "ESPHOME_ASK",
	"toolsets":      "ESPHOME_TOOLSETS",
	"allow-tools":   "ESPHOME_ALLOW_TOOLS",
	"deny-tools":    "ESPHOME_DENY_TOOLS",
	"listen":        "ESPHOME_LISTEN",
	"auth-token":    "ESPHOME_AUTH_TOKEN",
	"allow-no-auth": "ESPHOME_ALLOW_NO_AUTH",
	"undo":          "ESPHOME_UNDO",
	"undo-dir":      "ESPHOME_UNDO_DIR",
}

func configureFlags(root *cobra.Command) error {
	pflags := root.PersistentFlags()

	pflags.StringP("server", "s", "", "the ESPHome dashboard's address as a browser takes it, e.g. http://esphome.local:6052")
	pflags.StringP("username", "u", "", "the dashboard's username, for a dashboard started with a username and password")
	pflags.StringP("password", "p", "", "the dashboard's password (consider exporting to ESPHOME_PASSWORD instead)")

	pflags.String("ha-server", "", "reach the ESPHome app through this Home Assistant's app proxy instead, as http://homeassistant.local:8123")
	pflags.String("ha-token", "", "a Home Assistant long-lived access token, for --ha-server (consider exporting to ESPHOME_HA_TOKEN instead)")
	pflags.String("app", "", "the ESPHome app's slug on Home Assistant, when more than one is installed; the one found by default")

	pflags.Bool("enable-write", false, "register the tools that change something; without it every tool only reads")
	pflags.Bool("enable-delete", false, "register the tools that delete as well; needs --enable-write")
	pflags.Bool("ask", false, "ask the person at the client before each call of a tool that changes or deletes, refusing a client that cannot ask; needs --enable-write")
	pflags.Bool("undo", false, "have each change keep what it changed in a file first and answer the file, which the undo tool takes to put it back; needs --enable-write")
	pflags.String("undo-dir", "", "where the undo files are kept (default ~/.local/state/esphome-mcp/undos)")
	pflags.Bool("read-only", false, "register only tools that never change anything: the default, said out loud, and refused beside --enable-write or --ask")
	pflags.StringSlice("toolsets", nil, "groups of tools to register: all, "+strings.Join(tools.ToolsetOrder, ", ")+" (core and config by default; core is always included), or a resource family like config")
	pflags.StringSlice("allow-tools", nil, "tools to register by name, prefix globs like config_*, or the essential preset: added to the --toolsets given, or with no --toolsets the only tools registered")
	pflags.StringSlice("deny-tools", nil, "never register these tools: names or prefix globs like *_install; it is how a toolset is narrowed")
	pflags.String("listen", "", "serve MCP over HTTP on this address (e.g. :8080) instead of stdio")
	pflags.String("auth-token", "", "bearer token required on the HTTP endpoint (consider exporting to ESPHOME_AUTH_TOKEN instead)")
	pflags.Bool("allow-no-auth", false, "serve HTTP with no bearer token: anyone who can reach the port can use every tool")

	for name, env := range envNames {
		if err := viper.BindPFlag(name, pflags.Lookup(name)); err != nil {
			return fmt.Errorf("error binding '%s' flag: %w", name, err)
		}

		if err := viper.BindEnv(name, env); err != nil {
			return fmt.Errorf("error binding '%s' to env '%s' : %w", name, env, err)
		}
	}

	readConfigFiles()

	// a config file spells a setting the way the environment does, with or without the prefix - ENABLE_WRITE or ESPHOME_ENABLE_WRITE for
	// --enable-write - and viper only matches a key spelled as the flag is, so every two-word setting would be ignored. Carried across as
	// defaults, they still lose to a flag or the environment.
	for name, env := range envNames {
		for _, alt := range []string{strings.ReplaceAll(name, "-", "_"), strings.ToLower(env)} {
			if alt != name && viper.InConfig(alt) {
				viper.SetDefault(name, viper.Get(alt))

				break
			}
		}
	}

	return nil
}

// readConfigFiles reads ~/.esphome-mcp and then ./.esphome-mcp over it, setting by setting: the home file holds the usual settings and a
// project's file changes the ones it names. viper on its own reads only the first file it finds, so a project file that set one thing would
// lose the address and password from home.
func readConfigFiles() {
	viper.SetConfigType("env")

	var files []string
	if home, err := os.UserHomeDir(); err == nil {
		files = append(files, filepath.Join(home, configName))
	}
	if wd, err := os.Getwd(); err == nil && (len(files) == 0 || filepath.Join(wd, configName) != files[0]) {
		files = append(files, filepath.Join(wd, configName))
	}

	read := false
	for _, f := range files {
		raw, err := os.ReadFile(f) //nolint:gosec // G304: the path is this tool's own settings file in $HOME and the working directory
		if err != nil {
			continue
		}
		merge := viper.ReadConfig
		if read {
			merge = viper.MergeConfig
		}
		if err := merge(bytes.NewReader(dashesToUnderscores(raw))); err != nil {
			clog.Log.Errorf("Error reading config file %s: %s", f, unquoted(err))

			continue
		}
		read = true
	}
}

// dashesToUnderscores rewrites each setting's name in a config file with dashes as underscores, so a file may spell a setting the way the flag
// is (ha-server) or the environment is (HA_SERVER). The reader takes only letters, digits, underscore and dot in a name and would skip the
// whole file over one dash, losing every setting in it; the underscore form is mapped back to the flag's name where the flags are bound.
func dashesToUnderscores(raw []byte) []byte {
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			lines[i] = strings.ReplaceAll(key, "-", "_") + "=" + value
		}
	}

	return []byte(strings.Join(lines, "\n"))
}

// GetFlags returns the fully populated FlagData. It is read from viper, not from the flags themselves, because the flags hold only what was
// typed on the command line and viper lays the environment and the config file over that.
func GetFlags() *FlagData {
	var f FlagData
	if err := viper.Unmarshal(&f); err != nil {
		clog.Log.Fatalf("failed to unmarshal configuration: %v", err)
	}

	return &f
}

// NewConn is a connection to the configured dashboard: straight to it with a username and password, or through a Home Assistant's app proxy
// with --ha-server. Nothing is dialled until the connection is first called on, except that the proxy path finds the app now, since its page's
// address is needed to open the socket. Without --enable-write the connection itself refuses every command that changes something.
func (f *FlagData) NewConn(ctx context.Context) (*devicebuilderws.Conn, error) {
	opts := []devicebuilderws.Option{}
	if !f.EnableWrite {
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
	if f.ReadOnly && f.EnableWrite {
		return tools.Options{}, errors.New("--read-only and --enable-write contradict each other: give one")
	}
	if f.ReadOnly && f.Ask {
		return tools.Options{}, errors.New("--read-only and --ask contradict each other: give one")
	}

	sets := f.Toolsets
	if len(sets) == 0 && len(f.AllowTools) == 0 {
		sets = DefaultToolsets
	}

	return tools.Options{
		EnableWrite:  f.EnableWrite,
		EnableDelete: f.EnableDelete,
		Ask:          f.Ask,
		Toolsets:     sets,
		Allow:        f.AllowTools,
		Deny:         f.DenyTools,
		Undo:         f.Undo,
		UndoDir:      f.UndoDir,
	}, nil
}

// serveOptions is how this tool serves: stdio, or HTTP at --listen behind --auth-token.
func (f *FlagData) serveOptions() server.Options {
	return server.Options{
		Listen:      f.Listen,
		AuthToken:   f.AuthToken,
		AllowNoAuth: f.AllowNoAuth,
		Name:        "esphome-mcp",
		EnvPrefix:   "ESPHOME",
	}
}

// aLine is how a config file's reader quotes a line it cannot read, which may be the one holding a token or a key.
var aLine = regexp.MustCompile("line `[^`]*`")

// unquoted is why a config file could not be read, without the line it could not read: the error says that line whole.
func unquoted(err error) string {
	said := err.Error()
	if !aLine.MatchString(said) {
		return said
	}

	return aLine.ReplaceAllString(said, "a line") + ": each line is NAME=value, as AUTH_TOKEN"
}
