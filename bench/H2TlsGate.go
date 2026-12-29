// Actual independent TLS1.3 H2 origin and client, fixed-loopback only.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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

const total = 262144

type pattern struct{ at int }

func (p *pattern) Read(b []byte) (int, error) {
	if p.at == total {
		return 0, io.EOF
	}
	n := min(len(b), total-p.at)
	for i := range b[:n] {
		b[i] = byte((p.at + i) % 251)
	}
	p.at += n
	return n, nil
}
func verify(r io.Reader) error {
	var b [16384]byte
	at := 0
	for {
		n, e := r.Read(b[:])
		for i, x := range b[:n] {
			if x != byte((at+i)%251) {
				return fmt.Errorf("bad byte %d", at+i)
			}
		}
		at += n
		if at > total {
			return fmt.Errorf("oversize")
		}
		if e != nil {
			if e == io.EOF && at == total {
				return nil
			}
			return fmt.Errorf("read at %d: %v", at, e)
		}
	}
}
func protocols() *http.Protocols { p := new(http.Protocols); p.SetHTTP2(true); return p }
func run(bin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	origin, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer origin.Close()
	target := origin.Addr().String()
	held := make(chan struct{})
	fast := make(chan struct{})
	reset := make(chan struct{})
	resetDone := make(chan struct{})
	var requests, bad, accepts atomic.Int32
	server := &http.Server{Protocols: protocols(), ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			accepts.Add(1)
		}
	}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host != target || r.ProtoMajor != 2 || r.TLS == nil || r.TLS.NegotiatedProtocol != "h2" || r.TLS.Version != tls.VersionTLS13 {
			bad.Add(1)
			http.Error(w, "bad authority", 400)
			return
		}
		switch r.URL.Path {
		case "/hold":
			close(held)
			select {
			case <-fast:
			case <-r.Context().Done():
				return
			}
			if err := verify(r.Body); err != nil {
				bad.Add(1)
				return
			}
			if r.Trailer.Get("X-Client-Proof") != "done" {
				bad.Add(1)
				return
			}
			w.Header().Set("Trailer", "X-Origin-Proof")
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(200)
			_, e := io.Copy(w, &pattern{})
			if e != nil {
				bad.Add(1)
				return
			}
			w.Header().Set("X-Origin-Proof", "ok")
		case "/fast":
			close(fast)
			fmt.Fprint(w, "fast")
		case "/reset":
			close(reset)
			<-r.Context().Done()
			close(resetDone)
		case "/after":
			fmt.Fprint(w, "after")
		default:
			bad.Add(1)
			http.Error(w, "unexpected", 500)
		}
	})}
	defer server.Close()
	go server.ServeTLS(origin, "/cert/server.pem", "/cert/server.key")
	cmd := exec.CommandContext(ctx, bin, "127.0.0.1:0", target, "/cert/server.der", "/cert/server-key.der", "/cert/ca.der", "localhost")
	cmd.Stderr = os.Stderr
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	reader := bufio.NewReader(stdout)
	line, e := reader.ReadString('\n')
	if e != nil || !strings.HasPrefix(line, "ready 127.0.0.1:") {
		return fmt.Errorf("not ready %q %v", line, e)
	}
	address := strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	go io.Copy(io.Discard, reader)
	var dials atomic.Int32
	dial := net.Dialer{Timeout: time.Second}
	roots, e := rootsForClient()
	if e != nil {
		return e
	}
	tr := &http.Transport{Protocols: protocols(), TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return dial.DialContext(ctx, network, addr)
	}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	req, e := http.NewRequestWithContext(ctx, "POST", "https://"+address+"/hold", &pattern{})
	if e != nil {
		return e
	}
	req.Trailer = http.Header{"X-Client-Proof": []string{"done"}}
	heldResult := make(chan error, 1)
	go func() {
		resp, e := client.Do(req)
		if e != nil {
			heldResult <- e
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 || resp.ProtoMajor != 2 || resp.TLS == nil || resp.TLS.NegotiatedProtocol != "h2" || resp.TLS.Version != tls.VersionTLS13 {
			heldResult <- fmt.Errorf("hold status %d", resp.StatusCode)
			return
		}
		e = verify(resp.Body)
		if e == nil && resp.Trailer.Get("X-Origin-Proof") != "ok" {
			e = fmt.Errorf("bad response trailers %v", resp.Trailer)
		}
		heldResult <- e
	}()
	select {
	case <-held:
	case e := <-heldResult:
		return fmt.Errorf("early hold: %v", e)
	case <-ctx.Done():
		return ctx.Err()
	}
	exact := func(path, value string) error {
		r, _ := http.NewRequestWithContext(ctx, "GET", "https://"+address+path, nil)
		p, e := client.Do(r)
		if e != nil {
			return e
		}
		defer p.Body.Close()
		b, e := io.ReadAll(io.LimitReader(p.Body, 64))
		if e != nil || p.StatusCode != 200 || p.ProtoMajor != 2 || p.TLS == nil || p.TLS.NegotiatedProtocol != "h2" || !bytes.Equal(b, []byte(value)) {
			return fmt.Errorf("%s wrong %d %q %v", path, p.StatusCode, b, e)
		}
		return nil
	}
	if e := exact("/fast", "fast"); e != nil {
		return e
	}
	select {
	case e := <-heldResult:
		if e != nil {
			return e
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	fmt.Printf("after duplex dials=%d accept=%d\n", dials.Load(), accepts.Load())
	// Exact authority rejection must not reach origin.
	wrong, _ := http.NewRequestWithContext(ctx, "GET", "https://"+address+"/bad", nil)
	wrong.Host = "not-configured.invalid"
	if p, e := client.Do(wrong); e != nil {
		return fmt.Errorf("wrong authority response: %v", e)
	} else {
		io.Copy(io.Discard, io.LimitReader(p.Body, 64))
		p.Body.Close()
		if p.StatusCode != 400 {
			return fmt.Errorf("wrong authority accepted: %d", p.StatusCode)
		}
	}
	for _, invalid := range []struct{ method, path, forwarded string }{{"PUT", "/bad", ""}, {"GET", "/bad", "spoofed"}} {
		r, _ := http.NewRequestWithContext(ctx, invalid.method, "https://"+address+invalid.path, nil)
		if invalid.forwarded != "" {
			r.Header.Set("X-Forwarded-Host", invalid.forwarded)
		}
		p, e := client.Do(r)
		if e != nil {
			return fmt.Errorf("bad-policy response: %v", e)
		}
		p.Body.Close()
		if p.StatusCode != 400 {
			return fmt.Errorf("bad-policy status %d", p.StatusCode)
		}
	}
	fmt.Printf("after authority/method/forwarded dials=%d accept=%d\n", dials.Load(), accepts.Load())
	resetCtx, stop := context.WithCancel(ctx)
	r, _ := http.NewRequestWithContext(resetCtx, "GET", "https://"+address+"/reset", nil)
	go func() {
		p, e := client.Do(r)
		if e == nil {
			p.Body.Close()
		}
	}()
	select {
	case <-reset:
	case <-ctx.Done():
		stop()
		return ctx.Err()
	}
	stop()
	select {
	case <-resetDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	fmt.Printf("after reset dials=%d accept=%d\n", dials.Load(), accepts.Load())
	if e := exact("/after", "after"); e != nil {
		return e
	}
	if requests.Load() != 4 || accepts.Load() != 1 || dials.Load() != 1 || bad.Load() != 0 {
		return fmt.Errorf("requests=%d originConn=%d dials=%d invalid=%d", requests.Load(), accepts.Load(), dials.Load(), bad.Load())
	}
	fmt.Println("TLS ALPN H2 fixed gateway PASS: one client and one origin TCP, held upload independent fast stream, exact 256KiB duplex, request/response trailers, invalid authority isolation, cancellation/reset and surviving stream, no replay")
	return nil
}
func rootsForClient() (*x509.CertPool, error) {
	der, e := os.ReadFile("/cert/ca.der")
	if e != nil {
		return nil, e
	}
	cert, e := x509.ParseCertificate(der)
	if e != nil {
		return nil, e
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return roots, nil
}
func negative(bin, ca, name, mode string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer ln.Close()
	tc, e := tls.LoadX509KeyPair("/cert/server.pem", "/cert/server.key")
	if e != nil {
		return e
	}
	var accepts atomic.Int32
	result := make(chan error, 1)
	go func() {
		for {
			raw, e := ln.Accept()
			if e != nil {
				return
			}
			accepts.Add(1)
			if accepts.Load() > 1 {
				raw.Close()
				continue
			}
			func() {
				defer raw.Close()
				raw.SetDeadline(time.Now().Add(3 * time.Second))
				var b [32]byte
				if mode == "plain" {
					n, e := io.ReadFull(raw, b[:5])
					if e != nil || n != 5 || b[0] != 0x16 || b[1] != 3 {
						result <- fmt.Errorf("not TLS client handshake: %v %x", e, b[:n])
						return
					}
					result <- nil
					return
				}
				protos := []string{"h2"}
				if mode == "http1" {
					protos = []string{"http/1.1"}
				}
				if mode == "none" {
					protos = nil
				}
				c := tls.Server(raw, &tls.Config{Certificates: []tls.Certificate{tc}, NextProtos: protos, MinVersion: tls.VersionTLS13})
				if e = c.Handshake(); e == nil {
					n, _ := c.Read(b[:])
					if n > 0 {
						result <- fmt.Errorf("unexpected app bytes %d", n)
						return
					}
				}
				result <- nil
			}()
		}
	}()
	cmd := exec.CommandContext(ctx, bin, "127.0.0.1:0", ln.Addr().String(), "/cert/server.der", "/cert/server-key.der", ca, name)
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	rd := bufio.NewReader(stdout)
	line, e := rd.ReadString('\n')
	if e != nil || !strings.HasPrefix(line, "ready 127.0.0.1:") {
		return fmt.Errorf("negative gateway not ready %q %v", line, e)
	}
	address := strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	go io.Copy(io.Discard, rd)
	roots, e := rootsForClient()
	if e != nil {
		return e
	}
	tr := &http.Transport{Protocols: protocols(), TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}
	req, _ := http.NewRequestWithContext(ctx, "POST", "https://"+address+"/must-not-dispatch", io.NopCloser(strings.NewReader("nonreplayable")))
	if p, e := client.Do(req); e == nil {
		p.Body.Close()
		return fmt.Errorf("unexpected successful response %d", p.StatusCode)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case e = <-result:
		if e != nil {
			return e
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	time.Sleep(30 * time.Millisecond)
	if accepts.Load() != 1 {
		return fmt.Errorf("origin attempts %d", accepts.Load())
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		panic("binary")
	}
	if e := run(os.Args[1]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	for _, c := range []struct{ ca, name, mode string }{{"/cert/untrusted.der", "localhost", "h2"}, {"/cert/ca.der", "wrong.invalid", "h2"}, {"/cert/ca.der", "localhost", "http1"}, {"/cert/ca.der", "localhost", "none"}, {"/cert/ca.der", "localhost", "plain"}} {
		if e := negative(os.Args[1], c.ca, c.name, c.mode); e != nil {
			fmt.Fprintln(os.Stderr, c.mode, e)
			os.Exit(1)
		}
	}
	fmt.Println("TLS H2 gateway negative origins: wrong CA/name/HTTP1 ALPN/no ALPN/plaintext refused; one origin TCP attempt, zero application bytes/no replay")
}
