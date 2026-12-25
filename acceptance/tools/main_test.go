//go:build acceptance

// Package tools_test runs every MCP tool against a real ESPHome dashboard: the throwaway one .scripts/testenv.sh starts, with its pretend devices.
// The run fails when a registered tool was never seen to answer, and when a tool says a password or key it was given.
//
//	make testacc-tools                                                            # a dashboard started, tested and removed
//
//	eval "$(make testenv-up)" && go test -tags acceptance ./acceptance/tools/...  # or against one that is up
package tools_test

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(runSuite(m)) }
