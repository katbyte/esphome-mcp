// Package esphomeapitest is a stand-in ESPHome device for tests: it speaks the device API, encrypted with a key or not, and answers hello,
// device info, entities and states as a small device would. It frames messages itself rather than with the client's code, so a test checks the
// client against a second reading of the protocol.
package esphomeapitest

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/flynn/noise"
	"github.com/katbyte/esphome-mcp/sdk/esphomeapi/pb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// Name and MAC are what the stand-in says it is.
const (
	Name = "stand-in"
	MAC  = "02:00:00:00:00:99"
)

// Device is a stand-in device listening on Address.
type Device struct {
	Address string
	key     []byte

	mu       sync.Mutex
	received []string
	clients  []string
	conns    []*conn
}

// New starts a stand-in device, encrypted with key (base64, as ESPHome writes one) or not with "", and stops it when the test ends.
func New(tb testing.TB, key string) *Device {
	tb.Helper()

	d := &Device{}
	if key != "" {
		psk, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(psk) != 32 {
			tb.Fatalf("a stand-in key must be 32 bytes in base64")
		}
		d.key = psk
	}

	l, err := (&net.ListenConfig{}).Listen(tb.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	d.Address = l.Addr().String()
	tb.Cleanup(func() {
		_ = l.Close()
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, c := range d.conns {
			_ = c.c.Close()
		}
	})

	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go d.serve(c)
		}
	}()

	return d
}

// Received are the names of the messages the device was sent, in order, across every connection.
func (d *Device) Received() []string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return append([]string(nil), d.received...)
}

// Clients are the names the connections gave themselves when they said hello, in order.
func (d *Device) Clients() []string {
	d.mu.Lock()
	defer d.mu.Unlock()

	return append([]string(nil), d.clients...)
}

// Ping has the device ping every client connected, as a device does when a connection has been quiet.
func (d *Device) Ping() {
	d.each(func(c *conn) { _ = c.send(&pb.PingRequest{}) })
}

// Goodbye has the device end every connection, as one does before it restarts.
func (d *Device) Goodbye() {
	d.each(func(c *conn) { _ = c.send(&pb.DisconnectRequest{}) })
}

func (d *Device) each(f func(*conn)) {
	d.mu.Lock()
	conns := append([]*conn(nil), d.conns...)
	d.mu.Unlock()

	for _, c := range conns {
		f(c)
	}
}

// conn is one client's connection: framed plain or encrypted.
type conn struct {
	c       net.Conn
	r       *bufio.Reader
	mu      sync.Mutex
	out, in *noise.CipherState
}

func (d *Device) serve(nc net.Conn) {
	c := &conn{c: nc, r: bufio.NewReader(nc)}
	defer func() { _ = nc.Close() }()

	if d.key != nil {
		if err := d.handshake(c); err != nil {
			return
		}
	}
	d.mu.Lock()
	d.conns = append(d.conns, c)
	d.mu.Unlock()

	for {
		m, err := c.read(d.key != nil)
		if err != nil {
			return
		}
		d.mu.Lock()
		d.received = append(d.received, string(m.ProtoReflect().Descriptor().Name()))
		d.mu.Unlock()

		if !d.answer(c, m) {
			return
		}
	}
}

// answer answers one message as a small device does, and reports whether the connection goes on.
func (d *Device) answer(c *conn, m proto.Message) bool {
	switch m := m.(type) {
	case *pb.HelloRequest:
		d.mu.Lock()
		d.clients = append(d.clients, m.GetClientInfo())
		d.mu.Unlock()

		_ = c.send(&pb.HelloResponse{ApiVersionMajor: 1, ApiVersionMinor: 19, ServerInfo: "2026.11.3 (stand-in)", Name: Name})
	case *pb.DeviceInfoRequest:
		_ = c.send(&pb.DeviceInfoResponse{Name: Name, MacAddress: MAC, EsphomeVersion: "2026.11.3", FriendlyName: "Stand-in", ApiEncryptionSupported: d.key != nil})
	case *pb.ListEntitiesRequest:
		_ = c.send(&pb.ListEntitiesSensorResponse{ObjectId: "temperature", Key: 1, Name: "Temperature"})
		_ = c.send(&pb.ListEntitiesSwitchResponse{ObjectId: "relay", Key: 2, Name: "Relay"})
		_ = c.send(&pb.ListEntitiesDoneResponse{})
	case *pb.SubscribeStatesRequest:
		_ = c.send(&pb.SensorStateResponse{Key: 1, State: 21.5})
		_ = c.send(&pb.SwitchStateResponse{Key: 2, State: true})
	case *pb.SubscribeLogsRequest:
		for _, line := range []string{"[C][stand-in]: set up", "[I][stand-in]: running"} {
			_ = c.send(&pb.SubscribeLogsResponse{Level: pb.LogLevel_LOG_LEVEL_INFO, Message: []byte(line)})
		}
	case *pb.DisconnectRequest:
		_ = c.send(&pb.DisconnectResponse{})

		return false
	default:
	}

	return true
}

// handshake is the device's side of the Noise handshake: the client's empty hello and its first message, the device's hello with its name and
// MAC address, then the answer, or "Handshake MAC failure" when the client's key is not the device's.
func (d *Device) handshake(c *conn) error {
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite: noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256), Pattern: noise.HandshakeNN,
		Prologue: []byte("NoiseAPIInit\x00\x00"), PresharedKey: d.key,
	})
	if err != nil {
		return err
	}

	if hello, err := c.frame(); err != nil || len(hello) != 0 {
		return errors.New("no empty hello")
	}
	first, err := c.frame()
	if err != nil || len(first) == 0 || first[0] != 0 {
		return errors.New("no handshake")
	}
	if err := c.writeFrame(append([]byte{1}, []byte(Name+"\x00"+MAC+"\x00")...)); err != nil {
		return err
	}

	if _, _, _, err := hs.ReadMessage(nil, first[1:]); err != nil {
		_ = c.writeFrame(append([]byte{1}, "Handshake MAC failure"...))

		return err
	}
	answer, recv, send, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return err
	}
	c.in, c.out = recv, send

	return c.writeFrame(append([]byte{0}, answer...))
}

// frame reads one frame of the encrypted connection.
func (c *conn) frame() ([]byte, error) {
	var head [3]byte
	if _, err := io.ReadFull(c.r, head[:]); err != nil {
		return nil, err
	}
	if head[0] != 1 {
		// a client that does not encrypt is answered by closing, as a device does
		return nil, errors.New("not encrypted")
	}
	body := make([]byte, int(head[1])<<8|int(head[2]))
	_, err := io.ReadFull(c.r, body)

	return body, err
}

func (c *conn) writeFrame(body []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	_, err := c.c.Write(append(append([]byte{1}, be16(len(body))...), body...))

	return err
}

// read reads one message the device knows, plain or encrypted.
func (c *conn) read(encrypted bool) (proto.Message, error) {
	for {
		var kind uint64
		var body []byte
		if encrypted {
			sealed, err := c.frame()
			if err != nil {
				return nil, err
			}
			msg, err := c.in.Decrypt(nil, nil, sealed)
			if err != nil || len(msg) < 4 {
				return nil, errors.New("did not decrypt")
			}
			kind, body = uint64(msg[0])<<8|uint64(msg[1]), msg[4:]
		} else {
			first, err := c.r.ReadByte()
			if err != nil || first != 0 {
				// a client that encrypts is answered in the clear, which it takes as a device that does not
				_, _ = c.c.Write([]byte{0})

				return nil, errors.New("not plain")
			}
			size, err := binary.ReadUvarint(c.r)
			if err != nil {
				return nil, err
			}
			if kind, err = binary.ReadUvarint(c.r); err != nil {
				return nil, err
			}
			body = make([]byte, size)
			if _, err := io.ReadFull(c.r, body); err != nil {
				return nil, err
			}
		}

		if t := byID(kind); t != nil {
			m := t.New().Interface()
			if err := proto.Unmarshal(body, m); err != nil {
				return nil, err
			}

			return m, nil
		}
	}
}

// send writes one message, plain or encrypted as the connection is.
func (c *conn) send(m proto.Message) error {
	id, ok := proto.GetExtension(m.ProtoReflect().Descriptor().Options(), pb.E_Id).(uint32)
	if !ok {
		return errors.New("no id")
	}
	body, err := proto.Marshal(m)
	if err != nil {
		return err
	}

	if c.out != nil {
		sealed, sealErr := c.out.Encrypt(nil, nil, append(append(be16(int(id)), be16(len(body))...), body...))
		if sealErr != nil {
			return sealErr
		}

		return c.writeFrame(sealed)
	}

	frame := binary.AppendUvarint([]byte{0}, uint64(len(body)))
	frame = binary.AppendUvarint(frame, uint64(id))
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.c.Write(append(frame, body...))

	return err
}

// be16 is n as two bytes, high first; the stand-in only sends what fits.
func be16(n int) []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(n)) //nolint:gosec // G115: a frame, a message and its type fit in two bytes
}

// byID is the message type sent as id, or nil.
func byID(id uint64) protoreflect.MessageType {
	all := pb.File_api_proto.Messages()
	for i := range all.Len() {
		desc := all.Get(i)
		if got, ok := proto.GetExtension(desc.Options(), pb.E_Id).(uint32); ok && uint64(got) == id {
			t, err := protoregistry.GlobalTypes.FindMessageByName(desc.FullName())
			if err != nil {
				return nil
			}

			return t
		}
	}

	return nil
}
