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
stream_payload = bytes(range(256)) * 1200  # 300 KiB in memory, no disk fixture
upload_started = threading.Event()
download_continue = threading.Event()

class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def log_message(self, *args): pass
    def respond(self):
        length = int(self.headers.get('Content-Length', '0'))
        if self.path.endswith('/stream-upload'):
            first = self.rfile.read(4096)
            upload_started.set()
            body = first + self.rfile.read(length-len(first))
        else:
            body = self.rfile.read(length)
        received.append((self.command, self.path, dict(self.headers), body))
        if self.path.endswith('/stream-download') or self.path.endswith('/stream-truncated'):
            self.send_response(200)
            self.send_header('Content-Length', str(len(stream_payload)))
            self.send_header('Content-Type', 'application/octet-stream')
            self.end_headers()
            self.wfile.write(stream_payload[:4096]); self.wfile.flush()
            if self.path.endswith('/stream-download'):
                if download_continue.wait(2): self.wfile.write(stream_payload[4096:])
            self.close_connection = True
            return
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
        self.send_header('Connection', 'close, Proxy-Authenticate')
        self.send_header('Proxy-Authenticate', 'do-not-forward')
        self.end_headers()
        if self.command != 'HEAD': self.wfile.write(payload[:2]); self.wfile.flush(); self.wfile.write(payload[2:])
        self.close_connection = True
    do_GET = do_POST = do_HEAD = respond

def call(port, request, suffix=b'', half_close=False):
    # Historical short-connection fixture requests explicit close; new persistent tests below use raw framing.
    header, separator, rest = request.partition(b'\r\n\r\n')
    if separator and b'\r\nconnection:' not in header.lower():
        request = header + b'\r\nConnection: close' + separator + rest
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


def read_response(reader, head=False):
    first = reader.readline()
    assert first.startswith(b'HTTP/1.1 '), first
    status = int(first.split(b' ')[1]); fields = {}
    while True:
        line = reader.readline()
        assert line, 'unexpected EOF in response headers'
        if line == b'\r\n': break
        key, value = line.split(b':', 1); fields.setdefault(key.lower(), []).append(value.strip())
    size = 0 if head or status in (204,304) else int(fields[b'content-length'][0])
    body = reader.read(size); assert len(body) == size
    return status, fields, body


def keepalive_smoke(port):
    get = b'GET /api?one HTTP/1.1\r\nHost: localhost\r\n\r\n'
    post = b'POST /api?two HTTP/1.1\r\nHost: localhost\r\nContent-Length: 6\r\n\r\n' + payload
    head = b'HEAD /api?three HTTP/1.1\r\nHost: localhost\r\n\r\n'
    close = b'GET /api?last HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n'
    before = len(received)
    with socket.create_connection(('127.0.0.1', port), timeout=4) as conn:
        conn.settimeout(4)
        with conn.makefile('rb') as reader:
            # First read may contain multiple requests and a partial next header.
            conn.sendall(get + post + head[:17])
            first = read_response(reader); second = read_response(reader)
            assert first[0] == 200 and first[2] == payload and first[1][b'connection'] == [b'keep-alive']
            assert second[0] == 201 and second[2] == payload and second[1][b'connection'] == [b'keep-alive']
            conn.sendall(head[17:] + close)
            third = read_response(reader, head=True); fourth = read_response(reader)
            assert third[0] == 200 and third[2] == b'' and third[1][b'content-length'] == [b'6']
            assert fourth[0] == 200 and fourth[2] == payload and fourth[1][b'connection'] == [b'close']
            assert reader.read(1) == b''
    exchanges=received[before:]
    assert [x[0:2] for x in exchanges] == [('GET','/api?one'),('POST','/api?two'),('HEAD','/api?three'),('GET','/api?last')], exchanges
    assert exchanges[1][3] == payload and all(x[2].get('Connection', '').lower() == 'close' for x in exchanges)
    with socket.create_connection(('127.0.0.1', port), timeout=4) as conn:
        conn.settimeout(4)
        with conn.makefile('rb') as reader:
            for i in range(64):
                conn.sendall(get)
                status,fields,body=read_response(reader)
                assert status==200 and body==payload
                assert fields[b'connection']==[b'close' if i==63 else b'keep-alive']
            assert reader.read(1)==b''
    # A reused connection with an incomplete next header must not block another client.
    with socket.create_connection(('127.0.0.1', port), timeout=4) as conn:
        conn.settimeout(5)
        with conn.makefile('rb') as reader:
            conn.sendall(get); assert read_response(reader)[0]==200
            conn.sendall(b'GET /api HTTP/1.1\r\nHost: localhost\r\n')
            start=time.monotonic(); assert call(port,get)[0]==200 and time.monotonic()-start<1.5
            status,fields,_=read_response(reader); assert status==400 and fields[b'connection']==[b'close']
            assert reader.read(1)==b''
    print('keepalive/pipeline passed: FIFO mixed methods/binary body, partial header carry, request cap 64, reused slow-peer isolation')


def streaming_smoke(port):
    prefix=stream_payload[:4096]
    last=b'GET /api?after-stream HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n'
    before=len(received)
    with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
        conn.settimeout(4)
        with conn.makefile('rb') as reader:
            request=(f'POST /api/stream-upload HTTP/1.1\r\nHost: localhost\r\nContent-Length: {len(stream_payload)}\r\n\r\n').encode()
            conn.sendall(request+prefix)
            assert upload_started.wait(1.5), 'origin did not receive prefix before upload completed'
            conn.sendall(stream_payload[len(prefix):]+last)
            assert read_response(reader)[0:3:2]==(201,payload)
            assert read_response(reader)[0:3:2]==(200,payload)
            assert reader.read(1)==b''
    assert received[before][3]==stream_payload and received[before+1][1]=='/api?after-stream'
    with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
        conn.settimeout(4)
        with conn.makefile('rb') as reader:
            conn.sendall(b'GET /api/stream-download HTTP/1.1\r\nHost: localhost\r\n\r\n')
            assert reader.readline().startswith(b'HTTP/1.1 200 ')
            fields={}
            while True:
                line=reader.readline();assert line
                if line==b'\r\n':break
                name,value=line.split(b':',1);fields[name.lower()]=value.strip()
            assert int(fields[b'content-length'])==len(stream_payload)
            assert reader.read(len(prefix))==prefix, 'client did not receive prefix before origin completed'
            download_continue.set()
            assert reader.read(len(stream_payload)-len(prefix))==stream_payload[len(prefix):]
            conn.sendall(last);assert read_response(reader)[0:3:2]==(200,payload);assert reader.read(1)==b''
    status, header, partial=call(port,b'GET /api/stream-truncated HTTP/1.1\r\nHost: localhost\r\n\r\n')
    assert status==200 and b'content-length: 307200' in header and partial==prefix, (status,len(partial))
    assert b'HTTP/1.1' not in partial
    assert call(port,b'POST /api HTTP/1.1\r\nHost: localhost\r\nContent-Length: 67108865\r\n\r\n')[0]==400
    assert call(port,b'GET /api HTTP/1.1\r\nHost: localhost\r\n\r\n')[0]==200
    print('streaming passed: early producer and consumer prefix, exact 300 KiB binary bodies, pipeline/keepalive tail, late truncation close, oversized declaration rejected')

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
        status, headers, body = call(port, b'POST /api?x=1 HTTP/1.1\r\nHost: localhost\r\nContent-Length: 6\r\nConnection: close, TE\r\nTE: spoof\r\nX-Forwarded-For: spoof\r\nForwarded: spoof\r\n\r\n', payload)
        assert status == 201 and body == payload, (status, body)
        assert headers.count(b'set-cookie:') == 2 and b'proxy-authenticate:' not in headers
        method, path, upstream, uploaded = received[-1]
        upstream = {key.lower(): value for key, value in upstream.items()}
        assert method == 'POST' and path == '/api?x=1' and uploaded == payload
        assert upstream['host'] == f'127.0.0.1:{origin.server_port}' and upstream['x-forwarded-host'] == 'localhost'
        assert 'te' not in upstream and 'x-forwarded-for' not in upstream and 'forwarded' not in upstream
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
            keepalive_smoke(port)
            streaming_smoke(port)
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
