package devicebuilderws_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuildertest"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
)

func TestStreamEndsWithItsResult(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.HandleStream("devices/validate", func(_ context.Context, args map[string]any, send func(string, any)) (any, error) {
		for _, line := range []string{fmt.Sprint("INFO Reading configuration ", args["configuration"]), "INFO Configuration is valid!"} {
			send("output", line)
		}
		send("result", map[string]any{"success": true, "code": 0})

		return nil, nil
	})

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	var got []string
	record := func(e devicebuilderws.Event) error {
		got = append(got, e.Name+" "+string(e.Data))

		return nil
	}
	if err := conn.Stream(t.Context(), "devices/validate", []any{map[string]string{"configuration": "desk.yaml"}}, record, nil); err != nil {
		t.Fatal(err)
	}

	want := []string{`output "INFO Reading configuration desk.yaml"`, `output "INFO Configuration is valid!"`, `result {"code":0,"success":true}`}
	if !slices.Equal(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
}

func TestStreamStoppedWhenGivenUp(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	stopped := make(chan struct{})
	srv.HandleStream("firmware/follow_jobs", func(ctx context.Context, _ map[string]any, send func(string, any)) (any, error) {
		send("snapshot", map[string]string{"job_id": "j1"})
		<-ctx.Done()
		close(stopped)

		return nil, nil
	})

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	err := conn.Stream(ctx, "firmware/follow_jobs", nil, func(e devicebuilderws.Event) error {
		if e.Name == "snapshot" {
			cancel()
		}

		return nil
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a stream given up on: %v", err)
	}

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the dashboard was not told to stop the stream")
	}
	if calls := srv.Calls(); calls[len(calls)-1].Command != "devices/stop_stream" || calls[len(calls)-1].Args["stream_id"] != "1" {
		t.Errorf("calls %+v", calls)
	}
}

func TestStreamEndedByItsReader(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.HandleStream("devices/logs", func(ctx context.Context, _ map[string]any, send func(string, any)) (any, error) {
		for i := 0; ctx.Err() == nil; i++ {
			send("output", "[I][app:100]: line")
			time.Sleep(time.Millisecond)
		}

		return nil, nil
	})

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	enough := errors.New("enough lines")
	n := 0
	err := conn.Stream(t.Context(), "devices/logs", []any{map[string]string{"configuration": "desk.yaml"}}, func(devicebuilderws.Event) error {
		n++
		if n == 3 {
			return enough
		}

		return nil
	}, nil)
	if !errors.Is(err, enough) || n != 3 {
		t.Errorf("a reader that had enough after %d: %v", n, err)
	}
}

func TestStreamRefused(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.HandleStream("devices/logs", func(context.Context, map[string]any, func(string, any)) (any, error) {
		return nil, &devicebuildertest.CommandError{Code: "not_found", Details: "no such device"}
	})

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	err := conn.Stream(t.Context(), "devices/logs", nil, func(devicebuilderws.Event) error { return nil }, nil)
	if !devicebuilderws.IsNotFound(err) || !strings.Contains(err.Error(), "devices/logs") {
		t.Errorf("a refused stream: %v", err)
	}
}
