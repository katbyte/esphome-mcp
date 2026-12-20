package tools

import (
	"context"
	"fmt"

	"github.com/katbyte/esphome-mcp/sdk/devicebuilder"
	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerCatalogTools(r *registry) {
	registerComponentList(r)
	registerComponentGet(r)
	registerBoardList(r)
	registerBoardGet(r)
	registerYamlSearch(r)
	registerDashboardVersion(r)
}

// componentRow is one component a configuration can use, as component_list gives it.
type componentRow struct {
	ID          string   `json:"id"                    jsonschema:"the component, as component_get takes it and a configuration names it (sensor.dht)"`
	Name        string   `json:"name"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description,omitempty"`
	Platforms   []string `json:"platforms,omitempty"   jsonschema:"the chip families it works on; all of them when absent"`
	Needs       []string `json:"needs,omitempty"       jsonschema:"the components it needs beside it"`
	Docs        string   `json:"docs,omitempty"`
}

// categoryRow is one group of components, as component_list gives it.
type categoryRow struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Count int    `json:"count,omitempty"`
}

func registerComponentList(r *registry) {
	type in struct {
		Query    string `json:"query,omitempty"    jsonschema:"only components with this in their name or description"`
		Category string `json:"category,omitempty" jsonschema:"only this group, as categories gives it"`
		Platform string `json:"platform,omitempty" jsonschema:"only components that work on this chip family, as esp32 or esp8266"`
		Board    string `json:"board,omitempty"    jsonschema:"only components that work on this board, as board_list gives it"`
		Provides string `json:"provides,omitempty" jsonschema:"only components that provide this, as i2c or uart"`
		mcpregistry.PageIn
	}
	type out struct {
		Components []componentRow `json:"components"`
		Categories []categoryRow  `json:"categories,omitempty" jsonschema:"the groups components come in, for category"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "component_list",
		Description: "Search the components a configuration can use: sensors, displays, buses and the rest ESPHome supports, as the dashboard's catalog has them. component_get gives one's options.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		limit, offset := in.Args()
		fields := devicebuilder.ComponentsGetComponentsFields{Query: in.Query, Platform: in.Platform, BoardId: in.Board, Provides: in.Provides, Limit: limit, Offset: offset}
		if in.Category != "" {
			fields.Category = in.Category
		}
		got, err := r.db.Components.GetComponents(ctx, fields)
		if err != nil {
			return nil, out{}, fmt.Errorf("searching the components: %w", err)
		}

		o := out{Components: []componentRow{}}
		if a := got.Answer; a != nil {
			for i := range a.Components {
				c := &a.Components[i]
				o.Components = append(o.Components, componentRow{ID: c.Id, Name: c.Name, Category: c.Category, Description: c.Description, Platforms: c.SupportedPlatforms, Needs: c.Dependencies, Docs: c.DocsUrl})
			}
			for _, c := range a.Categories {
				row := categoryRow{ID: field(c, "id"), Name: field(c, "name")}
				if n, ok := c["count"].(float64); ok {
					row.Count = int(n)
				}
				o.Categories = append(o.Categories, row)
			}
			o.PageOut = mcpregistry.Paged(offset, len(o.Components), a.Total)
		}

		return nil, o, nil
	})
}

// optionRow is one setting a component takes, as component_get gives it.
type optionRow struct {
	Key         string           `json:"key"`
	Type        string           `json:"type,omitempty"`
	Required    bool             `json:"required,omitempty"`
	Default     any              `json:"default,omitempty"`
	Description string           `json:"description,omitempty"`
	Choices     []string         `json:"choices,omitempty"     jsonschema:"the values it takes, when it takes only some"`
	Range       []float64        `json:"range,omitempty"       jsonschema:"the least and most it takes"`
	Units       []string         `json:"units,omitempty"`
	Templatable bool             `json:"templatable,omitempty" jsonschema:"it can be worked out on the device with a lambda"`
	Advanced    bool             `json:"advanced,omitempty"`
	Platforms   []string         `json:"platforms,omitempty"   jsonschema:"the chip families it applies to; all of them when absent"`
	Nested      []map[string]any `json:"nested,omitempty"      jsonschema:"the settings inside it, for one that holds more"`
}

// componentDoc is one component and the settings it takes, as component_get gives it.
type componentDoc struct {
	componentRow
	Provides  []string    `json:"provides,omitempty"`
	MultiConf bool        `json:"many,omitempty"     jsonschema:"a configuration can have more than one of it"`
	Options   []optionRow `json:"options"`
	OneOf     [][]string  `json:"one_of,omitempty"   jsonschema:"groups of settings of which at least one, or exactly one, must be given"`
}

func registerComponentGet(r *registry) {
	type in struct {
		Components []string `json:"components"         jsonschema:"the components, as component_list gives them (sensor.dht)"`
		Board      string   `json:"board,omitempty"    jsonschema:"answer for this board, as board_list gives it: its pins and defaults"`
		Platform   string   `json:"platform,omitempty" jsonschema:"answer for this chip family"`
	}
	type out struct {
		Components []componentDoc `json:"components"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "component_get",
		Description: "Show what components take: each setting, its type and default, whether it is required, and the values it allows. Write a configuration from this, then check it with config_validate.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Components.GetComponentBodies(ctx, devicebuilder.ComponentsGetComponentBodiesFields{ComponentIds: in.Components, BoardId: in.Board, Platform: in.Platform})
		if err != nil {
			return nil, out{}, fmt.Errorf("reading the components: %w", err)
		}

		o := out{Components: []componentDoc{}}
		for _, id := range in.Components {
			c, ok := got.Answer[id]
			if !ok {
				continue
			}
			doc := componentDoc{
				ID: c.Id, Name: c.Name, Category: c.Category, Description: c.Description, Platforms: c.SupportedPlatforms, Needs: c.Dependencies, Docs: c.DocsUrl,
				Provides: c.Provides, MultiConf: c.MultiConf, Options: []optionRow{},
			}
			for _, g := range c.RequiredGroups {
				doc.OneOf = append(doc.OneOf, g.Keys)
			}
			for i := range c.ConfigEntries {
				e := &c.ConfigEntries[i]
				if e.Hidden {
					continue
				}
				opt := optionRow{Key: e.Key, Type: string(e.Type), Required: e.Required, Default: e.DefaultValue, Description: e.Description, Range: e.Range, Units: e.UnitOptions, Templatable: e.Templatable, Advanced: e.Advanced, Platforms: e.SupportedPlatforms, Nested: e.ConfigEntries}
				for _, v := range e.Options {
					opt.Choices = append(opt.Choices, v.Value)
				}
				doc.Options = append(doc.Options, opt)
			}
			o.Components = append(o.Components, doc)
		}

		return nil, o, nil
	})
}

// boardRow is one board a configuration can build for, as board_list gives it.
type boardRow struct {
	ID           string   `json:"id"                     jsonschema:"the board, as board_get and component_list take it"`
	Name         string   `json:"name"`
	Manufacturer string   `json:"manufacturer,omitempty"`
	Platform     string   `json:"platform,omitempty"     jsonschema:"the chip family, as esp32 or esp8266"`
	Variant      string   `json:"variant,omitempty"      jsonschema:"the chip within the family, as esp32c3"`
	Board        string   `json:"board,omitempty"        jsonschema:"what a configuration's board setting is for it"`
	Description  string   `json:"description,omitempty"`
	Tags         []string `json:"tags,omitempty"`
}

// boardOf is a board's row from what the catalog says of it.
func boardOf(id, name, manufacturer, description string, tags []string, e *devicebuilder.BoardEsphomeConfig) boardRow {
	row := boardRow{ID: id, Name: name, Manufacturer: manufacturer, Description: description, Tags: tags}
	if e != nil {
		row.Platform, row.Variant, row.Board = string(e.Platform), e.Variant, e.Board
	}

	return row
}

func registerBoardList(r *registry) {
	type in struct {
		Query    string `json:"query,omitempty"    jsonschema:"only boards with this in their name, maker or description"`
		Platform string `json:"platform,omitempty" jsonschema:"only this chip family, as esp32 or esp8266"`
		Variant  string `json:"variant,omitempty"  jsonschema:"only this chip within the family, as esp32c3"`
		Tag      string `json:"tag,omitempty"`
		mcpregistry.PageIn
	}
	type out struct {
		Boards []boardRow `json:"boards"`
		mcpregistry.PageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "board_list",
		Description: "Search the boards a configuration can build for, as the dashboard's catalog has them. board_get gives one's pins and hardware.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		limit, offset := in.Args()
		got, err := r.db.Boards.GetBoards(ctx, devicebuilder.BoardsGetBoardsFields{Query: in.Query, Platform: in.Platform, Variant: in.Variant, Tag: in.Tag, Limit: limit, Offset: offset})
		if err != nil {
			return nil, out{}, fmt.Errorf("searching the boards: %w", err)
		}

		o := out{Boards: []boardRow{}}
		if a := got.Answer; a != nil {
			for i := range a.Boards {
				b := &a.Boards[i]
				o.Boards = append(o.Boards, boardOf(b.Id, b.Name, b.Manufacturer, b.Description, b.Tags, b.Esphome))
			}
			o.PageOut = mcpregistry.Paged(offset, len(o.Boards), a.Total)
		}

		return nil, o, nil
	})
}

// pinRow is one of a board's pins, as board_get gives it.
type pinRow struct {
	GPIO     int      `json:"gpio"`
	Label    string   `json:"label,omitempty"    jsonschema:"what the board has printed by it"`
	Aliases  []string `json:"aliases,omitempty"`
	Features []string `json:"features,omitempty" jsonschema:"what it can do, as adc, touch or pwm"`
	Notes    string   `json:"notes,omitempty"    jsonschema:"what to know before using it, as a pin the chip needs to start"`
	Free     *bool    `json:"free,omitempty"     jsonschema:"it is free to use; false for one the board uses itself"`
	UsedBy   string   `json:"used_by,omitempty"`
}

func registerBoardGet(r *registry) {
	type in struct {
		Board string `json:"board" jsonschema:"the board, as board_list gives it"`
	}
	type out struct {
		boardRow
		Framework    string   `json:"framework,omitempty"`
		CPU          string   `json:"cpu,omitempty"`
		Flash        string   `json:"flash,omitempty"`
		RAM          int      `json:"ram,omitempty"`
		Connectivity []string `json:"connectivity,omitempty"`
		NeedsWiFi    bool     `json:"needs_wifi,omitempty"`
		Docs         string   `json:"docs,omitempty"`
		Product      string   `json:"product,omitempty"`
		Package      string   `json:"package,omitempty"            jsonschema:"the maker's own configuration a device of this board can start from"`
		DefaultParts []string `json:"default_components,omitempty" jsonschema:"the components a configuration for it has from the start"`
		Pins         []pinRow `json:"pins"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "board_get",
		Description: "Show a board: its chip, memory and connections, and each pin with what it can do and whether the board already uses it. Use it to pick pins when writing a configuration.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Boards.GetBoard(ctx, devicebuilder.BoardsGetBoardFields{BoardId: in.Board})
		if err != nil {
			return nil, out{}, fmt.Errorf("reading the board %s: %w", in.Board, err)
		}
		b := got.Answer
		if b == nil || b.Id == "" {
			return nil, out{}, fmt.Errorf("there is no board %s: board_list shows the ones there are", in.Board)
		}

		o := out{boardRow: boardOf(b.Id, b.Name, b.Manufacturer, b.Description, b.Tags, b.Esphome), NeedsWiFi: b.RequiresWifi, Docs: b.DocsUrl, Product: b.ProductUrl, Package: b.PackageImportUrl, Pins: []pinRow{}}
		if b.Esphome != nil {
			o.Framework = b.Esphome.Framework
		}
		if h := b.Hardware; h != nil {
			o.CPU, o.Flash, o.RAM, o.Connectivity = h.CpuFrequency, h.FlashSize, h.RamSize, h.Connectivity
		}
		for _, c := range b.DefaultComponents {
			o.DefaultParts = append(o.DefaultParts, c.Id)
		}
		for i := range b.Pins {
			p := &b.Pins[i]
			o.Pins = append(o.Pins, pinRow{GPIO: p.Gpio, Label: p.Label, Aliases: p.Aliases, Features: p.Features, Notes: p.Notes, Free: p.Available, UsedBy: p.OccupiedBy})
		}

		return nil, o, nil
	})
}

// matchRow is one line a search found, as yaml_search gives it.
type matchRow struct {
	Line   int      `json:"line"`
	Text   string   `json:"text"`
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

// searchRow is one configuration a search found something in, as yaml_search gives it.
type searchRow struct {
	Configuration string     `json:"configuration"`
	FriendlyName  string     `json:"friendly_name,omitempty"`
	Total         int        `json:"total"                   jsonschema:"how many lines matched, of which matches may be only the first"`
	Matches       []matchRow `json:"matches"`
}

func registerYamlSearch(r *registry) {
	type in struct {
		Query         string `json:"query"                    jsonschema:"the text to find"`
		CaseSensitive bool   `json:"case_sensitive,omitempty"`
		Context       int    `json:"context,omitempty"        jsonschema:"lines to show before and after each match"`
		Max           int    `json:"max,omitempty"            jsonschema:"the most matches to answer"`
	}
	type out struct {
		Results []searchRow `json:"results"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "yaml_search",
		Description: "Find text across every device's configuration: which devices use a component, a pin or a setting, with the lines it is on. secrets.yaml is never searched, and a password or key written in place is hidden.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in in) (*mcp.CallToolResult, out, error) {
		fields := devicebuilder.YamlSearchFields{Query: in.Query, ContextLines: in.Context, MaxResults: in.Max}
		if in.CaseSensitive {
			fields.CaseSensitive = &in.CaseSensitive
		}
		got, err := r.db.Yaml.Search(ctx, fields)
		if err != nil {
			return nil, out{}, fmt.Errorf("searching the configurations: %w", err)
		}

		o := out{Results: []searchRow{}}
		for i := range got.Answer {
			res := &got.Answer[i]
			if isPrivate(res.Configuration) {
				continue
			}
			row := searchRow{Configuration: res.Configuration, FriendlyName: res.FriendlyName, Total: res.TotalMatches, Matches: []matchRow{}}
			for _, m := range res.Matches {
				row.Matches = append(row.Matches, matchRow{Line: m.LineNumber, Text: hideValues(m.LineText)[0], Before: hideValues(m.Before...), After: hideValues(m.After...)})
			}
			o.Results = append(o.Results, row)
		}

		return nil, o, nil
	})
}

func registerDashboardVersion(r *registry) {
	type out struct {
		ESPHome   string `json:"esphome_version"   jsonschema:"the ESPHome version the dashboard builds firmware with"`
		Dashboard string `json:"dashboard_version" jsonschema:"the Device Builder dashboard's own version"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "dashboard_version",
		Description: "Say which ESPHome version the dashboard builds firmware with, and its own version. A device whose firmware is older is one firmware_install would update.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, out, error) {
		got, err := r.db.Config.Version(ctx)
		if err != nil {
			return nil, out{}, fmt.Errorf("asking the dashboard's version: %w", err)
		}

		var o out
		if a := got.Answer; a != nil {
			o.ESPHome, o.Dashboard = a.EsphomeVersion, a.ServerVersion
		}

		return nil, o, nil
	})
}
