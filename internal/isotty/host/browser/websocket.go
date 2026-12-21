package browser

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Playwright speaks the DevTools protocol over a WebSocket, so the relay
// answers one: the server's side of RFC 6455 for text messages, without
// extensions, which is all the protocol's client asks for.

const (
	wsText  = 0x1
	wsClose = 0x8
	wsPing  = 0x9
	wsPong  = 0xA
)

type socket struct {
	conn net.Conn
	rw   *bufio.ReadWriter
	wmu  sync.Mutex
}

// acceptSocket switches the request to a WebSocket.
func acceptSocket(w http.ResponseWriter, req *http.Request) (*socket, error) {
	key := req.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(req.Header.Get("Upgrade"), "websocket") || key == "" {
		return nil, errors.New("not a WebSocket request")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("the gateway cannot hand over the connection")
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return nil, err
	}
	// The server's header deadline would end the session.
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, err
	}
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	answer := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"
	if _, err := rw.WriteString(answer); err != nil {
		conn.Close()
		return nil, err
	}
	if err := rw.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	return &socket{conn: conn, rw: rw}, nil
}

func (s *socket) Close() error { return s.conn.Close() }

// read returns the next text message, answering pings on the way; io.EOF
// when the client closed.
func (s *socket) read() ([]byte, error) {
	var message []byte
	for {
		var header [2]byte
		if _, err := io.ReadFull(s.rw, header[:]); err != nil {
			return nil, err
		}
		final, opcode := header[0]&0x80 != 0, header[0]&0x0F
		if header[1]&0x80 == 0 {
			return nil, errors.New("a client's frame is masked")
		}
		length := uint64(header[1] & 0x7F)
		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(s.rw, ext[:]); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(s.rw, ext[:]); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}
		var mask [4]byte
		if _, err := io.ReadFull(s.rw, mask[:]); err != nil {
			return nil, err
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(s.rw, payload); err != nil {
			return nil, err
		}
		for i := range payload {
			payload[i] ^= mask[i%4]
		}
		switch opcode {
		case wsClose:
			return nil, io.EOF
		case wsPing:
			if err := s.frame(wsPong, payload); err != nil {
				return nil, err
			}
		case wsPong:
		case wsText, 0:
			message = append(message, payload...)
			if final {
				return message, nil
			}
		default:
			return nil, fmt.Errorf("a frame of a kind the relay does not take (%#x)", opcode)
		}
	}
}

func (s *socket) write(message []byte) error { return s.frame(wsText, message) }

func (s *socket) frame(opcode byte, payload []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	header := []byte{0x80 | opcode}
	switch n := len(payload); {
	case n < 126:
		header = append(header, byte(n))
	case n <= 0xFFFF:
		header = binary.BigEndian.AppendUint16(append(header, 126), uint16(n))
	default:
		header = binary.BigEndian.AppendUint64(append(header, 127), uint64(n))
	}
	if _, err := s.rw.Write(header); err != nil {
		return err
	}
	if _, err := s.rw.Write(payload); err != nil {
		return err
	}
	return s.rw.Flush()
}
