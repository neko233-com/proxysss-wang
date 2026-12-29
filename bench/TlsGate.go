// Actual verified origin TLS over loopback using an independent Go TLS peer.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type record struct {
	Path, Method, SNI, ALPN, Host, Proto string
	Body                                 []byte
}
type ledger struct {
	sync.Mutex
	entries []record
}

func (l *ledger) snapshot() []record {
	l.Lock()
	defer l.Unlock()
	return append([]record(nil), l.entries...)
}
func (l *ledger) handler(w http.ResponseWriter, r *http.Request) {
	b, e := io.ReadAll(io.LimitReader(r.Body, 1048577))
	if e != nil || len(b) > 1048576 || r.TLS == nil {
		http.Error(w, "bad fixture", 400)
		return
	}
	l.Lock()
	l.entries = append(l.entries, record{r.URL.Path, r.Method, r.TLS.ServerName, r.TLS.NegotiatedProtocol, r.Host, r.Header.Get("X-Forwarded-Proto"), b})
	l.Unlock()
	if r.URL.Path == "/truncate" || r.URL.Path == "/reset" {
		c, buf, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		if r.URL.Path == "/truncate" {
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 8\r\nConnection: close\r\n\r\nxy")
			_ = buf.Flush()
		}
		// Intentionally close TCP without TLS close_notify (fixture only).
		if tc, ok := c.(*tls.Conn); ok {
			_ = tc.NetConn().Close()
		} else {
			_ = c.Close()
		}
		return
	}
	w.Header().Set("Connection", "close")
	if r.Method == "HEAD" {
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(200)
		return
	}
	if r.URL.Path == "/chunk" {
		if r.Trailer.Get("Content-Digest") != "sha-256=:YWJj:" {
			http.Error(w, "bad trailer", 400)
			return
		}
		w.Header().Set("Trailer", "Repr-Digest")
		_, _ = w.Write(b)
		w.(http.Flusher).Flush()
		w.Header().Set("Repr-Digest", "sha-256=:eHl6:")
		return
	}
	if r.Method == "POST" {
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		_, _ = w.Write(b)
		return
	}
	w.Header().Set("Content-Length", "2")
	_, _ = w.Write([]byte("ok"))
}

type child struct {
	cmd  *exec.Cmd
	addr string
}

var eventMode bool
var dualMode bool
var listenerOnly bool
var drainMode bool

func launch(binary, upstream, name, ca string) (*child, error) {
	args := []string{"--upstream", upstream}
	if !listenerOnly {
		args = append(args, "--tls-name", name, "--tls-ca", ca)
	}
	if eventMode {
		args = append(args, "--slots", "4")
		if dualMode {
			args = append(args, "--tls-cert", "server.der", "--tls-key", "server-key.der")
		}
	}
	cmd := exec.Command(binary, args...)
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		return nil, e
	}
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		ready <- strings.TrimSpace(line)
		_, _ = io.Copy(io.Discard, out)
	}()
	select {
	case line := <-ready:
		if !strings.HasPrefix(line, "ready 127.0.0.1:") {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, fmt.Errorf("bad ready output: %q", line)
		}
		return &child{cmd, strings.TrimPrefix(line, "ready ")}, nil
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("gateway startup timeout")
	}
}
func (c *child) close() { _ = c.cmd.Process.Kill(); _ = c.cmd.Wait() }
func clientConfig(name, ca string) (*tls.Config, error) {
	der, e := os.ReadFile(ca)
	if e != nil {
		return nil, e
	}
	cert, e := x509.ParseCertificate(der)
	if e != nil {
		return nil, e
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}, nil
}
func dialGateway(addr string) (net.Conn, error) {
	if !dualMode {
		return net.DialTimeout("tcp4", addr, time.Second)
	}
	config, e := clientConfig("localhost", "ca.der")
	if e != nil {
		return nil, e
	}
	c, e := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp4", addr, config)
	if e != nil {
		return nil, e
	}
	if c.ConnectionState().NegotiatedProtocol != "http/1.1" {
		_ = c.Close()
		return nil, errors.New("ingress ALPN mismatch")
	}
	return c, nil
}
func request(addr, path, method string, body []byte, want int) ([]byte, error) {
	c, e := dialGateway(addr)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	h := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", method, path, len(body))
	if _, e = c.Write(append([]byte(h), body...)); e != nil {
		return nil, e
	}
	reader := bufio.NewReader(c)
	r, e := http.ReadResponse(reader, &http.Request{Method: method})
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	payload, e := io.ReadAll(io.LimitReader(r.Body, 1048577))
	if e != nil || r.StatusCode != want {
		return nil, fmt.Errorf("%s expected %d got %d body=%q error=%v", path, want, r.StatusCode, payload, e)
	}
	if method == "HEAD" {
		if _, e = reader.ReadByte(); !errors.Is(e, io.EOF) {
			return nil, fmt.Errorf("HEAD body or no EOF: %v", e)
		}
	}
	return payload, nil
}
func runListenerOnly(binary string) error {
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer listener.Close()
	upstream := listener.Addr().String()
	count := new(atomic.Int32)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil || r.Host != upstream || r.Header.Get("X-Forwarded-Proto") != "https" {
			http.Error(w, "transport metadata mismatch", 400)
			return
		}
		count.Add(1)
		b, e := io.ReadAll(io.LimitReader(r.Body, 65537))
		if e != nil {
			http.Error(w, "bad body", 400)
			return
		}
		if r.Method == "POST" {
			w.Header().Set("Content-Length", fmt.Sprint(len(b)))
			_, _ = w.Write(b)
			return
		}
		w.Header().Set("Content-Length", "2")
		_, _ = w.Write([]byte("ok"))
	}), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	c, e := launch(binary, upstream, "", "")
	if e != nil {
		return e
	}
	defer c.close()
	sample := []byte{0, 255, 128, 13, 10}
	out, e := request(c.addr, "/ingress", "POST", sample, 200)
	if e != nil || !bytes.Equal(out, sample) {
		return fmt.Errorf("ingress to plain origin: %v", e)
	}
	cfg, e := clientConfig("127.0.0.1", "ca.der")
	if e != nil {
		return e
	}
	ip, e := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp4", c.addr, cfg)
	if e != nil {
		return e
	}
	_ = ip.SetDeadline(time.Now().Add(3 * time.Second))
	_, e = ip.Write([]byte("GET /ip HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"))
	if e != nil {
		return e
	}
	r, e := http.ReadResponse(bufio.NewReader(ip), &http.Request{Method: "GET"})
	if e != nil {
		return e
	}
	body, e := io.ReadAll(r.Body)
	_ = r.Body.Close()
	_ = ip.Close()
	if e != nil || r.StatusCode != 200 || !bytes.Equal(body, []byte("ok")) || count.Load() != 2 {
		return errors.New("IP SAN or ingress-only origin count mismatch")
	}
	for _, args := range [][]string{
		{"--listen", "0.0.0.0:0", "--slots", "4", "--tls-cert", "server.der", "--tls-key", "server-key.der"},
		{"--slots", "9", "--tls-cert", "server.der", "--tls-key", "server-key.der", "--tls-name", "localhost", "--tls-ca", "ca.der"},
		{"--slots", "4", "--tls-cert", "server.der", "--tls-key", "unsafe-key.der"},
		{"--slots", "4", "--tls-cert", "server.der"},
		{"--slots", "4"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cmd := exec.CommandContext(ctx, binary, append([]string{"--upstream", upstream}, args...)...)
		out, e := cmd.CombinedOutput()
		cancel()
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != 2 || strings.Contains(string(out), "ready ") {
			return fmt.Errorf("insecure listener config did not reject: %v %q", e, out)
		}
	}
	fmt.Println("TLS listener-only gate: DNS and IP SAN client verification, plain fixed origin binary payload and trusted HTTPS proto, no public bind, reject dual cap >8, permissive key permissions, missing key/flags")
	return nil
}
func runDrain(binary string) error {
	cert, e := tls.LoadX509KeyPair("server.pem", "server.key")
	if e != nil {
		return e
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer listener.Close()
	activeSeen := make(chan string, 4)
	release := make(chan struct{})
	hangRelease := make(chan struct{})
	var requests atomic.Int32
	peer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		activeSeen <- r.URL.Path
		if r.URL.Path == "/active" {
			<-release
		} else {
			<-hangRelease
			return
		}
		w.Header().Set("Content-Length", "2")
		_, _ = w.Write([]byte("ok"))
	}), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}}
	go peer.Serve(tls.NewListener(listener, peer.TLSConfig))
	defer peer.Close()
	for _, budget := range []string{"1500", "200"} {
		dir, e := os.MkdirTemp("", "proxy-tls-drain-")
		if e != nil {
			return e
		}
		// Copy only disposable, owned fixture files from the read-only mount.
		defer os.RemoveAll(dir)
		for _, name := range []string{"ca.der", "server.der", "server-key.der"} {
			b, e := os.ReadFile(name)
			if e != nil {
				return e
			}
			if e = os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
				return e
			}
		}
		args := []string{"--upstream", listener.Addr().String(), "--slots", "4", "--tls-name", "localhost", "--tls-ca", "ca.der", "--tls-cert", "server.der", "--tls-key", "server-key.der", "--drain-file", "stop.marker", "--drain-ms", budget}
		cmd := exec.Command(binary, args...)
		cmd.Dir = dir
		stdout, e := cmd.StdoutPipe()
		if e != nil {
			return e
		}
		stderr, e := cmd.StderrPipe()
		if e != nil {
			return e
		}
		if e = cmd.Start(); e != nil {
			return e
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		defer cmd.Process.Kill()
		ready := make(chan string, 1)
		go func() {
			r := bufio.NewReader(stdout)
			line, _ := r.ReadString('\n')
			ready <- strings.TrimSpace(line)
			_, _ = io.Copy(io.Discard, r)
		}()
		lines := make(chan string, 16)
		go func() {
			r := bufio.NewScanner(stderr)
			for r.Scan() {
				lines <- r.Text()
			}
		}()
		var addr string
		select {
		case x := <-ready:
			if !strings.HasPrefix(x, "ready 127.0.0.1:") {
				return fmt.Errorf("drain ready: %q", x)
			}
			addr = strings.TrimPrefix(x, "ready ")
		case <-time.After(5 * time.Second):
			return errors.New("drain startup timeout")
		}
		active, e := dialGateway(addr)
		if e != nil {
			return e
		}
		defer active.Close()
		path := "/active"
		if budget == "200" {
			path = "/hang"
		}
		wire := "GET " + path + " HTTP/1.1\r\nHost: localhost\r\n\r\nGET /not-admitted HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"
		if _, e = active.Write([]byte(wire)); e != nil {
			return e
		}
		select {
		case got := <-activeSeen:
			if got != path {
				return fmt.Errorf("unexpected request %s", got)
			}
		case <-time.After(2 * time.Second):
			return errors.New("active origin request not seen")
		}
		var idle, silent net.Conn
		if budget == "1500" {
			idle, e = dialGateway(addr)
			if e != nil {
				return e
			}
			defer idle.Close()
			silent, e = net.DialTimeout("tcp4", addr, time.Second)
			if e != nil {
				return e
			}
			defer silent.Close()
		}
		marker := filepath.Join(dir, "stop.marker")
		if e = os.WriteFile(marker, []byte("operator"), 0600); e != nil {
			return e
		}
		select {
		case x := <-lines:
			if x != "draining" {
				return fmt.Errorf("drain event: %s", x)
			}
		case <-time.After(2 * time.Second):
			return errors.New("drain not observed")
		}
		forbidden, e := net.DialTimeout("tcp4", addr, 300*time.Millisecond)
		if e == nil {
			_ = forbidden.Close()
			return errors.New("listener still accepted after drain")
		}
		_ = active.SetDeadline(time.Now().Add(3 * time.Second))
		if budget == "1500" {
			_ = idle.SetDeadline(time.Now().Add(2 * time.Second))
			one := make([]byte, 1)
			n, e := idle.Read(one)
			if n != 0 || !errors.Is(e, io.EOF) {
				return fmt.Errorf("idle TLS not gracefully closed: %d %v", n, e)
			}
			_ = silent.SetDeadline(time.Now().Add(2 * time.Second))
			n, e = silent.Read(one)
			if n != 0 || !errors.Is(e, io.EOF) {
				return fmt.Errorf("silent TLS not closed: %d %v", n, e)
			}
			close(release)
			r := bufio.NewReader(active)
			resp, e := http.ReadResponse(r, &http.Request{Method: "GET"})
			if e != nil {
				return e
			}
			data, e := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if e != nil || resp.StatusCode != 200 || !resp.Close || !bytes.Equal(data, []byte("ok")) {
				return errors.New("active TLS drain response invalid")
			}
			_, e = r.ReadByte()
			if !errors.Is(e, io.EOF) {
				return fmt.Errorf("active TLS close_notify missing: %v", e)
			}
		} else {
			// Forced cap cancels transport; no plaintext or partial response.
			b, e := io.ReadAll(io.LimitReader(active, 1024))
			if len(b) != 0 {
				return fmt.Errorf("forced TLS drain emitted %d bytes (%v)", len(b), e)
			}
			close(hangRelease)
		}
		want := "drain complete forced=0"
		if budget == "200" {
			want = "drain complete forced=1"
		}
		select {
		case x := <-lines:
			if x != want {
				return fmt.Errorf("drain completion: %s", x)
			}
		case <-time.After(2 * time.Second):
			return errors.New("drain receipt missing")
		}
		select {
		case e := <-done:
			if e != nil {
				return e
			}
		case <-time.After(2 * time.Second):
			return errors.New("drain process did not exit")
		}
		markerBytes, e := os.ReadFile(marker)
		if e != nil || string(markerBytes) != "operator" {
			return errors.New("operator marker changed")
		}
	}
	if requests.Load() != 2 {
		return fmt.Errorf("unexpected admitted origin count %d", requests.Load())
	}
	fmt.Println("dual TLS drain: listener closed, authenticated idle/active close_notify, silent handshake cancelled, no FIFO tail admission, forced deadline cancels stalled peer, two clean exits and operator marker retained")
	return nil
}
func run(binary string) error {
	if listenerOnly {
		return runListenerOnly(binary)
	}
	if drainMode {
		return runDrain(binary)
	}
	cert, e := tls.LoadX509KeyPair("server.pem", "server.key")
	if e != nil {
		return e
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer listener.Close()
	l := new(ledger)
	var holdNext atomic.Bool
	heldHandshake := make(chan struct{}, 1)
	releaseHandshake := make(chan struct{})
	server := &http.Server{Handler: http.HandlerFunc(l.handler), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if holdNext.CompareAndSwap(true, false) {
			heldHandshake <- struct{}{}
			select {
			case <-releaseHandshake:
			case <-time.After(2 * time.Second):
				return nil, errors.New("held handshake timeout")
			}
		}
		return nil, nil
	}}}
	go server.Serve(tls.NewListener(listener, server.TLSConfig))
	defer server.Close()
	upstream := listener.Addr().String()
	c, e := launch(binary, upstream, "localhost", "ca.der")
	if e != nil {
		return e
	}
	defer c.close()
	initialFD := fd(c.cmd.Process.Pid)
	initialLinks := fdLinks(c.cmd.Process.Pid)
	initialRSS := rss(c.cmd.Process.Pid)
	data := bytes.Repeat([]byte{0, 255, 65, 13, 10, 128, 17, 9}, 4096)
	reply, e := request(c.addr, "/binary", "POST", data, 200)
	if e != nil || !bytes.Equal(reply, data) {
		return fmt.Errorf("binary TLS echo: %v", e)
	}
	time.Sleep(100 * time.Millisecond)
	warmFD := fd(c.cmd.Process.Pid)
	warmLinks := fdLinks(c.cmd.Process.Pid)
	if _, e = request(c.addr, "/head", "HEAD", nil, 200); e != nil {
		return e
	}
	if _, e = request(c.addr, "/truncate", "GET", nil, 502); e != nil {
		return e
	}
	if _, e = request(c.addr, "/reset", "POST", []byte("once"), 502); e != nil {
		return e
	}
	if _, e = request(c.addr, "/recover", "GET", nil, 200); e != nil {
		return e
	}
	got := l.snapshot()
	if len(got) != 5 || !bytes.Equal(got[0].Body, data) || got[3].Path != "/reset" || string(got[3].Body) != "once" {
		return fmt.Errorf("origin count/body mismatch: count=%d", len(got))
	}
	proto := "http"
	if dualMode {
		proto = "https"
	}
	for _, r := range got {
		if r.SNI != "localhost" || r.ALPN != "http/1.1" || r.Host != upstream || r.Proto != proto {
			return fmt.Errorf("origin TLS identity/ALPN/Host mismatch: %+v", r)
		}
	}
	for _, bad := range []struct{ name, ca string }{{"wrong.invalid", "ca.der"}, {"localhost", "wrong.der"}} {
		neg, e := launch(binary, upstream, bad.name, bad.ca)
		if e != nil {
			return e
		}
		_, e = request(neg.addr, "/forbidden", "GET", nil, 502)
		neg.close()
		if e != nil {
			return e
		}
	}
	if len(l.snapshot()) != 5 {
		return errors.New("unauthenticated request reached origin")
	}
	ip, e := launch(binary, upstream, "127.0.0.1", "ca.der")
	if e != nil {
		return e
	}
	_, e = request(ip.addr, "/ip", "GET", nil, 200)
	ip.close()
	if e != nil {
		return e
	}
	got = l.snapshot()
	if len(got) != 6 || got[5].Path != "/ip" || got[5].SNI != "" || got[5].ALPN != "http/1.1" {
		return errors.New("IP SAN verification failed")
	}
	if dualMode {
		before := len(l.snapshot())
		for _, bad := range []struct{ name, ca string }{{"wrong.invalid", "ca.der"}, {"localhost", "wrong.der"}} {
			config, e := clientConfig(bad.name, bad.ca)
			if e != nil {
				return e
			}
			invalid, e := tls.DialWithDialer(&net.Dialer{Timeout: 2 * time.Second}, "tcp4", c.addr, config)
			if e == nil {
				_ = invalid.Close()
				return errors.New("client accepted invalid gateway identity")
			}
		}
		raw, e := net.DialTimeout("tcp4", c.addr, time.Second)
		if e != nil {
			return e
		}
		_ = raw.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = raw.Write([]byte("GET /plaintext HTTP/1.1\r\nHost: localhost\r\n\r\n"))
		b, _ := io.ReadAll(io.LimitReader(raw, 1024))
		_ = raw.Close()
		if bytes.Contains(b, []byte("HTTP/1.1")) {
			return errors.New("plaintext fallback exposed")
		}
		if len(l.snapshot()) != before {
			return errors.New("invalid downstream TLS reached origin")
		}
		held, e := net.DialTimeout("tcp4", c.addr, time.Second)
		if e != nil {
			return e
		}
		defer held.Close()
		start := time.Now()
		_, e = request(c.addr, "/downstream-peer", "GET", nil, 200)
		elapsed := time.Since(start)
		if e != nil || elapsed >= 2*time.Second {
			return fmt.Errorf("held downstream handshake blocked peer: %v %v", elapsed, e)
		}
		// Stronger interlock than a tight latency threshold: the independent
		// request completed while the silent TLS peer was still open.
		_ = held.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		probe := make([]byte, 1)
		pn, pe := held.Read(probe)
		if pn != 0 || pe == nil {
			return errors.New("silent peer unexpected bytes")
		}
		if ne, ok := pe.(net.Error); !ok || !ne.Timeout() {
			return fmt.Errorf("silent peer already closed before peer completion: %v", pe)
		}
		_ = held.SetReadDeadline(time.Now().Add(4 * time.Second))
		one := make([]byte, 1)
		n, e := held.Read(one)
		if n != 0 || !errors.Is(e, io.EOF) {
			return fmt.Errorf("silent handshake not reclaimed at deadline: %d %v", n, e)
		}
		// A complete response closing the TLS client connection emits an
		// authenticated close_notify: reading past HTTP frame yields TLS EOF.
		secure, e := dialGateway(c.addr)
		if e != nil {
			return e
		}
		_ = secure.SetDeadline(time.Now().Add(3 * time.Second))
		_, e = secure.Write([]byte("GET /close-notify HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"))
		if e != nil {
			return e
		}
		reader := bufio.NewReader(secure)
		r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
		if e != nil {
			return e
		}
		body, e := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if e != nil || !bytes.Equal(body, []byte("ok")) {
			return errors.New("close_notify frame body")
		}
		_, e = reader.ReadByte()
		_ = secure.Close()
		if !errors.Is(e, io.EOF) {
			return fmt.Errorf("no authenticated downstream close_notify: %v", e)
		}
		fmt.Printf("TLS listener gate: wrong CA/name client rejection, plaintext no HTTP fallback, silent handshake deadline and independent peer %.3f ms, authenticated close_notify\n", float64(elapsed)/float64(time.Millisecond))
	}
	if eventMode {
		large := bytes.Repeat([]byte{0, 255, 128, 17}, 76800)
		payload, e := request(c.addr, "/large", "POST", large, 200)
		if e != nil || !bytes.Equal(payload, large) {
			return fmt.Errorf("streamed TLS 300 KiB: %v", e)
		}
		if e = chunked(c.addr, data); e != nil {
			return e
		}
		holdNext.Store(true)
		slow := make(chan error, 1)
		go func() { _, e := request(c.addr, "/held-handshake", "GET", nil, 200); slow <- e }()
		select {
		case <-heldHandshake:
		case e := <-slow:
			return fmt.Errorf("held handshake request returned before origin signal: %v", e)
		case <-time.After(2 * time.Second):
			return errors.New("held handshake not observed")
		}
		start := time.Now()
		_, e = request(c.addr, "/peer", "GET", nil, 200)
		elapsed := time.Since(start)
		close(releaseHandshake)
		if e != nil || elapsed >= 1500*time.Millisecond {
			return fmt.Errorf("independent peer blocked by held TLS handshake: %v %v", elapsed, e)
		}
		select {
		case e = <-slow:
			if e != nil {
				return e
			}
		case <-time.After(3 * time.Second):
			return errors.New("held handshake did not resume")
		}
		if e = pipeline(c.addr); e != nil {
			return e
		}
		fifo := l.snapshot()
		if len(fifo) < 2 || fifo[len(fifo)-2].Path != "/fifo-one" || fifo[len(fifo)-1].Path != "/fifo-two" {
			return errors.New("TLS FIFO origin order")
		}
		for i := 0; i < 24; i++ {
			if _, e = request(c.addr, "/reuse", "GET", nil, 200); e != nil {
				return fmt.Errorf("TLS session reuse %d: %v", i, e)
			}
		}
		time.Sleep(100 * time.Millisecond)
		finalFD := fd(c.cmd.Process.Pid)
		finalLinks := fdLinks(c.cmd.Process.Pid)
		fmt.Printf("TLS event descriptors initial=%v warm=%v final=%v\n", initialLinks, warmLinks, finalLinks)
		if initialFD < 0 || warmFD < 0 || finalFD < 0 || finalFD > warmFD {
			return fmt.Errorf("TLS event FD grew after warm request: %d -> %d -> %d", initialFD, warmFD, finalFD)
		}
		fmt.Printf("TLS event reuse: 24 sequential additional requests, two FIFO responses, fd %d->%d->%d, rss %s->%s, memory events %q\n", initialFD, warmFD, finalFD, initialRSS, rss(c.cmd.Process.Pid), events())
		fmt.Printf("TLS event gate: streamed %d each direction, chunked %d with digest trailers, peer during held TLS handshake %.3f ms, recovered\n", len(large), len(data), float64(elapsed)/float64(time.Millisecond))
	}
	fmt.Println("TLS socket gate: TLS1.3/HTTP1.1 verified DNS+IP SAN, SNI, 32768 binary bytes each direction, HEAD bodyless, wrong CA/name no origin application request, partial TLS response 502, reset POST once, recovery")
	return nil
}
func fd(pid int) int {
	entries, e := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/fd")
	if e != nil {
		return -1
	}
	return len(entries)
}
func fdLinks(pid int) []string {
	root := "/proc/" + strconv.Itoa(pid) + "/fd"
	entries, e := os.ReadDir(root)
	if e != nil {
		return nil
	}
	out := []string{}
	for _, entry := range entries {
		target, e := os.Readlink(root + "/" + entry.Name())
		if e == nil {
			out = append(out, entry.Name()+":"+target)
		}
	}
	return out
}
func rss(pid int) string {
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "VmRSS:"))
		}
	}
	return "unknown"
}
func events() string {
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.events")
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\n", ";"))
}
func pipeline(addr string) error {
	c, e := dialGateway(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	_, e = c.Write([]byte("GET /fifo-one HTTP/1.1\r\nHost: localhost\r\n\r\nGET /fifo-two HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"))
	if e != nil {
		return e
	}
	reader := bufio.NewReader(c)
	for i := 0; i < 2; i++ {
		r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
		if e != nil {
			return e
		}
		b, e := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if e != nil || r.StatusCode != 200 || !bytes.Equal(b, []byte("ok")) || r.Close != (i == 1) {
			return fmt.Errorf("TLS FIFO response %d: %d %t %q %v", i, r.StatusCode, r.Close, b, e)
		}
	}
	return nil
}
func chunked(addr string, data []byte) error {
	c, e := dialGateway(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	head := fmt.Sprintf("POST /chunk HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nTransfer-Encoding: chunked\r\nTrailer: Content-Digest\r\n\r\n%x;tag=exact\r\n", len(data))
	if _, e = c.Write([]byte(head)); e != nil {
		return e
	}
	if _, e = c.Write(data); e != nil {
		return e
	}
	if _, e = c.Write([]byte("\r\n0\r\nContent-Digest: sha-256=:YWJj:\r\n\r\n")); e != nil {
		return e
	}
	r, e := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: "POST"})
	if e != nil {
		return e
	}
	defer r.Body.Close()
	out, e := io.ReadAll(io.LimitReader(r.Body, 65537))
	if e != nil || r.StatusCode != 200 || !bytes.Equal(out, data) || r.Trailer.Get("Repr-Digest") != "sha-256=:eHl6:" {
		return fmt.Errorf("TLS chunked/trailer: status=%d bytes=%d trailers=%v err=%v", r.StatusCode, len(out), r.Trailer, e)
	}
	return nil
}
func main() {
	if len(os.Args) == 3 && os.Args[2] == "--event" {
		eventMode = true
	}
	if len(os.Args) == 3 && os.Args[2] == "--listener" {
		eventMode = true
		dualMode = true
		listenerOnly = true
	}
	if len(os.Args) == 3 && os.Args[2] == "--drain" {
		eventMode = true
		dualMode = true
		drainMode = true
	}
	if len(os.Args) == 3 && os.Args[2] == "--dual" {
		eventMode = true
		dualMode = true
	}
	if len(os.Args) != 2 && !eventMode {
		panic("usage: tls-gate gateway")
	}
	if e := run(os.Args[1]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
