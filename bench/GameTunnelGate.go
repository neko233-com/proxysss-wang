// Fixed-route persistent game transport acceptance and matched Go reference.
// No TLS, no application services, no external traffic.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const capacity = 32
const window = 65536

var message = bytes.Repeat([]byte{0, 255, 128, 42}, 16)
var duplex = bytes.Repeat([]byte{0, 255, 128, 42}, 65536)    // 256 KiB
var slowWindow = bytes.Repeat([]byte{7, 0, 255, 128}, 16384) // 64 KiB fixed
const slowChunks = 512                                       // 32 MiB bounded transfer, no body-sized allocation
type readerOnly struct{ io.Reader }
type writerOnly struct{ io.Writer }

func reference(upstream string) error {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer ln.Close()
	fmt.Println("ready " + ln.Addr().String())
	sem := make(chan struct{}, capacity)
	for {
		sem <- struct{}{}
		c, e := ln.Accept()
		if e != nil {
			<-sem
			return e
		}
		go func() {
			defer func() { _ = c.Close(); <-sem }()
			origin, e := net.DialTimeout("tcp4", upstream, 100*time.Millisecond)
			if e != nil {
				return
			}
			defer origin.Close()
			// Same explicit small-window bound; wrappers suppress optimized
			// io.Copy TCP splice/ReaderFrom paths.
			deadline := time.Now().Add(30 * time.Second)
			_ = c.SetDeadline(deadline)
			_ = origin.SetDeadline(deadline)
			done := make(chan error, 2)
			copyOne := func(dst, src net.Conn) {
				_, e := io.CopyBuffer(writerOnly{dst}, readerOnly{src}, make([]byte, window))
				if e == nil {
					e = dst.(*net.TCPConn).CloseWrite()
				}
				done <- e
			}
			go copyOne(origin, c)
			go copyOne(c, origin)
			if e = <-done; e != nil {
				_ = c.Close()
				_ = origin.Close()
			}
			<-done
		}()
	}
}

type origin struct {
	listener net.Listener
	accepted atomic.Int64
	live     atomic.Int64
	slowDone atomic.Int64
	halfDone atomic.Int64
}

func startOrigin() (*origin, error) {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	o := &origin{listener: ln}
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			o.accepted.Add(1)
			o.live.Add(1)
			go o.handle(c)
		}
	}()
	return o, nil
}
func (o *origin) handle(c net.Conn) {
	defer func() { _ = c.Close(); o.live.Add(-1) }()
	_ = c.SetDeadline(time.Now().Add(35 * time.Second))
	var mode [1]byte
	if _, e := io.ReadFull(c, mode[:]); e != nil {
		return
	}
	switch mode[0] {
	case 'E':
		var b [64]byte
		for {
			_, e := io.ReadFull(c, b[:])
			if e != nil {
				_ = c.(*net.TCPConn).CloseWrite()
				return
			}
			if !bytes.Equal(b[:], message) {
				return
			}
			if e = put(c, b[:]); e != nil {
				return
			}
		}
	case 'S':
		_ = c.(*net.TCPConn).SetWriteBuffer(4096)
		sent := true
		for i := 0; i < slowChunks; i++ {
			if put(c, slowWindow) != nil {
				sent = false
				break
			}
		}
		if sent {
			o.slowDone.Add(1)
		}
		_, _ = io.Copy(io.Discard, c)
	case 'F':
		b, e := io.ReadAll(io.LimitReader(c, int64(len(duplex)+1)))
		if e != nil || !bytes.Equal(b, duplex) {
			return
		}
		if put(c, duplex) == nil && c.(*net.TCPConn).CloseWrite() == nil {
			o.halfDone.Add(1)
		}
	case 'R':
		if put(c, message) != nil || c.(*net.TCPConn).CloseWrite() != nil {
			return
		}
		b, e := io.ReadAll(io.LimitReader(c, int64(len(duplex)+1)))
		if e == nil && bytes.Equal(b, duplex) {
			o.halfDone.Add(1)
		}
	}
}
func put(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, e := w.Write(b)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func waitFor(test func() bool, limit time.Duration) bool {
	until := time.Now().Add(limit)
	for time.Now().Before(until) {
		if test() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return test()
}

type child struct {
	cmd    *exec.Cmd
	addr   string
	cancel context.CancelFunc
}

func launch(path string, args ...string) (*child, error) {
	return launchIn(path, "", args...)
}
func launchIn(path, dir string, args ...string) (*child, error) {
	return launchWithEnv(path, dir, nil, args...)
}
func launchWithEnv(path, dir string, env []string, args ...string) (*child, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stderr = os.Stderr
	out, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		cancel()
		return nil, e
	}
	lines := make(chan string, 1)
	go func() {
		r := bufio.NewReader(out)
		s, _ := r.ReadString('\n')
		lines <- strings.TrimSpace(s)
		_, _ = io.Copy(io.Discard, r)
	}()
	select {
	case s := <-lines:
		if strings.HasPrefix(s, "ready 127.0.0.1:") {
			return &child{cmd, strings.TrimPrefix(s, "ready "), cancel}, nil
		}
	case <-time.After(5 * time.Second):
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	cancel()
	return nil, errors.New("child startup failed")
}
func (c *child) close() { _ = c.cmd.Process.Kill(); _ = c.cmd.Wait(); c.cancel() }
func dial(addr string, slow bool) (*net.TCPConn, error) {
	d := net.Dialer{Timeout: 2 * time.Second}
	if slow {
		d.Control = func(_, _ string, raw syscall.RawConn) error {
			var e error
			err := raw.Control(func(fd uintptr) { e = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096) })
			if err != nil {
				return err
			}
			return e
		}
	}
	c, e := d.Dial("tcp4", addr)
	if e != nil {
		return nil, e
	}
	return c.(*net.TCPConn), nil
}
func readEqual(c net.Conn, data []byte) error {
	b := make([]byte, len(data))
	_, e := io.ReadFull(c, b)
	if e != nil || !bytes.Equal(b, data) {
		return fmt.Errorf("byte mismatch %d: %v", len(data), e)
	}
	return nil
}
func halfGate(binary string, o *origin) error {
	c, e := launch(binary, "--upstream", o.listener.Addr().String(), "--slots", "4")
	if e != nil {
		return e
	}
	defer c.close()
	before := o.halfDone.Load()
	f, e := dial(c.addr, false)
	if e != nil {
		return e
	}
	_ = f.SetDeadline(time.Now().Add(4 * time.Second))
	if e = put(f, append([]byte{'F'}, duplex...)); e != nil {
		return e
	}
	_ = f.CloseWrite()
	if e = readEqual(f, duplex); e != nil {
		return e
	}
	one := make([]byte, 1)
	if n, e := f.Read(one); n != 0 || !errors.Is(e, io.EOF) {
		return fmt.Errorf("forward FIN: %d %v", n, e)
	}
	_ = f.Close()
	r, e := dial(c.addr, false)
	if e != nil {
		return e
	}
	_ = r.SetDeadline(time.Now().Add(4 * time.Second))
	_ = put(r, []byte{'R'})
	if e = readEqual(r, message); e != nil {
		return e
	}
	if n, e := r.Read(one); n != 0 || !errors.Is(e, io.EOF) {
		return fmt.Errorf("reverse FIN: %d %v", n, e)
	}
	if e = put(r, duplex); e != nil {
		return e
	}
	_ = r.CloseWrite()
	_ = r.Close()
	if !waitFor(func() bool { return o.halfDone.Load() == before+2 }, time.Second) {
		return errors.New("reverse bytes after origin FIN not received")
	}
	fmt.Println("Linux TCP half-close: 256 KiB reverse bytes after client FIN and origin FIN both exact")
	return nil
}
func rss(pid int) int64 {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "VmRSS:" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			return n
		}
	}
	return -1
}
func fd(pid int) int {
	e, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if err != nil {
		return -1
	}
	return len(e)
}
func ticks(pid int) int64 {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return -1
	}
	s := string(b)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return -1
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 13 {
		return -1
	}
	u, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	return u + st
}
func memoryCurrent() int64 {
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.current")
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}
func events() string {
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.events")
	return strings.Join(strings.Fields(string(b)), " ")
}

type sample struct {
	active, low []time.Duration
	errors      int
	elapsed     float64
}

func phase(active *net.TCPConn, low []*net.TCPConn, duration time.Duration, halt *atomic.Bool) sample {
	start := time.Now()
	end := start.Add(duration)
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := sample{}
	run := func(c *net.TCPConn, interval time.Duration, isActive bool) {
		defer wg.Done()
		var samples []time.Duration
		bad := 0
		next := start
		var response [64]byte
		for time.Now().Before(end) && !halt.Load() {
			if interval > 0 {
				if time.Now().Before(next) {
					time.Sleep(time.Until(next))
				}
				if !time.Now().Before(end) {
					break
				}
				next = next.Add(interval)
			}
			now := time.Now()
			_ = c.SetDeadline(now.Add(2 * time.Second))
			if e := put(c, message); e != nil {
				bad++
				break
			}
			if _, e := io.ReadFull(c, response[:]); e != nil || !bytes.Equal(response[:], message) {
				bad++
				break
			}
			samples = append(samples, time.Since(now))
		}
		mu.Lock()
		if isActive {
			out.active = append(out.active, samples...)
		} else {
			out.low = append(out.low, samples...)
		}
		out.errors += bad
		mu.Unlock()
	}
	wg.Add(1)
	go run(active, 0, true)
	for _, c := range low {
		wg.Add(1)
		go run(c, 100*time.Millisecond, false)
	}
	wg.Wait()
	out.elapsed = time.Since(start).Seconds()
	return out
}
func quantile(values []time.Duration, p int) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return float64(values[(len(values)*p+99)/100-1]) / float64(time.Millisecond)
}

type measurement struct {
	Mode           string  `json:"mode"`
	Round          int     `json:"round"`
	Seconds        float64 `json:"seconds"`
	ActiveMessages int     `json:"active_messages"`
	ActiveRate     float64 `json:"active_messages_per_second"`
	ActiveP99      float64 `json:"active_p99_ms"`
	LowMessages    int     `json:"low_rate_messages"`
	LowP99         float64 `json:"low_rate_p99_ms"`
	Errors         int     `json:"errors"`
	CPUSeconds     float64 `json:"child_cpu_seconds"`
	CPUPercent     float64 `json:"child_cpu_percent_one_core"`
	FDBefore       int     `json:"fd_before"`
	FDSessions     int     `json:"fd_sessions"`
	FDPeak         int     `json:"fd_peak"`
	FDAfter        int     `json:"fd_after"`
	RSSBefore      int64   `json:"rss_before_kib"`
	RSSSessions    int64   `json:"rss_sessions_kib"`
	RSSPeak        int64   `json:"rss_peak_kib"`
	RSSAfter       int64   `json:"rss_after_kib"`
	Events         string  `json:"memory_events"`
}

type ownTrace struct{ library, file string }

var traceNames = []string{"poll_calls", "poll_records", "poll_ready", "epoll_waits", "epoll_events", "epoll_add", "epoll_mod", "epoll_del", "recv_calls", "recv_bytes", "recv_eof", "recv_again", "recv_error", "send_calls", "send_bytes", "send_again", "send_error", "clock_calls"}

func traceSnapshot(path string) ([]uint64, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	if len(b) != 4096 || binary.LittleEndian.Uint64(b[:8]) != 0x50524f5859434e54 {
		return nil, errors.New("invalid own trace counter page")
	}
	values := make([]uint64, len(traceNames))
	for i := range values {
		values[i] = binary.LittleEndian.Uint64(b[8+i*8 : 16+i*8])
	}
	return values, nil
}

func measure(binary, mode string, round int, o *origin, hz float64) error {
	return measureWithTrace(binary, mode, round, o, hz, nil)
}
func measureWithTrace(binary, mode string, round int, o *origin, hz float64, trace *ownTrace) error {
	base := o.accepted.Load()
	slowBase := o.slowDone.Load()
	var c *child
	var e error
	if mode == "go" {
		c, e = launch(os.Args[0], "reference", o.listener.Addr().String())
	} else if trace != nil {
		// Explicit only for this exact child. The fixture and Go reference
		// never inherit the preload and no other process is instrumented.
		env := append(os.Environ(), "LD_PRELOAD="+trace.library, "PROXY_OWN_TRACE_FILE="+trace.file)
		c, e = launchWithEnv(binary, "", env, "--upstream", o.listener.Addr().String(), "--slots", "32", "--idle-ms", "30000", "--lifetime-ms", "300000")
	} else {
		c, e = launch(binary, "--upstream", o.listener.Addr().String(), "--slots", "32", "--idle-ms", "30000", "--lifetime-ms", "300000")
	}
	if e != nil {
		return e
	}
	defer c.close()
	pid := c.cmd.Process.Pid
	result := measurement{Mode: mode, Round: round, FDBefore: fd(pid), RSSBefore: rss(pid)}
	conns := []*net.TCPConn{}
	defer func() {
		for _, x := range conns {
			_ = x.Close()
		}
	}()
	for i := 0; i < capacity; i++ {
		x, e := dial(c.addr, i >= 25 && i < 27)
		if e != nil {
			return e
		}
		conns = append(conns, x)
	}
	if !waitFor(func() bool { return o.accepted.Load() == base+capacity }, 2*time.Second) {
		return fmt.Errorf("expected 32 established origins, got %d", o.accepted.Load()-base)
	}
	// 25 idle, two downstream-stalled, four at 10 msgs/s, one active.
	for i := 25; i < 27; i++ {
		_ = conns[i].SetDeadline(time.Now().Add(25 * time.Second))
		if e = put(conns[i], []byte{'S'}); e != nil {
			return e
		}
	}
	for i := 27; i < 32; i++ {
		if e = put(conns[i], []byte{'E'}); e != nil {
			return e
		}
	}
	if o.slowDone.Load() != slowBase {
		return fmt.Errorf("%s R%d: slow fixture did not create pressure", mode, round)
	}
	var halt atomic.Bool
	warm := phase(conns[31], conns[27:31], 500*time.Millisecond, &halt)
	if warm.errors != 0 {
		return errors.New("warmup error")
	}
	result.FDSessions = fd(pid)
	result.RSSSessions = rss(pid)
	result.FDPeak = result.FDSessions
	result.RSSPeak = result.RSSSessions
	var initial, final []uint64
	if trace != nil {
		initial, e = traceSnapshot(trace.file)
		if e != nil {
			return e
		}
	}
	beforeTicks := ticks(pid)
	done := make(chan struct{})
	var sampler sync.WaitGroup
	sampler.Add(1)
	go func() {
		defer sampler.Done()
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if n := fd(pid); n > result.FDPeak {
					result.FDPeak = n
				}
				if n := rss(pid); n > result.RSSPeak {
					result.RSSPeak = n
				}
				if result.RSSPeak > 250*1024 || memoryCurrent() > 300*1024*1024 {
					halt.Store(true)
				}
			}
		}
	}()
	measured := phase(conns[31], conns[27:31], 8*time.Second, &halt)
	close(done)
	sampler.Wait()
	afterTicks := ticks(pid)
	if trace != nil {
		final, e = traceSnapshot(trace.file)
		if e != nil {
			return e
		}
	}
	result.Seconds = measured.elapsed
	result.ActiveMessages = len(measured.active)
	result.LowMessages = len(measured.low)
	result.Errors = measured.errors
	result.ActiveRate = float64(result.ActiveMessages) / result.Seconds
	result.ActiveP99 = quantile(measured.active, 99)
	result.LowP99 = quantile(measured.low, 99)
	if beforeTicks < 0 || afterTicks < beforeTicks {
		return errors.New("CPU accounting unavailable")
	}
	result.CPUSeconds = float64(afterTicks-beforeTicks) / hz
	result.CPUPercent = result.CPUSeconds / result.Seconds * 100
	if o.slowDone.Load() != slowBase {
		return fmt.Errorf("%s R%d: slow peer pressure released during measurement (completed %d of 2)", mode, round, o.slowDone.Load()-slowBase)
	}
	if halt.Load() || result.Errors != 0 || result.LowMessages < 300 || result.ActiveMessages == 0 {
		return fmt.Errorf("invalid message gate: %+v", result)
	}
	// Release after measurement, allowing larger client receive socket
	// buffers only now. Verify with one reusable small pattern buffer.
	slowResult := make(chan error, 2)
	for i := 25; i < 27; i++ {
		go func(c *net.TCPConn) {
			_ = c.SetReadBuffer(256 * 1024)
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			b := make([]byte, len(slowWindow))
			for j := 0; j < slowChunks; j++ {
				if _, e := io.ReadFull(c, b); e != nil || !bytes.Equal(b, slowWindow) {
					slowResult <- fmt.Errorf("stalled payload mismatch: %v", e)
					return
				}
			}
			slowResult <- nil
		}(conns[i])
	}
	for i := 0; i < 2; i++ {
		if e = <-slowResult; e != nil {
			return e
		}
	}
	if !waitFor(func() bool { return o.slowDone.Load() == slowBase+2 }, time.Second) {
		return errors.New("stalled origin sends incomplete")
	}
	for _, x := range conns {
		_ = x.Close()
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, 2*time.Second) {
		return errors.New("origin sessions not reclaimed")
	}
	time.Sleep(250 * time.Millisecond)
	result.FDAfter = fd(pid)
	result.RSSAfter = rss(pid)
	result.Events = events()
	// Poll can hold one duplicate listener descriptor while waiting.
	if result.FDAfter < 0 || result.FDAfter > result.FDBefore+1 {
		return fmt.Errorf("FDs not reclaimed: %+v", result)
	}
	if !strings.Contains(result.Events, "oom 0") || !strings.Contains(result.Events, "oom_kill 0") {
		return fmt.Errorf("memory events: %s", result.Events)
	}
	b, _ := json.Marshal(result)
	fmt.Println(string(b))
	if trace != nil {
		counters := map[string]uint64{}
		for i, name := range traceNames {
			if final[i] < initial[i] {
				return errors.New("counter regressed")
			}
			counters[name] = final[i] - initial[i]
		}
		if counters["recv_calls"] == 0 || counters["send_calls"] == 0 || counters["recv_bytes"] == 0 || counters["send_bytes"] == 0 {
			return errors.New("interposer missed socket calls")
		}
		if mode == "trace-epoll" && (counters["epoll_waits"] == 0 || counters["poll_calls"] != 0) {
			return errors.New("wrong readiness path")
		}
		if mode == "trace-portable" && (counters["poll_calls"] == 0 || counters["epoll_waits"] != 0) {
			return errors.New("wrong readiness path")
		}
		report := map[string]any{"kind": "own_libc_counter_diagnostic", "mode": mode, "active_messages": result.ActiveMessages, "low_rate_messages": result.LowMessages, "counts": counters}
		encoded, _ := json.Marshal(report)
		fmt.Println(string(encoded))
	}
	return nil
}

func wsFrame(op byte, payload []byte, masked bool) []byte {
	b := []byte{0x80 | op}
	mask := byte(0)
	if masked {
		mask = 128
	}
	n := len(payload)
	if n < 126 {
		b = append(b, mask|byte(n))
	} else if n < 65536 {
		b = append(b, mask|126, byte(n>>8), byte(n))
	} else {
		b = append(b, mask|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(n))
		b = append(b, size[:]...)
	}
	if masked {
		k := []byte{1, 2, 3, 4}
		b = append(b, k...)
		for i, x := range payload {
			b = append(b, x^k[i%4])
		}
	} else {
		b = append(b, payload...)
	}
	return b
}
func wsRead(r io.Reader, wantMask bool) (byte, []byte, error) {
	var h [2]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return 0, nil, e
	}
	if (h[1]&128 != 0) != wantMask {
		return 0, nil, errors.New("mask")
	}
	n := uint64(h[1] & 127)
	if n == 126 {
		var b [2]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		if _, e := io.ReadFull(r, b[:]); e != nil {
			return 0, nil, e
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > uint64(len(duplex)) {
		return 0, nil, errors.New("frame cap fixture")
	}
	var key [4]byte
	if wantMask {
		if _, e := io.ReadFull(r, key[:]); e != nil {
			return 0, nil, e
		}
	}
	data := make([]byte, n)
	if _, e := io.ReadFull(r, data); e != nil {
		return 0, nil, e
	}
	if wantMask {
		for i := range data {
			data[i] ^= key[i%4]
		}
	}
	return h[0] & 15, data, nil
}
func wsGate(binaryPath string) error {
	ln, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer ln.Close()
	result := make(chan error, 1)
	go func() {
		c, e := ln.Accept()
		if e != nil {
			result <- e
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(4 * time.Second))
		r := bufio.NewReader(c)
		req, e := http.ReadRequest(r)
		if e != nil {
			result <- e
			return
		}
		if req.URL.Path != "/game/raw" || req.Host != ln.Addr().String() || req.Header.Get("Sec-WebSocket-Extensions") != "" {
			result <- errors.New("upgrade rewrite mismatch")
			return
		}
		hash := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		accept := base64.StdEncoding.EncodeToString(hash[:])
		header := []byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\nSec-WebSocket-Protocol: game\r\n\r\n")
		if e = put(c, append(header, wsFrame(2, message, false)...)); e != nil {
			result <- e
			return
		}
		op, data, e := wsRead(r, true)
		if e != nil || op != 2 || !bytes.Equal(data, duplex) {
			result <- fmt.Errorf("masked binary: %v", e)
			return
		}
		if e = put(c, wsFrame(2, data, false)); e != nil {
			result <- e
			return
		}
		op, data, e = wsRead(r, true)
		if e != nil || op != 8 {
			result <- fmt.Errorf("close frame: %v", e)
			return
		}
		if e = put(c, wsFrame(8, data, false)); e != nil {
			result <- e
			return
		}
		_ = c.(*net.TCPConn).CloseWrite()
		b, e := io.ReadAll(r)
		if e != nil || len(b) != 0 {
			result <- errors.New("WS reverse FIN")
			return
		}
		result <- nil
	}()
	p, e := launch(binaryPath, "--upstream", ln.Addr().String(), "--slots", "4", "--path", "/game")
	if e != nil {
		return e
	}
	defer p.close()
	c, e := dial(p.addr, false)
	if e != nil {
		return e
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	head := "GET /game/raw HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: game\r\nSec-WebSocket-Extensions: permessage-deflate\r\n\r\n"
	if e = put(c, []byte(head)); e != nil {
		return e
	}
	r := bufio.NewReader(c)
	resp, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil || resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" || resp.Header.Get("Sec-WebSocket-Protocol") != "game" {
		return fmt.Errorf("upgrade response: %v", e)
	}
	op, data, e := wsRead(r, false)
	if e != nil || op != 2 || !bytes.Equal(data, message) {
		return errors.New("early frame")
	}
	if e = put(c, wsFrame(2, duplex, true)); e != nil {
		return e
	}
	op, data, e = wsRead(r, false)
	if e != nil || op != 2 || !bytes.Equal(data, duplex) {
		return errors.New("WS exact binary echo")
	}
	if e = put(c, wsFrame(8, []byte{3, 232}, true)); e != nil {
		return e
	}
	op, data, e = wsRead(r, false)
	if e != nil || op != 8 || !bytes.Equal(data, []byte{3, 232}) {
		return errors.New("WS close frame")
	}
	if _, e = r.ReadByte(); !errors.Is(e, io.EOF) {
		return fmt.Errorf("WS origin FIN: %v", e)
	}
	_ = c.CloseWrite()
	select {
	case e = <-result:
		if e != nil {
			return e
		}
	case <-time.After(3 * time.Second):
		return errors.New("WS origin completion")
	}
	fmt.Println("Linux WebSocket: verified 101/accept/subprotocol, early frame, masked 256 KiB binary exact both directions, close/FIN")
	return nil
}

// Targeted actual opt-in lifecycle. Uses only fixture-owned cwd, one
// configured origin, finite logical slots and small binary messages.
func readinessLifecycle(binary string, o *origin) error {
	root, e := os.MkdirTemp("", "proxy-ready-lifecycle-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(root)
	marker := filepath.Join(root, "ready.stop")
	base := []string{"--upstream", o.listener.Addr().String(), "--slots", "1", "--drain-file", "ready.stop"}
	before := o.accepted.Load()
	occupied, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer occupied.Close()
	cfg := exec.Command(binary, "--check-config", "--listen", occupied.Addr().String(), "--upstream", o.listener.Addr().String())
	cfg.Dir = root
	report, e := cfg.Output()
	if e != nil {
		return e
	}
	var fields map[string]any
	if e = json.Unmarshal(report, &fields); e != nil || fields["ok"] != true || fields["readiness_backend"] != "epoll" || fields["network_verified"] != false || fields["bind_verified"] != false || o.accepted.Load() != before {
		return errors.New("readiness config-only policy")
	}
	cfg = exec.Command(binary, "--check-config", "--upstream", o.listener.Addr().String(), "--slots", "1", "--slots", "2")
	cfg.Dir = root
	if e = cfg.Run(); e == nil {
		return errors.New("readiness duplicate config allowed")
	}
	p, e := launchIn(binary, root, append(append([]string{}, base...), "--idle-ms", "500", "--drain-ms", "150")...)
	if e != nil {
		return e
	}
	defer p.close()
	first, e := dial(p.addr, false)
	if e != nil {
		return e
	}
	defer first.Close()
	if !waitFor(func() bool { return o.accepted.Load() == before+1 }, time.Second) {
		return errors.New("first origin not admitted")
	}
	next, e := dial(p.addr, false)
	if e != nil {
		return e
	}
	defer next.Close()
	_ = next.SetDeadline(time.Now().Add(3 * time.Second))
	if e = put(next, append([]byte{'E'}, message...)); e != nil {
		return e
	}
	time.Sleep(75 * time.Millisecond)
	if o.accepted.Load() != before+1 {
		return errors.New("full slot admitted another origin")
	}
	if e = readEqual(next, message); e != nil {
		return fmt.Errorf("reuse after idle deadline: %w", e)
	}
	_ = first.SetDeadline(time.Now().Add(time.Second))
	var one [1]byte
	if n, re := first.Read(one[:]); n != 0 || !errors.Is(re, io.EOF) {
		return fmt.Errorf("idle close: %d %v", n, re)
	}
	if o.accepted.Load() != before+2 {
		return errors.New("slot reuse origin count")
	}
	_ = next.Close()
	if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) {
		return errors.New("idle/reuse origins not reclaimed")
	}
	if e = os.WriteFile(marker, []byte("operator"), 0600); e != nil {
		return e
	}
	if e = p.cmd.Wait(); e != nil {
		return fmt.Errorf("idle drain exit: %w", e)
	}
	if b, re := os.ReadFile(marker); re != nil || string(b) != "operator" {
		return errors.New("marker changed")
	}
	if e = os.Remove(marker); e != nil {
		return e
	}
	before = o.accepted.Load()
	forced, e := launchIn(binary, root, append(append([]string{}, base...), "--idle-ms", "5000", "--drain-ms", "150")...)
	if e != nil {
		return e
	}
	defer forced.close()
	held, e := dial(forced.addr, false)
	if e != nil {
		return e
	}
	defer held.Close()
	_ = held.SetDeadline(time.Now().Add(3 * time.Second))
	if e = put(held, append([]byte{'E'}, message...)); e != nil {
		return e
	}
	if e = readEqual(held, message); e != nil {
		return e
	}
	// Invalid no-follow marker also initiates fail-closed bounded drain.
	if e = os.Symlink("missing-never-followed", marker); e != nil {
		return e
	}
	notAdmitted := waitFor(func() bool {
		c, err := dial(forced.addr, false)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	}, time.Second)
	if !notAdmitted {
		return errors.New("draining listener still admitted")
	}
	if e = forced.cmd.Wait(); e != nil {
		return fmt.Errorf("forced drain exit: %w", e)
	}
	if _, e = held.Read(one[:]); e == nil {
		return errors.New("forced drain retained active stream")
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) || o.accepted.Load() != before+1 {
		return errors.New("forced drain replay or leak")
	}
	link, e := os.Readlink(marker)
	if e != nil || link != "missing-never-followed" {
		return errors.New("invalid marker not retained")
	}
	fmt.Println("Linux readiness: checked config-only/no origin, duplicate reject, one-slot admission, idle reuse, both marker drains, no replay, exact cleanup")
	return nil
}

func readyGate(candidate, portable, ws string) error {
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.listener.Close()
	if e = halfGate(candidate, o); e != nil {
		return e
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) {
		return errors.New("candidate half-close origin leak")
	}
	if e = readinessLifecycle(candidate, o); e != nil {
		return e
	}
	if e = halfGate(portable, o); e != nil {
		return e
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) {
		return errors.New("portable half-close origin leak")
	}
	return wsGate(ws)
}

// Diagnostic only: libc interposition affects timings, and Go's direct
// runtime syscalls bypass libc. Print exact counts for the two owned GNU
// children; Go workload accounting only. Counter path belongs to the fixture.
func readyTrace(epoll, portable, library string) error {
	root, e := os.MkdirTemp("", "proxy-own-trace-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(root)
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.listener.Close()
	b, e := exec.Command("getconf", "CLK_TCK").Output()
	if e != nil {
		return e
	}
	hz, e := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if e != nil || hz <= 0 {
		return errors.New("CLK_TCK unavailable")
	}
	if e = measure(epoll, "go", 1, o, hz); e != nil {
		return e
	}
	if e = measureWithTrace(portable, "trace-portable", 1, o, hz, &ownTrace{library, filepath.Join(root, "portable.counter")}); e != nil {
		return e
	}
	return measureWithTrace(epoll, "trace-epoll", 1, o, hz, &ownTrace{library, filepath.Join(root, "epoll.counter")})
}

func readyAB(candidate, portable, original string) error {
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.listener.Close()
	b, e := exec.Command("getconf", "CLK_TCK").Output()
	if e != nil {
		return e
	}
	hz, e := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if e != nil || hz <= 0 {
		return errors.New("CLK_TCK unavailable")
	}
	for round := 1; round <= 2; round++ {
		order := []string{"go", "original", "portable", "candidate"}
		if round == 2 {
			order = []string{"candidate", "portable", "original", "go"}
		}
		for _, mode := range order {
			path := candidate
			if mode == "portable" {
				path = portable
			}
			if mode == "original" {
				path = original
			}
			if e = measure(path, mode, round, o, hz); e != nil {
				return e
			}
		}
	}
	return nil
}

func run(tunnelPath, wsPath, baselinePath string) error {
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.listener.Close()
	if e = halfGate(tunnelPath, o); e != nil {
		return e
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) {
		return errors.New("half-close origin not reclaimed")
	}
	if baselinePath != "" {
		if e = halfGate(baselinePath, o); e != nil {
			return e
		}
		if !waitFor(func() bool { return o.live.Load() == 0 }, time.Second) {
			return errors.New("baseline half-close origin not reclaimed")
		}
	}
	if e = wsGate(wsPath); e != nil {
		return e
	}
	b, e := exec.Command("getconf", "CLK_TCK").Output()
	if e != nil {
		return e
	}
	hz, e := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if e != nil || hz <= 0 {
		return errors.New("CLK_TCK unavailable")
	}
	for round := 1; round <= 2; round++ {
		order := []string{"go", "wang"}
		if round == 2 {
			order = []string{"wang", "go"}
		}
		if baselinePath != "" {
			order = []string{"go", "baseline", "candidate"}
			if round == 2 {
				order = []string{"candidate", "baseline", "go"}
			}
		}
		for _, mode := range order {
			path := tunnelPath
			if mode == "baseline" {
				path = baselinePath
			}
			if e = measure(path, mode, round, o, hz); e != nil {
				return e
			}
		}
	}
	return nil
}

// Mac diagnostic only: sample the fixture-owned gateway PID while the
// same bounded 32-peer load is active. Samples include blocking time, not
// on-CPU cycles or an uninstrumented performance comparison.
func profileMac(binary, output string) error {
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		return errors.New("sample path must be new")
	}
	if _, err := os.Stat("/usr/bin/sample"); err != nil {
		return errors.New("macOS sample unavailable")
	}
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.listener.Close()
	c, e := launch(binary, "--upstream", o.listener.Addr().String(), "--slots", "32", "--idle-ms", "30000", "--lifetime-ms", "300000")
	if e != nil {
		return e
	}
	defer c.close()
	conns := []*net.TCPConn{}
	defer func() {
		for _, x := range conns {
			_ = x.Close()
		}
	}()
	for i := 0; i < capacity; i++ {
		x, e := dial(c.addr, i >= 25 && i < 27)
		if e != nil {
			return e
		}
		conns = append(conns, x)
	}
	if !waitFor(func() bool { return o.accepted.Load() == capacity }, 2*time.Second) {
		return fmt.Errorf("profile expected32 origins got%d", o.accepted.Load())
	}
	for i := 25; i < 27; i++ {
		_ = conns[i].SetDeadline(time.Now().Add(25 * time.Second))
		if e = put(conns[i], []byte{'S'}); e != nil {
			return e
		}
	}
	for i := 27; i < 32; i++ {
		if e = put(conns[i], []byte{'E'}); e != nil {
			return e
		}
	}
	var halt atomic.Bool
	warm := phase(conns[31], conns[27:31], 500*time.Millisecond, &halt)
	if warm.errors != 0 || o.slowDone.Load() != 0 {
		return errors.New("profile warmup or pressure invalid")
	}
	// Never resolve by executable name; only this exact running child PID.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	sampler := exec.CommandContext(ctx, "/usr/bin/sample", strconv.Itoa(c.cmd.Process.Pid), "3", "1", "-file", output)
	sampler.Stdout = os.Stderr
	sampler.Stderr = os.Stderr
	if e = sampler.Start(); e != nil {
		return e
	}
	done := make(chan error, 1)
	go func() { done <- sampler.Wait() }()
	load := phase(conns[31], conns[27:31], 5*time.Second, &halt)
	if e = <-done; e != nil {
		return fmt.Errorf("owned child sampling failed: %w", e)
	}
	if halt.Load() || load.errors != 0 || len(load.active) == 0 || len(load.low) < 160 || o.slowDone.Load() != 0 {
		return errors.New("sample load or pressure invalid")
	}
	slowResult := make(chan error, 2)
	for i := 25; i < 27; i++ {
		go func(x *net.TCPConn) {
			_ = x.SetReadBuffer(256 * 1024)
			_ = x.SetDeadline(time.Now().Add(10 * time.Second))
			b := make([]byte, len(slowWindow))
			for j := 0; j < slowChunks; j++ {
				if _, e := io.ReadFull(x, b); e != nil || !bytes.Equal(b, slowWindow) {
					slowResult <- fmt.Errorf("profile stalled payload mismatch: %v", e)
					return
				}
			}
			slowResult <- nil
		}(conns[i])
	}
	for i := 0; i < 2; i++ {
		if e = <-slowResult; e != nil {
			return e
		}
	}
	if !waitFor(func() bool { return o.slowDone.Load() == 2 }, time.Second) {
		return errors.New("profile stalled sends incomplete")
	}
	for _, x := range conns {
		_ = x.Close()
	}
	if !waitFor(func() bool { return o.live.Load() == 0 }, 2*time.Second) {
		return errors.New("profile origins not reclaimed")
	}
	fmt.Printf("Mac bounded sample diagnostic: own child only, active=%d low=%d errors=%d stalled=2 exact/reclaimed; no QPS or CPU parity claim\n", len(load.active), len(load.low), load.errors)
	return nil
}
func main() {
	var e error
	if len(os.Args) == 5 && os.Args[1] == "ready-trace" {
		e = readyTrace(os.Args[2], os.Args[3], os.Args[4])
	} else if len(os.Args) == 5 && os.Args[1] == "ready-gate" {
		e = readyGate(os.Args[2], os.Args[3], os.Args[4])
	} else if len(os.Args) == 5 && os.Args[1] == "ready-ab" {
		e = readyAB(os.Args[2], os.Args[3], os.Args[4])
	} else if len(os.Args) == 4 && os.Args[1] == "profile-mac" {
		e = profileMac(os.Args[2], os.Args[3])
	} else if len(os.Args) == 3 && os.Args[1] == "reference" {
		e = reference(os.Args[2])
	} else if len(os.Args) == 3 {
		e = run(os.Args[1], os.Args[2], "")
	} else if len(os.Args) == 4 {
		e = run(os.Args[1], os.Args[2], os.Args[3])
	} else {
		e = errors.New("usage: GameTunnelGate tunnel websocket [baseline-tunnel]")
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
