// PoolGate checks tiny origin reuse, eviction, no replay, and idle bounds.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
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
	id                       int
	path, method, connection string
	body                     []byte
}
type origin struct {
	listener    net.Listener
	mu          sync.Mutex
	next        int
	live        map[int]net.Conn
	records     []record
	holdCount   int
	holdRelease chan struct{}
}

func (o *origin) serve() {
	for {
		c, e := o.listener.Accept()
		if e != nil {
			return
		}
		o.mu.Lock()
		o.next++
		id := o.next
		o.live[id] = c
		o.mu.Unlock()
		go o.handle(c, id)
	}
}
func (o *origin) close() {
	_ = o.listener.Close()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range o.live {
		_ = c.Close()
	}
}
func (o *origin) handle(c net.Conn, id int) {
	defer func() { _ = c.Close(); o.mu.Lock(); delete(o.live, id); o.mu.Unlock() }()
	reader := bufio.NewReader(c)
	for {
		_ = c.SetDeadline(time.Now().Add(7 * time.Second))
		req, e := http.ReadRequest(reader)
		if e != nil {
			return
		}
		data, e := io.ReadAll(io.LimitReader(req.Body, 1025))
		_ = req.Body.Close()
		if e != nil || len(data) > 1024 {
			return
		}
		path := req.URL.Path
		o.mu.Lock()
		o.records = append(o.records, record{id, path, req.Method, req.Header.Get("Connection"), data})
		if path == "/hold" {
			o.holdCount++
			if o.holdCount == 3 {
				close(o.holdRelease)
			}
		}
		o.mu.Unlock()
		switch path {
		case "/reset":
			if tcp, ok := c.(*net.TCPConn); ok {
				_ = tcp.SetLinger(0)
			}
			return
		case "/bad":
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Length: 2\r\n\r\nok")
			return
		case "/surplus":
			_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nokEXTRA")
			return
		case "/hold":
			select {
			case <-o.holdRelease:
			case <-time.After(2 * time.Second):
				return
			}
		}
		closeWire := path == "/close" || req.Close
		connection := "keep-alive"
		if closeWire {
			connection = "close"
		}
		_, e = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: "+connection+"\r\n\r\nok")
		if e != nil || closeWire || path == "/stale" {
			return
		}
	}
}
func (o *origin) latest(path string) record {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.records) - 1; i >= 0; i-- {
		if o.records[i].path == path {
			return o.records[i]
		}
	}
	return record{}
}
func (o *origin) count(path string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for _, r := range o.records {
		if r.path == path {
			n++
		}
	}
	return n
}
func (o *origin) snapshot() (int, int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.next, len(o.live), len(o.records)
}
func request(addr, path, method string, body []byte, expected int) error {
	c, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		return e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	head := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", method, path, len(body))
	wire := append([]byte(head), body...)
	if _, e = c.Write(wire); e != nil {
		return e
	}
	reader := bufio.NewReader(c)
	r, e := http.ReadResponse(reader, &http.Request{Method: method})
	if e != nil {
		return e
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 1025))
	if e != nil || r.StatusCode != expected || !r.Close {
		return fmt.Errorf("%s expected %d close got %d close=%t size=%d error=%v", path, expected, r.StatusCode, r.Close, len(b), e)
	}
	if expected == 200 && !bytes.Equal(b, []byte("ok")) {
		return fmt.Errorf("%s body mismatch", path)
	}
	return nil
}
func fd(pid int) int {
	e, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return -1
	}
	return len(e)
}
func rss(pid int) string {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if e != nil {
		return "unavailable"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			return strings.Join(strings.Fields(line)[1:], " ")
		}
	}
	return "unavailable"
}
func events() string {
	b, e := os.ReadFile("/sys/fs/cgroup/memory.events")
	if e != nil {
		return "unavailable"
	}
	return strings.Join(strings.Fields(string(b)), " ")
}
func run() error {
	enabled := flag.Bool("pool", false, "enable a bounded origin pool of 2; otherwise default-off sanity")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: PoolGate [-pool] gateway-binary")
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	o := &origin{listener: listener, live: map[int]net.Conn{}, holdRelease: make(chan struct{})}
	defer o.close()
	go o.serve()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	args := []string{"--listen", "127.0.0.1:0", "--upstream", listener.Addr().String(), "--host", "localhost", "--path", "/", "--mode", "event", "--slots", "4"}
	if *enabled {
		args = append(args, "--origin-pool", "2")
	}
	cmd := exec.CommandContext(ctx, flag.Arg(0), args...)
	cmd.Stderr = os.Stderr
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	defer func() {
		before := rss(cmd.Process.Pid)
		_ = cmd.Process.Kill()
		status := cmd.Wait()
		fmt.Printf("pool_child_cleanup rss=%s wait=%v events=%q\n", before, status, events())
	}()
	ready := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(stdout)
		for scan.Scan() {
			l := strings.TrimSpace(scan.Text())
			if strings.HasPrefix(l, "ready ") {
				select {
				case ready <- strings.TrimPrefix(l, "ready "):
				default:
				}
			}
		}
	}()
	var addr string
	select {
	case addr = <-ready:
	case <-time.After(5 * time.Second):
		return errors.New("pool gateway startup timeout")
	}
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" {
		return errors.New("gateway not bounded loopback")
	}
	time.Sleep(20 * time.Millisecond)
	initialFD := fd(cmd.Process.Pid)
	fmt.Printf("pool_gate_start enabled=%t fd=%d rss=%s events=%q\n", *enabled, initialFD, rss(cmd.Process.Pid), events())
	success := func(path string) error { return request(addr, path, "GET", nil, 200) }
	for _, path := range []string{"/first", "/second"} {
		if e = success(path); e != nil {
			return e
		}
	}
	first, second := o.latest("/first"), o.latest("/second")
	if *enabled {
		if first.id == 0 || first.id != second.id || strings.ToLower(first.connection) != "keep-alive" {
			return fmt.Errorf("origin not reused across distinct clients: %+v %+v", first, second)
		}
		fmt.Printf("origin_reuse distinct_client_sockets=2 accepted_origin_identity=%d upstream_connection=%s\n", first.id, first.connection)
	} else {
		if first.id == 0 || first.id == second.id || strings.ToLower(first.connection) != "close" {
			return fmt.Errorf("default-off unexpectedly pooled: %+v %+v", first, second)
		}
		time.Sleep(50 * time.Millisecond)
		accepts, live, count := o.snapshot()
		fmt.Printf("pool_default_off exact_responses=%d origin_accepts=%d live=%d fd=%d rss=%s events=%q\n", count, accepts, live, fd(cmd.Process.Pid), rss(cmd.Process.Pid), events())
		if live != 0 {
			return errors.New("default-off kept origin alive")
		}
		return nil
	}
	if e = success("/close"); e != nil {
		return e
	}
	if o.latest("/close").id != first.id {
		return errors.New("explicit close not sent on reused origin")
	}
	if e = success("/fresh"); e != nil {
		return e
	}
	if o.latest("/fresh").id == first.id {
		return errors.New("explicit close origin reused")
	}
	if e = success("/stale"); e != nil {
		return e
	}
	old := o.latest("/stale").id
	time.Sleep(100 * time.Millisecond)
	if e = success("/after-stale"); e != nil {
		return e
	}
	if o.latest("/after-stale").id == old {
		return errors.New("stale EOF origin reused")
	}
	for _, bad := range []string{"/bad", "/surplus"} {
		if e = request(addr, bad, "GET", nil, 502); e != nil {
			return e
		}
		if e = success("/after" + bad); e != nil {
			return e
		}
		if o.latest("/after"+bad).id == o.latest(bad).id {
			return fmt.Errorf("malformed origin reused: %s", bad)
		}
	}
	post := []byte{0, 255, 128, 13, 10, 42}
	if e = request(addr, "/reset", "POST", post, 502); e != nil {
		return e
	}
	if o.count("/reset") != 1 || o.latest("/reset").method != "POST" || !bytes.Equal(o.latest("/reset").body, post) {
		return errors.New("POST reset replay or body mismatch")
	}
	if e = success("/after-reset"); e != nil {
		return e
	}
	if o.latest("/after-reset").id == o.latest("/reset").id {
		return errors.New("reset origin reused")
	}
	fmt.Println("origin_eviction explicit_close=true stale_eof=true duplicate_length=true surplus=true reset_post_once=true")
	if e = success("/close"); e != nil {
		return e
	}
	for i := 0; i < 64; i++ {
		if e = success(fmt.Sprintf("/cap-%d", i)); e != nil {
			return e
		}
	}
	capFirst := o.latest("/cap-0").id
	for i := 0; i < 64; i++ {
		if o.latest(fmt.Sprintf("/cap-%d", i)).id != capFirst {
			return fmt.Errorf("origin cap early eviction at %d", i)
		}
	}
	if e = success("/cap-64"); e != nil {
		return e
	}
	capNext := o.latest("/cap-64").id
	if capNext == capFirst {
		return errors.New("origin 64-use cap not honored")
	}
	time.Sleep(2800 * time.Millisecond)
	if e = success("/after-idle"); e != nil {
		return e
	}
	if o.latest("/after-idle").id == capNext {
		return errors.New("origin idle expiry not honored")
	}
	fmt.Printf("origin_lifetime first_64_same=true sixty_fifth_new=true idle_expired=true old_id=%d next_id=%d\n", capFirst, capNext)
	result := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() { result <- success("/hold") }()
	}
	for i := 0; i < 3; i++ {
		select {
		case e = <-result:
			if e != nil {
				return e
			}
		case <-time.After(4 * time.Second):
			return errors.New("hold peer timeout")
		}
	}
	deadline := time.Now().Add(time.Second)
	live := 0
	for {
		_, live, _ = o.snapshot()
		if live <= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if live != 2 {
		return fmt.Errorf("expected exactly 2 idle after 3 holds, got %d", live)
	}
	if e = success("/after-hold"); e != nil {
		return e
	}
	time.Sleep(50 * time.Millisecond)
	accepts, live, count := o.snapshot()
	pooledFD := fd(cmd.Process.Pid)
	fmt.Printf("origin_idle_cap concurrent_requests=3 retained_idle=%d accepts=%d origin_requests=%d gateway_fd=%d rss=%s\n", live, accepts, count, pooledFD, rss(cmd.Process.Pid))
	if live > 2 || initialFD < 0 || pooledFD < 0 || pooledFD > initialFD+2 {
		return errors.New("origin pool resource cap exceeded")
	}
	o.close()
	// Refused is owned closed origin only; cannot be replayed to any external target.
	if e = request(addr, "/refused-post", "POST", post, 502); e != nil {
		return e
	}
	if o.count("/refused-post") != 0 {
		return errors.New("refused request unexpectedly reached origin")
	}
	time.Sleep(150 * time.Millisecond)
	finalFD := fd(cmd.Process.Pid)
	fmt.Printf("origin_pool_pass refused_post_502=true origin_requests=%d fd_before=%d fd_after=%d rss=%s events=%q\n", count, initialFD, finalFD, rss(cmd.Process.Pid), events())
	if finalFD > initialFD || finalFD < 0 {
		return errors.New("pool descriptors not reclaimed after origin stop")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
