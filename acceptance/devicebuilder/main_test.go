//go:build acceptance

// Package devicebuilder_test runs the client against a real ESPHome dashboard, the throwaway one .scripts/testenv.sh starts.
package devicebuilder_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
)

// server, username and password are the throwaway dashboard's, as .scripts/testenv.sh exports them.
var server, username, password string

func TestMain(m *testing.M) {
	server, username, password = os.Getenv("ESPHOME_SERVER"), os.Getenv("ESPHOME_USERNAME"), os.Getenv("ESPHOME_PASSWORD")
	if server == "" || os.Getenv("ESPHOME_TEST_CONTAINER") == "" {
		fmt.Fprintln(os.Stderr, `no test dashboard: run eval "$(.scripts/testenv.sh up)" first`)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

// live is a connection to the test dashboard, signed in, and the client over it, closed when the test ends.
func live(t *testing.T, opts ...devicebuilderws.Option) (*devicebuilderws.Conn, *devicebuilderclient.Client) {
	t.Helper()

	conn, err := devicebuilderws.New(server, append([]devicebuilderws.Option{devicebuilderws.Password(username, password)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	db, err := devicebuilderclient.New(conn)
	if err != nil {
		t.Fatal(err)
	}

	return conn, db
}
