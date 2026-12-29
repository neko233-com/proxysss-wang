// ChunkGate checks strict HTTP/1.1 chunk relay using tiny owned loopback fixtures.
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

const prefixSize = 4096

var payload = func() []byte {
	b := make([]byte, 256)
	for i := range b {
		b[i] = byte(i)
	}
	return bytes.Repeat(b, 1200)
}()

type receipt struct {
	path, method      string
	chunked, complete bool
	size              int
	exact             bool
	id                int
}
type origin struct {
	listener        net.Listener
	mu              sync.Mutex
	live            map[int]net.Conn
	records         []receipt
	next            int
	uploadPrefix    chan bool
	downloadRelease chan struct{}
	lateRelease     chan struct{}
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
func (o *origin) begin(r *http.Request, id int) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	chunked := len(r.TransferEncoding) == 1 && r.TransferEncoding[0] == "chunked" && r.ContentLength == -1
	o.records = append(o.records, receipt{path: r.URL.Path, method: r.Method, chunked: chunked, id: id})
	return len(o.records) - 1
}
func (o *origin) end(index int, data []byte, e error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r := &o.records[index]
	r.complete = e == nil
	r.size = len(data)
	r.exact = bytes.Equal(data, payload)
}
func (o *origin) lookup(path string) (receipt, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.records) - 1; i >= 0; i-- {
		if o.records[i].path == path {
			return o.records[i], true
		}
	}
	return receipt{}, false
}
func (o *origin) counts() (int, int, int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	complete := 0
	for _, r := range o.records {
		if r.complete {
			complete++
		}
	}
	return o.next, len(o.records), complete
}
func put(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, e := w.Write(data)
		if e != nil {
			return e
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
func fragments(w io.Writer, values ...[]byte) error {
	for _, b := range values {
		if e := put(w, b); e != nil {
			return e
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil
}
func (o *origin) handle(c net.Conn, id int) {
	defer func() { _ = c.Close(); o.mu.Lock(); delete(o.live, id); o.mu.Unlock() }()
	reader := bufio.NewReader(c)
	for {
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		req, e := http.ReadRequest(reader)
		if e != nil {
			return
		}
		index := o.begin(req, id)
		var data []byte
		if req.URL.Path == "/chunk-upload" {
			prefix := make([]byte, prefixSize)
			n, err := io.ReadFull(req.Body, prefix)
			o.uploadPrefix <- err == nil && bytes.Equal(prefix, payload[:prefixSize])
			data = prefix[:n]
			if err == nil {
				var rest []byte
				rest, err = io.ReadAll(io.LimitReader(req.Body, int64(len(payload)-prefixSize+1)))
				data = append(data, rest...)
			}
			e = err
		} else {
			data, e = io.ReadAll(io.LimitReader(req.Body, int64(len(payload)+1)))
		}
		_ = req.Body.Close()
		o.end(index, data, e)
		if e != nil {
			return
		}
		// Do not respond successfully to a malformed, incomplete or oversized body.
		switch req.URL.Path {
		case "/chunk-upload":
			if !bytes.Equal(data, payload) || req.Trailer.Get("Content-Digest") != "sha-256=:YWJj:" {
				return
			}
		case "/chunk-download":
			if e = put(c, []byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: Repr-Digest\r\nConnection: close\r\n\r\n")); e != nil {
				return
			}
			if e = fragments(c, []byte("2"), []byte("000;note=\"exact\"\r"), []byte("\n"), payload[:prefixSize]); e != nil {
				return
			}
			select {
			case <-o.downloadRelease:
			case <-time.After(2 * time.Second):
				return
			}
			if e = fragments(c, payload[prefixSize:8192], []byte("\r"), []byte("\n"), []byte(fmt.Sprintf("%X\r\n", len(payload)-8192))); e != nil {
				return
			}
			if e = put(c, payload[8192:]); e != nil {
				return
			}
			_ = fragments(c, []byte("\r\n0\r"), []byte("\nRepr-Digest: sha-256=:eHl6:\r\n\r"), []byte("\n"))
			return
		case "/chunk-truncated":
			_ = put(c, append([]byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n2000\r\n"), payload[:prefixSize]...))
			return
		case "/chunk-late-trailer":
			if e = put(c, []byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n4\r\nABCD\r\n")); e != nil {
				return
			}
			select {
			case <-o.lateRelease:
			case <-time.After(2 * time.Second):
				return
			}
			_ = put(c, []byte("0\r\nX-Trailer: forbidden\r\n\r\n"))
			return
		case "/chunk-response-conflict":
			_ = put(c, []byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nContent-Length: 0\r\nConnection: close\r\n\r\n0\r\n\r\n"))
			return
		}
		_ = put(c, []byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok"))
		return
	}
}
func dial(addr string) (net.Conn, *bufio.Reader, error) {
	c, e := net.DialTimeout("tcp4", addr, time.Second)
	if e != nil {
		return nil, nil, e
	}
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	return c, bufio.NewReader(c), nil
}
func get(path string, close bool) []byte {
	h := "GET " + path + " HTTP/1.1\r\nHost: localhost\r\n"
	if close {
		h += "Connection: close\r\n"
	}
	return []byte(h + "\r\n")
}
func chunkHead(path, extra string, close bool) []byte {
	h := "POST " + path + " HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: chunked\r\n" + extra
	if close {
		h += "Connection: close\r\n"
	}
	return []byte(h + "\r\n")
}
func response(reader *bufio.Reader, method string, status int, expect []byte, closed bool) error {
	r, e := http.ReadResponse(reader, &http.Request{Method: method})
	if e != nil {
		return e
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 1024))
	if e != nil || r.StatusCode != status || r.Close != closed || (expect != nil && !bytes.Equal(b, expect)) {
		return fmt.Errorf("expected %d close=%t got %d close=%t body=%q error=%v", status, closed, r.StatusCode, r.Close, b, e)
	}
	return nil
}
func fast(addr, path string) error {
	c, r, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = put(c, get(path, true)); e != nil {
		return e
	}
	return response(r, "GET", 200, []byte("ok"), true)
}
func upload(addr string, o *origin) error {
	c, r, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = fragments(c, chunkHead("/chunk-upload", "Trailer: Content-Digest\r\n", false), []byte("2"), []byte("000;note=\"exact\"\r"), []byte("\n"), payload[:prefixSize]); e != nil {
		return e
	}
	select {
	case seen := <-o.uploadPrefix:
		if !seen {
			return errors.New("origin decoded prefix mismatch")
		}
	case <-time.After(1500 * time.Millisecond):
		return errors.New("origin did not receive chunk prefix before upload completion")
	}
	start := time.Now()
	if e = fast(addr, "/peer-upload"); e != nil {
		return e
	}
	peer := time.Since(start)
	if e = fragments(c, payload[prefixSize:8192], []byte("\r"), []byte("\n"), []byte(fmt.Sprintf("%X\r\n", len(payload)-8192))); e != nil {
		return e
	}
	if e = put(c, payload[8192:]); e != nil {
		return e
	}
	if e = fragments(c, []byte("\r\n0\r"), []byte("\nContent-Digest: sha-256=:YWJj:\r\n\r"), append([]byte("\n"), get("/after-upload", true)...)); e != nil {
		return e
	}
	if e = response(r, "POST", 200, []byte("ok"), false); e != nil {
		return e
	}
	if e = response(r, "GET", 200, []byte("ok"), true); e != nil {
		return e
	}
	rec, ok := o.lookup("/chunk-upload")
	if !ok || !rec.chunked || !rec.complete || !rec.exact || rec.size != len(payload) {
		return fmt.Errorf("origin chunked upload receipt invalid: %+v", rec)
	}
	fmt.Printf("chunk_upload decoded_exact=%d early_prefix=%d peer_ms=%.3f pipeline_surplus=true upstream_te_chunked=true declared_content_digest=true\n", rec.size, prefixSize, float64(peer)/float64(time.Millisecond))
	return nil
}
func download(addr string, o *origin) error {
	c, reader, e := dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	defer func() {
		select {
		case <-o.downloadRelease:
		default:
			close(o.downloadRelease)
		}
	}()
	if e = put(c, get("/chunk-download", false)); e != nil {
		return e
	}
	_ = c.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	r, e := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 || r.Close || r.ContentLength != -1 || len(r.TransferEncoding) != 1 || r.TransferEncoding[0] != "chunked" {
		return errors.New("chunked response metadata mismatch")
	}
	prefix := make([]byte, prefixSize)
	if _, e = io.ReadFull(r.Body, prefix); e != nil || !bytes.Equal(prefix, payload[:prefixSize]) {
		return fmt.Errorf("chunked download early prefix: %v", e)
	}
	start := time.Now()
	if e = fast(addr, "/peer-download"); e != nil {
		return e
	}
	peer := time.Since(start)
	close(o.downloadRelease)
	_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
	tail, e := io.ReadAll(io.LimitReader(r.Body, int64(len(payload)-prefixSize+1)))
	if e != nil || !bytes.Equal(tail, payload[prefixSize:]) || r.Trailer.Get("Repr-Digest") != "sha-256=:eHl6:" {
		return fmt.Errorf("chunked download tail size=%d error=%v", len(tail), e)
	}
	if e = put(c, get("/after-download", true)); e != nil {
		return e
	}
	if e = response(reader, "GET", 200, []byte("ok"), true); e != nil {
		return e
	}
	fmt.Printf("chunk_download decoded_exact=%d early_prefix=%d peer_ms=%.3f keepalive_tail=true downstream_te_chunked=true declared_repr_digest=true\n", len(payload), prefixSize, float64(peer)/float64(time.Millisecond))
	return nil
}
func headerRejects(addr string, o *origin) error {
	cases := map[string]string{"/cl-te": "Content-Length: 0\r\n", "/duplicate-te": "Transfer-Encoding: chunked\r\n", "/trailer-header": "Trailer: X-Test\r\n", "/nominated-te": "Connection: Transfer-Encoding\r\n"}
	for path, extra := range cases {
		c, r, e := dial(addr)
		if e != nil {
			return e
		}
		e = put(c, chunkHead(path, extra, false))
		if e == nil {
			e = response(r, "POST", 400, nil, true)
		}
		_ = c.Close()
		if e != nil {
			return fmt.Errorf("%s: %w", path, e)
		}
		if _, ok := o.lookup(path); ok {
			return fmt.Errorf("ambiguous header %s reached origin", path)
		}
	}
	c, r, e := dial(addr)
	if e != nil {
		return e
	}
	e = put(c, []byte("POST /multiple-codings HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: gzip, chunked\r\n\r\n"))
	if e == nil {
		e = response(r, "POST", 400, nil, true)
	}
	_ = c.Close()
	if e != nil {
		return e
	}
	if _, ok := o.lookup("/multiple-codings"); ok {
		return errors.New("multiple coding header reached origin")
	}
	fmt.Println("chunk_header_rejects count=5 status_400=true no_origin=true")
	return nil
}
func waitOrigin(o *origin, path string) bool {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, ok := o.lookup(path); ok {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}
func bodyRejects(addr string, o *origin) error {
	cases := []struct{ path, wire string }{
		{"/bad-size", "G\r\n"}, {"/chunk-extension", "1;=y\r\nx\r\n0\r\n\r\n"},
		{"/bad-delimiter", "1\r\nxX\n0\r\n\r\n"},
		{"/chunk-trailer", "1\r\nx\r\n0\r\nX: forbidden\r\n\r\n"},
		{"/chunk-over-cap", "4000001\r\n"},
	}
	for _, x := range cases {
		c, r, e := dial(addr)
		if e != nil {
			return e
		}
		if e = put(c, chunkHead(x.path, "", false)); e != nil {
			_ = c.Close()
			return e
		}
		// Deliberately observe the streamed origin header first, then invalid body.
		if !waitOrigin(o, x.path) {
			_ = c.Close()
			return fmt.Errorf("origin header not observed for split malformed case %s", x.path)
		}
		e = put(c, []byte(x.wire))
		if e == nil {
			e = response(r, "POST", 400, nil, true)
		}
		_ = c.Close()
		if e != nil {
			return fmt.Errorf("%s: %w", x.path, e)
		}
		time.Sleep(10 * time.Millisecond)
		rec, ok := o.lookup(x.path)
		if !ok || rec.complete {
			return fmt.Errorf("malformed body completed at origin: %+v", rec)
		}
		fmt.Printf("chunk_body_reject path=%s status_400=true origin_header_seen=true origin_complete=false decoded_partial=%d\n", x.path, rec.size)
	}
	return nil
}
func lateResponses(addr string, o *origin) error {
	c, r, e := dial(addr)
	if e != nil {
		return e
	}
	if e = put(c, get("/chunk-response-conflict", true)); e == nil {
		e = response(r, "GET", 502, nil, true)
	}
	_ = c.Close()
	if e != nil {
		return e
	}
	c, r, e = dial(addr)
	if e != nil {
		return e
	}
	if e = put(c, get("/chunk-truncated", false)); e != nil {
		_ = c.Close()
		return e
	}
	truncated, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil {
		_ = c.Close()
		return e
	}
	b, err := io.ReadAll(io.LimitReader(truncated.Body, prefixSize+1))
	_ = truncated.Body.Close()
	_ = c.Close()
	if truncated.StatusCode != 200 || !bytes.Equal(b, payload[:prefixSize]) || err == nil || len(truncated.TransferEncoding) != 1 {
		return fmt.Errorf("late truncated wrong status=%d data=%d err=%v", truncated.StatusCode, len(b), err)
	}
	c, r, e = dial(addr)
	if e != nil {
		return e
	}
	defer c.Close()
	if e = put(c, get("/chunk-late-trailer", false)); e != nil {
		return e
	}
	late, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil {
		return e
	}
	defer late.Body.Close()
	prefix := make([]byte, 4)
	if _, e = io.ReadFull(late.Body, prefix); e != nil || !bytes.Equal(prefix, []byte("ABCD")) || late.StatusCode != 200 {
		return errors.New("late trailer prefix not delivered")
	}
	close(o.lateRelease)
	suffix, e := io.ReadAll(io.LimitReader(late.Body, 1024))
	if e == nil || len(suffix) != 0 {
		return fmt.Errorf("late invalid trailer did not close: bytes=%q err=%v", suffix, e)
	}
	if e = fast(addr, "/after-chunk-errors"); e != nil {
		return e
	}
	fmt.Printf("chunk_response_errors header_conflict_502=true late_truncated_200_prefix=%d late_trailer_200_prefix=4 no_second_status=true recovered=true\n", len(b))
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
	serial := flag.Bool("serial", false, "only verify serial rejects chunked without reaching origin")
	flag.Parse()
	if flag.NArg() != 1 {
		return errors.New("usage: ChunkGate [-serial] gateway-binary")
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return e
	}
	o := &origin{listener: l, live: map[int]net.Conn{}, uploadPrefix: make(chan bool, 1), downloadRelease: make(chan struct{}), lateRelease: make(chan struct{})}
	defer o.close()
	go o.serve()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	mode := "event"
	if *serial {
		mode = "serial"
	}
	cmd := exec.CommandContext(ctx, flag.Arg(0), "--listen", "127.0.0.1:0", "--upstream", l.Addr().String(), "--host", "localhost", "--path", "/", "--mode", mode, "--slots", "4")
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
		fmt.Printf("chunk_child_cleanup rss=%s wait=%v events=%q\n", before, status, events())
	}()
	ready := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(stdout)
		for scan.Scan() {
			line := strings.TrimSpace(scan.Text())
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
		return errors.New("chunk gateway startup timeout")
	}
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "0" {
		return errors.New("gateway not bounded loopback")
	}
	time.Sleep(20 * time.Millisecond)
	initialFD := fd(cmd.Process.Pid)
	fmt.Printf("chunk_gate_start mode=%s fd=%d rss=%s events=%q\n", mode, initialFD, rss(cmd.Process.Pid), events())
	if *serial {
		c, r, e := dial(addr)
		if e != nil {
			return e
		}
		e = put(c, append(chunkHead("/serial-chunk", "", true), []byte("1\r\nx\r\n0\r\n\r\n")...))
		if e == nil {
			e = response(r, "POST", 400, nil, true)
		}
		_ = c.Close()
		if e != nil {
			return e
		}
		if _, ok := o.lookup("/serial-chunk"); ok {
			return errors.New("serial chunk reached origin")
		}
		if e = fast(addr, "/serial-fixed"); e != nil {
			return e
		}
		fmt.Println("serial_chunked_rejected_400=true no_origin=true fixed_close_recovery=true")
		return nil
	}
	if e = upload(addr, o); e != nil {
		return e
	}
	if e = download(addr, o); e != nil {
		return e
	}
	if e = headerRejects(addr, o); e != nil {
		return e
	}
	if e = bodyRejects(addr, o); e != nil {
		return e
	}
	if e = lateResponses(addr, o); e != nil {
		return e
	}
	time.Sleep(100 * time.Millisecond)
	accepts, count, complete := o.counts()
	finalFD := fd(cmd.Process.Pid)
	fmt.Printf("chunk_gate_pass origin_accepts=%d origin_headers=%d complete_requests=%d fd_before=%d fd_after=%d rss=%s events=%q\n", accepts, count, complete, initialFD, finalFD, rss(cmd.Process.Pid), events())
	if initialFD < 0 || finalFD < 0 || finalFD > initialFD {
		return errors.New("chunk gateway FD not reclaimed")
	}
	return nil
}
func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
