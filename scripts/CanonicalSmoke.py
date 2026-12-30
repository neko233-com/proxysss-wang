#!/usr/bin/env python3
"""Small primary source-VM gate for exact canonical H1; synthetic loopback only."""
import os
import select
import socket
import subprocess
import sys
import threading
from pathlib import Path
import PoolSmoke as p


def main():
    if len(sys.argv) != 2:
        raise SystemExit('usage: CanonicalSmoke.py <reviewed Wang compiler>')
    compiler = Path(sys.argv[1]).resolve(strict=True)
    repo = Path(__file__).resolve().parent.parent
    origin = p.http.server.ThreadingHTTPServer(('127.0.0.1', 0), p.Origin)
    owner = threading.Thread(target=origin.serve_forever, daemon=True)
    owner.start()
    child = subprocess.Popen([str(compiler), 'run', str(repo), '--', '--upstream',
        f'127.0.0.1:{origin.server_port}', '--origin-pool', '2', '--slots', '4'],
        stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        env={**os.environ, 'CWANG': '0'})
    try:
        assert select.select([child.stdout], [], [], 5)[0], 'readiness timeout'
        ready = child.stdout.readline().strip()
        assert ready.startswith('ready 127.0.0.1:'), ready
        port = int(ready.rsplit(':', 1)[1])
        assert p.request(port, '/first') == (200, b'ok')
        first = p.latest('/first')
        assert p.request(port, '/second') == (200, b'ok')
        assert p.latest('/second')[1] == first[1]
        with socket.create_connection(('127.0.0.1', port), timeout=4) as client:
            client.sendall(b'POST /malformed HTTP/1.1\r\nHost: localhost\r\nContent-Length: 1\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx')
            raw = client.recv(4096)
            assert raw.startswith(b'HTTP/1.1 400 '), raw
        assert not any(x[0] == '/malformed' for x in p.requests)
        assert p.request(port, '/reset', 'POST', b'once')[0] == 502
        assert sum(x[0] == '/reset' for x in p.requests) == 1
        print('H1 reuse, duplicate length refusal before dispatch, reset POST once/no replay PASS')
    finally:
        child.terminate()
        try:
            child.wait(3)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait(3)
        error = child.stderr.read()
        origin.shutdown()
        origin.server_close()
        owner.join(2)
        if error:
            print(error[:1000], file=sys.stderr)


if __name__ == '__main__':
    main()
