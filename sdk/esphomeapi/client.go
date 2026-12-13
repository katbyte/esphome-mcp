package esphomeapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"google.golang.org/protobuf/proto"
)

// The version of the protocol this client speaks, api.proto's at the pinned release.
const (
	APIVersionMajor = 1
	APIVersionMinor = 19
)

// DefaultPort is the port a device's API listens on unless its config says otherwise.
const DefaultPort = "6053"

// ErrClosed is a connection that was closed, or that the device or the network ended.
var ErrClosed = errors.New("the connection to the device is closed")

// Option sets up a connection.
type Option func(*Client)

// Key is the device's API encryption key, as its config holds it: 32 bytes in base64. A device without encryption is asked without one.
func Key(key string) Option {
	return func(c *Client) { c.key = key }
}

// ClientInfo is how the connection names itself to the device, which its log shows.
func ClientInfo(name string) Option {
	return func(c *Client) { c.clientInfo = name }
}

// Client is one connection to one device. It answers the device's pings itself; one request is made at a time.
type Client struct {
	key, clientInfo string

	conn net.Conn
	f    framer
	wmu  sync.Mutex

	hello *pb.HelloResponse
	// the name and MAC address an encrypted device gives before the handshake
	name, mac string

	// one request at a time, and what hears the messages it is answered with
	op      sync.Mutex
	mu      sync.Mutex
	hearing *queue
	done    chan struct{}
	err     error
}

// Dial connects to the device at address (host, or host:port) and says hello. ctx bounds the connecting, not the connection.
func Dial(ctx context.Context, address string, opts ...Option) (*Client, error) {
	c := &Client{clientInfo: "esphome-mcp", done: make(chan struct{})}
	for _, o := range opts {
		o(c)
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		address = net.JoinHostPort(strings.Trim(address, "[]"), DefaultPort)
	}

	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", address, err)
	}
	if err := c.open(ctx, conn); err != nil {
		_ = conn.Close()

		return nil, fmt.Errorf("connecting to %s: %w", address, err)
	}

	go c.listen()

	return c, nil
}

// open sets the connection up: the handshake when there is a key, then hello, all before ctx ends.
func (c *Client) open(ctx context.Context, conn net.Conn) error {
	c.conn = conn
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	r := bufio.NewReader(conn)
	if c.key == "" {
		c.f = &plain{r: r, w: conn}
	} else {
		e, err := handshake(r, conn, c.key)
		if err != nil {
			return c.cause(ctx, err)
		}
		c.f, c.name, c.mac = e, e.name, e.mac
	}

	if err := c.send(&pb.HelloRequest{ClientInfo: c.clientInfo, ApiVersionMajor: APIVersionMajor, ApiVersionMinor: APIVersionMinor}); err != nil {
		return c.cause(ctx, err)
	}
	for {
		m, err := c.receive()
		if err != nil {
			return c.cause(ctx, err)
		}
		if h, ok := m.(*pb.HelloResponse); ok {
			c.hello = h

			break
		}
	}

	return conn.SetDeadline(time.Time{})
}

// cause is err, or the context's error when the context ending is what cut the connection off.
func (c *Client) cause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// the connection's deadline is only ever the context's, and can pass a moment before the context says so
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return context.DeadlineExceeded
	}
	// a device that encrypts closes a connection that starts unencrypted rather than answering it
	if c.key == "" && (errors.Is(err, net.ErrClosed) || isReset(err)) {
		return fmt.Errorf("%w (it closed the connection)", ErrNeedsKey)
	}

	return err
}

// isReset reports whether the device closed the connection, which reads as the end of it or a reset.
func isReset(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET)
}

// Name is the device's name, as it said hello with.
func (c *Client) Name() string { return c.hello.GetName() }

// MAC is the MAC address an encrypted device gave before the handshake, "" for one that does not encrypt.
func (c *Client) MAC() string { return c.mac }

// ServerInfo is what the device says it runs: its ESPHome version.
func (c *Client) ServerInfo() string { return c.hello.GetServerInfo() }

// APIVersion is the version of the protocol the device speaks, as major.minor.
func (c *Client) APIVersion() string {
	return fmt.Sprintf("%d.%d", c.hello.GetApiVersionMajor(), c.hello.GetApiVersionMinor())
}

// Encrypted reports whether the connection is encrypted.
func (c *Client) Encrypted() bool { return c.key != "" }

// send writes one message.
func (c *Client) send(m proto.Message) error {
	kind, body, err := encode(m)
	if err != nil {
		return err
	}

	c.wmu.Lock()
	defer c.wmu.Unlock()

	return c.f.write(kind, body)
}

// receive reads the next message this client knows, skipping any it does not.
func (c *Client) receive() (proto.Message, error) {
	for {
		kind, body, err := c.f.read()
		if err != nil {
			return nil, err
		}
		m, err := decode(kind, body)
		if err != nil {
			return nil, err
		}
		if m != nil {
			return m, nil
		}
	}
}

// listen reads every message until the connection ends: pings and goodbyes are answered here, and the rest go to the request being made.
func (c *Client) listen() {
	var err error
	defer func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
		_ = c.conn.Close()
	}()

	for {
		var m proto.Message
		if m, err = c.receive(); err != nil {
			return
		}

		switch m.(type) {
		case *pb.PingRequest:
			if err = c.send(&pb.PingResponse{}); err != nil {
				return
			}
		case *pb.DisconnectRequest:
			_ = c.send(&pb.DisconnectResponse{})
			err = errors.New("the device ended the connection")

			return
		default:
			c.mu.Lock()
			if c.hearing != nil {
				c.hearing.push(m)
			}
			c.mu.Unlock()
		}
	}
}

// lost is why the connection ended.
func (c *Client) lost() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.err == nil || errors.Is(c.err, net.ErrClosed) {
		return ErrClosed
	}

	return fmt.Errorf("%w: %w", ErrClosed, c.err)
}

// exchange sends req and hands every message that comes after it to take, in order, until take says it has what it wanted, ctx ends or the
// connection does. A request whose answers never end (states, logs) ends only by take or ctx.
func (c *Client) exchange(ctx context.Context, req proto.Message, take func(proto.Message) (bool, error)) error {
	c.op.Lock()
	defer c.op.Unlock()

	select {
	case <-c.done:
		return c.lost()
	default:
	}

	heard := newQueue()
	c.mu.Lock()
	c.hearing = heard
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.hearing = nil
		c.mu.Unlock()
	}()

	if err := c.send(req); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			// what came before the end is still handed over
			for _, m := range heard.take() {
				if done, err := take(m); done || err != nil {
					return err
				}
			}

			return c.lost()
		case <-heard.ready:
			for _, m := range heard.take() {
				if done, err := take(m); done || err != nil {
					return err
				}
			}
		}
	}
}

// Close says goodbye to the device and closes the connection.
func (c *Client) Close() error {
	select {
	case <-c.done:
		return nil
	default:
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.exchange(ctx, &pb.DisconnectRequest{}, func(m proto.Message) (bool, error) {
		_, ok := m.(*pb.DisconnectResponse)

		return ok, nil
	})

	err := c.conn.Close()
	<-c.done
	if errors.Is(err, net.ErrClosed) {
		return nil
	}

	return err
}

// queue holds what the listener heard for the request being made, which must never make the listener wait.
type queue struct {
	mu    sync.Mutex
	items []proto.Message
	ready chan struct{}
}

func newQueue() *queue {
	return &queue{ready: make(chan struct{}, 1)}
}

func (q *queue) push(m proto.Message) {
	q.mu.Lock()
	q.items = append(q.items, m)
	q.mu.Unlock()

	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *queue) take() []proto.Message {
	q.mu.Lock()
	defer q.mu.Unlock()

	out := q.items
	q.items = nil

	return out
}
