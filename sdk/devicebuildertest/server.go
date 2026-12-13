// Package devicebuildertest is a stand-in ESPHome dashboard for unit tests: a websocket that says what it is, signs in when given a password, and
// answers each command with what a test told it to, or streams events for it.
package devicebuildertest

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

// CommandError is a command the stand-in refuses, as the dashboard refuses one: a code such as not_found and its words. It is named for the
// dashboard's own.
type CommandError struct {
	Code    string
	Details string
}

func (r *CommandError) Error() string { return r.Code + ": " + r.Details }

// Handler answers a command from its args. An error that is a *CommandError is sent as the dashboard's error; any other is internal_error.
type Handler func(args map[string]any) (any, error)

// StreamHandler answers a command that streams: it sends events with send until it is done or ctx ends, as devices/stop_stream ends it, and then
// answers its result.
type StreamHandler func(ctx context.Context, args map[string]any, send func(event string, data any)) (any, error)

// Server is a stand-in dashboard.
type Server struct {
	URL string

	// Info is what the stand-in says of itself as a connection opens; RequiresAuth is set from Password.
	Info map[string]any

	mu       sync.Mutex
	username string
	password string
	handlers map[string]Handler
	streams  map[string]StreamHandler
	calls    []Call
	headers  []http.Header
	paths    []string
	sockets  []*websocket.Conn
}

// Call is one command the stand-in was sent.
type Call struct {
	Command string
	Args    map[string]any
}

// New starts a stand-in that answers ping and nothing else until told, and stops it when the test ends.
func New(tb testing.TB) *Server {
	tb.Helper()

	s := &Server{
		Info:     map[string]any{"server_version": "1.28.2", "esphome_version": "2026.11.3", "port": 6052},
		handlers: map[string]Handler{"ping": func(map[string]any) (any, error) { return map[string]bool{"pong": true}, nil }},
		streams:  map[string]StreamHandler{},
	}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	tb.Cleanup(srv.Close)
	s.URL = srv.URL

	return s
}

// Password has the stand-in ask every connection to sign in with these.
func (s *Server) Password(username, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.username, s.password = username, password
}

// Handle answers command with h.
func (s *Server) Handle(command string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.handlers[command] = h
}

// Answer answers command with the same value every time.
func (s *Server) Answer(command string, v any) {
	s.Handle(command, func(map[string]any) (any, error) { return v, nil })
}

// HandleStream answers command with events from h.
func (s *Server) HandleStream(command string, h StreamHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.streams[command] = h
}

// Calls are the commands the stand-in was sent, in order, sign-ins left out.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]Call(nil), s.calls...)
}

// Commands are the names of the commands the stand-in was sent, in order.
func (s *Server) Commands() []string {
	calls := s.Calls()
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Command)
	}

	return out
}

// Headers are the headers each connection was opened with, in order.
func (s *Server) Headers() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]http.Header(nil), s.headers...)
}

// Paths are the paths each connection was opened at, in order.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.paths...)
}

// Drop closes every open connection, as a dashboard that restarts does.
func (s *Server) Drop() {
	s.mu.Lock()
	sockets := s.sockets
	s.sockets = nil
	s.mu.Unlock()

	for _, c := range sockets {
		_ = c.CloseNow()
	}
}

// serve is one connection: what the stand-in is, a sign-in when it asks for one, then commands until the connection closes.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	// the socket is /ws under wherever the dashboard is, which behind Home Assistant's proxy is under the app's page
	if !strings.HasSuffix(r.URL.Path, "/ws") {
		http.NotFound(w, r)

		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(64 << 20)

	s.mu.Lock()
	s.headers = append(s.headers, r.Header.Clone())
	s.paths = append(s.paths, r.URL.Path)
	s.sockets = append(s.sockets, c)
	info := maps.Clone(s.Info)
	info["requires_auth"] = s.password != ""
	s.mu.Unlock()

	conn := &connection{server: s, socket: c, signedIn: s.password == "", streams: map[string]context.CancelFunc{}}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	_ = conn.send(ctx, info)
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}

		var m struct {
			Command   string         `json:"command"`
			MessageID string         `json:"message_id"`
			Args      map[string]any `json:"args"`
		}
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		go conn.handle(ctx, m.Command, m.MessageID, m.Args)
	}
}

// connection is one client of the stand-in.
type connection struct {
	server *Server
	socket *websocket.Conn

	mu       sync.Mutex
	signedIn bool
	streams  map[string]context.CancelFunc
}

func (c *connection) send(ctx context.Context, m any) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	return c.socket.Write(ctx, websocket.MessageText, data)
}

func (c *connection) result(ctx context.Context, id string, v any, err error) {
	if err == nil {
		_ = c.send(ctx, map[string]any{messageID: id, "result": v})

		return
	}

	var r *CommandError
	if !errors.As(err, &r) {
		r = &CommandError{Code: "internal_error", Details: err.Error()}
	}
	_ = c.send(ctx, map[string]any{messageID: id, "error_code": r.Code, "details": r.Details})
}

// handle answers one command.
func (c *connection) handle(ctx context.Context, command, id string, args map[string]any) {
	s := c.server

	if command == "auth/login" || command == "auth" {
		v, err := s.login(args, c)
		c.result(ctx, id, v, err)

		return
	}

	c.mu.Lock()
	signedIn := c.signedIn
	c.mu.Unlock()
	if !signedIn {
		c.result(ctx, id, nil, &CommandError{Code: "not_authenticated", Details: "sign in first"})

		return
	}

	s.mu.Lock()
	s.calls = append(s.calls, Call{Command: command, Args: args})
	h, isCall := s.handlers[command]
	sh, isStream := s.streams[command]
	s.mu.Unlock()

	switch {
	case command == "devices/stop_stream":
		streamID := text(args, "stream_id")
		c.mu.Lock()
		stop, ok := c.streams[streamID]
		c.mu.Unlock()
		if ok {
			stop()
		}
		c.result(ctx, id, map[string]bool{"stopped": ok}, nil)
	case isStream:
		sctx, stop := context.WithCancel(ctx)
		c.mu.Lock()
		c.streams[id] = stop
		c.mu.Unlock()
		v, err := sh(sctx, args, func(event string, data any) {
			_ = c.send(ctx, map[string]any{messageID: id, "event": event, "data": data})
		})
		stop()
		c.result(ctx, id, v, err)
	case isCall:
		v, err := h(args)
		c.result(ctx, id, v, err)
	default:
		c.result(ctx, id, nil, &CommandError{Code: "unknown_command", Details: "Unknown command: " + command})
	}
}

// Token is the session the stand-in gives a sign-in with the password.
const Token = "stand-in-session"

// login signs a connection in with the username and password, or with a session given before.
func (s *Server) login(args map[string]any, c *connection) (any, error) {
	s.mu.Lock()
	username, password := s.username, s.password
	s.mu.Unlock()

	token, u, p := text(args, "token"), text(args, "username"), text(args, "password")
	if token != Token && (u != username || p != password) {
		return nil, &CommandError{Code: "not_authenticated", Details: "Invalid username or password"}
	}

	c.mu.Lock()
	c.signedIn = true
	c.mu.Unlock()

	return map[string]any{"token": Token, "expires_at": 0}, nil
}

// messageID is the field every message after the first carries its command's id in.
const messageID = "message_id"

// text is an arg that is text, or "" for one that is missing or is not.
func text(args map[string]any, key string) string {
	if s, ok := args[key].(string); ok {
		return s
	}

	return ""
}
