// Independent Go H2 peers, actual lazy upstream admission with synthetic loopback keys.
package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

func certificates(dir string) error {
	if e := os.Mkdir(dir, 0700); e != nil {
		return e
	}
	now := time.Now()
	cert := func(serial int64, name string, ca bool) *x509.Certificate {
		c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, IsCA: ca}
		if ca {
			c.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
		} else {
			c.KeyUsage = x509.KeyUsageDigitalSignature
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			c.DNSNames = []string{"localhost"}
			c.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
		}
		return c
	}
	key := func() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }
	caKey, e := key()
	if e != nil {
		return e
	}
	ca := cert(1, "Disposable H2 CA", true)
	caDer, e := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if e != nil {
		return e
	}
	badKey, e := key()
	if e != nil {
		return e
	}
	bad := cert(2, "Disposable Untrusted H2 CA", true)
	badDer, e := x509.CreateCertificate(rand.Reader, bad, bad, &badKey.PublicKey, badKey)
	if e != nil {
		return e
	}
	serverKey, e := key()
	if e != nil {
		return e
	}
	serverDer, e := x509.CreateCertificate(rand.Reader, cert(3, "localhost", false), ca, &serverKey.PublicKey, caKey)
	if e != nil {
		return e
	}
	pkcs8, e := x509.MarshalPKCS8PrivateKey(serverKey)
	if e != nil {
		return e
	}
	for name, b := range map[string][]byte{"ca.der": caDer, "untrusted.der": badDer, "server.der": serverDer, "server-key.der": pkcs8, "server.pem": pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDer}), "server.key": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})} {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			return e
		}
	}
	return nil
}
func protocols(secure bool) *http.Protocols {
	p := new(http.Protocols)
	if secure {
		p.SetHTTP2(true)
	} else {
		p.SetUnencryptedHTTP2(true)
	}
	return p
}

type countedListener struct {
	net.Listener
	accepts atomic.Int32
}

func (l *countedListener) Accept() (net.Conn, error) {
	c, e := l.Listener.Accept()
	if e == nil {
		l.accepts.Add(1)
	}
	return c, e
}
func run(bin string, secure bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	l := &countedListener{Listener: raw}
	defer l.Close()
	var requests, bad atomic.Int32
	prefixSeen := make(chan struct{}, 1)
	requestReset := make(chan error, 1)
	releaseResponse := make(chan struct{})
	server := &http.Server{Protocols: protocols(secure), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host != l.Addr().String() || r.ProtoMajor != 2 || (secure && (r.TLS == nil || r.TLS.NegotiatedProtocol != "h2")) {
			bad.Add(1)
		}
		switch r.URL.Path {
		case "/valid":
			if r.Method != "GET" || r.URL.RawQuery != "x=%E6%B5%8B%2f%25" {
				bad.Add(1)
			}
			fmt.Fprint(w, "ok")
		case "/late-request":
			if r.Method != "POST" {
				bad.Add(1)
			}
			prefix := make([]byte, 3)
			_, e := io.ReadFull(r.Body, prefix)
			if e != nil || string(prefix) != "abc" {
				requestReset <- fmt.Errorf("prior request bytes %q %v", prefix, e)
				return
			}
			prefixSeen <- struct{}{}
			_, e = io.ReadAll(io.LimitReader(r.Body, 64))
			if e == nil || r.Trailer.Get("X-Real-IP") != "" {
				requestReset <- fmt.Errorf("late request not reset or spoof trailer reached origin: %v", e)
				return
			}
			requestReset <- nil
		case "/late-response":
			w.Header().Set("Trailer", "X-Original-URL")
			w.WriteHeader(200)
			fmt.Fprint(w, "abc")
			w.(http.Flusher).Flush()
			select {
			case <-releaseResponse:
				w.Header().Set("X-Original-URL", "/spoof")
			case <-ctx.Done():
			}
		case "/digest":
			b, e := io.ReadAll(io.LimitReader(r.Body, 64))
			if r.Method != "POST" || e != nil || string(b) != "abc" || r.Trailer.Get("Content-Digest") != "sha-256=:YWJj:" {
				bad.Add(1)
				http.Error(w, "bad digest fixture", 400)
				return
			}
			w.Header().Set("Trailer", "Repr-Digest")
			w.WriteHeader(200)
			fmt.Fprint(w, "xyz")
			w.Header().Set("Repr-Digest", "sha-256=:eHl6:")
		default:
			bad.Add(1)
			http.Error(w, "unexpected", 400)
		}
	})}
	defer server.Close()
	go func() {
		if secure {
			server.ServeTLS(l, "/cert/server.pem", "/cert/server.key")
		} else {
			server.Serve(l)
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
	addr := strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	scheme := "http"
	tr := &http.Transport{Protocols: protocols(secure), MaxConnsPerHost: 1}
	var tc *tls.Config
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
		tc = &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13, NextProtos: []string{"h2"}}
		tr.TLSClientConfig = tc.Clone()
	}
	defer tr.CloseIdleConnections()
	idle, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		return e
	}
	defer idle.Close()
	if secure {
		t := tls.Client(idle, tc.Clone())
		t.SetDeadline(time.Now().Add(time.Second))
		if e := t.Handshake(); e != nil {
			return e
		}
		if t.ConnectionState().NegotiatedProtocol != "h2" {
			return fmt.Errorf("idle ALPN")
		}
		defer t.Close()
	}
	time.Sleep(120 * time.Millisecond)
	if l.accepts.Load() != 0 {
		return fmt.Errorf("idle origin TCP accepts=%d", l.accepts.Load())
	}
	c := &http.Client{Transport: tr}
	type policyCase struct {
		method, path, host, header string
		valid                      bool
	}
	cases := []policyCase{{"GET", "/valid", "wrong.invalid", "", false}, {"PUT", "/valid", "", "", false}}
	for _, header := range []string{"X-Forwarded-Host", "X-Real-IP", "True-Client-IP", "CF-Connecting-IP", "Proxy", "Via", "X-Original-URL", "X-Rewrite-URL", "X-HTTP-Method-Override", "X-Method-Override", "X-HTTP-Method"} {
		cases = append(cases, policyCase{"GET", "/valid", "", header, false})
	}
	for _, path := range []string{"/api%2fhidden", "/api/%2e%2e/other", "/api/../other", "/api//other", "/api?x=%GG", "/api?x=%0b", "/api?x=%7F"} {
		cases = append(cases, policyCase{"GET", path, "", "", false})
	}
	denied := len(cases)
	cases = append(cases, policyCase{"GET", "/valid?x=%E6%B5%8B%2f%25", "", "", true}, policyCase{"GET", "/valid?x=%E6%B5%8B%2f%25", "", "", true})
	for i, test := range cases {
		want, body := 400, ""
		if test.valid {
			want = 200
			body = "ok"
		}
		r, e := http.NewRequestWithContext(ctx, test.method, scheme+"://"+addr+test.path, nil)
		if e != nil {
			return e
		}
		if test.host != "" {
			r.Host = test.host
		}
		if test.header != "" {
			r.Header.Set(test.header, "spoofed.invalid")
		}

		resp, e := c.Do(r)
		if e != nil {
			return fmt.Errorf("case %d: %w", i, e)
		}
		b, e := io.ReadAll(io.LimitReader(resp.Body, 32))
		resp.Body.Close()
		if e != nil || resp.StatusCode != want || string(b) != body {
			return fmt.Errorf("case %d status=%d body=%q %v", i, resp.StatusCode, b, e)
		}
		if i < denied && l.accepts.Load() != 0 {
			return fmt.Errorf("invalid case %d origin TCP accepts=%d", i, l.accepts.Load())
		}
	}
	if l.accepts.Load() != 1 || requests.Load() != 2 || bad.Load() != 0 {
		return fmt.Errorf("origin count accepts=%d requests=%d bad=%d", l.accepts.Load(), requests.Load(), bad.Load())
	}
	fmt.Printf("H2 lazy secure=%v PASS idle handshake + %d invalid=zero TCP; 2 exact query valid=one origin, no replay\n", secure, denied)
	// Data must reach the origin before the forbidden request trailer. Its
	// refusal is a stream reset, not a second HTTP status or a replay.
	pr, pw := io.Pipe()
	defer pr.Close()
	defer pw.Close()
	req, e := http.NewRequestWithContext(ctx, "POST", scheme+"://"+addr+"/late-request", pr)
	if e != nil {
		return e
	}
	req.Trailer = http.Header{"X-Real-Ip": nil}
	clientReset := make(chan error, 1)
	go func() {
		res, e := c.Do(req)
		if res != nil {
			res.Body.Close()
			clientReset <- nil
			return
		}
		clientReset <- e
	}()
	written := make(chan error, 1)
	go func() { _, e := pw.Write([]byte("abc")); written <- e }()
	select {
	case e = <-written:
		if e != nil {
			return e
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-prefixSeen:
	case e = <-requestReset:
		return fmt.Errorf("prefix not observed: %v", e)
	case <-ctx.Done():
		return ctx.Err()
	}
	req.Trailer.Set("X-Real-IP", "spoofed")
	pw.Close()
	select {
	case e = <-clientReset:
		if e == nil || !strings.Contains(e.Error(), "CANCEL") {
			return fmt.Errorf("late request did not return stream CANCEL: %v", e)
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case e = <-requestReset:
		if e != nil {
			return e
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	// Opposite direction: one verified response prefix, then forbidden trailer
	// leads to stream reset and cannot expose a spoof value to the client.
	r, e := http.NewRequestWithContext(ctx, "GET", scheme+"://"+addr+"/late-response", nil)
	if e != nil {
		return e
	}
	resp, e := c.Do(r)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	b := make([]byte, 3)
	_, e = io.ReadFull(resp.Body, b)
	if e != nil || resp.StatusCode != 200 || string(b) != "abc" {
		return fmt.Errorf("prior response prefix %q %v", b, e)
	}
	close(releaseResponse)
	_, e = io.ReadAll(io.LimitReader(resp.Body, 64))
	if e == nil || !strings.Contains(e.Error(), "CANCEL") || resp.Trailer.Get("X-Original-URL") != "" {
		return fmt.Errorf("late response not reset or spoof trailer delivered %v", e)
	}
	// Same connection survives; valid ordinary digest trailer bytes cross
	// both directions unchanged, with no claim of digest verification.
	r, e = http.NewRequestWithContext(ctx, "POST", scheme+"://"+addr+"/digest", strings.NewReader("abc"))
	if e != nil {
		return e
	}
	r.ContentLength = -1
	r.Trailer = http.Header{"Content-Digest": []string{"sha-256=:YWJj:"}}
	resp, e = c.Do(r)
	if e != nil {
		return e
	}
	b2, e := io.ReadAll(io.LimitReader(resp.Body, 64))
	resp.Body.Close()
	if e != nil || resp.StatusCode != 200 || string(b2) != "xyz" || resp.Trailer.Get("Repr-Digest") != "sha-256=:eHl6:" {
		return fmt.Errorf("digest relay status=%d body=%q error=%v trailer=%q", resp.StatusCode, b2, e, resp.Trailer.Get("Repr-Digest"))
	}
	if l.accepts.Load() != 1 || requests.Load() != 5 || bad.Load() != 0 {
		return fmt.Errorf("late stream recovery accepts=%d requests=%d bad=%d", l.accepts.Load(), requests.Load(), bad.Load())
	}
	fmt.Printf("H2 late trailers secure=%v PASS prior bytes both ways, spoof reset/no replay, exact digest trailers and surviving origin connection\n", secure)
	return nil
}
func main() {
	if len(os.Args) == 3 && os.Args[1] == "--certgen" {
		if e := certificates(os.Args[2]); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: H2LazyGate clear secure | --certgen directory")
		os.Exit(2)
	}
	for i, bin := range os.Args[1:] {
		if e := run(bin, i == 1); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
	}
}
