package esphomeapi_test

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/esphomeapi"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapitest"
)

const (
	key   = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	other = "ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA="
)

func dial(t *testing.T, address string, opts ...esphomeapi.Option) *esphomeapi.Client {
	t.Helper()

	c, err := esphomeapi.Dial(t.Context(), address, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })

	return c
}

// Both kinds of connection answer the same reads.
func TestReads(t *testing.T) {
	t.Parallel()

	for _, k := range []string{"", key} {
		t.Run("key "+k, func(t *testing.T) {
			t.Parallel()

			d := esphomeapitest.New(t, k)
			c := dial(t, d.Address, esphomeapi.Key(k))

			if c.Name() != esphomeapitest.Name || c.APIVersion() != "1.19" || c.Encrypted() != (k != "") {
				t.Errorf("hello: %q %q", c.Name(), c.APIVersion())
			}
			if want := map[bool]string{true: esphomeapitest.MAC, false: ""}[k != ""]; c.MAC() != want {
				t.Errorf("MAC %q, want %q", c.MAC(), want)
			}

			info, err := c.DeviceInfo(t.Context())
			if err != nil || info.GetMacAddress() != esphomeapitest.MAC {
				t.Fatalf("device info %v: %v", info, err)
			}
			entities, err := c.Entities(t.Context())
			if err != nil || len(entities) != 2 {
				t.Fatalf("entities %v: %v", entities, err)
			}
			states, err := c.States(t.Context())
			if err != nil || len(states) != 2 {
				t.Fatalf("states %v: %v", states, err)
			}

			var lines []string
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			err = c.Logs(ctx, pb.LogLevel_LOG_LEVEL_DEBUG, true, func(l *pb.SubscribeLogsResponse) error {
				lines = append(lines, string(l.GetMessage()))

				return nil
			})
			if !errors.Is(err, context.DeadlineExceeded) || len(lines) != 2 {
				t.Errorf("logs %q: %v", lines, err)
			}

			_ = c.Close()
			want := []string{"HelloRequest", "DeviceInfoRequest", "ListEntitiesRequest", "SubscribeStatesRequest", "SubscribeLogsRequest", "DisconnectRequest"}
			if got := d.Received(); !slices.Equal(got, want) {
				t.Errorf("the device was sent %v, want %v", got, want)
			}
		})
	}
}

// A connection names itself to the device, as esphome-mcp unless told another name.
func TestClientInfo(t *testing.T) {
	t.Parallel()

	d := esphomeapitest.New(t, key)
	dial(t, d.Address, esphomeapi.Key(key))
	dial(t, d.Address, esphomeapi.Key(key), esphomeapi.ClientInfo("a-workshop-script"))

	if got, want := d.Clients(), []string{"esphome-mcp", "a-workshop-script"}; !slices.Equal(got, want) {
		t.Errorf("the device was told %v, want %v", got, want)
	}
}

// A device's ping is answered by the connection itself, and a device that says goodbye ends it.
func TestPingAndGoodbye(t *testing.T) {
	t.Parallel()

	d := esphomeapitest.New(t, key)
	c := dial(t, d.Address, esphomeapi.Key(key))

	d.Ping()
	deadline := time.Now().Add(2 * time.Second)
	for !slices.Contains(d.Received(), "PingResponse") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !slices.Contains(d.Received(), "PingResponse") {
		t.Fatalf("the ping was not answered: %v", d.Received())
	}

	d.Goodbye()
	deadline = time.Now().Add(2 * time.Second)
	var err error
	for err == nil && time.Now().Before(deadline) {
		_, err = c.DeviceInfo(t.Context())
		time.Sleep(10 * time.Millisecond)
	}
	if !errors.Is(err, esphomeapi.ErrClosed) || !strings.Contains(err.Error(), "ended the connection") {
		t.Errorf("after the device said goodbye: %v", err)
	}
}

// What goes wrong before a connection is set up says what to do about it, and never carries a key.
func TestRefused(t *testing.T) {
	t.Parallel()

	encrypted, plain := esphomeapitest.New(t, key), esphomeapitest.New(t, "")
	cases := []struct {
		name    string
		address string
		key     string
		want    error
	}{
		{"no key", encrypted.Address, "", esphomeapi.ErrNeedsKey},
		{"wrong key", encrypted.Address, other, esphomeapi.ErrWrongKey},
		{"a key it does not use", plain.Address, key, esphomeapi.ErrNoEncryption},
		{"no key at all", encrypted.Address, "not a key", esphomeapi.ErrBadKey},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			conn, err := esphomeapi.Dial(t.Context(), c.address, esphomeapi.Key(c.key))
			if err == nil {
				_ = conn.Close()
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), other) {
				t.Errorf("the error carries a key: %v", err)
			}
		})
	}
}

// A device that takes the connection and never answers is given up on when the context ends.
func TestDialGivesUp(t *testing.T) {
	t.Parallel()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	for _, k := range []string{"", key} {
		if _, err := esphomeapi.Dial(ctx, l.Addr().String(), esphomeapi.Key(k)); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("key %q: %v", k, err)
		}
	}
}
