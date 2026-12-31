#!/usr/bin/env python3
"""Bounded actual plain event-buffer fixture; ephemeral loopback only."""
import hashlib
import http.server
import select
import socket
import subprocess
import sys
import threading
from pathlib import Path

SMALL = bytes(range(256)) * 256 + b"\xff"  # 65537 bytes
STREAM = bytes(range(256)) * 1024 + b"\x00"  # 262145 bytes
accepted = threading.Event()
stream_first = threading.Event()
received = []
lock = threading.Lock()


class OriginServer(http.server.ThreadingHTTPServer):
    def get_request(self):
        pair = super().get_request()
        accepted.set()
        return pair


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def respond(self):
        self.connection.settimeout(4)
        length = int(self.headers.get("Content-Length", "0"))
        assert 0 <= length <= len(STREAM)
        if self.path == "/stream":
            first = self.rfile.read(1)
            assert first == STREAM[:1]
            stream_first.set()
            body = first + self.rfile.read(length - 1)
        else:
            body = self.rfile.read(length)
        assert len(body) == length
        with lock:
            received.append((self.path, self.command, length, hashlib.sha256(body).hexdigest()))
        payload = SMALL if self.path == "/response" else hashlib.sha256(body).hexdigest().encode("ascii")
        self.send_response(200)
        self.send_header("Content-Length", str(len(payload)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(payload)
        self.wfile.flush()
        self.close_connection = True

    do_POST = do_GET = respond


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
    assert length is not None and 0 <= length <= len(SMALL)
    body = reader.read(length)
    assert len(body) == length
    return status, body


def connect(port):
    return socket.create_connection(("127.0.0.1", port), timeout=4)


def head(path, length, close=False):
    return (f"POST {path} HTTP/1.1\r\nHost: localhost\r\nContent-Length: {length}\r\n"
            + ("Connection: close\r\n" if close else "") + "\r\n").encode("ascii")


def main():
    assert len(sys.argv) == 2
    gateway = Path(sys.argv[1]).resolve(strict=True)
    origin = OriginServer(("127.0.0.1", 0), Origin)
    owner = threading.Thread(target=origin.serve_forever, daemon=True)
    owner.start()
    child = None
    try:
        child = subprocess.Popen(
            [str(gateway), "--listen", "127.0.0.1:0", "--upstream",
             f"127.0.0.1:{origin.server_port}", "--slots", "4"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        assert select.select([child.stdout], [], [], 5)[0], "readiness timeout"
        ready = child.stdout.readline().strip()
        assert ready.startswith("ready 127.0.0.1:"), ready
        port = int(ready.rsplit(":", 1)[1])
        assert 1 <= port <= 65535
        with connect(port) as client, client.makefile("rb") as reader:
            client.sendall(head("/buffered", len(SMALL)) + SMALL[:32768])
            # Independent bounded observation: incomplete small body must
            # remain buffered, not open an upstream connection.
            assert not accepted.wait(0.10), "small body dispatched before completion"
            client.sendall(SMALL[32768:] +
                b"GET /next HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
            assert response(reader) == (200, hashlib.sha256(SMALL).hexdigest().encode("ascii"))
            assert response(reader) == (200, hashlib.sha256(b"").hexdigest().encode("ascii"))
        with connect(port) as client, client.makefile("rb") as reader:
            client.sendall(head("/stream", len(STREAM), True) + STREAM[:8192])
            # Large fixed body follows existing streaming admission; the
            # origin observes a byte before the rest is made available.
            assert stream_first.wait(2), "large body failed streaming admission"
            client.sendall(STREAM[8192:])
            assert response(reader) == (200, hashlib.sha256(STREAM).hexdigest().encode("ascii"))
        with connect(port) as client, client.makefile("rb") as reader:
            client.sendall(b"GET /response HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
            assert response(reader) == (200, SMALL)
        with lock:
            assert received == [
                ("/buffered", "POST", len(SMALL), hashlib.sha256(SMALL).hexdigest()),
                ("/next", "GET", 0, hashlib.sha256(b"").hexdigest()),
                ("/stream", "POST", len(STREAM), hashlib.sha256(STREAM).hexdigest()),
                ("/response", "GET", 0, hashlib.sha256(b"").hexdigest()),
            ], received
        print("HTTP event buffers: buffered65537/pipeline; streamed262145; response65537; exact digest/no replay")
    finally:
        if child is not None:
            if child.poll() is None:
                child.terminate()
                try:
                    child.communicate(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.communicate(timeout=3)
            else:
                child.communicate(timeout=3)
        origin.shutdown()
        origin.server_close()
        owner.join(3)
        assert not owner.is_alive()


if __name__ == "__main__":
    main()
