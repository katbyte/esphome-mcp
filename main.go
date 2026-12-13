// Package main implements esphome-mcp, an MCP server and CLI for reading, checking and managing ESPHome devices.
package main

import (
	"os"

	"github.com/gookit/color"
	"github.com/katbyte/esphome-mcp/cli"
	"github.com/katbyte/go-kt/clog"
)

func main() {
	// the log level comes from ESPHOME_LOG; read it once here, before anything logs
	clog.SetLevelFromEnv("ESPHOME_LOG")

	cmd, err := cli.Make()
	if err != nil {
		clog.Log.Error(color.Sprintf("<red>esphome-mcp: building cmd</> %v", err))

		os.Exit(1)
	}

	if err := cmd.Execute(); err != nil {
		clog.Log.Error(color.Sprintf("<red>esphome-mcp:</> %v", err))

		os.Exit(1)
	}

	os.Exit(0)
}
