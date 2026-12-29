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
	server := &http.Server{Protocols: protocols(secure), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host != l.Addr().String() || r.Method != "GET" || r.ProtoMajor != 2 || (secure && (r.TLS == nil || r.TLS.NegotiatedProtocol != "h2")) {
			bad.Add(1)
		}
		if r.URL.Path != "/valid" {
			bad.Add(1)
		}
		fmt.Fprint(w, "ok")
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
	for i := 0; i < 5; i++ {
		method, path, want, body := "GET", "/valid", 400, ""
		if i == 1 {
			method = "PUT"
		}
		if i == 3 || i == 4 {
			want = 200
			body = "ok"
		}
		r, e := http.NewRequestWithContext(ctx, method, scheme+"://"+addr+path, nil)
		if e != nil {
			return e
		}
		if i == 0 {
			r.Host = "wrong.invalid"
		}
		if i == 2 {
			r.Header.Set("X-Forwarded-Host", "spoofed.invalid")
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
		if i < 3 && l.accepts.Load() != 0 {
			return fmt.Errorf("invalid case %d origin TCP accepts=%d", i, l.accepts.Load())
		}
	}
	if l.accepts.Load() != 1 || requests.Load() != 2 || bad.Load() != 0 {
		return fmt.Errorf("origin count accepts=%d requests=%d bad=%d", l.accepts.Load(), requests.Load(), bad.Load())
	}
	fmt.Printf("H2 lazy secure=%v PASS idle handshake + 3 invalid=zero TCP; 2 valid=one origin, no replay\n", secure)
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
