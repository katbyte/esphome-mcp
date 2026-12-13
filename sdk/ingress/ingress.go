// Package ingress reaches the ESPHome app on Home Assistant OS through Home Assistant's app proxy, with a Home Assistant token in place of the
// dashboard's own password. The app's page is found from the Supervisor, and every dial of the dashboard's socket opens a new proxy session for its
// cookie, so a session that ran out is never sent.
//
//	app, _ := ingress.Find(ctx, ha, "")                 // the ESPHome app, or the one named by its slug
//	conn, _ := devicebuilderws.New(app.Address(server), devicebuilderws.Headers(app.Headers(ha)))
package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant"
	"github.com/katbyte/home-assistant-mcp/sdk/homeassistant/homeassistantclient"
)

// Cookie is the cookie Home Assistant's app proxy takes a session in.
const Cookie = "ingress_session"

// Commands are the Home Assistant commands this package sends beyond the ones that only read: opening a session and reading an app's proxy page
// change nothing in the home, so a connection that only reads lets them through by name.
var Commands = []string{"supervisor/ingress/info", "supervisor/ingress/session"}

// IsRead is homeassistant.IsRead with Commands let through, for a Home Assistant connection made ReadsOnly that this package is used over.
func IsRead(method string) bool {
	return homeassistant.IsRead(method) || slices.Contains(Commands, method)
}

// App is an app on Home Assistant OS as its proxy reaches it.
type App struct {
	Slug, Name, Version, State string
	// URL is the app's page under Home Assistant's address: /api/hassio_ingress/<token>/
	URL string
}

// Find is the app named slug, or with slug "" the one ESPHome app installed. Two ESPHome apps (the release and the beta) are named in the error
// rather than one picked.
func Find(ctx context.Context, ha *homeassistantclient.Client, slug string) (App, error) {
	if slug == "" {
		found, err := esphomeSlug(ctx, ha)
		if err != nil {
			return App{}, err
		}
		slug = found
	}

	got, err := ha.SupervisorIngress.Info(ctx, homeassistant.SupervisorIngressInfoFields{Slug: slug})
	if err != nil {
		return App{}, fmt.Errorf("reading the app %s from Home Assistant: %w", slug, err)
	}

	if got.Answer == nil || got.Answer.IngressUrl == "" {
		return App{}, fmt.Errorf("the app %s has no page in Home Assistant: is it started, and does it show in the sidebar?", slug)
	}

	a := got.Answer

	return App{Slug: a.Slug, Name: a.Name, Version: a.Version, State: a.State, URL: a.IngressUrl}, nil
}

// esphomeSlug is the slug of the one ESPHome app the Supervisor has installed.
func esphomeSlug(ctx context.Context, ha *homeassistantclient.Client) (string, error) {
	got, err := ha.Supervisor.Api(ctx, homeassistant.SupervisorApiFields{Endpoint: "/addons", Method: "get"})
	if err != nil {
		return "", fmt.Errorf("listing the apps on Home Assistant OS: %w", err)
	}

	var list struct {
		Addons []struct {
			Slug      string `json:"slug"`
			Name      string `json:"name"`
			Installed *bool  `json:"installed"`
		} `json:"addons"`
	}
	if err := json.Unmarshal(got.Answer, &list); err != nil {
		return "", fmt.Errorf("listing the apps on Home Assistant OS: %w", err)
	}

	var slugs []string
	for _, a := range list.Addons {
		if a.Installed != nil && !*a.Installed {
			continue
		}
		if isESPHome(a.Slug, a.Name) {
			slugs = append(slugs, a.Slug)
		}
	}

	switch len(slugs) {
	case 0:
		return "", errors.New("no ESPHome app is installed on this Home Assistant: name the dashboard's address instead, or the app's slug")
	case 1:
		return slugs[0], nil
	default:
		return "", fmt.Errorf("more than one ESPHome app is installed (%s): name the one to use by its slug", strings.Join(slugs, ", "))
	}
}

// isESPHome reports whether an app is ESPHome's: the release is 5c53de3b_esphome, the beta and dev builds 5c53de3b_esphome-beta and -dev.
func isESPHome(slug, name string) bool {
	_, after, ok := strings.Cut(slug, "_")
	if !ok {
		after = slug
	}

	return after == "esphome" || strings.HasPrefix(after, "esphome-") || strings.HasPrefix(strings.ToLower(name), "esphome")
}

// Address is the dashboard's address through the proxy, under server, Home Assistant's own address.
func (a App) Address(server string) string {
	return strings.TrimSuffix(server, "/") + "/" + strings.TrimPrefix(a.URL, "/")
}

// Headers answers the cookie of a new proxy session each time it is called, for devicebuilderws.Headers.
func (a App) Headers(ha *homeassistantclient.Client) func(ctx context.Context) (http.Header, error) {
	return func(ctx context.Context) (http.Header, error) {
		got, err := ha.SupervisorIngress.Session(ctx, homeassistant.SupervisorIngressSessionFields{Slug: a.Slug})
		if err != nil {
			return nil, fmt.Errorf("opening a session for the app %s in Home Assistant: %w", a.Slug, err)
		}

		if got.Answer == nil || got.Answer.Session == "" {
			return nil, fmt.Errorf("Home Assistant opened no session for the app %s", a.Slug) //nolint:staticcheck // ST1005: Home Assistant is a name
		}

		return http.Header{"Cookie": {Cookie + "=" + got.Answer.Session}}, nil
	}
}
