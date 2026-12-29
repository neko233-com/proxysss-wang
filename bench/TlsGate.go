// Actual verified origin TLS over loopback using an independent Go TLS peer.
package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type record struct {
	Path, Method, SNI, ALPN, Host string
	Body                          []byte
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
	b, e := io.ReadAll(io.LimitReader(r.Body, 65537))
	if e != nil || len(b) > 65536 || r.TLS == nil {
		http.Error(w, "bad fixture", 400)
		return
	}
	l.Lock()
	l.entries = append(l.entries, record{r.URL.Path, r.Method, r.TLS.ServerName, r.TLS.NegotiatedProtocol, r.Host, b})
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

func launch(binary, upstream, name, ca string) (*child, error) {
	cmd := exec.Command(binary, "--upstream", upstream, "--tls-name", name, "--tls-ca", ca)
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
func request(addr, path, method string, body []byte, want int) ([]byte, error) {
	c, e := net.DialTimeout("tcp4", addr, time.Second)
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
	payload, e := io.ReadAll(io.LimitReader(r.Body, 65537))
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
func run(binary string) error {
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
	server := &http.Server{Handler: http.HandlerFunc(l.handler), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}}
	go server.Serve(tls.NewListener(listener, server.TLSConfig))
	defer server.Close()
	upstream := listener.Addr().String()
	c, e := launch(binary, upstream, "localhost", "ca.der")
	if e != nil {
		return e
	}
	defer c.close()
	data := bytes.Repeat([]byte{0, 255, 65, 13, 10, 128, 17, 9}, 4096)
	reply, e := request(c.addr, "/binary", "POST", data, 200)
	if e != nil || !bytes.Equal(reply, data) {
		return fmt.Errorf("binary TLS echo: %v", e)
	}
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
	for _, r := range got {
		if r.SNI != "localhost" || r.ALPN != "http/1.1" || r.Host != upstream {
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
	fmt.Println("TLS socket gate: TLS1.3/HTTP1.1 verified DNS+IP SAN, SNI, 32768 binary bytes each direction, HEAD bodyless, wrong CA/name no origin application request, partial TLS response 502, reset POST once, recovery")
	return nil
}
func main() {
	if len(os.Args) != 2 {
		panic("usage: tls-gate gateway")
	}
	if e := run(os.Args[1]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
