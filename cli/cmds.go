// Package cli implements the esphome-mcp command line interface: the commands, and the settings each takes.
package cli

import (
	"fmt"
	"strings"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/tools"
	"github.com/katbyte/go-kt/text"
	"github.com/spf13/cobra"
)

func Make() *cobra.Command {
	root := &cobra.Command{
		Use:   "esphome-mcp [command]",
		Short: "esphome-mcp is an MCP server and CLI for looking after ESPHome devices",
		Long: `An MCP server (and CLI) for looking after ESPHome devices from an AI client such as Claude Code.
Complete documentation is available at https://github.com/katbyte/esphome-mcp`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Run \"esphome-mcp help\" for more information about available esphome-mcp commands.")

			return nil
		},
	}

	f := configureFlags(root)

	root.AddCommand(serveCmd(f))
	root.AddCommand(toolsCmd(f))
	root.AddCommand(infoCmd(f))

	root.AddCommand(&cobra.Command{
		Use:           "version",
		Short:         "Print the version number of esphome-mcp",
		Long:          `Print the version number of esphome-mcp`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "esphome-mcp "+versionLine())
		},
	})

	return root
}

func infoCmd(f *FlagData) *cobra.Command {
	return &cobra.Command{
		Use:           "info",
		Short:         "Check the connection and the sign-in, and print the dashboard's version",
		Long:          `Connects to the configured dashboard, signs in and prints the ESPHome version it builds firmware with: the way to find out that the address and the sign-in are right.`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.connection(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			conn, err := f.NewConn(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()

			db, err := devicebuilderclient.New(conn)
			if err != nil {
				return err
			}
			got, err := db.Config.Version(cmd.Context())
			if err != nil {
				return fmt.Errorf("the dashboard at %s could not be asked its version: %w", conn.Address(), err)
			}
			if got.Answer == nil {
				return fmt.Errorf("the dashboard at %s answered no version", conn.Address())
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "ESPHome %s (Device Builder %s) at %s\n", got.Answer.EsphomeVersion, got.Answer.ServerVersion, conn.Address())

			return nil
		},
	}
}

func toolsCmd(f *FlagData) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tools",
		Short: "List the tools and toolsets, and what the current flags would register",
		Long: `Lists every tool esphome-mcp would register with the current flags, grouped by toolset, with its kind (read, write or delete) and what it does.

Needs no dashboard: it reports what would be registered, not what a dashboard accepts.

  esphome-mcp tools                               # the default sets (core and config), reads only
  esphome-mcp tools --toolsets all                # every tool that only reads
  esphome-mcp tools --toolsets all --enable-write # and the ones that change something
  esphome-mcp tools --enable-write --ask          # each that changes asking first
  esphome-mcp tools -q                            # names only`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.load(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()
			quiet, _ := cmd.Flags().GetBool("quiet")

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			list, err := tools.Describe(opts)
			if err != nil {
				return err
			}

			if quiet {
				for _, t := range list {
					_, _ = fmt.Fprintln(out, t.Name)
				}

				return nil
			}

			byset := map[string][]tools.ToolInfo{}
			counts := map[string]int{}
			asks := 0
			for _, t := range list {
				byset[t.Toolset] = append(byset[t.Toolset], t)
				counts[t.Kind]++
				if t.Asks {
					asks++
				}
			}

			// a tool that asks the person first says so beside its kind
			width := 6
			if asks > 0 {
				width = 12
			}

			for _, set := range tools.ToolsetOrder {
				in := byset[set]
				if len(in) == 0 {
					continue
				}
				_, _ = fmt.Fprintf(out, "\n%s (%d)\n", set, len(in))
				for _, t := range in {
					kind := t.Kind
					if t.Asks {
						kind += ", asks"
					}
					_, _ = fmt.Fprintf(out, "  %-32s %-*s %s\n", t.Name, width, kind, text.FirstSentence(t.Description))
				}
			}
			_, _ = fmt.Fprintf(out, "\n%d tools: %d read, %d write, %d delete\n", len(list), counts["read"], counts["write"], counts["delete"])
			if asks > 0 {
				_, _ = fmt.Fprintf(out, "%d ask the person at the client before each call (--ask)\n", asks)
			}
			switch {
			case !opts.EnableWrite:
				_, _ = fmt.Fprintln(out, "only tools that read are listed; --enable-write registers the ones that change something, and --enable-delete beside it the ones that delete")
			case !opts.EnableDelete:
				_, _ = fmt.Fprintln(out, "delete tools are hidden; --enable-delete registers them")
			default:
			}
			_, _ = fmt.Fprintf(out, "\ntoolsets: all, %s\n", strings.Join(tools.ToolsetNames(), ", "))
			_, _ = fmt.Fprintf(out, "families: %s\n", strings.Join(tools.FamilyNames(), ", "))
			_, _ = fmt.Fprintf(out, "select with --toolsets / ESPHOME_TOOLSETS; core is always included. Default is %s - use --toolsets all for every tool. --allow-tools adds tools to the sets by name, and with no --toolsets registers only the tools it names; --deny-tools takes tools away.\n", strings.Join(DefaultToolsets, ","))

			return nil
		},
	}
	cmd.Flags().BoolP("quiet", "q", false, "print tool names only")

	return cmd
}
