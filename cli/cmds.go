// Package cli implements the esphome-mcp command line interface: the cobra commands and the flag, environment and config file handling.
package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

func Make() (*cobra.Command, error) {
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

	if err := configureFlags(root); err != nil {
		return nil, err
	}

	root.AddCommand(serveCmd())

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

	return root, nil
}
