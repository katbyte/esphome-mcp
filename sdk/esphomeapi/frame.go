package esphomeapi

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/flynn/noise"
)

// The errors a connection that never got going ends in, for errors.Is. None of them carries the key.
var (
	// ErrNeedsKey is a device that encrypts its connections, asked without a key.
	ErrNeedsKey = errors.New("the device encrypts its connection: it needs its key")
	// ErrNoEncryption is a device that does not encrypt its connections, asked with a key.
	ErrNoEncryption = errors.New("the device does not encrypt its connection: ask it without a key")
	// ErrWrongKey is a device that refused the key it was asked with.
	ErrWrongKey = errors.New("the device refused the key")
	// ErrBadKey is a key that is not 32 bytes written in base64, as ESPHome writes one.
	ErrBadKey = errors.New("the key is not 32 bytes in base64")
)

// framer reads and writes whole messages, each a type and its encoded body.
type framer interface {
	write(kind uint32, body []byte) error
	read() (kind uint32, body []byte, err error)
}

// maxFrame is the most a frame of the encrypted connection holds: its length is two bytes.
const maxFrame = 0xffff

// plain is the unencrypted connection: a zero, the body's length and its type as varints, and the body.
type plain struct {
	r *bufio.Reader
	w io.Writer
}

func (p *plain) write(kind uint32, body []byte) error {
	frame := []byte{0}
	frame = binary.AppendUvarint(frame, uint64(len(body)))
	frame = binary.AppendUvarint(frame, uint64(kind))
	_, err := p.w.Write(append(frame, body...))

	return err
}

func (p *plain) read() (kind uint32, body []byte, err error) {
	first, err := p.r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	if first == 1 {
		return 0, nil, ErrNeedsKey
	}
	if first != 0 {
		return 0, nil, fmt.Errorf("the device sent a frame that starts with %#x, where 0 was expected", first)
	}

	size, err := binary.ReadUvarint(p.r)
	if err != nil {
		return 0, nil, err
	}
	id, err := binary.ReadUvarint(p.r)
	if err != nil {
		return 0, nil, err
	}
	if size > maxMessage || id > maxFrame {
		return 0, nil, fmt.Errorf("the device sent a message of type %d and %d bytes, more than any message is", id, size)
	}

	body = make([]byte, size)
	if _, err := io.ReadFull(p.r, body); err != nil {
		return 0, nil, err
	}

	return uint32(id), body, nil
}

// maxMessage is the most bytes one message of the unencrypted connection is read as, so a broken length cannot ask for gigabytes.
const maxMessage = 1 << 20

// encrypted is the connection encrypted with Noise: every frame is a one, two bytes of length and the frame, and each message is a frame that
// holds two bytes of type, two of length and the body, encrypted.
type encrypted struct {
	r          *bufio.Reader
	w          io.Writer
	send, recv *noise.CipherState
	// the name and MAC address the device gave in its hello, before the handshake
	name, mac string
}

// prologue is what both ends mix into the handshake first: the protocol's name, and the empty hello frame the client opens with.
var prologue = []byte("NoiseAPIInit\x00\x00")

// suite is Noise_NNpsk0_25519_ChaChaPoly_SHA256, the only one ESPHome speaks.
var suite = noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)

// handshake opens the encrypted connection with the device's key, written as ESPHome writes it: 32 bytes in base64.
func handshake(r *bufio.Reader, w io.Writer, key string) (*encrypted, error) {
	psk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil || len(psk) != 32 {
		return nil, ErrBadKey
	}

	hs, err := noise.NewHandshakeState(noise.Config{CipherSuite: suite, Pattern: noise.HandshakeNN, Initiator: true, Prologue: prologue, PresharedKey: psk})
	if err != nil {
		return nil, err
	}
	first, _, _, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return nil, err
	}

	e := &encrypted{r: r, w: w}
	// the empty hello frame, then the handshake's first message behind a zero that says it is one
	hello := append([]byte{1, 0, 0}, frameHeader(len(first)+1)...)
	if _, err := w.Write(append(append(hello, 0), first...)); err != nil {
		return nil, err
	}

	// the device's hello: the protocol it chose, then its name and its MAC address, each ended by a zero
	got, err := e.frame()
	if err != nil {
		return nil, err
	}
	if len(got) == 0 || got[0] != 1 {
		return nil, errors.New("the device chose no encryption this client speaks")
	}
	parts := strings.Split(string(got[1:]), "\x00")
	if len(parts) > 0 {
		e.name = parts[0]
	}
	if len(parts) > 1 {
		e.mac = parts[1]
	}

	// its answer to the handshake: a zero and the message, or anything else and why not
	got, err = e.frame()
	if err != nil {
		return nil, err
	}
	if len(got) == 0 {
		return nil, errors.New("the device answered the handshake with nothing")
	}
	if got[0] != 0 {
		if why := string(got[1:]); why != "Handshake MAC failure" {
			return nil, fmt.Errorf("the device refused the handshake: %s", printable(why))
		}

		return nil, ErrWrongKey
	}
	if _, e.send, e.recv, err = hs.ReadMessage(nil, got[1:]); err != nil {
		return nil, ErrWrongKey
	}

	return e, nil
}

// frameHeader is the start of a frame of the encrypted connection: the one every frame starts with, and the frame's length.
func frameHeader(size int) []byte {
	return append([]byte{1}, be16(size)...)
}

// be16 is n as two bytes, high first. Every caller has checked that n fits: a frame, a message or its type is never more than 0xffff.
func be16[N int | uint32](n N) []byte {
	return binary.BigEndian.AppendUint16(nil, uint16(n))
}

// frame reads one frame of the encrypted connection.
func (e *encrypted) frame() ([]byte, error) {
	// the first byte alone, since a device that does not encrypt may send no more before it closes
	first, err := e.r.ReadByte()
	if err != nil {
		return nil, err
	}
	switch first {
	case 1:
	case 0:
		return nil, ErrNoEncryption
	default:
		return nil, fmt.Errorf("the device sent a frame that starts with %#x, where 1 was expected", first)
	}

	var size [2]byte
	if _, err := io.ReadFull(e.r, size[:]); err != nil {
		return nil, err
	}
	body := make([]byte, int(size[0])<<8|int(size[1]))
	if _, err := io.ReadFull(e.r, body); err != nil {
		return nil, err
	}

	return body, nil
}

func (e *encrypted) write(kind uint32, body []byte) error {
	if len(body) > maxFrame-4-16 {
		return fmt.Errorf("a message of %d bytes is more than one frame holds", len(body))
	}

	if kind > maxFrame {
		return fmt.Errorf("a message of type %d is more than its two bytes hold", kind)
	}
	msg := append(append(be16(kind), be16(len(body))...), body...)
	sealed, err := e.send.Encrypt(nil, nil, msg)
	if err != nil {
		return err
	}
	_, err = e.w.Write(append(frameHeader(len(sealed)), sealed...))

	return err
}

func (e *encrypted) read() (kind uint32, body []byte, err error) {
	sealed, err := e.frame()
	if err != nil {
		return 0, nil, err
	}
	msg, err := e.recv.Decrypt(nil, nil, sealed)
	if err != nil {
		return 0, nil, errors.New("a message from the device did not decrypt")
	}
	if len(msg) < 4 {
		return 0, nil, fmt.Errorf("the device sent a message of %d bytes, shorter than its header", len(msg))
	}

	kind, size := uint32(msg[0])<<8|uint32(msg[1]), int(msg[2])<<8|int(msg[3])
	if size != len(msg)-4 {
		return 0, nil, fmt.Errorf("the device sent a message that says it is %d bytes and is %d", size, len(msg)-4)
	}

	return kind, msg[4:], nil
}

// printable is text a device sent, with what does not print taken out and cut short, for an error.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}

		return r
	}, s)
	if len(s) > 120 {
		s = s[:120] + "…"
	}

	return s
}
