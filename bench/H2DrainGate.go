// Operator marker drain on fixed H2C or dual TLS H2. Real local peers.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

func protocols(secure bool) *http.Protocols {
	p := new(http.Protocols)
	if secure {
		p.SetHTTP2(true)
	} else {
		p.SetUnencryptedHTTP2(true)
	}
	return p
}
func client(secure bool) (*http.Client, *http.Transport, error) {
	t := &http.Transport{Protocols: protocols(secure)}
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
	return &http.Client{Transport: t}, t, nil
}

type process struct {
	cmd          *exec.Cmd
	lines        chan string
	address, dir string
	done         chan error
}

func start(ctx context.Context, bin, origin string, secure bool, force bool, stale string) (*process, error) {
	dir, e := os.MkdirTemp("", "h2drain-agent-")
	if e != nil {
		return nil, e
	}
	marker := filepath.Join(dir, "drain.marker")
	if stale == "file" {
		e = os.WriteFile(marker, nil, 0600)
	} else if stale == "symlink" {
		e = os.Symlink("does-not-exist", marker)
	}
	if e != nil {
		os.RemoveAll(dir)
		return nil, e
	}
	ms := "3000"
	if force {
		ms = "300"
	}
	args := []string{"127.0.0.1:0", origin}
	if secure {
		for _, name := range []string{"server.der", "server-key.der", "ca.der"} {
			b, e := os.ReadFile("/cert/" + name)
			if e != nil {
				os.RemoveAll(dir)
				return nil, e
			}
			if e = os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
				os.RemoveAll(dir)
				return nil, e
			}
		}
		args = append(args, "server.der", "server-key.der", "ca.der", "localhost")
	}
	args = append(args, "--drain-file", "drain.marker", "--drain-ms", ms)
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		os.RemoveAll(dir)
		return nil, e
	}
	stderr, e := cmd.StderrPipe()
	if e != nil {
		os.RemoveAll(dir)
		return nil, e
	}
	if e = cmd.Start(); e != nil {
		os.RemoveAll(dir)
		return nil, e
	}
	p := &process{cmd: cmd, lines: make(chan string, 16), dir: dir, done: make(chan error, 1)}
	go func() {
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			p.lines <- s.Text()
		}
		close(p.lines)
	}()
	rd := bufio.NewReader(stdout)
	line, e := rd.ReadString('\n')
	if e != nil || !strings.HasPrefix(line, "ready 127.0.0.1:") {
		cmd.Process.Kill()
		cmd.Wait()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("not ready %q %v", line, e)
	}
	p.address = strings.TrimSpace(strings.TrimPrefix(line, "ready "))
	go io.Copy(io.Discard, rd)
	go func() { p.done <- cmd.Wait() }()
	return p, nil
}
func (p *process) cleanup() {
	_ = p.cmd.Process.Kill()
	select {
	case <-p.done:
	case <-time.After(100 * time.Millisecond):
	}
	os.RemoveAll(p.dir)
}
func (p *process) event(ctx context.Context, needle string) error {
	for {
		select {
		case line, ok := <-p.lines:
			if !ok {
				return fmt.Errorf("closed before %q", needle)
			}
			if strings.Contains(line, needle) {
				return nil
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (p *process) finish(ctx context.Context, expect string) error {
	if e := p.event(ctx, expect); e != nil {
		return e
	}
	select {
	case e := <-p.done:
		return e
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (p *process) signal() error {
	return os.WriteFile(filepath.Join(p.dir, "drain.marker"), []byte("operator"), 0600)
}
func payload() []byte {
	b := make([]byte, 32768)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}
func run(bin string, secure, force bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	origin, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer origin.Close()
	started, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var attempts atomic.Int32
	server := &http.Server{Protocols: protocols(secure), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		switch r.URL.Path {
		case "/idle":
			fmt.Fprint(w, "idle")
		case "/hold":
			close(started)
			defer close(stopped)
			select {
			case <-release:
				w.Header().Set("Trailer", "X-Drain")
				w.Write(payload())
				w.Header().Set("X-Drain", "complete")
			case <-r.Context().Done():
			}
		default:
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
	p, e := start(ctx, bin, origin.Addr().String(), secure, force, "")
	if e != nil {
		return e
	}
	defer p.cleanup()
	scheme := "http"
	if secure {
		scheme = "https"
	}
	address := scheme + "://" + p.address
	idle, t, e := client(secure)
	if e != nil {
		return e
	}
	defer t.CloseIdleConnections()
	if !force {
		r, e := idle.Get(address + "/idle")
		if e != nil {
			return e
		}
		b, e := io.ReadAll(r.Body)
		r.Body.Close()
		if e != nil || string(b) != "idle" {
			return fmt.Errorf("idle response %q %v", b, e)
		}
	}
	active, at, e := client(secure)
	if e != nil {
		return e
	}
	defer at.CloseIdleConnections()
	held := make(chan error, 1)
	go func() {
		r, _ := http.NewRequestWithContext(ctx, "GET", address+"/hold", nil)
		resp, e := active.Do(r)
		if e != nil {
			held <- e
			return
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 32769))
		if e == nil && (!bytes.Equal(b, payload()) || resp.StatusCode != 200 || resp.Trailer.Get("X-Drain") != "complete") {
			e = fmt.Errorf("hold mismatch len=%d trailer=%v", len(b), resp.Trailer)
		}
		held <- e
	}()
	select {
	case <-started:
	case e := <-held:
		return fmt.Errorf("early hold %v", e)
	case <-ctx.Done():
		return ctx.Err()
	}
	if e = p.signal(); e != nil {
		return e
	}
	if e = p.event(ctx, "draining"); e != nil {
		return e
	}
	if c, e := net.DialTimeout("tcp4", p.address, 200*time.Millisecond); e == nil {
		c.Close()
		return fmt.Errorf("listener admitted after drain")
	}
	if force {
		if e = p.finish(ctx, "drain complete forced=1 aborted=0"); e != nil {
			return e
		}
		select {
		case e = <-held:
			if e == nil {
				return fmt.Errorf("forced hold reported success")
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-stopped:
		case <-ctx.Done():
			return ctx.Err()
		}
		if attempts.Load() != 1 {
			return fmt.Errorf("forced attempts %d", attempts.Load())
		}
	} else {
		rejectCtx, stop := context.WithTimeout(ctx, 500*time.Millisecond)
		r, _ := http.NewRequestWithContext(rejectCtx, "POST", address+"/must-not", io.NopCloser(strings.NewReader("non-replayable")))
		resp, e := active.Do(r)
		stop()
		if e == nil {
			resp.Body.Close()
			return fmt.Errorf("new stream admitted")
		}
		close(release)
		select {
		case e = <-held:
			if e != nil {
				return e
			}
		case <-ctx.Done():
			return ctx.Err()
		}
		if e = p.finish(ctx, "drain complete forced=0 aborted=0"); e != nil {
			return e
		}
		if attempts.Load() != 2 {
			return fmt.Errorf("graceful attempts %d", attempts.Load())
		}
	}
	if _, e = os.Lstat(filepath.Join(p.dir, "drain.marker")); e != nil {
		return fmt.Errorf("marker removed %v", e)
	}
	fmt.Printf("H2 marker mode secure=%v force=%v PASS\n", secure, force)
	return nil
}
func stale(bin string, secure bool, mode string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer l.Close()
	p, e := start(ctx, bin, l.Addr().String(), secure, false, mode)
	if e != nil {
		return e
	}
	defer p.cleanup()
	if mode == "symlink" {
		if e = p.event(ctx, "drain marker invalid"); e != nil {
			return e
		}
	}
	if e = p.finish(ctx, "drain complete forced=0 aborted=0"); e != nil {
		return e
	}
	if _, e = os.Lstat(filepath.Join(p.dir, "drain.marker")); e != nil {
		return e
	}
	if c, e := net.DialTimeout("tcp4", p.address, 200*time.Millisecond); e == nil {
		c.Close()
		return fmt.Errorf("stale marker listener open")
	}
	fmt.Printf("H2 stale %s secure=%v PASS\n", mode, secure)
	return nil
}
func main() {
	if len(os.Args) != 3 {
		panic("clear and secure binaries")
	}
	for i := 1; i <= 2; i++ {
		secure := i == 2
		for _, force := range []bool{false, true} {
			if e := run(os.Args[i], secure, force); e != nil {
				fmt.Fprintln(os.Stderr, secure, force, e)
				os.Exit(1)
			}
		}
		for _, mode := range []string{"file", "symlink"} {
			if e := stale(os.Args[i], secure, mode); e != nil {
				fmt.Fprintln(os.Stderr, secure, mode, e)
				os.Exit(1)
			}
		}
	}
	fmt.Println("H2C and dual TLS H2 operator marker drain actual PASS")
}
