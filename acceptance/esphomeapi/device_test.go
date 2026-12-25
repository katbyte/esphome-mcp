//go:build acceptance

// Package esphomeapi_test runs the device client against the pretend devices .scripts/testenv.sh starts: desk encrypts, porch does not.
package esphomeapi_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilder/devicebuilderclient"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapi"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"github.com/katbyte/go-kt/mcp/acctest"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// desk and porch are where the suites reach the devices, and key is desk's, as the dashboard reads it from desk's config.
var desk, porch, key string

func TestMain(m *testing.M) {
	desk, porch = os.Getenv("ESPHOME_TEST_DESK"), os.Getenv("ESPHOME_TEST_PORCH")
	if desk == "" || porch == "" {
		fmt.Fprintln(os.Stderr, `no pretend devices: run eval "$(.scripts/testenv.sh up)" first`)
		os.Exit(1)
	}

	var err error
	if key, err = deskKey(); err != nil {
		fmt.Fprintln(os.Stderr, "reading desk's key from the dashboard:", err)
		os.Exit(1)
	}

	os.Exit(m.Run())
}

// deskKey is desk's key as the tools get one: from the dashboard, which reads it from the device's config.
func deskKey() (string, error) {
	conn, err := devicebuilderws.New(os.Getenv("ESPHOME_SERVER"), devicebuilderws.Password(os.Getenv("ESPHOME_USERNAME"), os.Getenv("ESPHOME_PASSWORD")))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()

	db, err := devicebuilderclient.New(conn)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	got, err := db.Devices.GetEncryptionKey(ctx, devicebuilder.DevicesGetEncryptionKeyFields{Configuration: "desk.yaml"})
	if err != nil {
		return "", err
	}
	if got.Answer["key"] != os.Getenv("ESPHOME_TEST_DESK_KEY") {
		return "", errors.New("the dashboard answered another key than desk's config holds")
	}

	return got.Answer["key"], nil
}

// dial connects to a device for the length of the test.
func dial(t *testing.T, address string, opts ...esphomeapi.Option) *esphomeapi.Client {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	c, err := esphomeapi.Dial(ctx, address, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("closing: %v", err)
		}
	})

	return c
}

func TestEncrypted(t *testing.T) {
	c := dial(t, desk, esphomeapi.Key(key))

	if c.Name() != "desk" || c.MAC() == "" || !strings.HasPrefix(c.ServerInfo(), "2026.11.3") {
		t.Errorf("hello: name %q, MAC %q, server %q", c.Name(), c.MAC(), c.ServerInfo())
	}
	if c.APIVersion() != fmt.Sprintf("%d.%d", esphomeapi.APIVersionMajor, esphomeapi.APIVersionMinor) {
		t.Errorf("the device speaks %s, where the client was written for the pinned release's", c.APIVersion())
	}

	info, err := c.DeviceInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.GetMacAddress() != "02:00:00:00:0D:01" || info.GetFriendlyName() != "Desk" || !info.GetApiEncryptionSupported() {
		t.Errorf("device info %v", info)
	}

	entities, err := c.Entities(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entities {
		names[string(e.ProtoReflect().Descriptor().Name())+" "+field(e, "name")] = true
	}
	if !names["ListEntitiesSensorResponse Temperature"] || !names["ListEntitiesBinarySensorResponse Status"] {
		t.Errorf("entities %v", names)
	}

	// desk reads its sensor every ten seconds, so one that has only just started has no reading yet, and it is waited for
	var states []proto.Message
	if !acctest.Eventually(func() bool {
		if states, err = c.States(t.Context()); err != nil {
			t.Fatal(err)
		}

		return slices.ContainsFunc(states, func(s proto.Message) bool {
			st, ok := s.(*pb.SensorStateResponse)

			return ok && st.GetState() == 21.5
		})
	}) {
		t.Errorf("no temperature of 21.5 in %d states", len(states))
	}

	// what it is set up as, which it logs when asked, and the same connection goes on after
	enough := errors.New("enough")
	var lines []string
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	err = c.Logs(ctx, pb.LogLevel_LOG_LEVEL_CONFIG, true, func(l *pb.SubscribeLogsResponse) error {
		lines = append(lines, string(l.GetMessage()))
		if strings.Contains(string(l.GetMessage()), "Noise encryption") {
			return enough
		}

		return nil
	})
	if !errors.Is(err, enough) {
		t.Fatalf("logs: %v after %d lines", err, len(lines))
	}
	for _, l := range lines {
		if strings.Contains(l, key) {
			t.Error("the device logged its key")
		}
	}
	if _, err := c.DeviceInfo(t.Context()); err != nil {
		t.Errorf("after the logs: %v", err)
	}
}

func TestPlain(t *testing.T) {
	c := dial(t, porch)

	if c.Name() != "porch" || c.MAC() != "" || c.Encrypted() {
		t.Errorf("hello: name %q, MAC %q", c.Name(), c.MAC())
	}
	info, err := c.DeviceInfo(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if info.GetApiEncryptionSupported() {
		t.Errorf("porch says it can encrypt: %v", info)
	}
	if entities, err := c.Entities(t.Context()); err != nil || len(entities) != 2 {
		t.Errorf("entities %v: %v", entities, err)
	}
}

func TestRefused(t *testing.T) {
	wrong := "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	cases := []struct {
		name    string
		address string
		opts    []esphomeapi.Option
		want    error
	}{
		{"no key for one that encrypts", desk, nil, esphomeapi.ErrNeedsKey},
		{"the wrong key", desk, []esphomeapi.Option{esphomeapi.Key(wrong)}, esphomeapi.ErrWrongKey},
		{"a key for one that does not encrypt", porch, []esphomeapi.Option{esphomeapi.Key(key)}, esphomeapi.ErrNoEncryption},
		{"a key that is no key", desk, []esphomeapi.Option{esphomeapi.Key("not-a-key")}, esphomeapi.ErrBadKey},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			conn, err := esphomeapi.Dial(ctx, c.address, c.opts...)
			if err == nil {
				_ = conn.Close()
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), wrong) {
				t.Errorf("the error carries a key: %v", err)
			}
		})
	}
}

// field is a text field of a message, by its name in api.proto.
func field(m proto.Message, name string) string {
	f := m.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(name))
	if f == nil {
		return ""
	}

	return m.ProtoReflect().Get(f).String()
}
