// Independent bounded H2C / TLS H2 capacity and held-flow isolation gate.
// No synthetic giant buffers, no external traffic, no throughput claim.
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxBody = 4 * 1024 * 1024
const heldCount = 24

type producer struct{ at atomic.Int64 }

func (p *producer) Read(b []byte) (int, error) {
	at := p.at.Load()
	if at >= maxBody {
		return 0, io.EOF
	}
	n := min(len(b), maxBody-int(at))
	for i := range b[:n] {
		b[i] = byte((int(at) + i) % 251)
	}
	p.at.Add(int64(n))
	return n, nil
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

type trackedTransport struct {
	*http.Transport
	mu    sync.Mutex
	owned []net.Conn
}

func (t *trackedTransport) CloseOwned() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	count := len(t.owned)
	for _, c := range t.owned {
		_ = c.Close()
	}
	t.owned = nil
	return count
}
func client(secure bool) (*http.Client, *trackedTransport, error) {
	t := &http.Transport{Protocols: protocols(secure), MaxConnsPerHost: 1, HTTP2: &http.HTTP2Config{StrictMaxConcurrentRequests: true}}
	if secure {
		der, e := os.ReadFile("/cert/ca.der")
		if e != nil {
			return nil, nil, e
		}
		c, e := x509.ParseCertificate(der)
		if e != nil {
			return nil, nil, e
		}
		roots := x509.NewCertPool()
		roots.AddCert(c)
		t.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	}
	tracked := &trackedTransport{Transport: t}
	dial := net.Dialer{Timeout: time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, e := dial.DialContext(ctx, network, addr)
		if e == nil {
			tracked.mu.Lock()
			tracked.owned = append(tracked.owned, c)
			tracked.mu.Unlock()
		}
		return c, e
	}
	return &http.Client{Transport: t}, tracked, nil
}

type sample struct {
	fd, rss, sockets int
	types            string
}

func usage(pid int) (sample, error) {
	var s sample
	f, e := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if e != nil {
		return s, e
	}
	s.fd = len(f)
	kinds := map[string]int{}
	for _, ent := range f {
		target, e := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, ent.Name()))
		if e != nil {
			continue
		}
		switch {
		case strings.HasPrefix(target, "socket:"):
			s.sockets++
			kinds["socket"]++
		case strings.HasPrefix(target, "pipe:"):
			kinds["pipe"]++
		case strings.HasPrefix(target, "anon_inode:"):
			kinds[target]++
		default:
			kinds[target]++
		}
	}
	s.types = fmt.Sprint(kinds)
	data, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if e != nil {
		return s, e
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) == 3 {
				s.rss, _ = strconv.Atoi(fields[1])
			}
		}
	}
	if s.rss <= 0 {
		return s, fmt.Errorf("missing RSS")
	}
	return s, nil
}
func run(bin string, secure bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	origin, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer origin.Close()
	started, stopped := make(chan struct{}, heldCount), make(chan struct{}, heldCount)
	var held, fast, unexpected, accept atomic.Int32
	server := &http.Server{Protocols: protocols(secure), HTTP2: &http.HTTP2Config{MaxConcurrentStreams: 8, MaxReceiveBufferPerConnection: 131072, MaxReceiveBufferPerStream: 16384}, ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			accept.Add(1)
		}
	}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || (secure && (r.TLS == nil || r.TLS.NegotiatedProtocol != "h2")) {
			unexpected.Add(1)
			http.Error(w, "bad protocol", 400)
			return
		}
		switch r.URL.Path {
		case "/held":
			held.Add(1)
			started <- struct{}{}
			<-r.Context().Done()
			stopped <- struct{}{}
		case "/fast":
			fast.Add(1)
			fmt.Fprint(w, "fast")
		default:
			unexpected.Add(1)
			http.Error(w, "unexpected", 500)
		}
	})}
	defer server.Close()
	go func() {
		if secure {
			server.ServeTLS(origin, "/cert/server.pem", "/cert/server.key")
		} else {
			server.Serve(origin)
		}
	}()
	args := []string{"127.0.0.1:0", origin.Addr().String()}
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
	scheme := "http"
	if secure {
		scheme = "https"
	}
	base := scheme + "://" + strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	go io.Copy(io.Discard, rd)
	baseline, e := usage(cmd.Process.Pid)
	if e != nil {
		return e
	}
	peak := baseline
	observe := func() error {
		s, e := usage(cmd.Process.Pid)
		if e != nil {
			return e
		}
		if s.fd > peak.fd {
			peak.fd = s.fd
		}
		if s.rss > peak.rss {
			peak.rss = s.rss
		}
		if s.rss > 128*1024 {
			return fmt.Errorf("gateway RSS safety cap %dKiB", s.rss)
		}
		return nil
	}
	heldCtx, stopHeld := context.WithCancel(ctx)
	defer stopHeld()
	clients := make([]*http.Client, 0, 4)
	transports := make([]*trackedTransport, 0, 4)
	defer func() {
		for _, t := range transports {
			t.CloseIdleConnections()
			t.CloseOwned()
		}
	}()
	producers := make([]*producer, 0, heldCount)
	results := make(chan error, heldCount)
	for c := 0; c < 3; c++ {
		cl, t, e := client(secure)
		if e != nil {
			return e
		}
		clients = append(clients, cl)
		transports = append(transports, t)
		// Open exactly eight stream slots on each of three independent connections.
		for j := 0; j < 8; j++ {
			p := new(producer)
			producers = append(producers, p)
			go func(cl *http.Client, p *producer) {
				r, _ := http.NewRequestWithContext(heldCtx, "POST", base+"/held", p)
				r.ContentLength = maxBody
				resp, e := cl.Do(r)
				if e == nil {
					resp.Body.Close()
					e = fmt.Errorf("held received premature response %d", resp.StatusCode)
				}
				results <- e
			}(cl, p)
		}
	}
	for i := 0; i < heldCount; i++ {
		select {
		case <-started:
		case e := <-results:
			return fmt.Errorf("premature producer %v held=%d", e, held.Load())
		case <-ctx.Done():
			return fmt.Errorf("only %d held: %v", held.Load(), ctx.Err())
		}
		if e = observe(); e != nil {
			return e
		}
	}
	assertPressure := func() error {
		for _, p := range producers {
			if p.at.Load() >= maxBody {
				return fmt.Errorf("pressure invalid: producer completed")
			}
		}
		select {
		case e := <-results:
			return fmt.Errorf("pressure invalid: early producer %v", e)
		default:
		}
		return nil
	}
	if e = assertPressure(); e != nil {
		return e
	}
	active, at, e := client(secure)
	if e != nil {
		return e
	}
	transports = append(transports, at)
	probe := func(cl *http.Client) error {
		r, _ := http.NewRequestWithContext(ctx, "GET", base+"/fast", nil)
		p, e := cl.Do(r)
		if e != nil {
			return e
		}
		defer p.Body.Close()
		b, e := io.ReadAll(io.LimitReader(p.Body, 16))
		if e != nil || p.StatusCode != 200 || string(b) != "fast" {
			return fmt.Errorf("bad fast result %d %q %v", p.StatusCode, b, e)
		}
		return nil
	}
	var maxLatency time.Duration
	for i := 0; i < 8; i++ {
		begin := time.Now()
		if e = probe(active); e != nil {
			return e
		}
		latency := time.Since(begin)
		if latency > maxLatency {
			maxLatency = latency
		}
		if latency > time.Second {
			return fmt.Errorf("fast lane exceeded isolation bound %s", latency)
		}
		if e = assertPressure(); e != nil {
			return e
		}
		if e = observe(); e != nil {
			return e
		}
		time.Sleep(25 * time.Millisecond)
	}
	if held.Load() != heldCount || fast.Load() != 8 || accept.Load() != 4 || unexpected.Load() != 0 {
		return fmt.Errorf("counts held=%d fast=%d origin connections=%d unexpected=%d", held.Load(), fast.Load(), accept.Load(), unexpected.Load())
	}
	// Cooperative client honors peer stream limit; ninth stream and fifth
	// connection must never reach application origin while slots occupied.
	deny := func(cl *http.Client) error {
		c, stop := context.WithTimeout(ctx, 250*time.Millisecond)
		defer stop()
		r, _ := http.NewRequestWithContext(c, "POST", base+"/must-not", io.NopCloser(strings.NewReader("nonreplayable")))
		p, e := cl.Do(r)
		if e == nil {
			p.Body.Close()
			return fmt.Errorf("capacity bypass status %d", p.StatusCode)
		}
		return nil
	}
	if e = deny(clients[0]); e != nil {
		return fmt.Errorf("ninth: %w", e)
	}
	fifth, ft, e := client(secure)
	if e != nil {
		return e
	}
	if e = deny(fifth); e != nil {
		ft.CloseIdleConnections()
		ft.CloseOwned()
		return fmt.Errorf("fifth: %w", e)
	}
	ft.CloseIdleConnections()
	ft.CloseOwned()
	if e = assertPressure(); e != nil {
		return e
	}
	if e = observe(); e != nil {
		return e
	}
	if held.Load() != heldCount || fast.Load() != 8 || accept.Load() != 4 || unexpected.Load() != 0 {
		return fmt.Errorf("admission bypass")
	}
	var maxProducer int64
	for _, p := range producers {
		if p.at.Load() > maxProducer {
			maxProducer = p.at.Load()
		}
	}
	stopHeld()
	for i := 0; i < heldCount; i++ {
		select {
		case <-stopped:
		case <-ctx.Done():
			return fmt.Errorf("origin cancellation %d/%d", i, heldCount)
		}
		select {
		case <-results:
		case <-ctx.Done():
			return fmt.Errorf("producer cancellation %d/%d", i, heldCount)
		}
	}
	for _, t := range transports {
		t.CloseIdleConnections()
	}
	beforeClose, e := usage(cmd.Process.Pid)
	if e != nil {
		return e
	}
	var ownedClosed int
	for _, t := range transports {
		ownedClosed += t.CloseOwned()
	}
	fmt.Printf("H2 pressure owned peer close secure=%v raw sockets=%d baseline=%s before explicit close=%s\n", secure, ownedClosed, baseline.types, beforeClose.types)
	// Wait for old connection descriptors to be reclaimed, then one new
	// connection must work and clean up again.
	waitFD := func() (sample, error) {
		until := time.Now().Add(2500 * time.Millisecond)
		for time.Now().Before(until) {
			s, e := usage(cmd.Process.Pid)
			if e != nil {
				return s, e
			}
			if s.fd <= baseline.fd {
				return s, nil
			}
			time.Sleep(25 * time.Millisecond)
		}
		s, e := usage(cmd.Process.Pid)
		return s, fmt.Errorf("FD cleanup %d baseline %d sockets %d/%d current=%s baseline=%s: %v", s.fd, baseline.fd, s.sockets, baseline.sockets, s.types, baseline.types, e)
	}
	if _, e = waitFD(); e != nil {
		return e
	}
	recovered, rt, e := client(secure)
	if e != nil {
		return e
	}
	if e = probe(recovered); e != nil {
		rt.CloseIdleConnections()
		rt.CloseOwned()
		return e
	}
	rt.CloseIdleConnections()
	rt.CloseOwned()
	after, e := waitFD()
	if e != nil {
		return e
	}
	if fast.Load() != 9 || accept.Load() < 5 || unexpected.Load() != 0 {
		return fmt.Errorf("recovery count fast=%d connections=%d unexpected=%d", fast.Load(), accept.Load(), unexpected.Load())
	}
	fmt.Printf("H2 capacity secure=%v PASS: held=%d (8x3), fourth active=8/8, ninth/fifth denied, 24 cancelled, recovered; max producer=%d/%d bytes, max fast latency=%s; FD baseline/peak/after=%d/%d/%d RSS KiB=%d/%d/%d; origin connections final=%d\n", secure, heldCount, maxProducer, maxBody, maxLatency, baseline.fd, peak.fd, after.fd, baseline.rss, peak.rss, after.rss, accept.Load())
	return nil
}
func main() {
	if len(os.Args) != 3 {
		panic("clear secure")
	}
	for i := 1; i <= 2; i++ {
		if e := run(os.Args[i], i == 2); e != nil {
			fmt.Fprintln(os.Stderr, i == 2, e)
			os.Exit(1)
		}
	}
}
