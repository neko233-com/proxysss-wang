"""Small local-only origin-pool contract: no replay, stale and bounded idle handles."""
import argparse
import concurrent.futures
import http.server
import select
import socket
import struct
import subprocess
import threading
import time
from pathlib import Path

lock = threading.Lock()
sequence = 0
live = set()
requests = []
barrier = threading.Barrier(3)

class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.1'
    def setup(self):
        super().setup()
        global sequence
        self.connection.settimeout(8)
        with lock:
            sequence += 1; self.identity = sequence; live.add(self.identity)
    def finish(self):
        try: super().finish()
        finally:
            with lock: live.discard(self.identity)
    def log_message(self, *args): pass
    def respond(self):
        data=self.rfile.read(int(self.headers.get('Content-Length','0')))
        with lock: requests.append((self.path,self.identity,self.command,data,self.headers.get('Connection')))
        if self.path == '/reset':
            self.connection.setsockopt(socket.SOL_SOCKET,socket.SO_LINGER,struct.pack('ii',1,0));self.close_connection=True;return
        if self.path == '/bad':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Length: 2\r\n\r\nok');self.close_connection=True;return
        if self.path == '/surplus':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nokEXTRA');self.close_connection=True;return
        if self.path == '/hold': barrier.wait(3)
        self.send_response(200);self.send_header('Content-Length','2')
        if self.path == '/close': self.send_header('Connection','close')
        else: self.send_header('Connection','keep-alive')
        self.end_headers();self.wfile.write(b'ok');self.wfile.flush()
        if self.path in ('/close','/stale'):self.close_connection=True
    do_GET = do_POST = respond

def request(port,path,method='GET',body=b''):
    with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
        conn.settimeout(4)
        head=f'{method} {path} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: {len(body)}\r\n\r\n'.encode()
        conn.sendall(head+body); chunks=[]
        while True:
            chunk=conn.recv(4096)
            if not chunk:break
            chunks.append(chunk)
    raw=b''.join(chunks);head,body=raw.split(b'\r\n\r\n',1)
    return int(head.split(b' ')[1]),body

def latest(path):
    with lock: return next(r for r in reversed(requests) if r[0]==path)

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin)
    owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start()
    child=subprocess.Popen([str(args.binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_port}','--origin-pool','2','--slots','4'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        assert select.select([child.stdout],[],[],5)[0], 'readiness timeout'
        ready=child.stdout.readline().strip();assert ready.startswith('ready 127.0.0.1:'),ready;port=int(ready.rsplit(':',1)[1])
        assert request(port,'/first')==(200,b'ok');one=latest('/first')
        assert request(port,'/second')==(200,b'ok');assert latest('/second')[1]==one[1] and one[4]=='keep-alive'
        assert request(port,'/close')==(200,b'ok');assert latest('/close')[1]==one[1]
        assert request(port,'/fresh')==(200,b'ok');assert latest('/fresh')[1]!=one[1]
        assert request(port,'/stale')==(200,b'ok');old=latest('/stale')[1];time.sleep(.1)
        assert request(port,'/after-stale')==(200,b'ok');assert latest('/after-stale')[1]!=old
        assert request(port,'/bad')[0]==502;bad=latest('/bad')[1]
        assert request(port,'/after-bad')==(200,b'ok');assert latest('/after-bad')[1]!=bad
        assert request(port,'/surplus')[0]==502;surplus=latest('/surplus')[1]
        assert request(port,'/after-surplus')==(200,b'ok');assert latest('/after-surplus')[1]!=surplus
        assert request(port,'/reset','POST',b'non-idempotent')[0]==502
        with lock: assert sum(r[0]=='/reset' for r in requests)==1
        assert request(port,'/after-reset')==(200,b'ok');assert latest('/after-reset')[1]!=latest('/reset')[1]
        assert request(port,'/close')==(200,b'ok')
        for i in range(64): assert request(port,f'/cap-{i}')==(200,b'ok')
        first=latest('/cap-0')[1];assert latest('/cap-63')[1]==first
        assert request(port,'/cap-64')==(200,b'ok');assert latest('/cap-64')[1]!=first
        before=latest('/cap-64')[1];time.sleep(2.8)
        assert request(port,'/after-idle')==(200,b'ok');assert latest('/after-idle')[1]!=before
        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as executor:
            futures=[executor.submit(request,port,'/hold') for _ in range(3)]
            assert all(f.result(timeout=5)==(200,b'ok') for f in futures)
        expiry=time.monotonic()+1.5
        while time.monotonic()<expiry:
            with lock: count=len(live)
            if count<=2:break
            time.sleep(.02)
        assert count<=2, ('idle cap',count)
        assert request(port,'/after-hold')==(200,b'ok')
        print('origin pool passed: distinct client reuse, close/stale/bad/surplus eviction, non-idempotent reset no replay, 64-use/idle caps and bounded 2-idle pool')
    finally:
        child.terminate()
        try:child.wait(3)
        except subprocess.TimeoutExpired:child.kill();child.wait(3)
        origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__': main()
