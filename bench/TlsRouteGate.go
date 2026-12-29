// Independent Go TLS peers; ephemeral private keys exist only in memory.
// Run the exact gateway binary in a bounded, network-none Linux container.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"log"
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

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func require(ok bool, msg string) {
	if !ok {
		panic(msg)
	}
}

type origin struct {
	addr, name, tag string
	server          *http.Server
	calls           atomic.Int32
	invalid         atomic.Int32
}

func newOrigin(root, name, tag, caFile string) *origin {
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ephemeral route " + tag}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	must(err)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	must(err)
	// Only this disposable public trust certificate is written. No private key file, transfer or mount.
	must(os.WriteFile(filepath.Join(root, caFile), caDER, 0600))
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	o := &origin{addr: l.Addr().String(), name: name, tag: tag}
	cert := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
	tlsCfg := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}
	o.server = &http.Server{ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxHeaderBytes: 8192, ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.calls.Add(1)
		body, err := io.ReadAll(io.LimitReader(r.Body, 1025))
		if err != nil || len(body) > 1024 || r.TLS == nil || r.TLS.ServerName != name || r.TLS.NegotiatedProtocol != "http/1.1" || r.Header.Get("X-Forwarded-Proto") != "http" || !strings.HasPrefix(r.URL.Path, "/"+tag+"/") {
			o.invalid.Add(1)
			http.Error(w, "unexpected route", 400)
			return
		}
		response := append([]byte(tag+":"), body...)
		w.Header().Set("Content-Length", fmt.Sprint(len(response)))
		w.Header().Set("Connection", "close")
		_, _ = w.Write(response)
	})}
	go func() { _ = o.server.Serve(tls.NewListener(l, tlsCfg)) }()
	return o
}
func main() {
	require(len(os.Args) == 2, "usage: tls-route-gate GATEWAY")
	binary, err := filepath.Abs(os.Args[1])
	must(err)
	root, err := os.MkdirTemp("", "tls-route-proof-")
	must(err)
	defer os.RemoveAll(root)
	a := newOrigin(root, "alpha.test", "alpha", "a.der")
	defer a.server.Close()
	b := newOrigin(root, "beta.test", "beta", "b.der")
	defer b.server.Close()
	route := func(path, endpoint, name, ca string) string {
		return "localhost|" + path + "|" + endpoint + "|" + name + "|" + ca
	}
	args := []string{"--upstream", a.addr, "--path", "/alpha", "--tls-name", a.name, "--tls-ca", "a.der", "--slots", "4", "--drain-file", "stop.marker", "--drain-ms", "1000",
		"--tls-route", route("/beta", b.addr, b.name, "b.der"), "--tls-route", route("/badca", b.addr, b.name, "a.der"), "--tls-route", route("/badname", a.addr, "wrong.test", "a.der")}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	ready := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stdout)
		if s.Scan() {
			ready <- s.Text()
		} else {
			ready <- ""
		}
		for s.Scan() {
		}
	}()
	var bound string
	select {
	case line := <-ready:
		require(strings.HasPrefix(line, "ready 127.0.0.1:"), "invalid listener readiness")
		bound = strings.TrimPrefix(line, "ready ")
	case <-time.After(4 * time.Second):
		panic("listener readiness timeout")
	}
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext, DisableKeepAlives: false, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 2 * time.Second}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 3 * time.Second}
	request := func(path, tag string, status int) {
		payload := []byte{0, 255, 1, 2, 3}
		r, err := http.NewRequest("POST", "http://"+bound+path, bytes.NewReader(payload))
		must(err)
		r.Host = "localhost"
		res, err := client.Do(r)
		must(err)
		data, err := io.ReadAll(io.LimitReader(res.Body, 2049))
		_ = res.Body.Close()
		must(err)
		require(res.StatusCode == status, fmt.Sprintf("status %s: %d != %d", path, res.StatusCode, status))
		if status == 200 {
			require(bytes.Equal(data, append([]byte(tag+":"), payload...)), "wrong origin bytes")
		}
	}
	for i := 0; i < 3; i++ {
		request("/alpha/echo", "alpha", 200)
		request("/beta/echo", "beta", 200)
		request("/badca/echo", "", 502)
		request("/badname/echo", "", 502)
		request("/missing/echo", "", 404)
		request("/beta/echo", "beta", 200)
		request("/alpha/echo", "alpha", 200)
	}
	require(a.calls.Load() == 6 && b.calls.Load() == 6 && a.invalid.Load() == 0 && b.invalid.Load() == 0, "untrusted route made business call or replay")
	must(os.WriteFile(filepath.Join(root, "stop.marker"), []byte("operator"), 0600))
	must(cmd.Wait())
	fmt.Println("TLS fixed routes isolated independent CA/SNI: exact A6 B6, 3x wrong CA/name + missing no business/replay, alternating healthy path recovery, marker drain PASS")
}
