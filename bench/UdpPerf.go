// Matched loopback UDP mixed persistent peers. No public bind or external data.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const peers = 32
const maxPacket = 4096
const maxPackets = 64
const maxCredit = 65536

var loopback = netip.MustParseAddr("127.0.0.1")

func udpSocket() (*net.UDPConn, error) {
	return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
}

type entry struct {
	link            *net.UDPConn
	peer            netip.AddrPort
	mu              sync.Mutex
	packets, credit int
}

func reference(upstream string) error {
	origin, e := netip.ParseAddrPort(upstream)
	if e != nil || origin.Addr() != loopback || origin.Port() == 0 {
		return errors.New("fixed IPv4 loopback upstream required")
	}
	listener, e := udpSocket()
	if e != nil {
		return e
	}
	defer listener.Close()
	fmt.Println("ready " + listener.LocalAddr().String())
	entries := map[netip.AddrPort]*entry{}
	defer func() {
		for _, x := range entries {
			_ = x.link.Close()
		}
	}()
	var data [maxPacket]byte
	for {
		n, _, flags, source, e := listener.ReadMsgUDPAddrPort(data[:], nil)
		if e != nil {
			return e
		}
		if flags&syscall.MSG_TRUNC != 0 || source.Addr() != loopback || source == origin || source.Port() == 0 || source == listener.LocalAddr().(*net.UDPAddr).AddrPort() {
			continue
		}
		x := entries[source]
		if x == nil {
			if len(entries) >= peers {
				continue
			}
			link, e := udpSocket()
			if e != nil {
				return e
			}
			x = &entry{link: link, peer: source}
			entries[source] = x
			go func(a *entry) {
				var reply [maxPacket]byte
				for {
					n, _, flags, actual, err := a.link.ReadMsgUDPAddrPort(reply[:], nil)
					if err != nil {
						return
					}
					if flags&syscall.MSG_TRUNC != 0 || actual != origin {
						continue
					}
					a.mu.Lock()
					allowed := a.packets > 0 && n <= a.credit
					if allowed {
						a.packets--
						a.credit -= n
					}
					a.mu.Unlock()
					if allowed {
						_, _ = listener.WriteToUDPAddrPort(reply[:n], a.peer)
					}
				}
			}(x)
		}
		x.mu.Lock()
		w, er := x.link.WriteToUDPAddrPort(data[:n], origin)
		if er == nil && w == n {
			x.packets = min(maxPackets, x.packets+1)
			x.credit = min(maxCredit, x.credit+n)
		}
		x.mu.Unlock()
	}
}

func startOrigin() (*net.UDPConn, error) {
	c, e := udpSocket()
	if e != nil {
		return nil, e
	}
	go func() {
		var b [maxPacket]byte
		// Each client id must retain its exact dedicated upstream source
		// throughout this run, including the post-measure idle probes.
		seen := map[uint64]netip.AddrPort{}
		for {
			n, _, flags, source, e := c.ReadMsgUDPAddrPort(b[:], nil)
			if e != nil {
				return
			}
			if flags&syscall.MSG_TRUNC == 0 && source.Addr() == loopback && n == 64 {
				id := binary.BigEndian.Uint64(b[:8])
				if id < 1 || id > peers {
					continue
				}
				prior, known := seen[id]
				if known && prior != source {
					continue
				}
				if !known {
					seen[id] = source
				}
				_, _ = c.WriteToUDPAddrPort(b[:n], source)
			}
		}
	}()
	return c, nil
}

type child struct {
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	endpoint netip.AddrPort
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
		if strings.HasPrefix(line, "ready ") {
			end, e := netip.ParseAddrPort(strings.TrimPrefix(line, "ready "))
			if e == nil && end.Addr() == loopback {
				return &child{cmd, cancel, end}, nil
			}
		}
	case <-time.After(3 * time.Second):
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	cancel()
	return nil, errors.New("gateway startup")
}
func (c *child) close() { _ = c.cmd.Process.Kill(); _ = c.cmd.Wait(); c.cancel() }
func rss(pid int) int64 {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "VmRSS:" {
			v, _ := strconv.ParseInt(f[1], 10, 64)
			return v
		}
	}
	return -1
}
func fd(pid int) int {
	x, e := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	if e != nil {
		return -1
	}
	return len(x)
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
	v, _ := strconv.ParseInt(f[12], 10, 64)
	return u + v
}
func memory() int64 {
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.current")
	v, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return v
}
func events() string {
	b, _ := os.ReadFile("/sys/fs/cgroup/memory.events")
	return strings.Join(strings.Fields(string(b)), " ")
}
func p99(v []time.Duration) float64 {
	if len(v) == 0 {
		return 0
	}
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return float64(v[(len(v)*99+99)/100-1]) / float64(time.Millisecond)
}

type client struct {
	conn    *net.UDPConn
	id, seq uint64
}

func (x *client) echo(gateway netip.AddrPort) error {
	var b, r [64]byte
	x.seq++
	binary.BigEndian.PutUint64(b[:8], x.id)
	binary.BigEndian.PutUint64(b[8:16], x.seq)
	for i := 16; i < len(b); i++ {
		b[i] = byte(i * 31)
	}
	_ = x.conn.SetDeadline(time.Now().Add(time.Second))
	n, e := x.conn.WriteToUDPAddrPort(b[:], gateway)
	if e != nil || n != 64 {
		return fmt.Errorf("send %d %v", n, e)
	}
	n, _, flags, actual, e := x.conn.ReadMsgUDPAddrPort(r[:], nil)
	if e != nil || n != 64 || flags&syscall.MSG_TRUNC != 0 || actual != gateway || !bytes.Equal(b[:], r[:]) {
		return fmt.Errorf("reply %d %v", n, e)
	}
	return nil
}

type sample struct {
	active, low []time.Duration
	errors      int
	elapsed     float64
}

func phase(gateway netip.AddrPort, clients []*client, duration time.Duration, halt *atomic.Bool) sample {
	start := time.Now()
	end := start.Add(duration)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var out sample
	for i, x := range clients[27:] {
		wg.Add(1)
		go func(id int, x *client) {
			defer wg.Done()
			v := make([]time.Duration, 0, 1024)
			next := start
			bad := 0
			for time.Now().Before(end) && !halt.Load() {
				if id < 4 {
					if time.Now().Before(next) {
						time.Sleep(time.Until(next))
					}
					if !time.Now().Before(end) {
						break
					}
					next = next.Add(100 * time.Millisecond)
				}
				before := time.Now()
				if e := x.echo(gateway); e != nil {
					bad++
					break
				}
				v = append(v, time.Since(before))
			}
			mu.Lock()
			if id < 4 {
				out.low = append(out.low, v...)
			} else {
				out.active = append(out.active, v...)
			}
			out.errors += bad
			mu.Unlock()
		}(i, x)
	}
	wg.Wait()
	out.elapsed = time.Since(start).Seconds()
	return out
}

type result struct {
	Mode       string  `json:"mode"`
	Round      int     `json:"round"`
	Seconds    float64 `json:"seconds"`
	Active     int     `json:"active_exact"`
	Rate       float64 `json:"active_msgs_s"`
	ActiveP99  float64 `json:"active_p99_ms"`
	Low        int     `json:"low_exact"`
	LowP99     float64 `json:"low_p99_ms"`
	Errors     int     `json:"errors"`
	CPU        float64 `json:"child_cpu_seconds"`
	CPUPercent float64 `json:"cpu_percent_one_core"`
	FDBefore   int     `json:"fd_before"`
	FDPeak     int     `json:"fd_peak"`
	FDAfter    int     `json:"fd_after_measure"`
	RSSBefore  int64   `json:"rss_before_kib"`
	RSSPeak    int64   `json:"rss_peak_kib"`
	RSSAfter   int64   `json:"rss_after_measure_kib"`
	Events     string  `json:"memory_events"`
}

func measure(binary, mode string, round int, hz float64) error {
	o, e := startOrigin()
	if e != nil {
		return e
	}
	defer o.Close()
	origin := o.LocalAddr().String()
	var proc *child
	if mode == "go" {
		proc, e = launch(os.Args[0], "reference", origin)
	} else {
		proc, e = launch(binary, "--upstream", origin, "--slots", "32", "--idle-ms", "30000")
	}
	if e != nil {
		return e
	}
	defer proc.close()
	pid := proc.cmd.Process.Pid
	out := result{Mode: mode, Round: round, FDBefore: fd(pid), RSSBefore: rss(pid)}
	var clients []*client
	defer func() {
		for _, x := range clients {
			_ = x.conn.Close()
		}
	}()
	for i := 0; i < peers; i++ {
		c, e := udpSocket()
		if e != nil {
			return e
		}
		x := &client{conn: c, id: uint64(i + 1)}
		clients = append(clients, x)
		if e = x.echo(proc.endpoint); e != nil {
			return e
		}
	}
	var halt atomic.Bool
	warm := phase(proc.endpoint, clients, 500*time.Millisecond, &halt)
	if warm.errors != 0 {
		return errors.New("warmup failed")
	}
	out.FDPeak = fd(pid)
	out.RSSPeak = rss(pid)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				out.FDPeak = max(out.FDPeak, fd(pid))
				out.RSSPeak = max(out.RSSPeak, rss(pid))
				if out.RSSPeak > 250*1024 || memory() > 300*1024*1024 {
					halt.Store(true)
				}
			}
		}
	}()
	before := ticks(pid)
	m := phase(proc.endpoint, clients, 8*time.Second, &halt)
	after := ticks(pid)
	close(done)
	wg.Wait()
	out.Seconds = m.elapsed
	out.Active = len(m.active)
	out.Rate = float64(out.Active) / out.Seconds
	out.ActiveP99 = p99(m.active)
	out.Low = len(m.low)
	out.LowP99 = p99(m.low)
	out.Errors = m.errors
	if before < 0 || after < before || halt.Load() {
		return errors.New("resource/accounting safety stop")
	}
	out.CPU = float64(after-before) / hz
	out.CPUPercent = out.CPU / out.Seconds * 100
	out.FDAfter = fd(pid)
	out.RSSAfter = rss(pid)
	out.Events = events()
	if out.Errors != 0 || out.Active == 0 || out.Low < 300 || !strings.Contains(out.Events, "oom 0") || !strings.Contains(out.Events, "oom_kill 0") {
		return fmt.Errorf("invalid workload %+v", out)
	}
	// Assert every idle association remained available and correct, without
	// recreating a packet or retrying after measured traffic.
	for _, x := range clients[:27] {
		if e = x.echo(proc.endpoint); e != nil {
			return e
		}
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
	return nil
}
func run(binary, baseline string) error {
	b, e := exec.Command("getconf", "CLK_TCK").Output()
	if e != nil {
		return e
	}
	hz, e := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
	if e != nil || hz <= 0 {
		return errors.New("CLK_TCK")
	}
	for r := 1; r <= 2; r++ {
		order := []string{"go", "wang"}
		if r == 2 {
			order = []string{"wang", "go"}
		}
		if baseline != "" {
			order = []string{"go", "baseline", "candidate"}
			if r == 2 {
				order = []string{"candidate", "baseline", "go"}
			}
		}
		for _, mode := range order {
			path := binary
			if mode == "baseline" {
				path = baseline
			}
			if e = measure(path, mode, r, hz); e != nil {
				return e
			}
		}
	}
	return nil
}
func main() {
	var e error
	if len(os.Args) == 3 && os.Args[1] == "reference" {
		e = reference(os.Args[2])
	} else if len(os.Args) == 2 {
		e = run(os.Args[1], "")
	} else if len(os.Args) == 3 {
		e = run(os.Args[1], os.Args[2])
	} else {
		e = errors.New("usage: UdpPerf relay [baseline-relay]")
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
