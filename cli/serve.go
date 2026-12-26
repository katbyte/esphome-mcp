package cli

import (
	"errors"

	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func serveCmd(f *FlagData) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server (stdio by default, HTTP with --listen)",
		Long: `Runs the MCP server for AI clients such as Claude Code.

Without --listen it speaks MCP over stdio: register it in .mcp.json with the ESPHOME_* environment variables set. With --listen (ESPHOME_LISTEN, e.g.
:8080) it serves the Streamable HTTP transport at /mcp instead, for an always-on deployment. --auth-token (ESPHOME_AUTH_TOKEN) is then required, and
clients must send "Authorization: Bearer <token>"; to serve with no token at all, which lets anyone who can reach the port use every tool, say so with
--allow-no-auth (ESPHOME_ALLOW_NO_AUTH=true).

Reach the dashboard straight with --server and a username and password, or through a Home Assistant's app proxy with --ha-server and a token.

Every tool only reads unless --enable-write (ESPHOME_ENABLE_WRITE=true) is given, and none deletes without --enable-delete beside it.
With --ask (ESPHOME_ASK=true) beside them, each call of a tool that changes or deletes asks the person at the client first.

The dashboard is not called at start, except that the Home Assistant proxy path finds the app: one that is down is something the tools report, not a reason to have no tools.`,
		Args: cobra.NoArgs,
		// the version comes first, so that a start that is refused still says what refused it
		PreRunE: func(cmd *cobra.Command, _ []string) error {
			announce("esphome-mcp %s starting", versionLine())

			return f.connection(cmd)
		},
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			// an open port is refused before the dashboard is asked anything; stdio has no port to guard
			if f.Serve.Listen != "" {
				if err := server.CheckAuth(f.Serve); err != nil {
					return err
				}
			}
			conn, err := f.NewConn(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()

			srv := mcp.NewServer(&mcp.Implementation{
				Name:    "esphome",
				Title:   "ESPHome",
				Version: version.Version,
			}, &mcp.ServerOptions{
				Instructions: server.Instructions(tools.Instructions...),
				// the tools never change while the server runs, so the heavy schemas are built on the first call that needs them, not at start, and the one cache shares a schema across tools of the same shape
				Capabilities: server.FixedTools(),
				SchemaCache:  mcp.NewSchemaCache(),
			})

			registered, err := tools.RegisterAll(srv, conn, opts)
			if err != nil {
				return err
			}
			clog.Log.Infof("registered %d tools for the ESPHome dashboard at %s", len(registered), conn.Address())

			return server.Run(cmd.Context(), srv, f.Serve)
		},
	}
}

// connection fills the settings, and refuses a start with no dashboard to reach: a direct address, or a Home Assistant to proxy through.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" && f.HAServer == "" {
		return errors.New("no dashboard to reach: give --server (ESPHOME_SERVER) and a username and password, or --ha-server (ESPHOME_HA_SERVER) and a token")
	}

	return nil
}
