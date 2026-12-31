#!/usr/bin/env python3
"""Tiny independent HTTP line-ending gate; loopback only, no external traffic."""
import http.server
import select
import socket
import subprocess
import sys
import threading
from pathlib import Path

BINARY = b"\0\xff\r\n\t"
received = []
lock = threading.Lock()


class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def respond(self):
        self.connection.settimeout(3)
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        with lock:
            received.append((self.path, self.command, body))
        if self.path == "/bad-response":
            self.connection.sendall(
                b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\nX-Wire: a\nb\r\n\r\n"
            )
            self.close_connection = True
            return
        payload = body if self.path == "/binary" else b"next"
        self.send_response(200)
        self.send_header("Content-Length", str(len(payload)))
        self.send_header("Connection", "close")
        self.end_headers()
        self.wfile.write(payload)
        self.wfile.flush()
        self.close_connection = True

    do_GET = do_POST = respond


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
    data = reader.read(length)
    assert len(data) == length
    return status, data


def connect(port):
    return socket.create_connection(("127.0.0.1", port), timeout=4)


def main():
    assert len(sys.argv) == 2
    gateway = Path(sys.argv[1]).resolve(strict=True)
    origin = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Origin)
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
            client.sendall(
                b"POST /binary HTTP/1.1\r\nHost: localhost\r\nContent-Length: 5\r"
            )
            client.sendall(b"\n\r")
            client.sendall(
                b"\n" + BINARY +
                b"GET /next HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"
            )
            assert response(reader) == (200, BINARY)
            assert response(reader) == (200, b"next")
        malformed = (
            b"GET /bad-one HTTP/1.1\nHost: localhost\r\n\r\n",
            b"GET /bad-two HTTP/1.1\rHost: localhost\r\n\r\n",
            b"GET /bad-three HTTP/1.1\r\nHost: local\nhost\r\n\r\n",
            b"GET /bad-four HTTP/1.1\r\nHost: local\rhost\r\n\r\n",
        )
        for wire in malformed:
            with connect(port) as client, client.makefile("rb") as reader:
                client.sendall(wire)
                assert response(reader)[0] == 400
        with connect(port) as client, client.makefile("rb") as reader:
            client.sendall(b"GET /bad-response HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
            assert response(reader)[0] == 502
        with lock:
            assert received == [
                ("/binary", "POST", BINARY),
                ("/next", "GET", b""),
                ("/bad-response", "GET", b""),
            ], received
        print("HTTP wire line endings: binary/pipeline exact; 4 local refusals; 1 origin 502/no replay")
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
