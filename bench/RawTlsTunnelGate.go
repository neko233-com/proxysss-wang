// Independent Go standard-library TLS1.3 peer; developer fixture only.
// No external endpoints, packages, credentials, system proxy or device.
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
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const wait = 5 * time.Second

func need(ok bool, message string) {
	if !ok {
		panic(message)
	}
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func task(fn func()) <-chan any {
	done := make(chan any, 1)
	go func() { defer func() { done <- recover() }(); fn() }()
	return done
}
func join(done <-chan any) {
	select {
	case problem := <-done:
		if problem != nil {
			panic(problem)
		}
	case <-time.After(10 * time.Second):
		panic("fixture task deadline")
	}
}
func fill(size int, seed byte) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i*31) ^ seed
	}
	return b
}
func exact(a, b []byte)              { need(bytes.Equal(a, b), "exact payload mismatch") }
func writeAll(w io.Writer, b []byte) { n, e := w.Write(b); must(e); need(n == len(b), "short write") }
func readAll(r io.Reader, limit int) []byte {
	b, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	must(e)
	need(len(b) <= limit, "unexpected surplus")
	return b
}
func cert(root, prefix string) (*tls.Config, string) {
	caKey, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	now := time.Now()
	ca := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "synthetic raw CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, e := x509.CreateCertificate(rand.Reader, &ca, &ca, &caKey.PublicKey, caKey)
	must(e)
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(e)
	leaf := x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDer, e := x509.CreateCertificate(rand.Reader, &leaf, &ca, &key.PublicKey, caKey)
	must(e)
	path := filepath.Join(root, prefix+".der")
	must(os.WriteFile(path, der, 0600))
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDer}, PrivateKey: key}}, MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13}, path
}

type gate struct {
	cmd      *exec.Cmd
	stopped  bool
	endpoint string
	marker   string
	stderr   bytes.Buffer
	done     chan error
	pipe     io.ReadCloser
}

func start(binary, root string, listener *net.TCPListener, ca, name string, extra ...string) *gate {
	g := &gate{marker: filepath.Join(root, "stop.marker"), done: make(chan error, 1)}
	_ = os.Remove(g.marker)
	args := []string{"--listen", "127.0.0.1:0", "--upstream", listener.Addr().String(), "--tls-name", name, "--tls-ca", ca, "--slots", "4", "--idle-ms", "4000", "--max-ms", "12000", "--handshake-ms", "1500", "--stop-file", "stop.marker"}
	// Only controlled fixture substitutions; no duplicate flags.
	for i := 0; i < len(extra); i += 2 {
		found := false
		for j := 0; j < len(args); j += 2 {
			if args[j] == extra[i] {
				args[j+1] = extra[i+1]
				found = true
				break
			}
		}
		need(found, "unsupported fixture setting")
	}
	g.cmd = exec.Command(binary, args...)
	g.cmd.Dir = root
	g.cmd.Env = []string{"CWANG=0", "PATH=", "HOME=" + root, "TMPDIR=" + root, "XDG_CACHE_HOME=" + root}
	pipe, e := g.cmd.StdoutPipe()
	must(e)
	g.pipe = pipe
	g.cmd.Stderr = &g.stderr
	must(g.cmd.Start())
	// Start the wait goroutine after reading the ready line; avoid racing
	// Cmd.Wait with the pipe reader.
	line := make(chan string, 1)
	go func() {
		s, e := bufio.NewReader(pipe).ReadString('\n')
		if e != nil {
			line <- ""
		} else {
			line <- s
		}
	}()
	select {
	case s := <-line:
		if !strings.HasPrefix(s, "ready 127.0.0.1:") {
			_ = g.cmd.Process.Kill()
			_ = g.cmd.Wait()
			panic("gateway readiness")
		}
		g.endpoint = strings.TrimSpace(strings.TrimPrefix(s, "ready "))
	case <-time.After(wait):
		_ = g.cmd.Process.Kill()
		_ = g.cmd.Wait()
		panic("gateway readiness deadline")
	}
	go func() { g.done <- g.cmd.Wait() }()
	return g
}
func (g *gate) close() string {
	if g.stopped {
		return g.stderr.String()
	}
	if e := os.WriteFile(g.marker, []byte("operator stop"), 0600); e != nil {
		g.abort()
		panic(e)
	}
	select {
	case e := <-g.done:
		g.stopped = true
		must(e)
	case <-time.After(wait):
		_ = g.cmd.Process.Kill()
		<-g.done
		g.stopped = true
		panic("gateway stop deadline")
	}
	_ = g.pipe.Close()
	_ = os.Remove(g.marker)
	return g.stderr.String()
}
func (g *gate) abort() {
	if !g.stopped {
		g.stopped = true
		_ = g.cmd.Process.Kill()
		select {
		case <-g.done:
		case <-time.After(wait):
		}
		_ = g.pipe.Close()
		_ = os.Remove(g.marker)
	}
}
func listener() *net.TCPListener {
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	must(e)
	must(l.SetDeadline(time.Now().Add(wait)))
	return l
}
func client(g *gate) *net.TCPConn {
	c, e := net.DialTimeout("tcp4", g.endpoint, wait)
	must(e)
	tcp := c.(*net.TCPConn)
	must(tcp.SetDeadline(time.Now().Add(wait)))
	return tcp
}

// This independent POSIX fixture sets receive capacity before the TCP SYN,
// not after window scaling is negotiated. No system/global setting changes.
func pressureClient(g *gate) *net.TCPConn {
	dialer := net.Dialer{Timeout: wait, Control: func(_, _ string, c syscall.RawConn) error {
		var socketErr error
		if err := c.Control(func(fd uintptr) {
			socketErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
			if socketErr != nil {
				return
			}
			var n int
			n, socketErr = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
			if socketErr == nil && (n <= 0 || n > 16384) {
				socketErr = errors.New("fixture receive buffer not bounded")
			}
		}); err != nil {
			return err
		}
		return socketErr
	}}
	conn, e := dialer.Dial("tcp4", g.endpoint)
	must(e)
	tcp := conn.(*net.TCPConn)
	must(tcp.SetDeadline(time.Now().Add(10 * time.Second)))
	return tcp
}

// Go TLS accepts a bare TCP EOF at a record boundary. Observe the actual
// underlying read independently: TLS EOF while no raw EOF was observed
// proves the peer processed a TLS close_notify, not a TCP EOF substitute.
type observedPeer struct {
	*net.TCPConn
	rawEOF atomic.Bool
}

func (c *observedPeer) Read(b []byte) (int, error) {
	n, e := c.TCPConn.Read(b)
	if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
		c.rawEOF.Store(true)
	}
	return n, e
}
func readNotified(t *tls.Conn, raw *observedPeer, limit int) []byte {
	b := readAll(t, limit)
	need(!raw.rawEOF.Load(), "TLS EOF was substituted by raw transport EOF")
	return b
}
func peer(l *net.TCPListener, conf *tls.Config) (*observedPeer, *tls.Conn) {
	c, e := l.AcceptTCP()
	must(e)
	must(c.SetDeadline(time.Now().Add(wait)))
	raw := &observedPeer{TCPConn: c}
	t := tls.Server(raw, conf)
	if e = t.Handshake(); e != nil {
		_ = c.Close()
		panic(e)
	}
	need(t.ConnectionState().NegotiatedProtocol == "", "unexpected ALPN")
	return raw, t
}
func report(g *gate, failures string, extra string) {
	logs := g.close()
	need(strings.Contains(logs, "failures="+failures+" ") && strings.Contains(logs, extra), "unexpected aggregate counters")
}
func half(binary, root, ca string, conf *tls.Config, originFirst bool) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost")
	defer g.abort()
	c := client(g)
	defer c.Close()
	up, down := fill(32768, 0x19), fill(32768, 0x91)
	done := task(func() {
		raw, t := peer(l, conf)
		defer raw.Close()
		if originFirst {
			writeAll(t, down)
			must(t.CloseWrite())
			exact(readNotified(t, raw, len(up)), up)
		} else {
			exact(readNotified(t, raw, len(up)), up)
			writeAll(t, down)
			must(t.CloseWrite())
		}
	})
	if originFirst {
		exact(readAll(c, len(down)), down)
		writeAll(c, up)
		must(c.CloseWrite())
	} else {
		writeAll(c, up)
		must(c.CloseWrite())
		exact(readAll(c, len(down)), down)
	}
	join(done)
	report(g, "0", "peer_eof=2 ")
}
func duplex(binary, root, ca string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost")
	defer g.abort()
	c := client(g)
	defer c.Close()
	up, down := fill(131072, 0x21), fill(131072, 0x81)
	done := task(func() {
		raw, t := peer(l, conf)
		defer raw.Close()
		sent := task(func() { writeAll(t, down); must(t.CloseWrite()) })
		exact(readNotified(t, raw, len(up)), up)
		join(sent)
	})
	sent := task(func() { writeAll(c, up); must(c.CloseWrite()) })
	exact(readAll(c, len(down)), down)
	join(sent)
	join(done)
	report(g, "0", "peer_eof=2 ")
}
func authFailure(binary, root, ca, name string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, name)
	defer g.abort()
	c := client(g)
	defer c.Close()
	_, _ = c.Write([]byte("synthetic only"))
	raw, e := l.AcceptTCP()
	must(e)
	defer raw.Close()
	must(raw.SetDeadline(time.Now().Add(wait)))
	t := tls.Server(raw, conf)
	need(t.Handshake() != nil, "bad identity unexpectedly authenticated")
	// Nothing can enter authenticated application data on failed handshake.
	b := make([]byte, 1)
	n, e := t.Read(b)
	need(n == 0 && e != nil, "application bytes after failed trust")
	n, e = c.Read(b)
	need(n == 0 && e != nil, "downstream not closed on trust failure")
	report(g, "1", "connected=0 ")
}
func truncation(binary, root, ca string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost")
	defer g.abort()
	c := client(g)
	defer c.Close()
	raw, t := peer(l, conf)
	writeAll(t, []byte("verified prefix"))
	must(raw.Close()) // no TLS close_notify
	b, e := io.ReadAll(io.LimitReader(c, 64))
	if e != nil {
		var ne net.Error
		need(errors.As(e, &ne) && !ne.Timeout(), "unexpected truncated downstream error")
	}
	need(bytes.HasPrefix([]byte("verified prefix"), b), "unverified/truncated surplus")
	report(g, "1", "connected=1 ")
}
func pressure(binary, root, ca string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost", "--idle-ms", "8000")
	defer g.abort()
	c := pressureClient(g)
	defer c.Close()
	raw, t := peer(l, conf)
	defer raw.Close()
	must(raw.SetWriteBuffer(4096))
	must(raw.SetDeadline(time.Now().Add(10 * time.Second)))
	payload := fill(524288, 0x53)
	begun := make(chan struct{})
	var sentBytes atomic.Int64
	finished := task(func() {
		for start := 0; start < len(payload); start += 16384 {
			end := start + 16384
			if end > len(payload) {
				end = len(payload)
			}
			writeAll(t, payload[start:end])
			sentBytes.Store(int64(end))
			if start == 0 {
				close(begun)
			}
		}
		must(t.CloseWrite())
	})
	select {
	case <-begun:
	case <-time.After(wait):
		panic("pressure producer start deadline")
	}
	// Observe an incomplete producer while the downstream is not reading,
	// and independently complete another slot before releasing pressure.
	select {
	case problem := <-finished:
		if problem != nil {
			panic(problem)
		}
		panic("pressure fixture did not block producer")
	case <-time.After(120 * time.Millisecond):
	}
	heldBefore := sentBytes.Load()
	need(heldBefore > 0 && heldBefore < int64(len(payload)), "pressure sender made no bounded partial progress")
	fast := client(g)
	defer fast.Close()
	r2, t2 := peer(l, conf)
	defer r2.Close()
	writeAll(fast, []byte("fast"))
	must(fast.CloseWrite())
	exact(readNotified(t2, r2, 4), []byte("fast"))
	writeAll(t2, []byte("reply"))
	must(t2.CloseWrite())
	exact(readAll(fast, 5), []byte("reply"))
	heldAfter := sentBytes.Load()
	need(heldAfter >= heldBefore && heldAfter < int64(len(payload)), "producer completed before downstream pressure release")
	fmt.Printf("pressure completed plaintext before/after independent peer=%d/%d of %d\n", heldBefore, heldAfter, len(payload))
	exact(readAll(c, len(payload)), payload)
	must(c.CloseWrite())
	exact(readNotified(t, raw, 0), nil)
	join(finished)
	need(sentBytes.Load() == int64(len(payload)), "producer not fully completed after relief")
	report(g, "0", "peer_eof=4 ")
}
func handshakeStall(binary, root, ca string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost", "--handshake-ms", "400")
	defer g.abort()
	stalled := client(g)
	defer stalled.Close()
	raw, e := l.AcceptTCP()
	must(e)
	defer raw.Close() // don't handshake
	fast := client(g)
	defer fast.Close()
	r2, t2 := peer(l, conf)
	defer r2.Close()
	writeAll(fast, []byte("fast"))
	must(fast.CloseWrite())
	exact(readNotified(t2, r2, 4), []byte("fast"))
	writeAll(t2, []byte("done"))
	must(t2.CloseWrite())
	exact(readAll(fast, 4), []byte("done"))
	b := make([]byte, 1)
	n, e := stalled.Read(b)
	need(n == 0 && e != nil, "stalled peer not retired")
	report(g, "0", "timeouts=1 ")
}
func cancel(binary, root, ca string, conf *tls.Config) {
	l := listener()
	defer l.Close()
	g := start(binary, root, l, ca, "localhost")
	defer g.abort()
	c := client(g)
	defer c.Close()
	raw, t := peer(l, conf)
	defer raw.Close()
	writeAll(c, []byte("x"))
	b := make([]byte, 1)
	_, e := io.ReadFull(t, b)
	must(e)
	exact(b, []byte("x"))
	logs := g.close()
	need(strings.Contains(logs, "raw_tls_tunnel stopped cancelled=1"), "active cancellation not observed")
}
func invalidCli(binary, root, ca string) {
	cases := [][]string{
		{"--listen", "0.0.0.0:0", "--upstream", "127.0.0.1:1", "--tls-name", "localhost", "--tls-ca", ca},
		{"--upstream", "https://127.0.0.1:1", "--tls-name", "localhost", "--tls-ca", ca},
		{"--upstream", "127.0.0.1:1"},
		{"--upstream", "127.0.0.1:1", "--upstream", "127.0.0.1:1", "--tls-name", "localhost", "--tls-ca", ca},
	}
	for _, args := range cases {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = root
		cmd.Env = []string{"CWANG=0", "PATH=", "HOME=" + root, "TMPDIR=" + root, "XDG_CACHE_HOME=" + root}
		out, err := cmd.CombinedOutput()
		var status *exec.ExitError
		need(errors.As(err, &status) && status.ExitCode() == 2 && ctx.Err() == nil && !bytes.Contains(out, []byte("ready ")), "invalid CLI admitted")
		cancel()
	}
}
func main() {
	need(len(os.Args) == 2 || (len(os.Args) == 3 && os.Args[2] == "pressure-tail"), "usage raw TLS gate <native binary> [pressure-tail]")
	binary, e := filepath.Abs(os.Args[1])
	must(e)
	root, e := os.MkdirTemp("", "raw-tls-gate-")
	must(e)
	defer os.RemoveAll(root)
	conf, ca := cert(root, "fixture")
	if len(os.Args) == 3 {
		pressure(binary, root, ca, conf)
		fmt.Println("PASS held producer and independent slot")
		handshakeStall(binary, root, ca, conf)
		fmt.Println("PASS handshake stall isolation")
		cancel(binary, root, ca, conf)
		fmt.Println("PASS owned marker cancellation")
		return
	}
	_, other := cert(root, "other")
	invalidCli(binary, root, ca)
	fmt.Println("PASS four invalid CLI refusals")
	half(binary, root, ca, conf, false)
	fmt.Println("PASS client-first half-close")
	half(binary, root, ca, conf, true)
	fmt.Println("PASS origin-first close_notify")
	duplex(binary, root, ca, conf)
	fmt.Println("PASS simultaneous duplex")
	authFailure(binary, root, other, "localhost", conf)
	fmt.Println("PASS wrong CA")
	authFailure(binary, root, ca, "wrong.example.test", conf)
	fmt.Println("PASS wrong name")
	truncation(binary, root, ca, conf)
	fmt.Println("PASS unauthenticated EOF")
	pressure(binary, root, ca, conf)
	fmt.Println("PASS held producer and independent slot")
	handshakeStall(binary, root, ca, conf)
	fmt.Println("PASS handshake stall isolation")
	cancel(binary, root, ca, conf)
	fmt.Println("PASS owned marker cancellation")
}
