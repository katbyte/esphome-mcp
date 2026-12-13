package devicebuilderws_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/sdk/devicebuildertest"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/pandorest/workarounds"
)

func TestAddress(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"http://esphome.local:6052":                   "ws://esphome.local:6052",
		"esphome.local:6052":                          "ws://esphome.local:6052",
		"https://ha.example/api/hassio_ingress/abc/":  "wss://ha.example/api/hassio_ingress/abc",
		"http://esphome.local:6052/?tab=devices#frag": "ws://esphome.local:6052",
	} {
		c, err := devicebuilderws.New(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := c.Address(); got != want {
			t.Errorf("%s: address %s, want %s", in, got, want)
		}
	}

	for _, bad := range []string{"ftp://esphome.local", "http://"} {
		if _, err := devicebuilderws.New(bad); err == nil {
			t.Errorf("%s was taken as a dashboard's address", bad)
		}
	}

	if _, err := devicebuilderws.New("http://esphome.local", devicebuilderws.Password("admin", "")); err == nil {
		t.Error("a username with no password was taken")
	}
}

func TestCallThroughTheClient(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.Answer("devices/get_config", "esphome:\n  name: desk\n")
	srv.Answer("devices/list", map[string]any{"configured": []any{map[string]any{"name": "desk", "configuration": "desk.yaml", "mac_address": "AA:BB:CC:DD:EE:FF"}}, "importable": []any{}})

	conn, err := devicebuilderws.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	db, err := devicebuilderclient.New(conn)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := db.Devices.GetConfig(t.Context(), devicebuilder.DevicesGetConfigFields{Configuration: "desk.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Answer == nil || !strings.Contains(*cfg.Answer, "name: desk") {
		t.Errorf("config %v", cfg.Answer)
	}

	list, err := db.Devices.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if list.Answer == nil || len(list.Answer.Configured) != 1 || list.Answer.Configured[0].MacAddress != "AA:BB:CC:DD:EE:FF" {
		t.Errorf("devices %+v", list.Answer)
	}

	calls := srv.Calls()
	if len(calls) != 2 || calls[0].Command != "devices/get_config" || calls[0].Args["configuration"] != "desk.yaml" {
		t.Errorf("calls %+v", calls)
	}

	info, err := conn.Info(t.Context())
	if err != nil || info.ESPHomeVersion != "2026.11.3" {
		t.Errorf("info %+v, %v", info, err)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.Handle("devices/get_config", func(map[string]any) (any, error) {
		return nil, &devicebuildertest.CommandError{Code: "not_found", Details: "no such device"}
	})
	srv.Handle("devices/update_config", func(map[string]any) (any, error) {
		return nil, &devicebuildertest.CommandError{Code: "precondition_failed", Details: "the file changed"}
	})

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	err := conn.Call(t.Context(), "devices/get_config", []any{map[string]string{"configuration": "gone.yaml"}}, nil)
	if !devicebuilderws.IsNotFound(err) || devicebuilderws.IsChanged(err) || !strings.Contains(err.Error(), "no such device") {
		t.Errorf("not found: %v", err)
	}

	err = conn.Call(t.Context(), "devices/update_config", []any{map[string]string{"configuration": "desk.yaml"}}, nil)
	if !devicebuilderws.IsChanged(err) {
		t.Errorf("changed: %v", err)
	}

	err = conn.Call(t.Context(), "devices/nothing", nil, nil)
	if !devicebuilderws.IsCode(err, "unknown_command") {
		t.Errorf("unknown: %v", err)
	}
}

func TestReadsOnly(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.Answer("devices/list", map[string]any{"configured": []any{}})

	conn, _ := devicebuilderws.New(srv.URL, devicebuilderws.ReadsOnly(workarounds.IsRead))
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.Call(t.Context(), "devices/list", nil, nil); err != nil {
		t.Fatal(err)
	}
	err := conn.Call(t.Context(), "devices/delete", []any{map[string]string{"configuration": "desk.yaml"}}, nil)
	if !errors.Is(err, devicebuilderws.ErrOnlyReads) {
		t.Errorf("a delete on a connection that only reads: %v", err)
	}
	err = conn.Stream(t.Context(), "firmware/compile", nil, func(devicebuilderws.Event) error { return nil }, nil)
	if !errors.Is(err, devicebuilderws.ErrOnlyReads) {
		t.Errorf("a compile on a connection that only reads: %v", err)
	}
	if got := srv.Commands(); !slices.Equal(got, []string{"devices/list"}) {
		t.Errorf("the refused commands were sent: %v", got)
	}
}

func TestSignIn(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.Password("admin", "s3cret-pass")
	srv.Answer("config/version", map[string]string{"esphome_version": "2026.11.3"})

	// no password: refused before any command is sent, and saying why
	conn, _ := devicebuilderws.New(srv.URL)
	if err := conn.Connect(t.Context()); !errors.Is(err, devicebuilderws.ErrNoSignIn) {
		t.Errorf("no password: %v", err)
	}

	// the wrong one: refused, and the error never repeats it
	conn, _ = devicebuilderws.New(srv.URL, devicebuilderws.Password("admin", "wrong-pass"))
	err := conn.Connect(t.Context())
	if err == nil || strings.Contains(err.Error(), "wrong-pass") || !devicebuilderws.IsCode(err, "not_authenticated") {
		t.Errorf("the wrong password: %v", err)
	}

	// the right one, then the session it gave on the next dial
	conn, _ = devicebuilderws.New(srv.URL, devicebuilderws.Password("admin", "s3cret-pass"))
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Call(t.Context(), "config/version", nil, nil); err != nil {
		t.Fatal(err)
	}
	srv.Password("admin", "changed-since")
	srv.Drop()
	if err := redial(t.Context(), conn, "config/version"); err != nil {
		t.Errorf("signing in again with the session: %v", err)
	}
}

// redial calls until a call goes through, as a dropped connection fails the one call that was waiting on it and the next dials again.
func redial(ctx context.Context, conn *devicebuilderws.Conn, command string) error {
	var err error
	for range 5 {
		if err = conn.Call(ctx, command, nil, nil); err == nil || !errors.Is(err, devicebuilderws.ErrLost) {
			return err
		}
	}

	return err
}

func TestHeaders(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	asked := 0
	conn, _ := devicebuilderws.New(srv.URL, devicebuilderws.Headers(func(context.Context) (http.Header, error) {
		asked++

		return http.Header{"Cookie": {"ingress_session=abc"}}, nil
	}))
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.Call(t.Context(), "ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	if h := srv.Headers(); len(h) != 1 || h[0].Get("Cookie") != "ingress_session=abc" || asked != 1 {
		t.Errorf("headers %v, asked %d times", h, asked)
	}

	// a failure to make the headers is a failure to dial, and nothing is sent
	failing, _ := devicebuilderws.New(srv.URL, devicebuilderws.Headers(func(context.Context) (http.Header, error) {
		return nil, errors.New("no session")
	}))
	if err := failing.Connect(t.Context()); err == nil || !strings.Contains(err.Error(), "no session") {
		t.Errorf("failing headers: %v", err)
	}
}

func TestLostAndDialledAgain(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	hold := make(chan struct{})
	srv.Handle("devices/troubleshoot", func(map[string]any) (any, error) {
		<-hold

		return map[string]any{}, nil
	})
	t.Cleanup(func() { close(hold) })

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- conn.Call(context.Background(), "devices/troubleshoot", nil, nil) }()
	waitFor(t, func() bool { return slices.Contains(srv.Commands(), "devices/troubleshoot") })
	srv.Drop()

	if err := <-done; !errors.Is(err, devicebuilderws.ErrLost) {
		t.Errorf("a call waiting on a dropped connection: %v", err)
	}
	if err := redial(t.Context(), conn, "ping"); err != nil {
		t.Errorf("the next call: %v", err)
	}
}

func TestDeadline(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	hold := make(chan struct{})
	srv.Handle("devices/troubleshoot", func(map[string]any) (any, error) {
		<-hold

		return nil, nil
	})
	t.Cleanup(func() { close(hold) })

	conn, _ := devicebuilderws.New(srv.URL)
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if err := conn.Call(ctx, "devices/troubleshoot", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a call past its deadline: %v", err)
	}

	// the connection is still good for the next
	if err := conn.Call(t.Context(), "ping", nil, nil); err != nil {
		t.Error(err)
	}
}

func TestAnswersHeard(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	srv.Answer("labels/list", []any{map[string]string{"id": "l1", "name": "kitchen"}})

	heard := map[string]string{}
	conn, _ := devicebuilderws.New(srv.URL, devicebuilderws.WithAnswers(func(method string, answer json.RawMessage) { heard[method] = string(answer) }))
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.Call(t.Context(), "labels/list", nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(heard["labels/list"], "kitchen") {
		t.Errorf("heard %v", heard)
	}
}

func TestKeepAlive(t *testing.T) {
	t.Parallel()

	srv := devicebuildertest.New(t)
	conn, _ := devicebuilderws.New(srv.URL, devicebuilderws.KeepAlive(20*time.Millisecond))
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool { return slices.Contains(srv.Commands(), "ping") })
}

// waitFor waits up to a few seconds for ok to hold.
func waitFor(t *testing.T, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out waiting")
}
