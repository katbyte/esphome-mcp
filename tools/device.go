package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	"github.com/katbyte/esphome-mcp/sdk/devicebuilderws"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// deviceWait is how long a tool that talks to a device itself waits for it, connecting and reading, before giving up.
const deviceWait = 30 * time.Second

// Logs are read for a while and then stopped: by default for logSeconds or logLines, whichever comes first, and never past the most a call takes.
const (
	logSeconds    = 10
	maxLogSeconds = 300
	logLines      = 200
	maxLogLines   = 5000
)

func registerLiveTools(r *registry) {
	registerDeviceInfo(r)
	registerDeviceStates(r)
	registerDeviceLogs(r)
	registerDeviceTroubleshoot(r)
	registerDeviceBacktrace(r)
}

// addressIn is what a tool that talks to a device itself takes to find it.
type addressIn struct {
	Configuration string `json:"configuration"     jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
	Address       string `json:"address,omitempty" jsonschema:"where to reach the device, host or host:port, when not where the dashboard reaches it"`
}

// dialDevice connects to a device itself, at the address given or where the dashboard reaches it, with its key when it encrypts. The key is used
// only to connect and is never answered.
func (r *registry) dialDevice(ctx context.Context, in addressIn) (*esphomeapi.Client, error) {
	if err := checkName(in.Configuration); err != nil {
		return nil, err
	}

	got, err := r.db.Devices.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the devices: %w", err)
	}
	var d *devicebuilder.Device
	for i := range got.Configured {
		if got.Configured[i].Configuration == in.Configuration {
			d = &got.Configured[i]
		}
	}
	if d == nil {
		return nil, fmt.Errorf("the dashboard has no device %s: device_list shows the ones it has", in.Configuration)
	}

	address := cmp.Or(in.Address, d.Ip, d.Address)
	if address == "" {
		return nil, fmt.Errorf("the dashboard has no address for %s: pass address", in.Configuration)
	}

	// the dashboard's key answer can be the OTA password when the device has no API key, so it is only sent to a device that encrypts
	key := ""
	if d.ApiEncrypted {
		if key, err = r.deviceKey(ctx, in.Configuration); err != nil {
			return nil, err
		}
	}
	c, err := esphomeapi.Dial(ctx, address, keyOption(key)...)
	switch {
	case errors.Is(err, esphomeapi.ErrNeedsKey) && key == "":
		if key, err = r.deviceKey(ctx, in.Configuration); err != nil {
			return nil, err
		}
		c, err = esphomeapi.Dial(ctx, address, keyOption(key)...)
	case errors.Is(err, esphomeapi.ErrNoEncryption) && key != "":
		c, err = esphomeapi.Dial(ctx, address)
	}
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", in.Configuration, err)
	}

	return c, nil
}

// deviceKey is a device's API key from its configuration, for dialDevice alone.
func (r *registry) deviceKey(ctx context.Context, configuration string) (string, error) {
	got, err := r.db.Devices.GetEncryptionKey(ctx, devicebuilder.DevicesGetEncryptionKeyFields{Configuration: configuration})
	if err != nil {
		return "", fmt.Errorf("finding the key %s encrypts with: %w", configuration, err)
	}
	if got.Answer["key"] == "" {
		return "", fmt.Errorf("the device %s encrypts, and its configuration has no key for it", configuration)
	}

	return got.Answer["key"], nil
}

// keyOption is the dial option for a key, none for no key.
func keyOption(key string) []esphomeapi.Option {
	if key == "" {
		return nil
	}

	return []esphomeapi.Option{esphomeapi.Key(key)}
}

func registerDeviceInfo(r *registry) {
	type out struct {
		Name            string `json:"name"`
		FriendlyName    string `json:"friendly_name,omitempty"`
		MAC             string `json:"mac_address,omitempty"`
		Version         string `json:"esphome_version,omitempty"  jsonschema:"the ESPHome version the firmware it runs was built with"`
		Built           string `json:"compilation_time,omitempty" jsonschema:"when the firmware it runs was built"`
		Model           string `json:"model,omitempty"`
		Manufacturer    string `json:"manufacturer,omitempty"`
		Project         string `json:"project_name,omitempty"`
		ProjectVersion  string `json:"project_version,omitempty"`
		Area            string `json:"area,omitempty"`
		DeepSleep       bool   `json:"deep_sleep,omitempty"       jsonschema:"it sleeps between wake-ups, so it is often unreachable"`
		WebServerPort   uint32 `json:"web_server_port,omitempty"`
		BluetoothProxy  bool   `json:"bluetooth_proxy,omitempty"`
		VoiceAssistant  bool   `json:"voice_assistant,omitempty"`
		Encrypted       bool   `json:"encrypted"                  jsonschema:"this connection to it was encrypted"`
		EncryptionReady bool   `json:"encryption_supported"       jsonschema:"its firmware can encrypt its connection"`
		APIVersion      string `json:"api_version,omitempty"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_info",
		Description: "Ask a device itself what it is: the firmware it really runs and when it was built, its MAC address, model and project. Compare with device_list, which says what the dashboard would build. The device must be reachable from here; pass address when the dashboard reaches it another way.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in addressIn) (*mcp.CallToolResult, out, error) {
		ctx, cancel := context.WithTimeout(ctx, deviceWait)
		defer cancel()

		c, err := r.dialDevice(ctx, in)
		if err != nil {
			return nil, out{}, err
		}
		defer func() { _ = c.Close() }() //nolint:contextcheck // saying goodbye to the device takes no context: it is done after the call's may have ended

		info, err := c.DeviceInfo(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("asking %s what it is: %w", in.Configuration, err)
		}

		return nil, out{
			Name: info.GetName(), FriendlyName: info.GetFriendlyName(), MAC: info.GetMacAddress(), Version: info.GetEsphomeVersion(), Built: info.GetCompilationTime(),
			Model: info.GetModel(), Manufacturer: info.GetManufacturer(), Project: info.GetProjectName(), ProjectVersion: info.GetProjectVersion(),
			Area: cmp.Or(info.GetArea().GetName(), info.GetSuggestedArea()), DeepSleep: info.GetHasDeepSleep(), WebServerPort: info.GetWebserverPort(),
			BluetoothProxy: info.GetBluetoothProxyFeatureFlags() != 0,
			VoiceAssistant: info.GetVoiceAssistantFeatureFlags() != 0,
			Encrypted:      c.Encrypted(), EncryptionReady: info.GetApiEncryptionSupported(), APIVersion: c.APIVersion(),
		}, nil
	})
}

// entityRow is one of a device's entities and its value now, as device_states gives it.
type entityRow struct {
	Name        string         `json:"name"`
	Kind        string         `json:"kind"                   jsonschema:"what it is: sensor, binary_sensor, switch, light and so on"`
	ObjectID    string         `json:"object_id,omitempty"`
	Unit        string         `json:"unit,omitempty"`
	DeviceClass string         `json:"device_class,omitempty"`
	Category    string         `json:"category,omitempty"     jsonschema:"config or diagnostic, for an entity that is not one of the device's main ones"`
	State       any            `json:"state"                  jsonschema:"its value now; null when it has none, as a button"`
	Unknown     bool           `json:"unknown,omitempty"      jsonschema:"the device has no value for it yet"`
	Attributes  map[string]any `json:"attributes,omitempty"   jsonschema:"the rest of its state, as a light's brightness or a cover's position"`
}

func registerDeviceStates(r *registry) {
	type in struct {
		addressIn
		Query string `json:"query,omitempty" jsonschema:"only entities with this in their name or kind, whatever its case"`
	}
	type out struct {
		Entities []entityRow `json:"entities"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_states",
		Description: "Read a device's entities and their values now, from the device itself: each sensor's reading, each switch on or off, each light's brightness. The dashboard only knows whether a device is online; this is what it is doing. The device must be reachable from here; pass address when the dashboard reaches it another way.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		ctx, cancel := context.WithTimeout(ctx, deviceWait)
		defer cancel()

		c, err := r.dialDevice(ctx, in.addressIn)
		if err != nil {
			return nil, out{}, err
		}
		defer func() { _ = c.Close() }() //nolint:contextcheck // saying goodbye to the device takes no context: it is done after the call's may have ended

		entities, err := c.Entities(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("listing the entities of %s: %w", in.Configuration, err)
		}
		states, err := c.States(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("reading the states of %s: %w", in.Configuration, err)
		}

		// a device can send an entity's state more than once; the last is its value now
		byKey := map[uint32]protoreflect.Message{}
		for _, s := range states {
			m := s.ProtoReflect()
			byKey[key(m)] = m
		}

		o := out{Entities: []entityRow{}}
		for _, e := range entities {
			row, ok := entityOf(e)
			if !ok || !has(in.Query, row.Name, row.Kind, row.ObjectID) {
				continue
			}
			if s := byKey[key(e.ProtoReflect())]; s != nil {
				row.State, row.Attributes, row.Unknown = stateOf(s)
			}
			o.Entities = append(o.Entities, row)
		}
		slices.SortFunc(o.Entities, func(a, b entityRow) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
		})

		return nil, o, nil
	})
}

// entityOf is an entity as device_states gives it, from the ListEntities…Response the device describes it with; false for what is not an entity
// with a state, such as the actions a device offers.
func entityOf(e proto.Message) (entityRow, bool) {
	m := e.ProtoReflect()
	kind := strings.TrimSuffix(strings.TrimPrefix(string(m.Descriptor().Name()), "ListEntities"), "Response")
	if kind == "Services" || m.Descriptor().Fields().ByName("key") == nil {
		return entityRow{}, false
	}

	row := entityRow{Kind: snake(kind), Name: text(m, "name"), ObjectID: text(m, "object_id"), Unit: text(m, "unit_of_measurement"), DeviceClass: text(m, "device_class")}
	row.Name = cmp.Or(row.Name, row.ObjectID)
	if category, ok := plain(m, "entity_category").(string); ok && category != "ENTITY_CATEGORY_NONE" {
		row.Category = strings.ToLower(strings.TrimPrefix(category, "ENTITY_CATEGORY_"))
	}

	return row, true
}

// stateOf is an entity's value, the rest of its state, and whether the device has no value for it yet.
func stateOf(m protoreflect.Message) (state any, rest map[string]any, unknown bool) {
	rest = map[string]any{}
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		switch name := string(f.Name()); {
		case name == "key" || name == "device_id":
		case name == "missing_state":
			unknown = m.Get(f).Bool()
		case name == "state":
			state = plain(m, name)
		case m.Has(f):
			if v := plain(m, name); v != nil {
				rest[name] = v
			}
		}
	}
	if unknown {
		state = nil
	}
	if len(rest) == 0 {
		rest = nil
	}

	return state, rest, unknown
}

// key is the key that names an entity, in its description and its state alike.
func key(m protoreflect.Message) uint32 {
	f := m.Descriptor().Fields().ByName("key")
	if f == nil {
		return 0
	}

	return uint32(m.Get(f).Uint()) //nolint:gosec // a key is a fixed32, so it fits
}

// text is a text field of a message by name, "" when it has none of that name.
func text(m protoreflect.Message, name string) string {
	f := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	if f == nil || f.Kind() != protoreflect.StringKind || f.IsList() {
		return ""
	}

	return m.Get(f).String()
}

// plain is a field of a message as a JSON answer holds it: an enum by its name, a number that is not one (a sensor with no reading) as null,
// and nil for what has no plain form.
func plain(m protoreflect.Message, name string) any {
	f := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	if f == nil || f.IsMap() {
		return nil
	}
	if !f.IsList() {
		return scalar(f, m.Get(f))
	}

	l := m.Get(f).List()
	out := make([]any, 0, l.Len())
	for i := range l.Len() {
		out = append(out, scalar(f, l.Get(i)))
	}

	return out
}

// scalar is one value of a field, as plain says.
func scalar(f protoreflect.FieldDescriptor, v protoreflect.Value) any {
	switch f.Kind() {
	case protoreflect.EnumKind:
		if e := f.Enum().Values().ByNumber(v.Enum()); e != nil {
			return string(e.Name())
		}

		return int(v.Enum())
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		n := v.Float()
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil
		}
		if f.Kind() == protoreflect.FloatKind {
			return float32(n)
		}

		return n
	case protoreflect.MessageKind, protoreflect.GroupKind, protoreflect.BytesKind:
		return nil
	default:
		return v.Interface()
	}
}

// snake is a name in CamelCase as snake_case: BinarySensor as binary_sensor.
func snake(name string) string {
	var b strings.Builder
	for i, c := range name {
		if unicode.IsUpper(c) {
			if i > 0 {
				b.WriteByte('_')
			}
			c = unicode.ToLower(c)
		}
		b.WriteRune(c)
	}

	return b.String()
}

// colour matches the terminal colour codes a device's log lines carry, which mean nothing in an answer: the escape itself, or written out as
// text (\033[32m) as the dashboard sends them.
var colour = regexp.MustCompile(`(?:\x1b|\\033|\\x1b|\\e)\[[0-9;]*[A-Za-z]`)

// errEnoughLines ends a log stream that has given as many lines as were asked for.
var errEnoughLines = errors.New("enough lines")

func registerDeviceLogs(r *registry) {
	type in struct {
		Configuration string `json:"configuration"       jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Seconds       int    `json:"seconds,omitempty"   jsonschema:"how long to read for, 10 unless given, 300 at most"`
		Lines         int    `json:"lines,omitempty"     jsonschema:"stop after this many lines, 200 unless given, 5000 at most"`
		Match         string `json:"match,omitempty"     jsonschema:"only lines with this in them, whatever its case"`
		Port          string `json:"port,omitempty"      jsonschema:"read over this serial port, or from this address, instead of the device's own address over the air"`
		NoStates      bool   `json:"no_states,omitempty" jsonschema:"leave out the lines that only report a sensor's new value"`
	}
	type out struct {
		Lines []string `json:"lines"`
		Ended string   `json:"ended" jsonschema:"why reading stopped: time, lines, or stopped when the log ended by itself, as when the device could not be reached"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_logs",
		Description: "Read a device's live log for a while: what it is doing, its errors and warnings, and why it restarted. The dashboard connects to the device, so it works wherever the dashboard can reach it. Reading starts with the device's settings as it reports them. Stops after seconds or lines, whichever comes first.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		seconds := min(cmp.Or(max(in.Seconds, 0), logSeconds), maxLogSeconds)
		limit := min(cmp.Or(max(in.Lines, 0), logLines), maxLogLines)
		reading, cancel := context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
		defer cancel()

		o := out{Lines: []string{}, Ended: "stopped"}
		onEvent := func(e devicebuilderws.Event) error {
			if e.Name != "output" {
				return nil
			}
			var line string
			_ = json.Unmarshal(e.Data, &line)
			line = strings.TrimRight(colour.ReplaceAllString(line, ""), "\r\n")
			if !has(in.Match, line) {
				return nil
			}
			o.Lines = append(o.Lines, line)
			if len(o.Lines) >= limit {
				return errEnoughLines
			}

			return nil
		}
		fields := devicebuilder.DevicesLogsFields{Configuration: in.Configuration, Port: in.Port}
		if in.NoStates {
			fields.NoStates = &in.NoStates
		}
		err := r.conn.Stream(reading, "devices/logs", callParams(fields), onEvent, nil)
		switch {
		case errors.Is(err, errEnoughLines):
			o.Ended = "lines"
		case ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded):
			o.Ended = "time"
		case err != nil:
			return nil, out{}, fmt.Errorf("reading the log of %s: %w", in.Configuration, err)
		}

		return nil, o, nil
	})
}

func registerDeviceTroubleshoot(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
	}
	type out struct {
		Address         string   `json:"address,omitempty"            jsonschema:"the name or address the dashboard looks the device up by"`
		NameFound       bool     `json:"name_found"                   jsonschema:"the address was found by an ordinary name lookup"`
		NameAddresses   []string `json:"name_addresses,omitempty"`
		NameUnsure      bool     `json:"name_unsure,omitempty"        jsonschema:"the name lookup could not say either way"`
		NameFailedEarly bool     `json:"name_failed_before,omitempty" jsonschema:"an earlier name lookup failed and was remembered"`
		LocalAddresses  []string `json:"local_addresses,omitempty"    jsonschema:"what the device announces of itself on the local network (mDNS)"`
		LocalUnsure     bool     `json:"local_unsure,omitempty"`
		LocalListening  bool     `json:"local_listening"              jsonschema:"the dashboard is listening for devices announcing themselves"`
		Pinged          bool     `json:"pinged"`
		PingTarget      string   `json:"ping_target,omitempty"`
		PingFrom        string   `json:"ping_target_from,omitempty"   jsonschema:"where the address pinged came from"`
		PingMs          float64  `json:"ping_ms,omitempty"            jsonschema:"how long the device took to answer a ping; absent when it did not"`
		PingAvailable   *bool    `json:"ping_available,omitempty"     jsonschema:"the dashboard can ping at all"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_troubleshoot",
		Description: "Find out why the dashboard cannot reach a device: whether its name is found, what it announces on the local network, and whether it answers a ping. Use it when device_list shows a device offline or a firmware_install cannot find it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		got, err := r.db.Devices.Troubleshoot(ctx, devicebuilder.DevicesTroubleshootFields{Configuration: in.Configuration})
		if err != nil {
			return nil, out{}, fmt.Errorf("troubleshooting %s: %w", in.Configuration, err)
		}
		t := got.Answer
		if t == nil {
			return nil, out{}, fmt.Errorf("the dashboard said nothing of %s", in.Configuration)
		}

		return nil, out{
			Address: t.Address, NameFound: t.DnsResolved, NameAddresses: t.DnsAddresses, NameUnsure: t.DnsInconclusive, NameFailedEarly: t.DnsHadCachedFailure,
			LocalAddresses: t.MdnsAddresses, LocalUnsure: t.MdnsInconclusive, LocalListening: t.ZeroconfRunning,
			Pinged: t.PingAttempted, PingTarget: t.PingTarget, PingFrom: string(t.PingTargetSource), PingMs: t.PingRttMs, PingAvailable: t.IcmpAvailable,
		}, nil
	})
}

func registerDeviceBacktrace(r *registry) {
	type in struct {
		Configuration string `json:"configuration" jsonschema:"the device's configuration file, as device_list gives it (plug.yaml)"`
		Backtrace     string `json:"backtrace"     jsonschema:"the crash lines from the device's log, as they were printed"`
	}
	type out struct {
		Decoded     []any  `json:"decoded"               jsonschema:"each address in the crash, as the place in the code it points to"`
		StaleBuild  bool   `json:"stale_build,omitempty" jsonschema:"the configuration changed since the firmware was built, so the places may be wrong"`
		Unavailable string `json:"unavailable,omitempty" jsonschema:"why nothing could be decoded, as when the firmware was never built here"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "device_backtrace",
		Description: "Turn the crash lines a device printed when it restarted into the places in the code they point to, using the firmware the dashboard built for it. Read the crash with device_logs.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		if err := checkName(in.Configuration); err != nil {
			return nil, out{}, err
		}

		lines := strings.Split(strings.ReplaceAll(colour.ReplaceAllString(in.Backtrace, ""), "\r", ""), "\n")
		got, err := r.db.Devices.DecodeBacktrace(ctx, devicebuilder.DevicesDecodeBacktraceFields{Configuration: in.Configuration, Lines: lines})
		if err != nil {
			return nil, out{}, fmt.Errorf("decoding the crash of %s: %w", in.Configuration, err)
		}

		o := out{Decoded: []any{}}
		if a := got.Answer; a != nil {
			o.StaleBuild, o.Unavailable = a.StaleBuild, a.UnavailableReason
			if a.Decoded != nil {
				o.Decoded = a.Decoded
			}
		}

		return nil, o, nil
	})
}
