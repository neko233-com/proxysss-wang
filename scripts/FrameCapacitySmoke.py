#!/usr/bin/env python3
"""Actual opt-in frame capacity and dual-slot scheduling witness; local only."""
import hashlib
import http.server
import queue
import select
import socket
import subprocess
import sys
import threading
import time
from pathlib import Path

WINDOW = 65536
PAYLOAD = bytes(range(256)) * 256 + b"\xff"
fast_started = threading.Event()
release_fast = threading.Event()
queued_started = threading.Event()
records = []
records_lock = threading.Lock()


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def respond(self):
        self.connection.settimeout(4)
        length = int(self.headers.get("Content-Length", "0"))
        assert 0 <= length <= len(PAYLOAD)
        body = self.rfile.read(length)
        assert len(body) == length
        with records_lock:
            records.append((self.path, self.command, length, hashlib.sha256(body).hexdigest()))
        if self.path == "/fast":
            fast_started.set()
            assert release_fast.wait(2.2), "fast release timeout"
        elif self.path == "/queued":
            queued_started.set()
        self.send_response(200)
        self.send_header("Content-Length", "2")
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(b"ok")
        self.wfile.flush()
        self.close_connection = True

    do_GET = do_POST = respond


def connect(port):
    return socket.create_connection(("127.0.0.1", port), timeout=4)


def response(reader):
    line = reader.readline(1025)
    assert line.startswith(b"HTTP/1.1 ") and line.endswith(b"\r\n"), line
    status = int(line.split(b" ")[1])
    length = None
    for _ in range(100):
        line = reader.readline(1025)
        assert line.endswith(b"\r\n"), line
        if line == b"\r\n":
            break
        key, value = line[:-2].split(b":", 1)
        if key.lower() == b"content-length":
            assert length is None
            length = int(value.strip())
    else:
        raise AssertionError("header bound")
    assert length is not None and 0 <= length <= 1024
    body = reader.read(length)
    assert len(body) == length
    return status, body


def fields(line, kind):
    assert line.startswith(kind + " ")
    output = {}
    for item in line.strip().split()[1:]:
        key, value = item.split("=", 1)
        assert key not in output
        output[key] = value
    return output


def wait_pair(lines, active, timeout):
    until = time.monotonic() + timeout
    metrics = None
    while time.monotonic() < until:
        line = lines.get(timeout=max(0.01, until - time.monotonic()))
        if line.startswith("metrics "):
            metrics = fields(line, "metrics")
        elif line.startswith("frame_capacity "):
            capacity = fields(line, "frame_capacity")
            assert metrics is not None, "missing previous legacy metrics line"
            assert capacity["scope"] == "global" and capacity["slot_capacity"] == "2"
            assert int(capacity["active_slots"]) + int(capacity["idle_slots"]) == 2
            assert int(capacity["total_frame_data_bytes"]) == (
                int(capacity["active_frame_data_bytes"]) + int(capacity["idle_frame_data_bytes"])
            )
            assert metrics["active_connections"] == capacity["active_slots"]
            assert metrics["connection_capacity"] == capacity["slot_capacity"]
            if int(capacity["active_slots"]) == active:
                return metrics, capacity
            metrics = None
    raise AssertionError("metric snapshot timeout")


def main():
    assert len(sys.argv) == 2
    gateway = Path(sys.argv[1]).resolve(strict=True)
    origin = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin)
    owner = threading.Thread(target=origin.serve_forever, daemon=True)
    owner.start()
    child = None
    stderr_reader = None
    lines = queue.Queue(maxsize=64)
    overflow = threading.Event()
    try:
        child = subprocess.Popen(
            [str(gateway), "--listen", "127.0.0.1:0", "--upstream",
             f"127.0.0.1:{origin.server_port}", "--slots", "2", "--metrics-ms", "1000"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        def drain_metrics():
            for line in child.stderr:
                try:
                    lines.put_nowait(line)
                except queue.Full:
                    overflow.set()
                    break
        stderr_reader = threading.Thread(target=drain_metrics, daemon=True)
        stderr_reader.start()
        assert select.select([child.stdout], [], [], 5)[0], "readiness timeout"
        ready = child.stdout.readline().strip()
        assert ready.startswith("ready 127.0.0.1:"), ready
        port = int(ready.rsplit(":", 1)[1])
        assert 1 <= port <= 65535
        held_head = (
            f"POST /held HTTP/1.1\r\nHost: localhost\r\nContent-Length: {len(PAYLOAD)}\r\n"
            "Connection: close\r\n\r\n"
        ).encode("ascii")
        grown = len(held_head) + len(PAYLOAD)
        assert grown > WINDOW
        with connect(port) as held, held.makefile("rb") as held_read:
            held.sendall(held_head + PAYLOAD[:32768])
            with connect(port) as fast, fast.makefile("rb") as fast_read:
                fast.sendall(b"GET /fast HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
                assert fast_started.wait(1), "fast request starved by incomplete buffered body"
                with connect(port) as queued, queued.makefile("rb") as queued_read:
                    queued.sendall(b"GET /queued HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
                    assert not queued_started.wait(0.10), "third request admitted above slot cap"
                    metrics, active = wait_pair(lines, 2, 1.6)
                    assert active["idle_slots"] == "0"
                    assert int(active["active_frame_data_bytes"]) == grown + WINDOW, active
                    assert active["idle_frame_data_bytes"] == "0"
                    assert metrics["peak_connections"] == "2"
                    assert not queued_started.is_set(), "queued request dispatched while both slots active"
                    release_fast.set()
                    assert response(fast_read) == (200, b"ok")
                    assert queued_started.wait(1), "retired slot failed to admit queued request"
                    assert response(queued_read) == (200, b"ok")
            held.sendall(PAYLOAD[32768:])
            assert response(held_read) == (200, b"ok")
        metrics, idle = wait_pair(lines, 0, 3)
        assert idle["idle_slots"] == "2"
        assert idle["active_frame_data_bytes"] == "0"
        assert int(idle["idle_frame_data_bytes"]) == 2 * WINDOW, idle
        assert int(idle["total_frame_data_bytes"]) == 2 * WINDOW
        exact = {"requests":"3","admitted":"3","limited":"0","rejected":"0",
                 "completed":"3","failures":"0","request_body_bytes":str(len(PAYLOAD)),
                 "completed_response_body_bytes":"6","status_2xx":"3","active_connections":"0",
                 "peak_connections":"2","connection_capacity":"2"}
        assert all(metrics[k] == v for k, v in exact.items()), metrics
        with records_lock:
            empty = hashlib.sha256(b"").hexdigest()
            assert records == [
                ("/fast", "GET", 0, empty),
                ("/queued", "GET", 0, empty),
                ("/held", "POST", len(PAYLOAD), hashlib.sha256(PAYLOAD).hexdigest()),
            ], records
        assert not overflow.is_set()
        print(f"frame capacity active={grown + WINDOW} idle={2 * WINDOW}; 2-slot cap; fast/queued/held exact; admitted=completed=3")
    finally:
        release_fast.set()
        if child is not None:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait(timeout=3)
            if stderr_reader is not None:
                stderr_reader.join(3)
                assert not stderr_reader.is_alive()
            child.stdout.close()
            child.stderr.close()
        origin.shutdown()
        origin.server_close()
        owner.join(3)
        assert not owner.is_alive()


if __name__ == "__main__":
    main()
