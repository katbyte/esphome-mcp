package devicebuilderws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/katbyte/pandorest/client"
)

// What a connection does when it is told nothing else.
const (
	// DefaultDialWait is how long a dashboard has to take the connection and the sign-in.
	DefaultDialWait = 20 * time.Second
	// DefaultCallWait is how long a call may take when its context sets no deadline.
	DefaultCallWait = 2 * time.Minute
	// DefaultMaxAnswer is the longest answer held: a component catalogue runs to megabytes.
	DefaultMaxAnswer = 64 << 20
)

// ErrLost is a call whose connection went away before it was answered. The next call dials again.
var ErrLost = errors.New("the connection to the ESPHome dashboard went away before the call was answered")

// ErrOnlyReads is a command that changes something, refused unsent by a connection made ReadsOnly.
var ErrOnlyReads = errors.New("this connection only reads, and the command changes something")

// ErrNoSignIn is a dashboard that asks for a password when none was given.
var ErrNoSignIn = errors.New("the dashboard asks for a username and password, and none was given")

// ServerInfo is what the dashboard says of itself as a connection opens.
type ServerInfo struct {
	ServerVersion  string `json:"server_version"`
	ESPHomeVersion string `json:"esphome_version"`
	Port           int    `json:"port"`
	HAAddon        bool   `json:"ha_addon"`
	HAIngress      bool   `json:"ha_ingress"`
	FriendlyName   string `json:"friendly_name"`
	RequiresAuth   bool   `json:"requires_auth"`
	InDocker       bool   `json:"in_docker"`
}

// Conn is a connection to one ESPHome dashboard. It is safe to call from many goroutines at once.
type Conn struct {
	server  string
	address string

	username string
	password string
	headers  func(ctx context.Context) (http.Header, error)

	heard     func(method string, answer json.RawMessage)
	isRead    func(method string) bool
	keepAlive time.Duration

	mu    sync.Mutex
	token string // the session the dashboard gave at sign-in, reused when the connection is dialled again
	link  *link
}

// Option changes how a connection behaves.
type Option func(*Conn)

// Password signs in with a username and password, for a dashboard started with them.
func Password(username, password string) Option {
	return func(c *Conn) { c.username, c.password = username, password }
}

// Headers has every dial send the headers the function answers, asked afresh each time: the cookie of a session through Home Assistant's app proxy,
// which runs out and is made again.
func Headers(headers func(ctx context.Context) (http.Header, error)) Option {
	return func(c *Conn) { c.headers = headers }
}

// WithAnswers has every answer to a call that was not refused handed to heard as the dashboard sent it, before it is read. The live suites use it
// to note what each command answers. It is called from whichever goroutine made the call.
func WithAnswers(heard func(method string, answer json.RawMessage)) Option {
	return func(c *Conn) { c.heard = heard }
}

// ReadsOnly has the connection refuse, unsent, every command isRead does not say changes nothing: workarounds.IsRead is the list's word on each.
// It is a second lock for a caller that means to change nothing, whatever code is written over the connection.
func ReadsOnly(isRead func(method string) bool) Option {
	return func(c *Conn) { c.isRead = isRead }
}

// KeepAlive has the connection ping the dashboard every so often while it is up, and close it when a ping goes unanswered for as long again.
func KeepAlive(every time.Duration) Option {
	return func(c *Conn) { c.keepAlive = every }
}

// New makes a connection to the dashboard at server, an address as a browser takes it (http://esphome.local:6052), or the address of its page
// behind a proxy. Nothing is dialled until the first call.
func New(server string, opts ...Option) (*Conn, error) {
	address, err := socketAddress(server)
	if err != nil {
		return nil, err
	}

	c := &Conn{server: strings.TrimSuffix(strings.TrimSuffix(address, "/ws"), "/"), address: address}
	for _, opt := range opts {
		opt(c)
	}
	if (c.username == "") != (c.password == "") {
		return nil, errors.New("a dashboard is signed into with both a username and a password: give both or neither")
	}

	return c, nil
}

// Address is where the dashboard is asked, as its socket's address without the path: ws://esphome.local:6052.
func (c *Conn) Address() string { return c.server }

// socketAddress is where a dashboard's socket is, from its address as a browser takes it.
func socketAddress(server string) (string, error) {
	if !strings.Contains(server, "://") {
		server = "http://" + server
	}

	u, err := url.Parse(server)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not the address of an ESPHome dashboard: want one like http://esphome.local:6052", server)
	}

	switch u.Scheme {
	case "http", "ws":
		u.Scheme = "ws"
	case "https", "wss":
		u.Scheme = "wss"
	default:
		return "", fmt.Errorf("%q is not the address of an ESPHome dashboard: it is reached over http or https", server)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/ws"
	u.RawQuery, u.Fragment = "", ""

	return u.String(), nil
}

// Connect dials and signs in now, where a call would do it when first made.
func (c *Conn) Connect(ctx context.Context) error {
	_, err := c.connected(ctx)

	return err
}

// Info is what the dashboard said of itself when the connection opened: its release and ESPHome's.
func (c *Conn) Info(ctx context.Context) (ServerInfo, error) {
	l, err := c.connected(ctx)
	if err != nil {
		return ServerInfo{}, err
	}

	return l.info, nil
}

// Close ends the connection. A call made after it dials again.
func (c *Conn) Close() error {
	c.mu.Lock()
	l := c.link
	c.link = nil
	c.mu.Unlock()

	if l == nil {
		return nil
	}

	return l.socket.Close(websocket.StatusNormalClosure, "")
}

// connected is the link calls go over, dialled and signed in if there is none or the last one went away.
func (c *Conn) connected(ctx context.Context) (*link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.link != nil {
		select {
		case <-c.link.done:
		default:
			return c.link, nil
		}
	}

	ctx, cancel := context.WithTimeout(ctx, DefaultDialWait)
	defer cancel()

	l, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	c.link = l

	if c.keepAlive > 0 {
		go l.beat(c.keepAlive) //nolint:gosec,contextcheck // G118: the pings last as long as the connection, not the call that dialled it
	}

	return l, nil
}

// dial opens a websocket, reads what the dashboard says of itself, and signs in when it asks.
func (c *Conn) dial(ctx context.Context) (*link, error) {
	header := http.Header{}
	if c.headers != nil {
		h, err := c.headers(ctx)
		if err != nil {
			return nil, fmt.Errorf("reaching the ESPHome dashboard at %s: %w", c.server, err)
		}
		header = h.Clone()
	}

	socket, resp, err := websocket.Dial(ctx, c.address, &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("reaching the ESPHome dashboard at %s: %w", c.server, err)
	}
	socket.SetReadLimit(DefaultMaxAnswer)

	fail := func(err error) (*link, error) {
		_ = socket.CloseNow()

		return nil, err
	}

	var info ServerInfo
	if err := read(ctx, socket, &info); err != nil {
		return fail(fmt.Errorf("opening the ESPHome dashboard at %s: %w", c.server, err))
	}
	if info.ServerVersion == "" && info.ESPHomeVersion == "" {
		return fail(fmt.Errorf("%s did not say what it is as an ESPHome dashboard does", c.server))
	}

	if info.RequiresAuth {
		if err := c.signIn(ctx, socket); err != nil {
			return fail(err)
		}
	}

	l := &link{socket: socket, info: info, waiting: map[string]*pending{}, done: make(chan struct{})}
	go l.listen() //nolint:gosec,contextcheck // G118: the listener lives as long as the connection, not the call that dialled it

	return l, nil
}

// signIn signs in over a new socket: with the session from the last sign-in where there is one, and with the username and password where there
// is none or the dashboard no longer takes it. The session is kept for the next dial. Neither is ever put in an error.
func (c *Conn) signIn(ctx context.Context, socket *websocket.Conn) error {
	if c.token != "" {
		token, err := login(ctx, socket, map[string]string{"token": c.token})
		if err == nil {
			c.token = token

			return nil
		}
		c.token = ""
	}
	if c.password == "" {
		return fmt.Errorf("%s: %w", c.server, ErrNoSignIn)
	}

	token, err := login(ctx, socket, map[string]string{"username": c.username, "password": c.password})
	if err != nil {
		return fmt.Errorf("signing into the ESPHome dashboard at %s: %w", c.server, err)
	}
	c.token = token

	return nil
}

// login sends auth/login with what it is given and answers the session the dashboard makes. Nothing else is sent until it is answered, so the
// next message read is its answer.
func login(ctx context.Context, socket *websocket.Conn, args map[string]string) (string, error) {
	if err := write(ctx, socket, map[string]any{"command": "auth/login", "message_id": "sign-in", "args": args}); err != nil {
		return "", err
	}

	var got message
	if err := read(ctx, socket, &got); err != nil {
		return "", err
	}
	if got.ErrorCode != "" {
		// the dashboard's words, which never repeat the password
		return "", &client.CallError{Method: "auth/login", Message: got.Details, ErrName: got.ErrorCode, Reason: got.Details}
	}

	var session struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(got.Result, &session); err != nil || session.Token == "" {
		return "", errors.New("the dashboard took the sign-in and gave no session")
	}

	return session.Token, nil
}

// message is anything the dashboard sends on a connection after it says what it is: a call's result, its error, or an event of a stream.
type message struct {
	MessageID string          `json:"message_id"`
	Result    json.RawMessage `json:"result"`
	ErrorCode string          `json:"error_code"`
	Details   string          `json:"details"`
	Event     string          `json:"event"`
	Data      json.RawMessage `json:"data"`
}

// envelope is a frame's routing fields alone: the id and whether it is an error or an event. The big result or event data is taken from the frame by
// name with client.Member, a slice of the frame rather than a copy, so a large answer is read straight from where it arrived.
type envelope struct {
	MessageID string `json:"message_id"`
	ErrorCode string `json:"error_code"`
	Details   string `json:"details"`
	Event     string `json:"event"`
}

// read reads one message.
func read(ctx context.Context, socket *websocket.Conn, into any) error {
	_, data, err := socket.Read(ctx)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, into)
}

// write sends one message.
func write(ctx context.Context, socket *websocket.Conn, m any) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}

	return socket.Write(ctx, websocket.MessageText, data)
}

// link is one websocket, signed in, with the calls and streams waiting on it.
type link struct {
	socket *websocket.Conn
	info   ServerInfo

	mu      sync.Mutex
	next    int
	waiting map[string]*pending
	lost    error
	done    chan struct{}
}

// pending is a call or stream waiting on its message id: its one result or error, and for a stream the events before it.
type pending struct {
	result chan message // gets the result or the error, then nothing more
	events *queue       // nil for a call, which drops any event
}

// listen hands each result to the call waiting for it and each event to its stream, until the connection goes away, and then tells everyone
// still waiting.
func (l *link) listen() {
	for {
		_, data, err := l.socket.Read(context.Background())
		if err != nil {
			l.mu.Lock()
			l.lost = fmt.Errorf("%w: %w", ErrLost, err)
			// marked gone before anyone waiting is told, so that a caller told its call was lost dials again with its very next call
			close(l.done)
			for id, p := range l.waiting {
				close(p.result)
				delete(l.waiting, id)
			}
			l.mu.Unlock()

			return
		}

		var e envelope
		if json.Unmarshal(data, &e) != nil || e.MessageID == "" {
			continue
		}
		m := message{MessageID: e.MessageID, ErrorCode: e.ErrorCode, Details: e.Details, Event: e.Event}
		if e.Event != "" {
			m.Data = client.Member(data, "data")
		} else {
			m.Result = client.Member(data, "result")
		}

		l.mu.Lock()
		p := l.waiting[m.MessageID]
		if p != nil && m.Event == "" {
			delete(l.waiting, m.MessageID)
		}
		l.mu.Unlock()

		switch {
		case p == nil:
		case m.Event != "":
			if p.events != nil {
				p.events.push(Event{Name: m.Event, Data: m.Data})
			}
		default:
			p.result <- m
		}
	}
}

// beat pings the dashboard every so often until the link goes away, and closes the link itself when a ping is not answered in that time.
func (l *link) beat(every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()

	for {
		select {
		case <-l.done:
			return
		case <-tick.C:
		}

		ctx, cancel := context.WithTimeout(context.Background(), every)
		_, err := l.ask(ctx, "ping", map[string]json.RawMessage{}, nil)
		cancel()

		if err != nil {
			_ = l.socket.CloseNow()

			return
		}
	}
}

// Call sends a command and reads its result into what into points at, or leaves the result alone for nil. method is the command as the generated
// client names it, and params is nothing or the one record of the command's fields, which are sent as its args. A command the dashboard refuses is
// a *client.CallError whose ErrName is the code it gave (not_found, invalid_args, precondition_failed); IsCode tells them apart.
func (c *Conn) Call(ctx context.Context, method string, params []any, into any) error {
	args, err := record(method, params)
	if err != nil {
		return err
	}
	if c.isRead != nil && !c.isRead(method) {
		return fmt.Errorf("%s: %w", method, ErrOnlyReads)
	}

	l, err := c.connected(ctx)
	if err != nil {
		return err
	}

	ctx, cancel := withDeadline(ctx)
	defer cancel()

	got, err := l.ask(ctx, method, args, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}

	return c.answer(method, got, into)
}

// answer reads a command's result, or turns its error into a CallError.
func (c *Conn) answer(method string, got message, into any) error {
	if got.ErrorCode != "" {
		return &client.CallError{Method: method, Message: got.Details, ErrName: got.ErrorCode, Reason: got.Details}
	}

	if c.heard != nil && len(got.Result) > 0 {
		c.heard(method, got.Result)
	}
	if into == nil || len(got.Result) == 0 {
		return nil
	}
	// ReadAnswer is json.Unmarshal that counts a long list first, so a big answer's rows are not copied over and over as the slice grows
	if err := client.ReadAnswer(got.Result, into); err != nil {
		return fmt.Errorf("%s: reading the answer: %w", method, err)
	}

	return nil
}

// record is a command's fields as they are sent: by name, as the command's args.
func record(method string, params []any) (map[string]json.RawMessage, error) {
	args := map[string]json.RawMessage{}

	switch len(params) {
	case 0:
	case 1:
		fields, err := json.Marshal(params[0])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", method, err)
		}
		if err := json.Unmarshal(fields, &args); err != nil {
			return nil, fmt.Errorf("%s: a command's fields are one record, sent by name: %w", method, err)
		}
	default:
		return nil, fmt.Errorf("%s: a command takes its fields as one record, and was given %d values", method, len(params))
	}

	return args, nil
}

// withDeadline is the context a command waits under: its own when it sets a deadline, and DefaultCallWait when it sets none.
func withDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}

	return context.WithTimeout(ctx, DefaultCallWait)
}

// send sends one command over the link under the next message id, waiting on that id from before it is sent so no event is missed. It answers
// the id and what will hear its result.
func (l *link) send(ctx context.Context, command string, args map[string]json.RawMessage, events *queue) (string, *pending, error) {
	p := &pending{result: make(chan message, 1), events: events}

	// ids are given and messages sent under one lock, so the dashboard sees them in order
	l.mu.Lock()
	if l.lost != nil {
		l.mu.Unlock()

		return "", nil, l.lost
	}
	l.next++
	id := strconv.Itoa(l.next)
	l.waiting[id] = p
	err := write(ctx, l.socket, map[string]any{"command": command, "message_id": id, "args": args})
	l.mu.Unlock()

	if err != nil {
		l.forget(id)

		return "", nil, err
	}

	return id, p, nil
}

// ask sends one command and waits for its result.
func (l *link) ask(ctx context.Context, command string, args map[string]json.RawMessage, events *queue) (message, error) {
	id, p, err := l.send(ctx, command, args, events)
	if err != nil {
		return message{}, err
	}

	select {
	case <-ctx.Done():
		l.forget(id)

		return message{}, ctx.Err()
	case got, ok := <-p.result:
		if !ok {
			return message{}, l.lost
		}

		return got, nil
	}
}

// forget stops waiting for a message id.
func (l *link) forget(id string) {
	l.mu.Lock()
	delete(l.waiting, id)
	l.mu.Unlock()
}

// IsCode reports whether err is a command the dashboard refused with one of codes: not_found, invalid_args, precondition_failed, unavailable.
func IsCode(err error, codes ...string) bool {
	return client.IsRefusedCall(err, codes...)
}

// IsNotFound reports whether err is the dashboard saying what was named is not there.
func IsNotFound(err error) bool { return IsCode(err, "not_found") }

// IsChanged reports whether err is the dashboard refusing a save because the file changed since it was read.
func IsChanged(err error) bool { return IsCode(err, "precondition_failed") }
