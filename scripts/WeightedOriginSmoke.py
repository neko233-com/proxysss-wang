"""Actual bounded weighted origins, no retry/replay and independent health/pool."""
import argparse
import select
import socket
import socketserver
import subprocess
import threading
import time
from pathlib import Path
from ChunkSmoke import read_head, stop


class Origin(socketserver.BaseRequestHandler):
    def handle(self):
        c = self.request
        c.settimeout(6)
        try:
            with c.makefile("rb") as r:
                while True:
                    line = r.readline()
                    if not line:
                        return
                    method, path, version = line.strip().split(b" ")
                    assert version == b"HTTP/1.1"
                    headers = {}
                    while True:
                        line = r.readline()
                        assert line
                        if line == b"\r\n":
                            break
                        k, v = line.split(b":", 1)
                        headers[k.lower()] = v.strip()
                    assert headers[b"host"] == f"127.0.0.1:{self.server.server_address[1]}".encode()
                    assert headers[b"x-forwarded-host"] == b"weighted.test"
                    assert headers[b"x-forwarded-proto"] == b"http"
                    if method == b"HEAD":
                        assert path == b"/health"
                        with self.server.lock:
                            self.server.probes += 1
                            ready = self.server.ready
                        if ready:
                            c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 1\r\nConnection: close\r\n\r\n")
                        else:
                            c.sendall(b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
                        return
                    assert path == b"/api"
                    length = int(headers.get(b"content-length", b"0"))
                    body = r.read(length)
                    assert len(body) == length
                    with self.server.lock:
                        self.server.users.append((method, body, c.getpeername()))
                        reset = self.server.reset_post and method == b"POST"
                    if reset:
                        return
                    c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 1\r\nConnection: keep-alive\r\n\r\n" + self.server.label)
        except (ConnectionError, TimeoutError):
            pass


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, label):
        super().__init__(("127.0.0.1", 0), Origin)
        self.label = label
        self.lock = threading.Lock()
        self.users = []
        self.probes = 0
        self.ready = True
        self.reset_post = False

    def stats(self):
        with self.lock:
            return list(self.users), self.probes

    def set_ready(self, ready):
        with self.lock:
            self.ready = ready


def request(port, method=b"GET", body=b""):
    with socket.create_connection(("127.0.0.1", port), timeout=2) as c:
        c.settimeout(3)
        wire = method + b" /api HTTP/1.1\r\nHost: weighted.test\r\nConnection: close\r\n"
        if body or method == b"POST":
            wire += f"Content-Length: {len(body)}\r\n".encode()
        c.sendall(wire + b"\r\n" + body)
        with c.makefile("rb") as r:
            status, fields = read_head(r)
            n = int(fields[b"content-length"][0])
            data = r.read(n)
            assert len(data) == n
            return status, data


def start(base, *extra):
    child = subprocess.Popen(base + list(extra), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        assert select.select([child.stdout], [], [], 5)[0]
        line = child.stdout.readline().strip()
        assert line.startswith("ready 127.0.0.1:"), line
        return child, int(line.rsplit(":", 1)[1])
    except BaseException:
        stop(child)
        raise


def until(port, status, expected=None, seconds=4):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        s, data = request(port)
        if s == status and (expected is None or data == expected):
            return
        time.sleep(.04)
    raise AssertionError((status, expected))


def wait_probe(origin, before):
    end = time.monotonic() + 1.5
    while time.monotonic() < end:
        if origin.stats()[1] > before:
            time.sleep(.08)
            return
        time.sleep(.015)
    raise AssertionError("probe missed")


def main():
    p = argparse.ArgumentParser()
    p.add_argument("binary", type=Path)
    args = p.parse_args()
    a, b = Server(b"A"), Server(b"B")
    owners = [threading.Thread(target=x.serve_forever, daemon=True) for x in (a, b)]
    for x in owners:
        x.start()
    base = [str(args.binary.resolve()), "--upstream", f"127.0.0.1:{a.server_address[1]}@3,127.0.0.1:{b.server_address[1]}@1", "--host", "weighted.test", "--path", "/api", "--slots", "4"]
    child = None
    try:
        child, port = start(base, "--origin-pool", "1")
        sequence = [request(port) for _ in range(20)]
        assert sequence == [(200, x) for x in [b"A", b"A", b"B", b"A"] * 5], sequence
        au, bu = a.stats()[0], b.stats()[0]
        assert len(au) == 15 and len(bu) == 5
        assert len({x[2] for x in au}) == len({x[2] for x in bu}) == 1
        stop(child); child = None

        # A denied rate-limited request must not change weighted position.
        child, port = start(base, "--rate", "1", "--burst", "1")
        assert request(port) == (200, b"A")
        assert request(port)[0] == 429
        time.sleep(1.05)
        assert request(port) == (200, b"A")
        time.sleep(1.05)
        assert request(port) == (200, b"B")
        stop(child); child = None

        # Selected POST to A resets after reading the exact payload, opens
        # only A's passive breaker, never replayed or retried against B.
        with a.lock:
            a.reset_post = True
        before_a, before_b = len(a.stats()[0]), len(b.stats()[0])
        child, port = start(base, "--failure-threshold", "1", "--failure-cooldown-ms", "1000", "--origin-pool", "1")
        payload = b"unique POST\x00\xff"
        assert request(port, b"POST", payload)[0] == 502
        assert len(a.stats()[0]) == before_a + 1 and a.stats()[0][-1][:2] == (b"POST", payload)
        assert len(b.stats()[0]) == before_b
        assert [request(port) for _ in range(4)] == [(200, b"B")] * 4
        with a.lock:
            a.reset_post = False
        time.sleep(1.05)
        assert request(port) == (200, b"A")
        assert sum(x[0] == b"POST" for x in a.stats()[0] + b.stats()[0]) == 1
        stop(child); child = None

        # Active probe eligibility belongs to each origin, not the route.
        a.set_ready(False)
        before_a = len(a.stats()[0])
        child, port = start(base, "--health-probe-path", "/health", "--health-probe-ms", "1000", "--origin-pool", "1")
        until(port, 200, b"B")
        assert [request(port) for _ in range(3)] == [(200, b"B")] * 3
        assert len(a.stats()[0]) == before_a
        before_probe = a.stats()[1]
        a.set_ready(True)
        wait_probe(a, before_probe)
        assert [request(port) for _ in range(4)] == [(200, x) for x in [b"A", b"A", b"B", b"A"]]
        a.set_ready(False); b.set_ready(False)
        until(port, 503)
        blocked_a, blocked_b = len(a.stats()[0]), len(b.stats()[0])
        assert request(port)[0] == 503
        assert len(a.stats()[0]) == blocked_a and len(b.stats()[0]) == blocked_b
        b.set_ready(True)
        until(port, 200, b"B")
        assert request(port) == (200, b"B")
        assert len(a.stats()[0]) == blocked_a
        stop(child); child = None

        # Invalid grouping and resource caps rejected before opening listener.
        binary = str(args.binary.resolve())
        endpoint = f"127.0.0.1:{a.server_address[1]}"
        invalid = [
            ["--upstream", endpoint + "@0"], ["--upstream", endpoint + "@101"],
            ["--upstream", endpoint + "@1,127.0.0.1:0" + str(a.server_address[1]) + "@2"],
            ["--upstream", ",".join(f"127.0.0.1:{9000+i}" for i in range(5))],
            base[1:] + ["--mode", "serial"], base[1:] + ["--origin-pool", "17"],
            base[1:] + ["--tls-ca", "not-used.der", "--tls-name", "localhost"],
        ]
        grouped = ["--upstream", ",".join(f"127.0.0.1:{9000+i}" for i in range(4))]
        for i in range(4):
            grouped += ["--route", f"route{i}.test|/|127.0.0.1:9000,127.0.0.1:9001,127.0.0.1:9002,127.0.0.1:9003"]
        invalid.append(grouped)
        for flags in invalid:
            x = subprocess.run([binary] + flags, capture_output=True, timeout=3)
            assert x.returncode == 2, (flags, x.stdout)
        print("Weighted fixed origins: exact smooth 3:1 (15/5), separate pool peers, rate deny no rotation, selected POST reset once/no replay, passive and active per-origin failover/recovery, all unhealthy 503, bounds and unsupported modes reject")
    finally:
        stop(child)
        for server, owner in zip((a, b), owners):
            server.shutdown()
            server.server_close()
            owner.join(2)


if __name__ == "__main__":
    main()
