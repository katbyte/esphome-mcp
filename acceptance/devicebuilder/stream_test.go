//go:build acceptance

package devicebuilder_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
)

// errEnough ends a stream once a test has seen what it came for.
var errEnough = errors.New("seen enough")

// Every command that answers with events is followed against the dashboard until it sends what it is for. The sweep skips them.
func TestStreams(t *testing.T) {
	conn, _ := live(t)
	key := os.Getenv("ESPHOME_TEST_DESK_KEY")

	desk, err := os.ReadFile(os.Getenv("ESPHOME_TEST_DATA") + "/config/desk.yaml") //nolint:gosec // G703: the config .scripts/testenv.sh wrote
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		method string
		fields any
		// until is the event that shows the stream works: "*" for any, "" to wait for the stream's own end, and "-" for one that sends
		// nothing on a new dashboard, which is given up on
		until string
		// say is text one of its events must carry
		say string
	}{
		{"validate", "devices/validate", devicebuilder.DevicesValidateFields{Configuration: sweepDevice}, "", "Configuration is valid"},
		// the dashboard reaches the running device over its encrypted connection for this
		{"logs", "devices/logs", devicebuilder.DevicesLogsFields{Configuration: sweepDevice}, "output", ""},
		{"validate yaml", "editor/validate_yaml", devicebuilder.EditorValidateYamlFields{Configuration: sweepDevice, Content: string(desk)}, "", ""},
		{"reachability", "devices/subscribe_reachability", devicebuilder.DevicesSubscribeReachabilityFields{DeviceName: "desk"}, "*", ""},
		// a snapshot is an event per job, and a new dashboard has run none
		{"jobs", "firmware/follow_jobs", devicebuilder.FirmwareFollowJobsFields{Snapshot: new(true)}, "-", ""},
		{"events", "subscribe_events", nil, "*", ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wait := 60 * time.Second
			if c.until == "-" {
				wait = 3 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()

			var params []any
			if c.fields != nil {
				params = []any{c.fields}
			}
			var names []string
			said := c.say == ""
			err := conn.Stream(ctx, c.method, params, func(e devicebuilderws.Event) error {
				names = append(names, e.Name)
				// no event may carry the device's key, whatever the command
				if key != "" && strings.Contains(string(e.Data), key) {
					t.Errorf("%s sent desk's key in a %s event", c.method, e.Name)
				}
				said = said || strings.Contains(string(e.Data), c.say)
				if c.until == "*" || e.Name == c.until {
					return errEnough
				}

				return nil
			}, nil)

			switch {
			case c.until == "-":
				if !errors.Is(err, context.DeadlineExceeded) || len(names) > 0 {
					t.Fatalf("%s on a new dashboard: %v, after %v", c.method, err, names)
				}
				// given up on, it is stopped, and the connection goes on
				if err := conn.Call(t.Context(), "ping", nil, nil); err != nil {
					t.Fatalf("after giving up on %s: %v", c.method, err)
				}
			case c.until == "" && err != nil:
				t.Fatalf("%s did not end by itself: %v, after %v", c.method, err, names)
			case c.until != "" && !errors.Is(err, errEnough):
				t.Fatalf("%s sent no %q: %v, after %v", c.method, c.until, err, names)
			}
			if !said {
				t.Errorf("%s never said %q", c.method, c.say)
			}
			t.Logf("%s: %d events, the first %v", c.method, len(names), names[:min(len(names), 3)])
		})
	}
}
