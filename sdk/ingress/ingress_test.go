package ingress_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/katbyte/esphome-mcp/sdk/devicebuildertest"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/ingress"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant/homeassistantclient"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistanttest"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistantws"
)

// home is a stand-in Home Assistant with the apps given, each app's page at /api/hassio_ingress/<slug>-page/, and a session numbered per call.
func home(t *testing.T, apps ...map[string]any) (*homeassistantclient.Client, *atomic.Int32) {
	t.Helper()

	h := homeassistanttest.New(t)
	h.Answer("supervisor/api", map[string]any{"addons": apps})
	h.Handle("supervisor/ingress/info", func(sent map[string]json.RawMessage) (any, *homeassistanttest.Refusal) {
		var slug string
		_ = json.Unmarshal(sent["slug"], &slug)

		return map[string]any{"slug": slug, "name": "ESPHome Device Builder", "version": "2026.11.3", "state": "started", "ingress_url": "/api/hassio_ingress/" + slug + "-page/"}, nil
	})
	sessions := &atomic.Int32{}
	h.Handle("supervisor/ingress/session", func(map[string]json.RawMessage) (any, *homeassistanttest.Refusal) {
		return map[string]any{"session": fmt.Sprintf("session-%d", sessions.Add(1))}, nil
	})

	conn, err := homeassistantws.New(h.Address(), homeassistanttest.Token, homeassistantws.ReadsOnly(ingress.IsRead))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ha, err := homeassistantclient.New(conn)
	if err != nil {
		t.Fatal(err)
	}

	return ha, sessions
}

func TestFindTheOneESPHomeApp(t *testing.T) {
	t.Parallel()

	ha, _ := home(t, map[string]any{"slug": "core_samba", "name": "Samba share"}, map[string]any{"slug": "5c53de3b_esphome", "name": "ESPHome Device Builder"})

	app, err := ingress.Find(t.Context(), ha, "")
	if err != nil {
		t.Fatal(err)
	}
	if app.Slug != "5c53de3b_esphome" || app.Address("http://ha.local:8123/") != "http://ha.local:8123/api/hassio_ingress/5c53de3b_esphome-page/" {
		t.Errorf("app %+v at %s", app, app.Address("http://ha.local:8123/"))
	}
}

func TestFindRefusesToGuess(t *testing.T) {
	t.Parallel()

	ha, _ := home(t, map[string]any{"slug": "5c53de3b_esphome"}, map[string]any{"slug": "5c53de3b_esphome-beta"})
	if _, err := ingress.Find(t.Context(), ha, ""); err == nil || !strings.Contains(err.Error(), "5c53de3b_esphome-beta") {
		t.Errorf("two ESPHome apps: %v", err)
	}

	// named, it is the one used
	app, err := ingress.Find(t.Context(), ha, "5c53de3b_esphome-beta")
	if err != nil || app.Slug != "5c53de3b_esphome-beta" {
		t.Errorf("named: %+v, %v", app, err)
	}

	none, _ := home(t, map[string]any{"slug": "core_samba", "name": "Samba share"})
	if _, err := ingress.Find(t.Context(), none, ""); err == nil || !strings.Contains(err.Error(), "no ESPHome app") {
		t.Errorf("no ESPHome app: %v", err)
	}
}

// The dashboard is reached under the app's page, with a new session's cookie on every dial.
func TestThroughTheProxy(t *testing.T) {
	t.Parallel()

	ha, sessions := home(t, map[string]any{"slug": "5c53de3b_esphome"})
	app, err := ingress.Find(t.Context(), ha, "")
	if err != nil {
		t.Fatal(err)
	}

	dashboard := devicebuildertest.New(t)
	conn, err := devicebuilderws.New(app.Address(dashboard.URL), devicebuilderws.Headers(app.Headers(ha)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if err := conn.Call(t.Context(), "ping", nil, nil); err != nil {
		t.Fatal(err)
	}
	dashboard.Drop()
	for range 5 {
		if err = conn.Call(t.Context(), "ping", nil, nil); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}

	if got := dashboard.Paths(); !slices.Equal(got, []string{"/api/hassio_ingress/5c53de3b_esphome-page/ws", "/api/hassio_ingress/5c53de3b_esphome-page/ws"}) {
		t.Errorf("paths %v", got)
	}
	headers := dashboard.Headers()
	cookies := make([]string, 0, len(headers))
	for _, h := range headers {
		cookies = append(cookies, h.Get("Cookie"))
	}
	if !slices.Equal(cookies, []string{"ingress_session=session-1", "ingress_session=session-2"}) || sessions.Load() != 2 {
		t.Errorf("cookies %v after %d sessions", cookies, sessions.Load())
	}
}
