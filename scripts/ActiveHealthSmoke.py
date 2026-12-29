"""Independent active HEAD probe/route isolation/health generation/pool gate."""
import argparse
import queue
import select
import socket
import socketserver
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from ChunkSmoke import read_head, stop


class Origin(socketserver.BaseRequestHandler):
    def handle(self):
        c = self.request
        c.settimeout(5)
        with c.makefile("rb") as reader:
            try:
                while True:
                    first = reader.readline()
                    if not first:
                        return
                    method, path, protocol = first.strip().split(b" ")
                    assert protocol == b"HTTP/1.1"
                    headers = {}
                    while True:
                        line = reader.readline()
                        assert line
                        if line == b"\r\n":
                            break
                        k, v = line.split(b":", 1)
                        headers[k.lower()] = v.strip()
                    assert headers[b"host"] == f"127.0.0.1:{self.server.server_address[1]}".encode()
                    assert headers[b"x-forwarded-host"] == self.server.host
                    assert headers[b"x-forwarded-proto"] == b"http"
                    if method == b"HEAD":
                        assert path == b"/health" and headers[b"connection"] == b"close"
                        with self.server.lock:
                            self.server.probes += 1
                            self.server.probe_live += 1
                            self.server.probe_peak = max(self.server.probe_peak, self.server.probe_live)
                            mode = self.server.mode
                        try:
                            if mode == "hold":
                                self.server.held.set()
                                assert self.server.release.wait(2)
                            elif mode == "bad":
                                c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                                return
                            elif mode == "unavailable":
                                c.sendall(b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                                return
                            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n")
                        finally:
                            with self.server.lock:
                                self.server.probe_live -= 1
                        return
                    assert method == b"GET" and path.startswith(b"/api")
                    with self.server.lock:
                        self.server.users += 1
                        self.server.user_peers.append(c.getpeername())
                    if path == b"/api/hold":
                        self.server.user_held.set()
                        assert self.server.user_release.wait(2.4)
                    c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: keep-alive\r\n\r\nok")
                    # Waiting for next request on the same pool socket.
                    # Mark EOF/close by owner's handler exit; no user data.
                    self.server.pooled.set()
            except (TimeoutError, ConnectionError):
                pass
            finally:
                with self.server.lock:
                    if c.getpeername() in self.server.user_peers:
                        self.server.pool_closed.set()


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, host, mode):
        super().__init__(("127.0.0.1", 0), Origin)
        self.host = host
        self.mode = mode
        self.lock = threading.Lock()
        self.probes = self.probe_live = self.probe_peak = self.users = 0
        self.user_peers = []
        self.held = threading.Event()
        self.release = threading.Event()
        self.pooled = threading.Event()
        self.pool_closed = threading.Event()
        self.user_held = threading.Event()
        self.user_release = threading.Event()

    def set_mode(self, mode):
        with self.lock:
            self.mode = mode

    def count(self):
        with self.lock:
            return self.users

    def probe_count(self):
        with self.lock:
            return self.probes


def request(port, host, path=b"/api") :
    with socket.create_connection(("127.0.0.1", port), timeout=2) as c:
        c.settimeout(3)
        c.sendall(b"GET " + path + b" HTTP/1.1\r\nHost: " + host + b"\r\nConnection: close\r\n\r\n")
        with c.makefile("rb") as r:
            status, fields = read_head(r)
            n = int(fields[b"content-length"][0])
            data = r.read(n)
            assert len(data) == n
            if status == 200:
                assert data == b"ok"
            else:
                assert status == 503, status
            return status


def wait_status(port, host, status, seconds=4):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        if request(port, host) == status:
            return
        time.sleep(.04)
    raise AssertionError(f"route {host!r} did not reach {status}")


def next_probe(server, before):
    until = time.monotonic() + 1.4
    while time.monotonic() < until:
        if server.probe_count() > before:
            time.sleep(.08)
            return
        time.sleep(.015)
    raise AssertionError("scheduled probe not observed")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("binary", type=Path)
    args = p.parse_args()
    a = Server(b"a.test", "hold")
    b = Server(b"b.test", "good")
    owners = [threading.Thread(target=x.serve_forever, daemon=True) for x in (a, b)]
    for x in owners:
        x.start()
    child = None
    reader = None
    try:
        with tempfile.TemporaryDirectory(prefix="proxy-active-health-") as folder:
            base = [str(args.binary.resolve()), "--upstream", f"127.0.0.1:{a.server_address[1]}", "--host", "a.test", "--path", "/api", "--route", f"b.test|/api|127.0.0.1:{b.server_address[1]}"]
            child = subprocess.Popen(base + ["--slots", "1", "--origin-pool", "1", "--health-probe-path", "/health", "--health-probe-ms", "1000", "--metrics-ms", "1000", "--drain-file", "stop.marker"], cwd=folder, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
            assert select.select([child.stdout], [], [], 5)[0]
            line = child.stdout.readline().strip()
            assert line.startswith("ready 127.0.0.1:"), line
            port = int(line.rsplit(":", 1)[1])
            logs = queue.Queue()
            def collect():
                for line in child.stderr:
                    logs.put(line.strip())
            reader = threading.Thread(target=collect, daemon=True)
            reader.start()
            assert a.held.wait(1.5)
            start = time.monotonic()
            wait_status(port, b"b.test", 200, 1.5)
            assert time.monotonic() - start < 1.5
            assert request(port, b"a.test") == 503 and a.count() == 0
            # Hold through the 500ms probe cap, then recover on the next
            # scheduled fixed query, not via a client-origin retry.
            time.sleep(.6)
            a.set_mode("good")
            a.release.set()
            wait_status(port, b"a.test", 200)
            assert a.pooled.wait(1)
            # Same route reuses one eligible origin; a malformed probe must
            # close that idle pool and block users before the origin.
            assert request(port, b"a.test") == 200
            with a.lock:
                assert len(set(a.user_peers)) == 1, a.user_peers
            a.set_mode("bad")
            wait_status(port, b"a.test", 503)
            assert a.pool_closed.wait(1), "active health failure did not close idle pool"
            denied_count = a.count()
            assert request(port, b"a.test") == 503 and a.count() == denied_count
            assert request(port, b"b.test") == 200
            a.set_mode("unavailable")
            time.sleep(1.2)
            assert request(port, b"a.test") == 503 and a.count() == denied_count
            a.set_mode("good")
            wait_status(port, b"a.test", 200)
            assert a.count() == denied_count + 1
            # In-flight user request from an older health generation can
            # complete after active failure/recovery, but cannot rejoin
            # idle pool. Probe uses no user slot even while this holds it.
            a.pool_closed.clear()
            results = queue.Queue()
            def hold_user():
                try:
                    results.put(request(port, b"a.test", b"/api/hold"))
                except Exception as e:
                    results.put(e)
            held_user = threading.Thread(target=hold_user, daemon=True)
            held_user.start()
            assert a.user_held.wait(1)
            before = a.probe_count()
            a.set_mode("bad")
            next_probe(a, before)
            before = a.probe_count()
            a.set_mode("good")
            next_probe(a, before)
            a.user_release.set()
            held_user.join(1)
            assert not held_user.is_alive() and results.get_nowait() == 200
            assert a.pool_closed.wait(1), "stale-generation response returned to pool"
            # Explicit drain closes probes/idle pools without user slot use.
            marker = Path(folder) / "stop.marker"
            marker.write_text("operator")
            assert child.wait(3) == 0
            reader.join(1)
            records = []
            while not logs.empty():
                records.append(logs.get())
            metrics = [x for x in records if x.startswith("metrics ")][-1]
            assert "drain complete forced=0" in records
            fields = dict(x.split("=", 1) for x in metrics.split()[1:])
            assert int(fields["active_probes_started"]) >= 5
            assert int(fields["active_probes_succeeded"]) >= 3
            assert int(fields["active_probes_failed"]) >= 2
            assert int(fields["origin_health_rejected"]) >= 2
            assert a.probe_peak == b.probe_peak == 1
            assert marker.read_text() == "operator"
            print("Active HEAD probe gate: isolated user slot, unknown/timeout/malformed/non2xx deny before origin, recovery, pooled socket close, stale generation response not pooled, other route live, marker drain; " + metrics)
            child = None
            for options in (["--health-probe-ms", "1000"], ["--health-probe-path", "/health?query"], ["--mode", "serial", "--health-probe-path", "/health"], ["--health-probe-path", "/health", "--health-probe-ms", "0"]):
                invalid = subprocess.run(base + options, capture_output=True, timeout=3)
                assert invalid.returncode == 2, (options, invalid.returncode)
    finally:
        stop(child)
        if reader:
            reader.join(1)
        a.release.set()
        a.user_release.set()
        for server, owner in zip((a, b), owners):
            server.shutdown()
            server.server_close()
            owner.join(2)


if __name__ == "__main__":
    main()
