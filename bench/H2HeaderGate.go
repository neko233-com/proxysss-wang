// Header-only early response regression independent Go H2 peers.
package main

import (
	"bufio"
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

func protocols(secure bool) *http.Protocols {
	p := new(http.Protocols)
	if secure {
		p.SetHTTP2(true)
	} else {
		p.SetUnencryptedHTTP2(true)
	}
	return p
}
func run(bin string, secure bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer l.Close()
	var requests, conns, bad atomic.Int32
	s := &http.Server{Protocols: protocols(secure), ConnState: func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.ContentLength != 0 || r.ProtoMajor != 2 {
			bad.Add(1)
		}
		// Deliberately respond without waiting for request-body consumption.
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", "2")
			w.WriteHeader(200)
			return
		}
		if r.URL.Path == "/empty" {
			w.WriteHeader(204)
			return
		}
		fmt.Fprint(w, "ok")
	})}
	defer s.Close()
	go func() {
		if secure {
			s.ServeTLS(l, "/cert/server.pem", "/cert/server.key")
		} else {
			s.Serve(l)
		}
	}()
	args := []string{"127.0.0.1:0", l.Addr().String()}
	if secure {
		args = append(args, "/cert/server.der", "/cert/server-key.der", "/cert/ca.der", "localhost")
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = os.Stderr
	out, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	rd := bufio.NewReader(out)
	line, e := rd.ReadString('\n')
	if e != nil || !strings.HasPrefix(line, "ready 127.0.0.1:") {
		return fmt.Errorf("not ready %q %v", line, e)
	}
	go io.Copy(io.Discard, rd)
	scheme := "http"
	t := &http.Transport{Protocols: protocols(secure), MaxConnsPerHost: 1}
	if secure {
		scheme = "https"
		der, e := os.ReadFile("/cert/ca.der")
		if e != nil {
			return e
		}
		ca, e := x509.ParseCertificate(der)
		if e != nil {
			return e
		}
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		t.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	}
	defer t.CloseIdleConnections()
	c := &http.Client{Transport: t}
	base := scheme + "://" + strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	for i := 0; i < 40; i++ {
		method, path, expect, code := "GET", "/fast", "ok", 200
		if i%3 == 1 {
			method, path, expect = "HEAD", "/head", ""
		} else if i%3 == 2 {
			path, expect, code = "/empty", "", 204
		}
		r, _ := http.NewRequestWithContext(ctx, method, base+path, nil)
		resp, e := c.Do(r)
		if e != nil {
			return fmt.Errorf("header request %d: %w", i, e)
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, 16))
		resp.Body.Close()
		if e != nil || resp.StatusCode != code || string(b) != expect {
			return fmt.Errorf("header %d status=%d body=%q %v", i, resp.StatusCode, b, e)
		}
	}
	if requests.Load() != 40 || conns.Load() != 1 || bad.Load() != 0 {
		return fmt.Errorf("origin count %d connections %d bad %d", requests.Load(), conns.Load(), bad.Load())
	}
	fmt.Printf("H2 exact header-only early responses secure=%v PASS 40/40 GET HEAD 204, one origin connection\n", secure)
	return nil
}
func main() {
	if len(os.Args) != 3 {
		panic("clear secure")
	}
	for i := 1; i <= 2; i++ {
		if e := run(os.Args[i], i == 2); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	}
}
