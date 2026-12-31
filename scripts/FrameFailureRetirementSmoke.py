#!/usr/bin/env python3
"""Tiny plain event failure-retirement capacity witness; loopback only."""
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
accepted = threading.Event()
stall_started = threading.Event()
release_stall = threading.Event()
records = []
records_lock = threading.Lock()


class OriginServer(http.server.ThreadingHTTPServer):
    def get_request(self):
        pair = super().get_request()
        accepted.set()
        return pair


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def do_POST(self):
        self.connection.settimeout(4)
        length = int(self.headers.get("Content-Length", "0"))
        assert length == len(PAYLOAD)
        body = self.rfile.read(length)
        assert len(body) == length
        with records_lock:
            records.append((self.path, length, hashlib.sha256(body).hexdigest()))
        assert self.path == "/timeout"
        stall_started.set()
        # No origin response; the existing gateway timeout must retire the
        # request. Release only to clean up the owned synthetic peer.
        release_stall.wait(5)
        self.close_connection = True


def connect(port):
    return socket.create_connection(("127.0.0.1", port), timeout=4)


def head(path):
    return (f"POST {path} HTTP/1.1\r\nHost: localhost\r\nContent-Length: {len(PAYLOAD)}\r\n"
            "Connection: close\r\n\r\n").encode("ascii")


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
            assert metrics is not None
            assert capacity["scope"] == "global" and capacity["slot_capacity"] == "1"
            assert int(capacity["active_slots"]) + int(capacity["idle_slots"]) == 1
            assert int(capacity["total_frame_data_bytes"]) == (
                int(capacity["active_frame_data_bytes"]) + int(capacity["idle_frame_data_bytes"])
            )
            assert metrics["active_connections"] == capacity["active_slots"]
            assert metrics["connection_capacity"] == "1"
            if int(capacity["active_slots"]) == active:
                return metrics, capacity
            metrics = None
    raise AssertionError("metric snapshot timeout")


def check_idle(metrics, capacity, expected):
    assert capacity["active_slots"] == "0" and capacity["idle_slots"] == "1"
    assert capacity["active_frame_data_bytes"] == "0"
    assert int(capacity["idle_frame_data_bytes"]) == WINDOW
    assert int(capacity["total_frame_data_bytes"]) == WINDOW
    assert all(metrics[k] == v for k, v in expected.items()), metrics


def main():
    assert len(sys.argv) == 2
    gateway = Path(sys.argv[1]).resolve(strict=True)
    origin = OriginServer(("127.0.0.1", 0), Origin)
    owner = threading.Thread(target=origin.serve_forever, daemon=True)
    owner.start()
    child = None
    reader = None
    lines = queue.Queue(maxsize=64)
    overflow = threading.Event()
    try:
        child = subprocess.Popen(
            [str(gateway), "--listen", "127.0.0.1:0", "--upstream",
             f"127.0.0.1:{origin.server_port}", "--slots", "1", "--metrics-ms", "1000"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        def drain_metrics():
            for line in child.stderr:
                try:
                    lines.put_nowait(line)
                except queue.Full:
                    overflow.set()
                    break
        reader = threading.Thread(target=drain_metrics, daemon=True)
        reader.start()
        assert select.select([child.stdout], [], [], 5)[0], "readiness timeout"
        ready = child.stdout.readline().strip()
        assert ready.startswith("ready 127.0.0.1:"), ready
        port = int(ready.rsplit(":", 1)[1])
        assert 1 <= port <= 65535
        with connect(port) as abort:
            wire = head("/abort")
            abort.sendall(wire + PAYLOAD[:1])
            metrics, capacity = wait_pair(lines, 1, 1.6)
            assert int(capacity["active_frame_data_bytes"]) == len(wire) + len(PAYLOAD)
            assert metrics["admitted"] == "0" and not accepted.is_set()
        # Client closed before supplying the complete buffered body.
        metrics, capacity = wait_pair(lines, 0, 3)
        check_idle(metrics, capacity, {"requests":"1","admitted":"0","rejected":"1",
                                       "completed":"0","failures":"0","admitted_timeouts":"0"})
        assert not accepted.is_set(), "aborted partial request reached origin"
        with records_lock:
            assert not records
        with connect(port) as client, client.makefile("rb") as read:
            wire = head("/timeout")
            client.sendall(wire + PAYLOAD)
            assert stall_started.wait(1), "origin did not receive the full buffered request"
            metrics, capacity = wait_pair(lines, 1, 1.6)
            assert int(capacity["active_frame_data_bytes"]) == len(wire) + len(PAYLOAD)
            assert metrics["admitted"] == "1"
            assert response(read)[0] == 502, "stalled origin did not receive bounded 502"
        metrics, capacity = wait_pair(lines, 0, 3)
        check_idle(metrics, capacity, {"requests":"2","admitted":"1","rejected":"1",
                                       "limited":"0","completed":"0","failures":"1",
                                       "admitted_timeouts":"1","request_body_bytes":str(len(PAYLOAD)),
                                       "completed_response_body_bytes":"0","peak_connections":"1"})
        with records_lock:
            assert records == [("/timeout", len(PAYLOAD), hashlib.sha256(PAYLOAD).hexdigest())], records
        assert not overflow.is_set()
        print("failure retirement idle=65536 twice; abort origin=0; stalled origin=1 exact; 502/timeout/failure=1; no replay")
    finally:
        release_stall.set()
        if child is not None:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait(timeout=3)
            if reader is not None:
                reader.join(3)
                assert not reader.is_alive()
            child.stdout.close()
            child.stderr.close()
        origin.shutdown()
        origin.server_close()
        owner.join(3)
        assert not owner.is_alive()


if __name__ == "__main__":
    main()
