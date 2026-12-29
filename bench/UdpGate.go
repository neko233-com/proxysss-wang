// Independent Linux x64 loopback datagram relay gate, no external dependencies.
package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func require(ok bool, message string) {
	if !ok {
		panic(message)
	}
}
func peer() *net.UDPConn {
	c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require(e == nil, fmt.Sprint(e))
	return c
}
func send(c *net.UDPConn, dst *net.UDPAddr, data []byte) {
	n, e := c.WriteToUDP(data, dst)
	require(e == nil && n == len(data), fmt.Sprint("send ", n, " ", e))
}
func receive(c *net.UDPConn, data []byte, source *net.UDPAddr) *net.UDPAddr {
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	b := make([]byte, 65536)
	n, a, e := c.ReadFromUDP(b)
	require(e == nil && bytes.Equal(b[:n], data), fmt.Sprint("receive ", n, " ", e))
	if source != nil {
		require(source.String() == a.String(), "wrong source")
	}
	return a
}
func empty(c *net.UDPConn) {
	_ = c.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	b := make([]byte, 4096)
	_, _, e := c.ReadFromUDP(b)
	ne, ok := e.(net.Error)
	require(ok && ne.Timeout(), "unexpected datagram")
}
func address(c *net.UDPConn) *net.UDPAddr { return c.LocalAddr().(*net.UDPAddr) }
func exchange(c, origin *net.UDPConn, gateway, upstream *net.UDPAddr, data []byte) *net.UDPAddr {
	send(c, gateway, data)
	actual := receive(origin, data, upstream)
	send(origin, actual, data)
	receive(c, data, gateway)
	return actual
}
func bindable(a *net.UDPAddr, want bool) {
	c, e := net.ListenUDP("udp4", a)
	if c != nil {
		_ = c.Close()
	}
	require((e == nil) == want, fmt.Sprint("unexpected port state ", a, " ", e))
}
func run(binary string) {
	origin, a, b, c, wrong := peer(), peer(), peer(), peer(), peer()
	defer origin.Close()
	defer a.Close()
	defer b.Close()
	defer c.Close()
	defer wrong.Close()
	dir, e := os.MkdirTemp("", "udp-gate-")
	require(e == nil, fmt.Sprint(e))
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "--upstream", address(origin).String(), "--slots", "2", "--idle-ms", "1000", "--quarantine-ms", "1200", "--metrics-ms", "1000", "--stop-file", "stop.marker")
	child.Dir = dir
	var logs bytes.Buffer
	child.Stderr = &logs
	out, e := child.StdoutPipe()
	require(e == nil, fmt.Sprint(e))
	require(child.Start() == nil, "child start")
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	lines := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(out).ReadString('\n'); lines <- strings.TrimSpace(line) }()
	var line string
	select {
	case line = <-lines:
	case <-time.After(3 * time.Second):
		panic("ready timeout")
	}
	require(strings.HasPrefix(line, "ready 127.0.0.1:"), line)
	gateway, e := net.ResolveUDPAddr("udp4", strings.TrimPrefix(line, "ready "))
	require(e == nil, fmt.Sprint(e))
	data := bytes.Repeat([]byte{0, 255, 128, 7}, 1024)
	ua := exchange(a, origin, gateway, nil, data)
	ub := exchange(b, origin, gateway, nil, []byte{})
	require(ua.String() != ub.String() && ua.String() != gateway.String() && ub.String() != gateway.String(), "association identity")
	send(a, gateway, []byte("first"))
	receive(origin, []byte("first"), ua)
	send(b, gateway, []byte("second"))
	receive(origin, []byte("second"), ub)
	send(origin, ub, []byte("second"))
	receive(b, []byte("second"), gateway)
	send(origin, ua, []byte("first"))
	receive(a, []byte("first"), gateway)
	send(c, gateway, []byte("third"))
	empty(origin)
	send(origin, gateway, []byte("origin-as-client"))
	empty(origin)
	send(a, gateway, make([]byte, 4097))
	empty(origin)
	send(a, gateway, []byte("credit"))
	receive(origin, []byte("credit"), ua)
	send(wrong, ua, []byte("credit"))
	empty(a)
	send(origin, ua, make([]byte, 4097))
	empty(a)
	send(origin, ua, []byte("excess!"))
	empty(a)
	send(origin, ua, []byte("credit"))
	receive(a, []byte("credit"), gateway)
	send(origin, ua, []byte{})
	empty(a)
	exchange(b, origin, gateway, ub, []byte("renew"))
	time.Sleep(1120 * time.Millisecond)
	send(origin, ua, []byte("late"))
	send(origin, ub, []byte("late"))
	empty(a)
	empty(b)
	send(c, gateway, []byte("still-full"))
	empty(origin)
	bindable(ua, false)
	bindable(ub, false)
	time.Sleep(1250 * time.Millisecond)
	uc := exchange(c, origin, gateway, nil, []byte("new"))
	empty(a)
	empty(b)
	marker := filepath.Join(dir, "stop.marker")
	require(os.WriteFile(marker, []byte("operator"), 0600) == nil, "marker")
	require(child.Wait() == nil, "marker shutdown")
	require(strings.Contains(logs.String(), "udp stopped"), logs.String())
	fields := ""
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.HasPrefix(line, "udp_metrics ") {
			fields = line
		}
	}
	require(strings.Contains(fields, "forwarded=7 replied=7 oversized=2 denied=4 capacity_drops=2 send_drops=0"), fields)
	s, e := os.ReadFile(marker)
	require(e == nil && string(s) == "operator", "marker preserved")
	bindable(gateway, true)
	bindable(uc, true)
	fmt.Println("Linux UDP gate: 4096/zero datagrams, exact distinct peers and boundaries, wrong source/oversize/credit/capacity, finite quarantine/late-drop/reclaim, marker shutdown/rebind; " + fields)
}
func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: UdpGate relay")
		os.Exit(2)
	}
	defer func() {
		if err := recover(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}()
	run(os.Args[1])
}
