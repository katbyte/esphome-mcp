package tools

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAskMarksEachChange proves --ask covers every tool that changes or deletes and no tool that only reads, and is refused without
// --enable-write, as nothing would be there to ask about.
func TestAskMarksEachChange(t *testing.T) {
	t.Parallel()

	infos, err := Describe(Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, EnableDelete: true, Ask: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		if reads := info.Kind == "read"; info.Asks == reads {
			t.Errorf("%s is a %s tool, and asks is %v", info.Name, info.Kind, info.Asks)
		}
	}

	if _, err := Describe(Options{Ask: true}); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("--ask without --enable-write = %v", err)
	}
}

// TestAsk proves a change the person says no to is not run, a dry run is not asked about, and a client that cannot ask its user is refused. No
// dashboard is behind the tools: a call that got past the question would fail for want of one, with other words.
func TestAsk(t *testing.T) {
	t.Parallel()

	connect := func(client *mcp.ClientOptions) *mcp.ClientSession {
		srv := mcp.NewServer(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ServerOptions{Capabilities: server.FixedTools()})
		every := Options{Toolsets: []string{mcpregistry.All}, EnableWrite: true, Ask: true}
		if _, err := described(every).Register(srv, every.selection()); err != nil {
			t.Fatal(err)
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, client).Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })

		return cs
	}
	said := func(cs *mcp.ClientSession, args map[string]any) string {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "config_write", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError || len(res.Content) == 0 {
			return ""
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("config_write answered with %T, which is no text", res.Content[0])
		}

		return text.Text
	}

	var asked atomic.Int32
	var question atomic.Pointer[string]
	declining := connect(&mcp.ClientOptions{ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked.Add(1)
		question.Store(&req.Params.Message)

		return &mcp.ElicitResult{Action: "decline"}, nil
	}})

	if msg := said(declining, map[string]any{"configuration": "porch.yaml", "content": "esphome:\n  name: porch\n", "dry_run": true}); asked.Load() != 0 || strings.Contains(msg, "did not say yes") {
		t.Errorf("a dry run was asked about %d times, and answered %q", asked.Load(), msg)
	}
	msg := said(declining, map[string]any{"configuration": "porch.yaml", "content": "esphome:\n  name: porch\n"})
	if q := question.Load(); asked.Load() != 1 || !strings.Contains(msg, "did not say yes") || q == nil || !strings.Contains(*q, "run config_write?") || !strings.Contains(*q, "configuration: porch.yaml") {
		t.Errorf("a change said no to: asked %d times, answered %q", asked.Load(), msg)
	}

	if msg := said(connect(nil), map[string]any{"configuration": "porch.yaml", "content": "esphome:\n  name: porch\n"}); !strings.Contains(msg, "cannot ask its user") {
		t.Errorf("a client that cannot ask was told %q", msg)
	}
}
