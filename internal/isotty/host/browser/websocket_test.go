package browser

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// testSocket is the client's side of a WebSocket, as Playwright's: it
// masks what it sends.
type testSocket struct {
	conn net.Conn
	r    *bufio.Reader
}

func dialSocket(t *testing.T, url string) (*testSocket, *http.Response) {
	t.Helper()
	address := strings.TrimPrefix(url, "http://")
	host, path, _ := strings.Cut(address, "/")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET /%s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n", path, host)
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &testSocket{conn: conn, r: r}, resp
}

func (s *testSocket) send(opcode byte, payload []byte, final bool) error {
	header := []byte{opcode}
	if final {
		header[0] |= 0x80
	}
	switch n := len(payload); {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n <= 0xFFFF:
		header = binary.BigEndian.AppendUint16(append(header, 0x80|126), uint16(n))
	default:
		header = binary.BigEndian.AppendUint64(append(header, 0x80|127), uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	masked := make([]byte, len(payload))
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	_, err := s.conn.Write(append(append(header, mask[:]...), masked...))
	return err
}

func (s *testSocket) receive() (byte, []byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(s.r, header[:]); err != nil {
		return 0, nil, err
	}
	length := uint64(header[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(s.r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(s.r, ext[:]); err != nil {
			return 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	payload := make([]byte, length)
	_, err := io.ReadFull(s.r, payload)
	return header[0] & 0x0F, payload, err
}

// The relay's WebSocket carries messages of every size both ways, puts a
// message sent in parts together, and answers a ping.
func TestSocketCarriesMessages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sock, err := acceptSocket(w, req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer sock.Close()
		for {
			message, err := sock.read()
			if err != nil {
				return
			}
			if sock.write(message) != nil {
				return
			}
		}
	}))
	defer server.Close()
	client, resp := dialSocket(t, server.URL+"/")
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("the handshake: %d %v", resp.StatusCode, resp.Header)
	}
	for _, size := range []int{0, 5, 125, 126, 65535, 65536, 3 << 20} {
		message := bytes.Repeat([]byte("x"), size)
		if err := client.send(wsText, message, true); err != nil {
			t.Fatal(err)
		}
		opcode, got, err := client.receive()
		if err != nil || opcode != wsText || !bytes.Equal(got, message) {
			t.Fatalf("a message of %d bytes came back as %d bytes, opcode %d, %v", size, len(got), opcode, err)
		}
	}
	client.send(wsText, []byte("in "), false)
	client.send(wsPing, []byte("still there?"), true)
	client.send(0, []byte("parts"), true)
	if opcode, got, err := client.receive(); err != nil || opcode != wsPong || string(got) != "still there?" {
		t.Fatalf("a ping got %d %q, %v", opcode, got, err)
	}
	if opcode, got, err := client.receive(); err != nil || opcode != wsText || string(got) != "in parts" {
		t.Fatalf("a message in parts came back as %d %q, %v", opcode, got, err)
	}

	resp, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a request that asks for no WebSocket: %d", resp.StatusCode)
	}
}
