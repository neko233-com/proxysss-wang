// FeatureGate verifies tiny, deterministic HTTP/1.1 feature boundaries on loopback.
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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const timeout = 4 * time.Second

const streamPrefix = 4096

var sample = func() []byte {
	pattern := make([]byte, 256)
	for i := range pattern {
		pattern[i] = byte(i)
	}
	return bytes.Repeat(pattern, 1200) // 300 KiB binary in memory, above fixed-buffer threshold.
}()

type fixture struct {
	mu              sync.Mutex
	paths           map[string]string
	accept          int
	responseRelease chan struct{}
	requestSeen     chan bool
}

func (f *fixture) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths[r.URL.Path] = r.RemoteAddr
	f.mu.Unlock()
	switch r.URL.Path {
	case "/reset-origin":
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "fixture unavailable", 500)
			return
		}
		c, _, e := hijacker.Hijack()
		if e != nil {
			return
		}
		if tcp, ok := c.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = c.Close()
	case "/pipeline-echo":
		body, e := io.ReadAll(io.LimitReader(r.Body, 7))
		if r.Method != "POST" || e != nil || !bytes.Equal(body, []byte{0, 255, 128, 13, 10, 42}) {
			http.Error(w, "bad echo", 400)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	case "/stream-truncated":
		w.Header().Set("Content-Length", strconv.Itoa(len(sample)))
		w.Header().Set("Connection", "close")
		_, _ = w.Write(sample[:streamPrefix])
		if flush, ok := w.(http.Flusher); ok {
			flush.Flush()
		}
	case "/stream-small-short":
		w.Header().Set("Content-Length", "32")
		w.Header().Set("Connection", "close")
		_, _ = w.Write([]byte{42})
	case "/stream-response":
		w.Header().Set("Content-Length", strconv.Itoa(len(sample)))
		_, _ = w.Write(sample[:streamPrefix])
		if flush, ok := w.(http.Flusher); ok {
			flush.Flush()
		}
		select {
		case <-f.responseRelease:
		case <-r.Context().Done():
			return
		case <-time.After(timeout):
			return
		}
		_, _ = w.Write(sample[streamPrefix:])
	case "/stream-request":
		buf := make([]byte, len(sample))
		_, e := io.ReadFull(r.Body, buf[:streamPrefix])
		f.requestSeen <- e == nil && bytes.Equal(buf[:streamPrefix], sample[:streamPrefix])
		if e != nil {
			http.Error(w, "bad request stream", 400)
			return
		}
		_, e = io.ReadFull(r.Body, buf[streamPrefix:])
		if e != nil || !bytes.Equal(buf, sample) {
			http.Error(w, "body mismatch", 400)
			return
		}
		_, _ = w.Write([]byte("uploaded"))
	default:
		body := []byte("payload:" + r.URL.Path)
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	}
}
func (f *fixture) remote(path string) string { f.mu.Lock(); defer f.mu.Unlock(); return f.paths[path] }
func (f *fixture) accepted() int             { f.mu.Lock(); defer f.mu.Unlock(); return f.accept }

func dial(addr string) (net.Conn, *bufio.Reader, error) {
	c, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		return nil, nil, e
	}
	_ = c.SetDeadline(time.Now().Add(timeout))
	return c, bufio.NewReader(c), nil
}
func get(path string, close bool) string {
	s := "GET " + path + " HTTP/1.1\r\nHost: localhost\r\n"
	if close {
		s += "Connection: close\r\n"
	}
	return s + "\r\n"
}
func response(reader *bufio.Reader, method string, expected []byte) (bool, error) {
	r, e := http.ReadResponse(reader, &http.Request{Method: method})
	if e != nil {
		return false, e
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, int64(len(expected)+1)))
	if e != nil || r.StatusCode != 200 || !bytes.Equal(b, expected) {
		return r.Close, fmt.Errorf("response status=%d size=%d expected=%d err=%v", r.StatusCode, len(b), len(expected), e)
	}
	return r.Close, nil
}
func fast(addr, path string) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	_, e = io.WriteString(c, get(path, true))
	if e != nil {
		return e
	}
	_, e = response(reader, "GET", []byte("payload:"+path))
	return e
}
func keepalive(addr string, f *fixture, requireOrigin bool) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	for i, path := range []string{"/reuse-one", "/reuse-two", "/reuse-three"} {
		_, e = io.WriteString(c, get(path, i == 2))
		if e != nil {
			return e
		}
		closed, e := response(reader, "GET", []byte("payload:"+path))
		if e != nil {
			return e
		}
		if i != 2 && closed {
			return errors.New("client connection closed before next request")
		}
		if i == 2 && !closed {
			return errors.New("Connection: close not honored")
		}
	}
	first, second, third := f.remote("/reuse-one"), f.remote("/reuse-two"), f.remote("/reuse-three")
	reused := first != "" && first == second && second == third
	fmt.Printf("keepalive exact_responses=3 same_client_socket=true same_origin_socket=%t origin_accepts=%d\n", reused, f.accepted())
	if requireOrigin && !reused {
		return errors.New("upstream pool did not reuse socket")
	}
	return nil
}
func pipeline(addr string) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	// Three request starts in one write; the HEAD is deliberately incomplete.
	first := []byte(get("/pipeline-first", false) + "POST /pipeline-echo HTTP/1.1\r\nHost: localhost\r\nContent-Length: 6\r\n\r\n")
	first = append(first, []byte{0, 255, 128, 13, 10, 42}...)
	first = append(first, []byte("HEAD /pipeline-head HTTP/1.1\r\nHost: localhost\r\n")...)
	if _, e = c.Write(first); e != nil {
		return e
	}
	closed, e := response(reader, "GET", []byte("payload:/pipeline-first"))
	if e != nil {
		return e
	}
	if closed {
		return errors.New("pipeline initial GET closed unexpectedly")
	}
	// Finish the partial header and send a final explicit close GET.
	if _, e = io.WriteString(c, "\r\n"+get("/pipeline-last", true)); e != nil {
		return e
	}
	closed, e = response(reader, "POST", []byte{0, 255, 128, 13, 10, 42})
	if e != nil {
		return e
	}
	if closed {
		return errors.New("pipeline binary POST closed unexpectedly")
	}
	head, e := http.ReadResponse(reader, &http.Request{Method: "HEAD"})
	if e != nil {
		return e
	}
	b, e := io.ReadAll(head.Body)
	_ = head.Body.Close()
	if e != nil || head.StatusCode != 200 || head.Close || len(b) != 0 || head.ContentLength != int64(len("payload:/pipeline-head")) {
		return fmt.Errorf("pipeline HEAD metadata mismatch: status=%d len=%d body=%d close=%t err=%v", head.StatusCode, head.ContentLength, len(b), head.Close, e)
	}
	closed, e = response(reader, "GET", []byte("payload:/pipeline-last"))
	if e != nil {
		return e
	}
	if !closed {
		return errors.New("pipeline final close not honored")
	}
	fmt.Println("pipeline exact_responses=4 methods=GET,POST,HEAD,GET binary_echo=true ordered=true partial_surplus_preserved=true")
	return nil
}
func requestCap(addr string, f *fixture) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	for i := 1; i <= 64; i++ {
		path := "/cap-" + strconv.Itoa(i)
		wire := get(path, false)
		if i == 64 {
			wire += get("/cap-65", false)
		}
		if _, e = io.WriteString(c, wire); e != nil {
			return e
		}
		closed, e := response(reader, "GET", []byte("payload:"+path))
		if e != nil {
			return fmt.Errorf("cap response %d: %w", i, e)
		}
		if i < 64 && closed {
			return fmt.Errorf("request %d closed before cap", i)
		}
		if i == 64 && !closed {
			return errors.New("64th response does not advertise close")
		}
	}
	// A bounded EOF check ensures advertised closure releases the socket.
	_ = c.SetReadDeadline(time.Now().Add(time.Second))
	if _, e = reader.ReadByte(); !errors.Is(e, io.EOF) {
		return fmt.Errorf("expected EOF after 64th response, got %v", e)
	}
	if f.remote("/cap-65") != "" {
		return errors.New("65th pipelined request reached origin")
	}
	fmt.Println("keepalive_cap exact_responses=64 close_on_cap=true eof=true pipelined_65th_not_forwarded=true")
	return nil
}
func slowKeepalive(addr string) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if _, e = io.WriteString(c, get("/slow-first", false)); e != nil {
		return e
	}
	closed, e := response(reader, "GET", []byte("payload:/slow-first"))
	if e != nil {
		return e
	}
	if closed {
		return errors.New("slow fixture first response closed unexpectedly")
	}
	if _, e = io.WriteString(c, "GET /slow-next HTTP/1.1\r\nHost: localhost\r\n"); e != nil {
		return e
	}
	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	if e = fast(addr, "/peer-during-keepalive"); e != nil {
		return e
	}
	elapsed := time.Since(start)
	if elapsed >= 1500*time.Millisecond {
		return errors.New("partial next request blocked unrelated peer")
	}
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if e != nil {
		return fmt.Errorf("partial next response: %w", e)
	}
	defer r.Body.Close()
	_, e = io.ReadAll(io.LimitReader(r.Body, 1024))
	if e != nil || r.StatusCode != 400 || !r.Close {
		return fmt.Errorf("partial next timeout expected 400 close: %d %t %v", r.StatusCode, r.Close, e)
	}
	fmt.Printf("slow_keepalive peer_ms=%.3f timeout_400_close=true\n", float64(elapsed)/float64(time.Millisecond))
	return fast(addr, "/peer-after-keepalive-timeout")
}
func streamedResponse(addr string, f *fixture) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	defer func() {
		select {
		case <-f.responseRelease:
		default:
			close(f.responseRelease)
		}
	}()
	_, e = io.WriteString(c, get("/stream-response", false))
	if e != nil {
		return e
	}
	// The origin cannot complete until the client has received a prefix.
	_ = c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if e != nil {
		return fmt.Errorf("no response prefix before origin release: %w", e)
	}
	defer r.Body.Close()
	prefix := make([]byte, streamPrefix)
	_, e = io.ReadFull(r.Body, prefix)
	if e != nil || !bytes.Equal(prefix, sample[:streamPrefix]) || r.StatusCode != 200 || r.ContentLength != int64(len(sample)) || r.Close {
		return fmt.Errorf("stream response prefix mismatch: %v", e)
	}
	start := time.Now()
	if e = fast(addr, "/peer-during-response"); e != nil {
		return e
	}
	peer := time.Since(start)
	close(f.responseRelease)
	_ = c.SetReadDeadline(time.Now().Add(timeout))
	// Pause modestly while origin can write remaining data: client backpressure is bounded synthetic, not proof of high-watermark behavior.
	time.Sleep(30 * time.Millisecond)
	if e = fast(addr, "/peer-during-slow-reader"); e != nil {
		return e
	}
	tail, e := io.ReadAll(io.LimitReader(r.Body, int64(len(sample)-streamPrefix+1)))
	if e != nil || !bytes.Equal(tail, sample[streamPrefix:]) {
		return fmt.Errorf("stream response suffix size=%d err=%v", len(tail), e)
	}
	if _, e = io.WriteString(c, get("/after-stream-download", true)); e != nil {
		return e
	}
	closed, e := response(reader, "GET", []byte("payload:/after-stream-download"))
	if e != nil {
		return e
	}
	if !closed {
		return errors.New("download keepalive tail not closed")
	}
	fmt.Printf("stream_response exact_bytes=%d prefix_before_origin_complete=true independent_peer_ms=%.3f slow_reader_peer=true keepalive_tail=true\n", len(sample), float64(peer)/float64(time.Millisecond))
	return nil
}
func streamedRequest(addr string, f *fixture) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	header := "POST /stream-request HTTP/1.1\r\nHost: localhost\r\nContent-Length: " + strconv.Itoa(len(sample)) + "\r\n\r\n"
	_, e = io.WriteString(c, header)
	if e != nil {
		return e
	}
	_, e = c.Write(sample[:streamPrefix])
	if e != nil {
		return e
	}
	select {
	case seen := <-f.requestSeen:
		if !seen {
			return errors.New("upload prefix mismatch")
		}
	case <-time.After(1500 * time.Millisecond):
		return errors.New("origin did not receive upload prefix before client completion")
	}
	start := time.Now()
	if e = fast(addr, "/peer-during-request"); e != nil {
		return e
	}
	peer := time.Since(start)
	tail := append(append([]byte(nil), sample[streamPrefix:]...), []byte(get("/after-stream-upload", true))...)
	if _, e = c.Write(tail); e != nil {
		return e
	}
	closed, e := response(reader, "POST", []byte("uploaded"))
	if e != nil {
		return e
	}
	if closed {
		return errors.New("upload response closed unexpectedly")
	}
	closed, e = response(reader, "GET", []byte("payload:/after-stream-upload"))
	if e != nil {
		return e
	}
	if !closed {
		return errors.New("upload pipeline tail not closed")
	}
	fmt.Printf("stream_request exact_bytes=%d prefix_before_client_complete=true independent_peer_ms=%.3f pipeline_tail=true\n", len(sample), float64(peer)/float64(time.Millisecond))
	return nil
}
func streamFailures(addr string, f *fixture) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	if _, e = io.WriteString(c, get("/stream-truncated", false)); e != nil {
		_ = c.Close()
		return e
	}
	r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if e != nil {
		_ = c.Close()
		return e
	}
	raw, readErr := io.ReadAll(io.LimitReader(r.Body, int64(streamPrefix+1)))
	_ = r.Body.Close()
	_ = c.Close()
	if r.StatusCode != 200 || r.ContentLength != int64(len(sample)) || !bytes.Equal(raw, sample[:streamPrefix]) || readErr == nil {
		return fmt.Errorf("late truncated stream wrong status=%d declared=%d received=%d error=%v", r.StatusCode, r.ContentLength, len(raw), readErr)
	}
	if e = errorStatus(addr, "/stream-small-short", 502); e != nil {
		return e
	}
	oversized, rd, e := dial(addr)
	if e != nil {
		return e
	}
	// Only an oversized declaration; no allocation or body transfer at this size.
	_, e = io.WriteString(oversized, "POST /oversized-stream HTTP/1.1\r\nHost: localhost\r\nContent-Length: 67108865\r\n\r\n")
	if e != nil {
		_ = oversized.Close()
		return e
	}
	bad, e := http.ReadResponse(rd, &http.Request{Method: "POST"})
	if e != nil {
		_ = oversized.Close()
		return e
	}
	_, e = io.ReadAll(io.LimitReader(bad.Body, 1024))
	_ = bad.Body.Close()
	_ = oversized.Close()
	if e != nil || bad.StatusCode != 400 || !bad.Close || f.remote("/oversized-stream") != "" {
		return fmt.Errorf("oversized declaration not rejected before origin: %d close=%t err=%v", bad.StatusCode, bad.Close, e)
	}
	if e = fast(addr, "/after-stream-errors"); e != nil {
		return e
	}
	fmt.Printf("stream_failures late_truncated_200_prefix=%d no_second_status=true small_truncated_502=true oversized_67108865_declaration_only_400=true recovered=true\n", len(raw))
	return nil
}
func errorStatus(addr, path string, status int) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if _, e = io.WriteString(c, get(path, true)); e != nil {
		return e
	}
	r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if e != nil {
		return e
	}
	defer r.Body.Close()
	_, e = io.ReadAll(io.LimitReader(r.Body, 1024))
	if e != nil || r.StatusCode != status || !r.Close {
		return fmt.Errorf("expected %d close got %d close=%t err=%v", status, r.StatusCode, r.Close, e)
	}
	return nil
}
func fdCount(pid int) int {
	f, e := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if e != nil {
		return -1
	}
	return len(f)
}

// Saturate only a synthetic loopback listener with backlog 1. A separate dial
// timeout proves the queue is full before testing gateway pending deadlines.
func pendingGate(binary string) error {
	fd, e := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if e != nil {
		return e
	}
	defer syscall.Close(fd)
	if e = syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); e != nil {
		return e
	}
	if e = syscall.Listen(fd, 1); e != nil {
		return e
	}
	local, e := syscall.Getsockname(fd)
	if e != nil {
		return e
	}
	upstream := fmt.Sprintf("127.0.0.1:%d", local.(*syscall.SockaddrInet4).Port)
	var fillers []net.Conn
	defer func() {
		for _, c := range fillers {
			_ = c.Close()
		}
	}()
	saturated := false
	for i := 0; i < 4; i++ {
		c, e := net.DialTimeout("tcp4", upstream, 40*time.Millisecond)
		if e != nil {
			if ne, ok := e.(net.Error); ok && ne.Timeout() {
				saturated = true
				break
			}
			return e
		}
		fillers = append(fillers, c)
	}
	if !saturated {
		return errors.New("bounded listener did not reach independently confirmed connect timeout")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--listen", "127.0.0.1:0", "--upstream", upstream, "--host", "localhost", "--path", "/", "--mode", "event", "--slots", "32")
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
		fmt.Printf("pending_child_cleanup rss=%s wait=%v cgroup_memory_events=%q\n", before, status, readFile("/sys/fs/cgroup/memory.events"))
	}()
	ready := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "ready ") {
				select {
				case ready <- strings.TrimPrefix(line, "ready "):
				default:
				}
			}
		}
	}()
	var addr string
	select {
	case addr = <-ready:
	case <-time.After(5 * time.Second):
		return errors.New("pending gateway startup timeout")
	}
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" {
		return errors.New("pending gateway not bounded loopback")
	}
	// A listener readiness waiter may duplicate one FD, so measure during idle.
	time.Sleep(20 * time.Millisecond)
	before := fdCount(cmd.Process.Pid)
	start := time.Now()
	result := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { result <- errorStatus(addr, "/pending", 502) }()
	}
	abandoned, _, e := dial(addr)
	if e != nil {
		return e
	}
	if _, e = io.WriteString(abandoned, get("/abandoned-pending", true)); e != nil {
		_ = abandoned.Close()
		return e
	}
	time.Sleep(20 * time.Millisecond)
	_ = abandoned.Close()
	for i := 0; i < 4; i++ {
		select {
		case e = <-result:
			if e != nil {
				return e
			}
		case <-time.After(time.Second):
			return errors.New("pending requests did not finish")
		}
	}
	elapsed := time.Since(start)
	time.Sleep(150 * time.Millisecond)
	after := fdCount(cmd.Process.Pid)
	fmt.Printf("pending_connect backlog_fillers=%d probe_timed_out=true concurrent_502=4 elapsed_ms=%.3f early_client_abandoned=true fd_before=%d fd_after=%d rss=%s\n", len(fillers), float64(elapsed)/float64(time.Millisecond), before, after, rss(cmd.Process.Pid))
	if elapsed >= 350*time.Millisecond {
		return errors.New("pending deadlines serialized or exceeded bounded concurrent budget")
	}
	if before < 0 || after < 0 || after > before {
		return errors.New("pending connection FD count did not return to idle baseline")
	}
	return nil
}
func readFile(path string) string {
	b, e := os.ReadFile(path)
	if e != nil {
		return "unavailable"
	}
	return strings.Join(strings.Fields(string(b)), " ")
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
func run() error {
	var reuse, piped, cap64, slowReuse, streamRes, streamReq, originReuse, asyncFailures, streamErrors bool
	flag.BoolVar(&reuse, "keepalive", false, "verify three sequential responses on one client socket")
	flag.BoolVar(&piped, "pipeline", false, "verify mixed GET/binary POST/HEAD/GET FIFO and partial surplus")
	flag.BoolVar(&cap64, "cap64", false, "verify exact 64 request lifetime cap")
	flag.BoolVar(&slowReuse, "slow-keepalive", false, "verify partial next message cannot block other peers")
	flag.BoolVar(&streamRes, "stream-response", false, "verify early origin response prefix")
	flag.BoolVar(&streamReq, "stream-request", false, "verify early client request prefix")
	flag.BoolVar(&streamErrors, "stream-errors", false, "verify late truncation and header-only oversized rejection")
	flag.BoolVar(&originReuse, "origin-reuse", false, "require exact same upstream connection on sequential reuse")
	flag.BoolVar(&asyncFailures, "async-failures", false, "verify reset/refused and saturated pending origin deadlines")
	flag.Parse()
	if flag.NArg() != 1 || !(reuse || piped || cap64 || slowReuse || streamRes || streamReq || asyncFailures || streamErrors) {
		return errors.New("usage: FeatureGate [features] gateway-binary")
	}
	if originReuse && !reuse {
		return errors.New("--origin-reuse requires --keepalive")
	}
	f := &fixture{paths: map[string]string{}, responseRelease: make(chan struct{}), requestSeen: make(chan bool, 1)}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	server := http.Server{Handler: http.HandlerFunc(f.handler), ReadHeaderTimeout: time.Second, ReadTimeout: timeout, WriteTimeout: timeout, MaxHeaderBytes: 16384, ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			f.mu.Lock()
			f.accept++
			f.mu.Unlock()
		}
	}}
	go server.Serve(listener)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, flag.Arg(0), "--listen", "127.0.0.1:0", "--upstream", listener.Addr().String(), "--host", "localhost", "--path", "/", "--mode", "event", "--slots", "32")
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
		fmt.Printf("child_cleanup rss=%s wait=%v cgroup_memory_events=%q\n", before, status, readFile("/sys/fs/cgroup/memory.events"))
	}()
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			l := strings.TrimSpace(scanner.Text())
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
		return errors.New("gateway startup timeout")
	}
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" {
		return errors.New("gateway did not bind bounded loopback")
	}
	time.Sleep(20 * time.Millisecond)
	initialFD := fdCount(cmd.Process.Pid)
	fmt.Printf("feature_gate_start rss=%s fd=%d cgroup_memory_events=%q\n", rss(cmd.Process.Pid), initialFD, readFile("/sys/fs/cgroup/memory.events"))
	if e = fast(addr, "/warmup"); e != nil {
		return e
	}
	if reuse {
		if e = keepalive(addr, f, originReuse); e != nil {
			return e
		}
	}
	if piped {
		if e = pipeline(addr); e != nil {
			return e
		}
	}
	if cap64 {
		if e = requestCap(addr, f); e != nil {
			return e
		}
	}
	if slowReuse {
		if e = slowKeepalive(addr); e != nil {
			return e
		}
	}
	if streamRes {
		if e = streamedResponse(addr, f); e != nil {
			return e
		}
	}
	if streamReq {
		if e = streamedRequest(addr, f); e != nil {
			return e
		}
	}
	if streamErrors {
		if e = streamFailures(addr, f); e != nil {
			return e
		}
	}
	if e = fast(addr, "/final"); e != nil {
		return e
	}
	if asyncFailures {
		if e = errorStatus(addr, "/reset-origin", 502); e != nil {
			return e
		}
		if e = fast(addr, "/after-origin-reset"); e != nil {
			return e
		}
		if e = server.Close(); e != nil {
			return e
		}
		if e = errorStatus(addr, "/refused-origin", 502); e != nil {
			return e
		}
		fmt.Println("async_origin_reset_502=true recovery=true refused_origin_502=true")
		if e = pendingGate(flag.Arg(0)); e != nil {
			return e
		}
	}
	time.Sleep(100 * time.Millisecond)
	finalFD := fdCount(cmd.Process.Pid)
	fmt.Printf("feature_gate_pass origin_connections=%d rss=%s fd_before=%d fd_after=%d cgroup_memory_events=%q\n", f.accepted(), rss(cmd.Process.Pid), initialFD, finalFD, readFile("/sys/fs/cgroup/memory.events"))
	if (streamRes || streamReq || streamErrors) && (initialFD < 0 || finalFD > initialFD) {
		return errors.New("stream test FD count did not return to idle baseline")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
