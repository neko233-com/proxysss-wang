package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var payload = bytes.Repeat([]byte("0123456789abcdef"), 64)

func client() *http.Client {
	return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true, Proxy: nil, MaxResponseHeaderBytes: 16 * 1024}}
}
func once(c *http.Client, base string) bool {
	req, e := http.NewRequest("GET", base+"/bench", nil)
	if e != nil {
		return false
	}
	req.Host = "localhost"
	req.Close = true
	r, e := c.Do(req)
	if e != nil {
		return false
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 1025))
	return e == nil && r.StatusCode == 200 && r.ContentLength == 1024 && bytes.Equal(b, payload)
}
func rss(pid int) int64 {
	p, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if e != nil {
		return 0
	}
	for _, l := range strings.Split(string(p), "\n") {
		fields := strings.Fields(l)
		if len(fields) >= 2 && fields[0] == "VmRSS:" {
			n, _ := strconv.ParseInt(fields[1], 10, 64)
			return n
		}
	}
	return 0
}

type result struct {
	Mode        string  `json:"mode"`
	Concurrency int     `json:"concurrency"`
	Seconds     float64 `json:"seconds"`
	Passed      int     `json:"passed"`
	Errors      int     `json:"errors"`
	RPS         float64 `json:"successful_rps"`
	P50         float64 `json:"p50_ms"`
	P95         float64 `json:"p95_ms"`
	P99         float64 `json:"p99_ms"`
	PeakRSSKiB  int64   `json:"sampled_peak_rss_kib"`
	SafetyStop  bool    `json:"safety_stop"`
}

func phase(base, mode string, n int, pid int, duration time.Duration, report bool) int {
	c := client()
	var wg sync.WaitGroup
	var mu sync.Mutex
	var samples []time.Duration
	errors := 0
	start := time.Now()
	stop := start.Add(duration)
	var peak int64
	var safety atomic.Bool
	var sampler sync.WaitGroup
	done := make(chan struct{})
	if pid > 0 {
		sampler.Add(1)
		go func() {
			defer sampler.Done()
			t := time.NewTicker(50 * time.Millisecond)
			defer t.Stop()
			for {
				x := rss(pid)
				if x > peak {
					peak = x
				}
				if x > 250*1024 || memoryCurrent() > 300*1024*1024 {
					safety.Store(true)
				}
				select {
				case <-done:
					return
				case <-t.C:
				}
			}
		}()
	}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := make([]time.Duration, 0, 512)
			bad := 0
			for time.Now().Before(stop) && !safety.Load() {
				t := time.Now()
				if once(c, base) {
					local = append(local, time.Since(t))
				} else {
					bad++
					time.Sleep(time.Millisecond)
				}
			}
			mu.Lock()
			samples = append(samples, local...)
			errors += bad
			mu.Unlock()
		}()
	}
	wg.Wait()
	elapsed := time.Since(start).Seconds()
	close(done)
	sampler.Wait()
	if !report {
		if safety.Load() {
			return errors + 1
		}
		return errors
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	p := func(percent int) float64 {
		if len(samples) == 0 {
			return 0
		}
		idx := (len(samples)*percent+99)/100 - 1
		return float64(samples[idx]) / float64(time.Millisecond)
	}
	r := result{mode, n, elapsed, len(samples), errors, float64(len(samples)) / elapsed, p(50), p(95), p(99), peak, safety.Load()}
	b, _ := json.Marshal(r)
	fmt.Println(string(b))
	if safety.Load() {
		return errors + 1
	}
	return errors
}
func memoryCurrent() int64 {
	b, e := os.ReadFile("/sys/fs/cgroup/memory.current")
	if e != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}
func memoryEvents() string {
	b, e := os.ReadFile("/sys/fs/cgroup/memory.events")
	if e != nil {
		return "unavailable"
	}
	return strings.Join(strings.Fields(string(b)), " ")
}
func diagnose(base string, pid int) bool {
	c := client()
	before := rss(pid)
	fmt.Printf("diagnostic_start rss_kib=%d container_memory_bytes=%d events=%q\n", before, memoryCurrent(), memoryEvents())
	if before == 0 {
		return false
	}
	done := 0
	peak := before
	deadline := time.Now().Add(20 * time.Second)
	for _, target := range []int{100, 1000, 5000} {
		for done < target {
			if time.Now().After(deadline) || !once(c, base) {
				fmt.Printf("diagnostic_failed completed=%d rss_kib=%d events=%q\n", done, rss(pid), memoryEvents())
				return false
			}
			done++
			if done%100 == 0 {
				now := rss(pid)
				if now > peak {
					peak = now
				}
				if now == 0 || now > 250*1024 || memoryCurrent() > 300*1024*1024 {
					fmt.Printf("diagnostic_safety_stop completed=%d rss_kib=%d peak_rss_kib=%d container_memory_bytes=%d events=%q\n", done, now, peak, memoryCurrent(), memoryEvents())
					return false
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
		now := rss(pid)
		if now > peak {
			peak = now
		}
		fmt.Printf("diagnostic_stage completed=%d idle_rss_kib=%d peak_rss_kib=%d container_memory_bytes=%d events=%q\n", done, now, peak, memoryCurrent(), memoryEvents())
		if now == 0 {
			return false
		}
	}
	return true
}
func slowSmoke(addr string) bool {
	slow, err := net.DialTimeout("tcp4", addr, 2*time.Second)
	if err != nil {
		return false
	}
	defer slow.Close()
	_ = slow.SetDeadline(time.Now().Add(5 * time.Second))
	_, err = io.WriteString(slow, "GET /bench HTTP/1.1\r\nHost: localhost\r\n")
	if err != nil {
		return false
	}
	// The partial header deliberately holds one slot while a peer completes.
	time.Sleep(30 * time.Millisecond)
	start := time.Now()
	fast := once(client(), "http://"+addr)
	elapsed := time.Since(start)
	if !fast || elapsed >= 1500*time.Millisecond {
		fmt.Printf("slow_smoke_failed peer_ok=%t peer_ms=%.3f\n", fast, float64(elapsed)/float64(time.Millisecond))
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(slow, 4096))
	timeout := strings.HasPrefix(string(raw), "HTTP/1.1 400 ")
	fmt.Printf("slow_smoke peer_ms=%.3f slow_received_400=%t read_error=%v\n", float64(elapsed)/float64(time.Millisecond), timeout, err)
	return timeout && err == nil && once(client(), "http://"+addr)
}
func main() {
	if len(os.Args) > 1 && os.Args[1] == "reference" {
		u, _ := url.Parse("http://" + os.Args[2])
		ln, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			panic(e)
		}
		p := httputil.NewSingleHostReverseProxy(u)
		p.Transport = &http.Transport{DisableKeepAlives: true, DisableCompression: true, Proxy: nil, MaxResponseHeaderBytes: 16 * 1024}
		original := p.Director
		p.Director = func(r *http.Request) { original(r); r.Host = "localhost"; r.Close = true }
		s := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "localhost" {
				http.Error(w, "bad host", 400)
				return
			}
			w.Header().Set("Connection", "close")
			p.ServeHTTP(w, r)
		}), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, MaxHeaderBytes: 16 * 1024}
		s.SetKeepAlivesEnabled(false)
		fmt.Println("ready " + ln.Addr().String())
		panic(s.Serve(ln))
	}
	if len(os.Args) < 2 {
		panic("usage: bench gateway-binary [--rss-diagnose] [--gateway-mode event|serial] [--slots 1..32] [--slow-smoke] [--repeat 1..2] [--sustained-ms 15000..30000]")
	}
	diagnostic, slow := false, false
	gatewayMode := ""
	slots := 0
	repeat := 1
	sustained := time.Duration(0)
	for i := 2; i < len(os.Args); i++ {
		switch os.Args[i] {
		case "--rss-diagnose":
			diagnostic = true
		case "--slow-smoke":
			slow = true
		case "--gateway-mode":
			i++
			if i >= len(os.Args) || (os.Args[i] != "event" && os.Args[i] != "serial") {
				panic("invalid gateway mode")
			}
			gatewayMode = os.Args[i]
		case "--repeat":
			i++
			if i >= len(os.Args) {
				panic("missing repeat")
			}
			repeat, _ = strconv.Atoi(os.Args[i])
			if repeat < 1 || repeat > 2 {
				panic("invalid repeat")
			}
		case "--sustained-ms":
			i++
			if i >= len(os.Args) {
				panic("missing duration")
			}
			ms, _ := strconv.Atoi(os.Args[i])
			if ms < 15000 || ms > 30000 {
				panic("invalid sustained duration")
			}
			sustained = time.Duration(ms) * time.Millisecond
		case "--slots":
			i++
			if i >= len(os.Args) {
				panic("missing slots")
			}
			slots, _ = strconv.Atoi(os.Args[i])
			if slots < 1 || slots > 32 {
				panic("invalid slots")
			}
		default:
			panic("unknown benchmark option")
		}
	}
	if diagnostic && (repeat != 1 || sustained > 0) {
		panic("diagnostic cannot combine throughput repeats")
	}
	if slow && (!diagnostic || gatewayMode != "event") {
		panic("--slow-smoke requires --rss-diagnose --gateway-mode event")
	}
	if slots > 0 && gatewayMode != "event" {
		panic("--slots requires event mode")
	}

	direct, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		panic(e)
	}
	upstream := direct.Addr().String()
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bench" || r.Method != "GET" {
			http.Error(w, "bad request", 400)
			return
		}
		w.Header().Set("Content-Length", "1024")
		w.Header().Set("Connection", "close")
		_, _ = w.Write(payload)
	}), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second, MaxHeaderBytes: 16 * 1024}
	server.SetKeepAlivesEnabled(false)
	go server.Serve(direct)
	defer server.Close()
	failed := false
	if !diagnostic {
		for _, n := range []int{1, 8, 32} {
			if phase("http://"+upstream, "direct", n, 0, 500*time.Millisecond, false) > 0 {
				failed = true
			}
			if phase("http://"+upstream, "direct", n, 0, 2*time.Second, true) > 0 {
				failed = true
			}
		}
	}
	modes := []string{"go-reference", "wang"}
	if diagnostic {
		modes = []string{"wang"}
	}
	for _, mode := range modes {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second+time.Duration(repeat-1)*8*time.Second+sustained)
		command := exec.CommandContext(ctx, os.Args[0], "reference", upstream)
		if mode == "wang" {
			args := []string{"--listen", "127.0.0.1:0", "--upstream", upstream, "--host", "localhost", "--path", "/"}
			if gatewayMode != "" {
				args = append(args, "--mode", gatewayMode)
			}
			if slots > 0 {
				args = append(args, "--slots", strconv.Itoa(slots))
			}
			command = exec.CommandContext(ctx, os.Args[1], args...)
			fmt.Printf("wang_gateway_mode=%s slots=%d\n", gatewayMode, slots)
		}
		command.Stderr = os.Stderr
		out, e := command.StdoutPipe()
		if e != nil {
			panic(e)
		}
		if e = command.Start(); e != nil {
			panic(e)
		}
		func() {
			defer cancel()
			defer func() {
				pre := rss(command.Process.Pid)
				eventsBefore := memoryEvents()
				_ = command.Process.Kill()
				status := command.Wait()
				fmt.Fprintf(os.Stderr, "child_cleanup mode=%s pre_kill_rss_kib=%d wait=%v events_before=%q events_after=%q\n", mode, pre, status, eventsBefore, memoryEvents())
			}()
			lines := bufio.NewScanner(out)
			ready := make(chan string, 1)
			go func() {
				for lines.Scan() {
					l := strings.TrimSpace(lines.Text())
					if strings.HasPrefix(l, "ready ") {
						select {
						case ready <- strings.TrimSpace(strings.TrimPrefix(l, "ready ")):
						default:
						}
					}
				}
			}()
			var addr string
			select {
			case addr = <-ready:
			case <-time.After(5 * time.Second):
				panic(mode + " startup timeout")
			}
			host, port, e := net.SplitHostPort(addr)
			if e != nil || host != "127.0.0.1" || port == "0" {
				panic("not a bounded loopback listener: " + addr)
			}
			if !once(client(), "http://"+addr) {
				panic(mode + " failed correctness")
			}
			if diagnostic {
				if slow && !slowSmoke(addr) {
					failed = true
					return
				}
				if !diagnose("http://"+addr, command.Process.Pid) {
					failed = true
				}
				return
			}
			for round := 1; round <= repeat; round++ {
				label := mode
				if repeat > 1 {
					label = fmt.Sprintf("%s-r%d", mode, round)
				}
				for _, n := range []int{1, 8, 32} {
					if phase("http://"+addr, label, n, command.Process.Pid, 500*time.Millisecond, false) > 0 {
						failed = true
						return
					}
					if phase("http://"+addr, label, n, command.Process.Pid, 2*time.Second, true) > 0 {
						failed = true
						return
					}
					if rss(command.Process.Pid) == 0 {
						fmt.Fprintln(os.Stderr, mode+" process missing or no RSS; remaining concurrency skipped")
						failed = true
						return
					}
				}
			}
			if sustained > 0 {
				before := rss(command.Process.Pid)
				if phase("http://"+addr, mode+"-sustained", 32, command.Process.Pid, 500*time.Millisecond, false) > 0 {
					failed = true
					return
				}
				if phase("http://"+addr, mode+"-sustained", 32, command.Process.Pid, sustained, true) > 0 {
					failed = true
					return
				}
				time.Sleep(500 * time.Millisecond)
				fmt.Printf("sustained_receipt mode=%s before_rss_kib=%d idle_rss_kib=%d container_memory_bytes=%d events=%q\n", mode, before, rss(command.Process.Pid), memoryCurrent(), memoryEvents())
			}

		}()
	}
	if failed {
		os.Exit(1)
	}
}
