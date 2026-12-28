"""Only synthetic loopback HTTP traffic. Own and clean subprocess on all paths."""
import argparse
import concurrent.futures
import http.server
import socket
import struct
import subprocess
import threading
import time
from pathlib import Path

received = []
payload = bytes([0, 255, 128, 13, 10, 42])

class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *args): pass
    def respond(self):
        body = self.rfile.read(int(self.headers.get('Content-Length', '0')))
        received.append((self.command, self.path, dict(self.headers), body))
        if self.path.endswith('/reset'):
            self.connection.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 0))
            self.close_connection = True
            return
        if self.path.endswith('/cached'):
            self.send_response(304)
            self.send_header('Content-Length', str(len(payload)))
            self.end_headers()
            self.close_connection = True
            return
        if self.path.endswith('/bad'):
            self.wfile.write(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nContent-Length: 0\r\n\r\n')
            self.close_connection = True
            return
        if self.path.endswith('/short'):
            self.wfile.write(b'HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\n1')
            self.close_connection = True
            return
        if self.path.endswith('/empty'):
            self.send_response(204)
            self.end_headers()
            self.close_connection = True
            return
        self.send_response(201 if self.command == 'POST' else 200)
        self.send_header('Content-Length', str(len(payload)))
        self.send_header('Content-Type', 'application/octet-stream')
        self.send_header('Set-Cookie', 'a=1')
        self.send_header('Set-Cookie', 'b=2')
        self.send_header('Connection', 'close, internal')
        self.send_header('Internal', 'do-not-forward')
        self.end_headers()
        if self.command != 'HEAD': self.wfile.write(payload[:2]); self.wfile.flush(); self.wfile.write(payload[2:])
        self.close_connection = True
    do_GET = do_POST = do_HEAD = respond

def call(port, request, suffix=b'', half_close=False):
    with socket.create_connection(('127.0.0.1', port), timeout=4) as conn:
        conn.settimeout(5)
        conn.sendall(request)
        if suffix: conn.sendall(suffix)
        if half_close: conn.shutdown(socket.SHUT_WR)
        chunks = []
        while True:
            try: chunk = conn.recv(65536)
            except ConnectionResetError: break
            if not chunk: break
            chunks.append(chunk)
    header, body = b''.join(chunks).split(b'\r\n\r\n', 1)
    return int(header.split(b' ')[1]), header.lower(), body

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('binary', type=Path)
    parser.add_argument('--mode', choices=('event', 'serial'), default='event')
    args = parser.parse_args()
    self_loop = subprocess.run([str(args.binary.resolve()), '--listen', '127.0.0.1:80', '--upstream', '127.0.0.1:080'], capture_output=True, text=True, timeout=3)
    assert self_loop.returncode == 2 and 'self upstream' in self_loop.stdout, self_loop.stdout
    origin = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Origin)
    thread = threading.Thread(target=origin.serve_forever, daemon=True)
    thread.start()
    child = subprocess.Popen([str(args.binary.resolve()), '--listen', '127.0.0.1:0', '--upstream', f'127.0.0.1:{origin.server_port}', '--host', 'localhost', '--path', '/api', '--mode', args.mode, '--slots', '2'], stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        import select
        assert select.select([child.stdout], [], [], 5)[0], 'readiness timeout'
        ready = child.stdout.readline().strip()
        assert ready.startswith('ready 127.0.0.1:'), ready
        port = int(ready.rsplit(':', 1)[1])
        status, headers, body = call(port, b'POST /api?x=1 HTTP/1.1\r\nHost: localhost\r\nContent-Length: 6\r\nConnection: close, ghost\r\nGhost: spoof\r\nX-Forwarded-For: spoof\r\nForwarded: spoof\r\n\r\n', payload)
        assert status == 201 and body == payload, (status, body)
        assert headers.count(b'set-cookie:') == 2 and b'internal:' not in headers
        method, path, upstream, uploaded = received[-1]
        upstream = {key.lower(): value for key, value in upstream.items()}
        assert method == 'POST' and path == '/api?x=1' and uploaded == payload
        assert upstream['host'] == f'127.0.0.1:{origin.server_port}' and upstream['x-forwarded-host'] == 'localhost'
        assert 'ghost' not in upstream and 'x-forwarded-for' not in upstream and 'forwarded' not in upstream
        status, header, body = call(port, b'HEAD /api HTTP/1.1\r\nHost: localhost\r\n\r\n')
        assert status == 200 and b'content-length: 6' in header and body == b''
        assert call(port, b'GET /api/empty HTTP/1.1\r\nHost: localhost\r\n\r\n')[0:1] == (204,)
        cached_status, cached_header, cached_body = call(port, b'GET /api/cached HTTP/1.1\r\nHost: localhost\r\n\r\n')
        assert cached_status == 304 and b'content-length: 6' in cached_header and not cached_body
        missing_status, _, missing_body = call(port, b'HEAD /other HTTP/1.1\r\nHost: localhost\r\n\r\n')
        assert missing_status == 404 and not missing_body
        before = len(received)
        for request, expected in [(b'GET /api HTTP/1.1\r\nHost: wrong\r\n\r\n',404),(b'GET /apix HTTP/1.1\r\nHost: localhost\r\n\r\n',404),(b'GET http://other/ HTTP/1.1\r\nHost: localhost\r\n\r\n',400),(b'POST /api HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\nContent-Length: 0\r\n\r\n',400),(b'POST /api HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: chunked\r\nContent-Length: 0\r\n\r\n',400),(b'GET /api HTTP/1.1\r\nHost: localhost\r\nConnection: Host\r\n\r\n',400)]:
            assert call(port, request)[0] == expected
        assert len(received) == before
        assert call(port, b'GET /api/bad HTTP/1.1\r\nHost: localhost\r\n\r\n')[0] == 502
        assert call(port, b'GET /api/short HTTP/1.1\r\nHost: localhost\r\n\r\n')[0] == 502
        assert call(port, b'GET /api/reset HTTP/1.1\r\nHost: localhost\r\n\r\n')[0] == 502
        assert call(port, b'GET /api HTTP/1.1\r\nHost: localhost\r\n\r\n')[0] == 200
        assert call(port, b'GET /api HTTP/1.1\r\nHost: localhost\r\n\r\n', half_close=True)[0] == 200
        if args.mode == 'event':
            partial = b'GET /api HTTP/1.1\r\nHost: localhost\r\n'
            valid = b'GET /api HTTP/1.1\r\nHost: localhost\r\n\r\n'
            with socket.create_connection(('127.0.0.1', port), timeout=4) as slow:
                slow.settimeout(5); slow.sendall(partial)
                start = time.monotonic()
                assert call(port, valid)[0] == 200 and time.monotonic() - start < 1.5, 'slow client blocked peer'
                timed_out = b''
                while True:
                    chunk = slow.recv(4096)
                    if not chunk: break
                    timed_out += chunk
                assert timed_out.startswith(b'HTTP/1.1 400 '), timed_out
            with socket.create_connection(('127.0.0.1', port), timeout=4) as one, socket.create_connection(('127.0.0.1', port), timeout=4) as two, concurrent.futures.ThreadPoolExecutor(max_workers=1) as worker:
                one.sendall(partial); two.sendall(partial); time.sleep(.15)
                before = len(received)
                pending = worker.submit(call, port, valid)
                time.sleep(.2)
                assert not pending.done() and len(received) == before, 'connection cap failed'
                one.close()
                assert pending.result(timeout=1.5)[0] == 200, 'freed slot did not serve queued peer'
            assert call(port, valid)[0] == 200
            print('event slot fairness passed: slow peer isolation, timeout release, two-slot cap, queued peer')
        origin.shutdown(); origin.server_close(); thread.join(3)
        assert call(port, b'GET /api HTTP/1.1\r\nHost: localhost\r\n\r\n')[0] == 502
        print('native loopback smoke passed: binary POST/HEAD/204/304, duplicate Set-Cookie, hop and identity stripping, host/path, smuggling guards, truncated/reset/unavailable origin, same-port loop rejected')
    finally:
        child.terminate()
        try: child.wait(3)
        except subprocess.TimeoutExpired: child.kill(); child.wait(3)
        origin.shutdown(); origin.server_close(); thread.join(3)

if __name__ == '__main__': main()
