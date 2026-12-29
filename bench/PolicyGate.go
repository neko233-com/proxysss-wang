// PolicyGate checks a small loopback rate-admission/aggregate-counter contract.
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
	"time"
)

type receipt struct {
	path, method string
	body         []byte
}
type origin struct {
	mu       sync.Mutex
	requests []receipt
}

func (o *origin) handler(w http.ResponseWriter, r *http.Request) {
	b, e := io.ReadAll(io.LimitReader(r.Body, 1025))
	_ = r.Body.Close()
	if e != nil || len(b) > 1024 {
		http.Error(w, "fixture body invalid", 400)
		return
	}
	o.mu.Lock()
	o.requests = append(o.requests, receipt{r.URL.Path, r.Method, b})
	o.mu.Unlock()
	if r.URL.Path == "/api/stall" {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
		return
	}
	if r.URL.Path == "/api/reset" {
		h, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "fixture no hijacker", 500)
			return
		}
		c, _, e := h.Hijack()
		if e != nil {
			return
		}
		if tcp, ok := c.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = c.Close()
		return
	}
	w.Header().Set("Content-Length", "2")
	w.Header().Set("Connection", "close")
	_, _ = w.Write([]byte("ok"))
}
func (o *origin) snapshot() []receipt {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]receipt(nil), o.requests...)
}
func request(addr, path, method string, body []byte, status int) (http.Header, error) {
	c, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		return nil, e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	header := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", method, path, len(body))
	if _, e = c.Write(append([]byte(header), body...)); e != nil {
		return nil, e
	}
	reader := bufio.NewReader(c)
	r, e := http.ReadResponse(reader, &http.Request{Method: method})
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	payload, e := io.ReadAll(io.LimitReader(r.Body, 1024))
	if e != nil || r.StatusCode != status || !r.Close {
		return nil, fmt.Errorf("%s expected %d close got %d close=%t body=%q err=%v", path, status, r.StatusCode, r.Close, payload, e)
	}
	if method == "HEAD" {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		if _, e = reader.ReadByte(); !errors.Is(e, io.EOF) {
			return nil, fmt.Errorf("HEAD unexpectedly emitted response-body bytes (or never closed): %v", e)
		}
	} else if status == 200 && !bytes.Equal(payload, []byte("ok")) {
		return nil, errors.New("successful payload mismatch")
	}
	return r.Header, nil
}
func invalid(binary, upstream string, args []string, want string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	base := []string{"--listen", "127.0.0.1:0", "--upstream", upstream, "--host", "localhost", "--path", "/api"}
	cmd := exec.CommandContext(ctx, binary, append(base, args...)...)
	b, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(b), want) {
		return fmt.Errorf("invalid CLI did not fail closed: %v %q", e, b)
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
	enabled := flag.Bool("rate", false, "enable rate=1 burst=1 and metrics")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: PolicyGate [-rate] gateway-binary")
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	o := &origin{}
	server := http.Server{Handler: http.HandlerFunc(o.handler), ReadHeaderTimeout: time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second}
	go server.Serve(listener)
	defer server.Close()
	if *enabled {
		if e = invalid(flag.Arg(0), listener.Addr().String(), []string{"--mode", "serial", "--rate", "1", "--burst", "1"}, "require event mode"); e != nil {
			return e
		}
		if e = invalid(flag.Arg(0), listener.Addr().String(), []string{"--rate", "1"}, "rate"); e != nil {
			return e
		}
		if len(o.snapshot()) != 0 {
			return errors.New("invalid CLI reached origin")
		}
		fmt.Println("policy_invalid_cli serial_rate_rejected=true incomplete_rate_rejected=true")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	args := []string{"--listen", "127.0.0.1:0", "--upstream", listener.Addr().String(), "--host", "localhost", "--path", "/api", "--mode", "event", "--slots", "2"}
	if *enabled {
		args = append(args, "--rate", "1", "--burst", "1", "--metrics-ms", "1000")
	}
	cmd := exec.CommandContext(ctx, flag.Arg(0), args...)
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	stderr, e := cmd.StderrPipe()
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
		fmt.Printf("policy_child_cleanup rss=%s wait=%v events=%q\n", before, status, events())
	}()
	ready := make(chan string, 1)
	metric := make(chan string, 16)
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
	go func() {
		scan := bufio.NewScanner(stderr)
		for scan.Scan() {
			l := strings.TrimSpace(scan.Text())
			if strings.HasPrefix(l, "metrics ") {
				select {
				case metric <- l:
				default:
				}
			} else {
				fmt.Fprintln(os.Stderr, l)
			}
		}
	}()
	var addr string
	select {
	case addr = <-ready:
	case <-time.After(5 * time.Second):
		return errors.New("policy gateway startup timeout")
	}
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" {
		return errors.New("gateway not bounded loopback")
	}
	time.Sleep(20 * time.Millisecond)
	initialFD := fd(cmd.Process.Pid)
	fmt.Printf("policy_gate_start enabled=%t fd=%d rss=%s events=%q\n", *enabled, initialFD, rss(cmd.Process.Pid), events())
	if !*enabled {
		for _, path := range []string{"/api/one", "/api/two"} {
			if _, e = request(addr, path, "GET", nil, 200); e != nil {
				return e
			}
		}
		if got := o.snapshot(); len(got) != 2 || got[0].path != "/api/one" || got[1].path != "/api/two" {
			return errors.New("default-off origin count mismatch")
		}
		time.Sleep(50 * time.Millisecond)
		fmt.Printf("policy_default_off exact_responses=2 origin_requests=2 fd=%d rss=%s events=%q\n", fd(cmd.Process.Pid), rss(cmd.Process.Pid), events())
		return nil
	}
	if _, e = request(addr, "/other", "GET", nil, 404); e != nil {
		return e
	}
	if _, e = request(addr, "/api/first", "GET", nil, 200); e != nil {
		return e
	}
	headers, e := request(addr, "/api/limited", "HEAD", nil, 429)
	if e != nil {
		return e
	}
	retry := headers.Get("Retry-After")
	if retry != "1" {
		return fmt.Errorf("expected exact Retry-After: 1, got %q", retry)
	}
	fmt.Printf("policy_rate_limit head_status=429 no_body=true retry_after=%q\n", retry)
	if got := o.snapshot(); len(got) != 1 || got[0].path != "/api/first" {
		return errors.New("rejected or limited attempt reached origin")
	}
	time.Sleep(1100 * time.Millisecond)
	if _, e = request(addr, "/api/reset", "POST", []byte("abc"), 502); e != nil {
		return e
	}
	time.Sleep(1100 * time.Millisecond)
	if _, e = request(addr, "/api/last", "POST", []byte("xy"), 200); e != nil {
		return e
	}
	expected := map[string]string{"requests": "5", "admitted": "3", "limited": "1", "rejected": "1", "completed": "2", "failures": "1", "request_body_bytes": "5", "completed_response_body_bytes": "4", "status_2xx": "2", "status_3xx": "0", "status_4xx": "0", "status_5xx": "0", "active_connections": "0", "peak_connections": "1", "connection_capacity": "2"}
	deadline := time.After(3 * time.Second)
	var final string
	for final == "" {
		select {
		case l := <-metric:
			values := map[string]string{}
			for _, word := range strings.Fields(strings.TrimPrefix(l, "metrics ")) {
				key, value, ok := strings.Cut(word, "=")
				if ok {
					values[key] = value
				}
			}
			if values["completed"] == "2" && values["failures"] == "1" {
				for key, want := range expected {
					if values[key] != want {
						return fmt.Errorf("counter %s expected %s got %s: %s", key, want, values[key], l)
					}
				}
				final = l
			}
		case <-deadline:
			return errors.New("final aggregate metrics snapshot missing")
		}
	}
	got := o.snapshot()
	if len(got) != 3 || got[0].path != "/api/first" || got[0].method != "GET" || got[1].path != "/api/reset" || got[1].method != "POST" || !bytes.Equal(got[1].body, []byte("abc")) || got[2].path != "/api/last" || got[2].method != "POST" || !bytes.Equal(got[2].body, []byte("xy")) {
		return fmt.Errorf("origin admitted records mismatch: %+v", got)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, e = request(addr, "/api/stall", "GET", nil, 502); e != nil {
		return e
	}
	timeoutDeadline := time.After(3 * time.Second)
	var timeoutLine string
	for timeoutLine == "" {
		select {
		case l := <-metric:
			values := map[string]string{}
			for _, word := range strings.Fields(strings.TrimPrefix(l, "metrics ")) {
				k, v, ok := strings.Cut(word, "=")
				if ok {
					values[k] = v
				}
			}
			if values["admitted_timeouts"] == "1" {
				if values["failures"] != "2" || values["completed"] != "2" {
					return fmt.Errorf("incorrect timeout metrics: %s", l)
				}
				var latency int
				for k, v := range values {
					if strings.HasPrefix(k, "latency_ms_") {
						n, err := strconv.Atoi(v)
						if err != nil {
							return err
						}
						latency += n
					}
				}
				if latency != 2 {
					return fmt.Errorf("latency count expected 2: %s", l)
				}
				timeoutLine = l
			}
		case <-timeoutDeadline:
			return errors.New("admitted deadline metrics missing")
		}
	}
	if got := o.snapshot(); len(got) != 4 || got[3].path != "/api/stall" {
		return fmt.Errorf("deadline origin record mismatch: %+v", got)
	}
	fmt.Println(timeoutLine)
	time.Sleep(100 * time.Millisecond)
	finalFD := fd(cmd.Process.Pid)
	fmt.Printf("%s\npolicy_gate_pass origin_requests=4 admitted_deadline=true reset_post_once=true refill=true fd_before=%d fd_after=%d rss=%s events=%q\n", final, initialFD, finalFD, rss(cmd.Process.Pid), events())
	if finalFD < 0 || initialFD < 0 || finalFD > initialFD {
		return errors.New("policy gateway FD count not reclaimed")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
