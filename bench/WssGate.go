// Independent Go TLS1.3 client and plaintext WebSocket origin.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

var duplex = bytes.Repeat([]byte{0, 255, 128, 42}, 65536)
var early = []byte{0, 255, 7, 42}

const key = "dGhlIHNhbXBsZSBub25jZQ=="
const accept = "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="

func put(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, e := w.Write(b)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func wsFrame(op byte, payload []byte, masked bool) []byte {
	b := []byte{0x80 | op}
	mask := byte(0)
	if masked {
		mask = 128
	}
	n := len(payload)
	if n < 126 {
		b = append(b, mask|byte(n))
	} else if n < 65536 {
		b = append(b, mask|126, byte(n>>8), byte(n))
	} else {
		b = append(b, mask|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(n))
		b = append(b, size[:]...)
	}
	if masked {
		k := []byte{1, 2, 3, 4}
		b = append(b, k...)
		for i, x := range payload {
			b = append(b, x^k[i%4])
		}
	} else {
		b = append(b, payload...)
	}
	return b
}
func wsRead(r io.Reader, wantMask bool) (byte, []byte, error) {
	var h [2]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return 0, nil, e
	}
	if (h[1]&128 != 0) != wantMask {
		return 0, nil, errors.New("mask")
	}
	n := uint64(h[1] & 127)
	if n == 126 {
		var b [2]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > uint64(len(duplex)) {
		return 0, nil, errors.New("frame cap fixture")
	}
	var key [4]byte
	if wantMask {
		if _, e := io.ReadFull(r, key[:]); e != nil {
			return 0, nil, e
		}
	}
	data := make([]byte, n)
	if _, e := io.ReadFull(r, data); e != nil {
		return 0, nil, e
	}
	if wantMask {
		for i := range data {
			data[i] ^= key[i%4]
		}
	}
	return h[0] & 15, data, nil
}

type origin struct {
	ln       net.Listener
	accepted atomic.Int64
	done     chan error
}

func startOrigin() (*origin, error) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	o := &origin{ln: ln, done: make(chan error, 16)}
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			o.accepted.Add(1)
			go func() { o.done <- o.handle(c) }()
		}
	}()
	return o, nil
}
func (o *origin) handle(c net.Conn) error {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(8 * time.Second))
	r := bufio.NewReader(c)
	req, e := http.ReadRequest(r)
	if e != nil {
		return e
	}
	if req.Host != o.ln.Addr().String() || req.Header.Get("X-Forwarded-Proto") != "https" || req.Header.Get("X-Forwarded-Host") != "localhost" || req.Header.Get("Sec-WebSocket-Extensions") != "" || req.Header.Get("Origin") != "https://example.invalid" || req.Header.Get("Sec-WebSocket-Key") != key {
		return errors.New("origin rewrite/identity")
	}
	checksum := accept
	if req.URL.Path == "/game/badaccept" {
		checksum = "wrong"
	}
	head := "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: " + checksum + "\r\nSec-WebSocket-Protocol: game\r\n\r\n"
	if e = put(c, append([]byte(head), wsFrame(2, early, false)...)); e != nil {
		return e
	}
	if req.URL.Path == "/game/badaccept" {
		return nil
	}
	if req.URL.Path == "/game/trunc" {
		_, e = r.ReadByte()
		if e == nil {
			return errors.New("truncation replay")
		}
		return nil
	}
	if req.URL.Path != "/game/room" && req.URL.Path != "/game/fast" && req.URL.Path != "/game/client-fin" {
		return errors.New("unexpected path")
	}
	op, data, e := wsRead(r, true)
	if e != nil || op != 2 || !bytes.Equal(data, duplex) {
		return fmt.Errorf("origin binary: %v %d", e, len(data))
	}
	if req.URL.Path == "/game/client-fin" {
		if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
			return fmt.Errorf("authenticated client close did not propagate FIN: %v", e)
		}
		if e = put(c, wsFrame(2, duplex, false)); e != nil {
			return e
		}
		return c.(*net.TCPConn).CloseWrite()
	}
	if e = put(c, wsFrame(2, duplex, false)); e != nil {
		return e
	}
	op, data, e = wsRead(r, true)
	if e != nil || op != 8 || !bytes.Equal(data, []byte{3, 232}) {
		return errors.New("origin close frame")
	}
	if e = put(c, wsFrame(8, []byte{3, 232}, false)); e != nil {
		return e
	}
	if e = c.(*net.TCPConn).CloseWrite(); e != nil {
		return e
	}
	if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
		return fmt.Errorf("origin reverse FIN: %v", e)
	}
	return nil
}
func await(o *origin) error {
	select {
	case e := <-o.done:
		return e
	case <-time.After(4 * time.Second):
		return errors.New("origin completion timeout")
	}
}
func pool(path string) (*x509.CertPool, error) {
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	cert, e := x509.ParseCertificate(data)
	if e != nil {
		return nil, e
	}
	p := x509.NewCertPool()
	p.AddCert(cert)
	return p, nil
}
func dial(address string, roots *x509.CertPool, name string) (*tls.Conn, error) {
	d := &net.Dialer{Timeout: 3 * time.Second}
	c, e := tls.DialWithDialer(d, "tcp4", address, &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}})
	if e != nil {
		return nil, e
	}
	_ = c.SetDeadline(time.Now().Add(6 * time.Second))
	if c.ConnectionState().NegotiatedProtocol != "http/1.1" || c.ConnectionState().Version != tls.VersionTLS13 {
		c.Close()
		return nil, errors.New("TLS ALPN/version")
	}
	return c, nil
}
func request(path, origin string) string {
	head := "GET " + path + " HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Protocol: game\r\nSec-WebSocket-Extensions: permessage-deflate\r\nX-Forwarded-Proto: spoof\r\n"
	if origin != "" {
		head += "Origin: " + origin + "\r\n"
	}
	return head + "\r\n"
}
func response(c *tls.Conn, path, origin string, want int) (*bufio.Reader, error) {
	if e := put(c, []byte(request(path, origin))); e != nil {
		return nil, e
	}
	r := bufio.NewReader(c)
	resp, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil || resp.StatusCode != want {
		return nil, fmt.Errorf("status %v %v", resp, e)
	}
	if want == 101 {
		if resp.Header.Get("Sec-WebSocket-Accept") != accept || resp.Header.Get("Sec-WebSocket-Protocol") != "game" || resp.Header.Get("Sec-WebSocket-Extensions") != "" {
			return nil, errors.New("101 contract")
		}
		op, data, e := wsRead(r, false)
		if e != nil || op != 2 || !bytes.Equal(data, early) {
			return nil, errors.New("early exact frame")
		}
	} else {
		if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
			return nil, fmt.Errorf("encrypted error close_notify: %v", e)
		}
	}
	return r, nil
}
func complete(address, path string, roots *x509.CertPool, o *origin) error {
	c, e := dial(address, roots, "localhost")
	if e != nil {
		return e
	}
	defer c.Close()
	r, e := response(c, path, "https://example.invalid", 101)
	if e != nil {
		return e
	}
	if e = put(c, wsFrame(2, duplex, true)); e != nil {
		return e
	}
	op, data, e := wsRead(r, false)
	if e != nil || op != 2 || !bytes.Equal(data, duplex) {
		return fmt.Errorf("client exact frame: %v %d", e, len(data))
	}
	if e = put(c, wsFrame(8, []byte{3, 232}, true)); e != nil {
		return e
	}
	op, data, e = wsRead(r, false)
	if e != nil || op != 8 || !bytes.Equal(data, []byte{3, 232}) {
		return errors.New("client close frame")
	}
	if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
		return fmt.Errorf("TLS authenticated close: %v", e)
	}
	if e = c.CloseWrite(); e != nil {
		return e
	}
	return await(o)
}
func run(binaryPath string) error {
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.ln.Close()
	roots, e := pool("ca.der")
	if e != nil {
		return e
	}
	wrong, e := pool("wrong.der")
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binaryPath, "--listen", "127.0.0.1:0", "--upstream", o.ln.Addr().String(), "--slots", "4", "--tls-cert", "server.der", "--tls-key", "server-key.der", "--allow-origin", "https://example.invalid")
	out, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	lines := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(out).ReadString('\n'); lines <- strings.TrimSpace(line) }()
	var line string
	select {
	case line = <-lines:
	case <-time.After(5 * time.Second):
		return errors.New("ready timeout")
	}
	if !strings.HasPrefix(line, "ready 127.0.0.1:") {
		return fmt.Errorf("startup %s", line)
	}
	address := strings.TrimPrefix(line, "ready ")
	for _, bad := range []struct {
		roots *x509.CertPool
		name  string
	}{{wrong, "localhost"}, {roots, "wrong.invalid"}} {
		c, e := dial(address, bad.roots, bad.name)
		if c != nil {
			c.Close()
		}
		if e == nil {
			return errors.New("untrusted/wrong-name TLS accepted")
		}
	}
	raw, e := net.DialTimeout("tcp4", address, time.Second)
	if e != nil {
		return e
	}
	_ = raw.SetDeadline(time.Now().Add(3 * time.Second))
	_ = put(raw, []byte(request("/game/room", "https://example.invalid")))
	one := make([]byte, 1)
	n, e := raw.Read(one)
	raw.Close()
	if n > 0 && one[0] == 'H' {
		return errors.New("plaintext fallback")
	}
	for _, x := range []string{"", "null", "https://wrong.invalid"} {
		c, e := dial(address, roots, "localhost")
		if e != nil {
			return e
		}
		_, e = response(c, "/game/room", x, 403)
		c.Close()
		if e != nil {
			return e
		}
	}
	if o.accepted.Load() != 0 {
		return errors.New("denials reached origin")
	}
	c, e := dial(address, roots, "localhost")
	if e != nil {
		return e
	}
	_, e = response(c, "/game/badaccept", "https://example.invalid", 502)
	c.Close()
	if e != nil {
		return e
	}
	if e = await(o); e != nil {
		return e
	}
	if e = complete(address, "/game/room", roots, o); e != nil {
		return e
	}
	c, e = dial(address, roots, "localhost")
	if e != nil {
		return e
	}
	r, e := response(c, "/game/client-fin", "https://example.invalid", 101)
	if e != nil {
		c.Close()
		return e
	}
	if e = put(c, wsFrame(2, duplex, true)); e != nil {
		c.Close()
		return e
	}
	if e = c.CloseWrite(); e != nil {
		c.Close()
		return e
	}
	op, data, e := wsRead(r, false)
	if e != nil || op != 2 || !bytes.Equal(data, duplex) {
		c.Close()
		return errors.New("reverse exact binary after authenticated client close")
	}
	if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
		c.Close()
		return fmt.Errorf("server close_notify after reverse bytes: %v", e)
	}
	c.Close()
	if e = await(o); e != nil {
		return e
	}
	slow, e := net.DialTimeout("tcp4", address, time.Second)
	if e != nil {
		return e
	}
	defer slow.Close()
	start := time.Now()
	if e = complete(address, "/game/fast", roots, o); e != nil {
		return e
	}
	elapsed := time.Since(start)
	if elapsed > 1500*time.Millisecond {
		return fmt.Errorf("silent handshake delayed peer %v", elapsed)
	}
	_ = slow.SetDeadline(time.Now().Add(4 * time.Second))
	n, e = slow.Read(one)
	if n != 0 || e == nil {
		return errors.New("silent TLS handshake not expired")
	}
	c, e = dial(address, roots, "localhost")
	if e != nil {
		return e
	}
	_, e = response(c, "/game/trunc", "https://example.invalid", 101)
	if e != nil {
		c.Close()
		return e
	}
	_ = c.NetConn().Close()
	if e = await(o); e != nil {
		return e
	}
	if o.accepted.Load() != 5 {
		return fmt.Errorf("origin admissions %d", o.accepted.Load())
	}
	fmt.Printf("WSS native: TLS1.3/HTTP1.1 trust/name+Origin denials before origin, bad 101 encrypted 502, exact masked 256KiB/early/close frame+authenticated close_notify/reverse FIN x2 and client-first 256KiB reverse, truncation no replay, silent handshake isolation %v\n", elapsed)
	return nil
}
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: WssGate binary")
		os.Exit(2)
	}
	if e := run(os.Args[1]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
