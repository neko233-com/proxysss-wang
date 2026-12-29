// Independent fixed loopback weighted/active health Linux static gateway gate.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type origin struct {
	ln     net.Listener
	server *http.Server
	label  string
	mode   atomic.Int32 // 0 healthy, 1 unavailable, 2 malformed, 3 held past deadline
	reset  atomic.Bool
	probes atomic.Int64
	users  atomic.Int64
	posts  atomic.Int64
	mu     sync.Mutex
	peers  map[string]struct{}
	body   string
}

func startOrigin(label string) (*origin, error) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	o := &origin{ln: ln, label: label, peers: map[string]struct{}{}}
	o.server = &http.Server{Handler: http.HandlerFunc(o.handle), ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second}
	go func() { _ = o.server.Serve(ln) }()
	return o, nil
}
func (o *origin) close() { _ = o.server.Close(); _ = o.ln.Close() }
func (o *origin) handle(w http.ResponseWriter, r *http.Request) {
	if r.Host != o.ln.Addr().String() || r.Header.Get("X-Forwarded-Host") != "weighted.test" || r.Header.Get("X-Forwarded-Proto") != "http" {
		http.Error(w, "identity", 400)
		return
	}
	if r.Method == "HEAD" && r.URL.Path == "/health" {
		o.probes.Add(1)
		switch o.mode.Load() {
		case 1:
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(503)
			return
		case 2:
			c, b, e := w.(http.Hijacker).Hijack()
			if e != nil {
				return
			}
			defer c.Close()
			_, _ = b.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
			_ = b.Flush()
			return
		case 3:
			time.Sleep(650 * time.Millisecond)
		}
		w.Header().Set("Content-Length", "1")
		w.WriteHeader(200)
		return
	}
	if r.URL.Path != "/api" {
		http.Error(w, "path", 400)
		return
	}
	body, e := io.ReadAll(io.LimitReader(r.Body, 4097))
	if e != nil || len(body) > 4096 {
		http.Error(w, "body", 400)
		return
	}
	o.users.Add(1)
	o.mu.Lock()
	o.peers[r.RemoteAddr] = struct{}{}
	if r.Method == "POST" {
		o.body = string(body)
		o.posts.Add(1)
	}
	o.mu.Unlock()
	if r.Method == "POST" && o.reset.Load() {
		c, _, e := w.(http.Hijacker).Hijack()
		if e == nil {
			_ = c.Close()
		}
		return
	}
	w.Header().Set("Content-Length", "1")
	_, _ = io.WriteString(w, o.label)
}
func (o *origin) peerCount() int   { o.mu.Lock(); defer o.mu.Unlock(); return len(o.peers) }
func (o *origin) postBody() string { o.mu.Lock(); defer o.mu.Unlock(); return o.body }

type child struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	url    string
}

func launch(binary string, args ...string) (*child, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, binary, args...)
	out, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	cmd.Stderr = os.Stderr
	if e = cmd.Start(); e != nil {
		cancel()
		return nil, e
	}
	lines := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(out).ReadString('\n'); lines <- strings.TrimSpace(line) }()
	select {
	case line := <-lines:
		if strings.HasPrefix(line, "ready 127.0.0.1:") {
			return &child{cmd, cancel, "http://" + strings.TrimPrefix(line, "ready ") + "/api"}, nil
		}
	case <-time.After(4 * time.Second):
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	cancel()
	return nil, errors.New("startup failed")
}
func (c *child) close() { _ = c.cmd.Process.Kill(); _ = c.cmd.Wait(); c.cancel() }

var client = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 3 * time.Second}

func request(c *child, method, body string) (int, string, error) {
	r, e := http.NewRequest(method, c.url, strings.NewReader(body))
	if e != nil {
		return 0, "", e
	}
	r.Host = "weighted.test"
	resp, e := client.Do(r)
	if e != nil {
		return 0, "", e
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4097))
	return resp.StatusCode, string(b), e
}
func expect(c *child, method, body string, status int, want string) error {
	code, data, e := request(c, method, body)
	if e != nil || code != status || (want != "" && data != want) {
		return fmt.Errorf("want %s %d %q got %d %q %v", method, status, want, code, data, e)
	}
	return nil
}
func until(c *child, status int, want string) error {
	end := time.Now().Add(4 * time.Second)
	for time.Now().Before(end) {
		if expect(c, "GET", "", status, want) == nil {
			return nil
		}
		time.Sleep(40 * time.Millisecond)
	}
	return fmt.Errorf("status transition %d/%s absent", status, want)
}
func waitProbe(o *origin, before int64) error {
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		if o.probes.Load() > before {
			time.Sleep(100 * time.Millisecond)
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return errors.New("scheduled probe absent")
}
func pair(binary string, a, b *origin, args ...string) (*child, error) {
	base := []string{"--upstream", a.ln.Addr().String() + "@3," + b.ln.Addr().String() + "@1", "--host", "weighted.test", "--path", "/api", "--slots", "1"}
	return launch(binary, append(base, args...)...)
}
func run(binary string) error {
	a, e := startOrigin("A")
	if e != nil {
		return e
	}
	defer a.close()
	b, e := startOrigin("B")
	if e != nil {
		return e
	}
	defer b.close()
	c, e := pair(binary, a, b, "--origin-pool", "1")
	if e != nil {
		return e
	}
	defer func() {
		if c != nil {
			c.close()
		}
	}()
	for i := 0; i < 20; i++ {
		want := "A"
		if i%4 == 2 {
			want = "B"
		}
		if e = expect(c, "GET", "", 200, want); e != nil {
			return e
		}
	}
	if a.users.Load() != 15 || b.users.Load() != 5 || a.peerCount() != 1 || b.peerCount() != 1 {
		return errors.New("weighted ratio/pool mismatch")
	}
	c.close()
	c = nil
	c, e = pair(binary, a, b, "--rate", "1", "--burst", "1")
	if e != nil {
		return e
	}
	if e = expect(c, "GET", "", 200, "A"); e != nil {
		return e
	}
	if e = expect(c, "GET", "", 429, ""); e != nil {
		return e
	}
	time.Sleep(1050 * time.Millisecond)
	if e = expect(c, "GET", "", 200, "A"); e != nil {
		return e
	}
	time.Sleep(1050 * time.Millisecond)
	if e = expect(c, "GET", "", 200, "B"); e != nil {
		return e
	}
	c.close()
	c = nil
	a.reset.Store(true)
	baseA, baseB := a.users.Load(), b.users.Load()
	c, e = pair(binary, a, b, "--failure-threshold", "1", "--failure-cooldown-ms", "1000", "--origin-pool", "1")
	if e != nil {
		return e
	}
	payload := "unique POST\x00\xff"
	if e = expect(c, "POST", payload, 502, ""); e != nil {
		return e
	}
	if a.users.Load() != baseA+1 || b.users.Load() != baseB || a.posts.Load() != 1 || b.posts.Load() != 0 || a.postBody() != payload {
		return errors.New("POST replay or source mismatch")
	}
	for i := 0; i < 4; i++ {
		if e = expect(c, "GET", "", 200, "B"); e != nil {
			return e
		}
	}
	a.reset.Store(false)
	time.Sleep(1050 * time.Millisecond)
	if e = expect(c, "GET", "", 200, "A"); e != nil {
		return e
	}
	c.close()
	c = nil
	// Dedicated active probe slots, one user slot. Held A HEAD must not
	// delay B, even while A's health remains unavailable.
	a.mode.Store(3)
	baseA = a.users.Load()
	c, e = pair(binary, a, b, "--health-probe-path", "/health", "--health-probe-ms", "1000", "--origin-pool", "1")
	if e != nil {
		return e
	}
	start := time.Now()
	if e = until(c, 200, "B"); e != nil {
		return e
	}
	if time.Since(start) > 1500*time.Millisecond {
		return errors.New("healthy route blocked by held probe")
	}
	if a.users.Load() != baseA {
		return errors.New("unknown/held origin admitted user")
	}
	time.Sleep(700 * time.Millisecond)
	a.mode.Store(0)
	before := a.probes.Load()
	if e = waitProbe(a, before); e != nil {
		return e
	}
	for _, want := range []string{"A", "A", "B", "A"} {
		if e = expect(c, "GET", "", 200, want); e != nil {
			return e
		}
	}
	// Malformed HEAD on A and non2xx on B exclude both, then recover B only.
	a.mode.Store(2)
	b.mode.Store(1)
	if e = until(c, 503, ""); e != nil {
		return e
	}
	baseA, baseB = a.users.Load(), b.users.Load()
	if e = expect(c, "GET", "", 503, ""); e != nil {
		return e
	}
	if a.users.Load() != baseA || b.users.Load() != baseB {
		return errors.New("all-down forwarded")
	}
	b.mode.Store(0)
	if e = until(c, 200, "B"); e != nil {
		return e
	}
	if e = expect(c, "GET", "", 200, "B"); e != nil {
		return e
	}
	if a.users.Load() != baseA {
		return errors.New("malformed health admitted")
	}
	c.close()
	c = nil
	fmt.Println("Linux weighted/active gate: 20 exact smooth3:1 (15/5), per-origin pooled peers, rate reject no rotation, reset POST once/no replay, passive recovery, one user slot independent held HEAD, malformed/non2xx all-down503, B recovery")
	return nil
}
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: WeightedGate binary")
		os.Exit(2)
	}
	if e := run(os.Args[1]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
