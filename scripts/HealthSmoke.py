"""Passive fixed-route breaker: no replay, one generation-safe probe."""
import argparse
import http.server
import queue
import subprocess
import socket
import struct
import threading
import time
from pathlib import Path
from ChunkSmoke import start,stop,raw,read_head

lock=threading.Lock();records=[];healthy=False;held=threading.Event();release=threading.Event()
class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*args):pass
    def handle_request(self):
        body=self.rfile.read(int(self.headers.get('Content-Length','0')))
        with lock:records.append((self.server.label,self.path,self.command,body));working=healthy
        if self.server.label=='bad' and not working:
            self.connection.setsockopt(socket.SOL_SOCKET,socket.SO_LINGER,struct.pack('ii',1,0));self.close_connection=True;return
        if self.path=='/bad/probe':held.set();release.wait(3)
        self.send_response(200);self.send_header('Content-Length','2');self.send_header('Connection','close');self.end_headers();self.wfile.write(b'ok');self.close_connection=True
    do_GET=do_POST=handle_request
def server(label):
    s=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin);s.label=label;owner=threading.Thread(target=s.serve_forever,daemon=True);owner.start();return s,owner
def req(path,method='GET',body=b''):
    return f'{method} {path} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: {len(body)}\r\n\r\n'.encode()+body
def status(port,path,expected,method='GET',body=b''):
    r=raw(port,req(path,method,body));assert r.startswith(f'HTTP/1.1 {expected} '.encode()),r
def main():
    global healthy
    p=argparse.ArgumentParser();p.add_argument('binary',type=Path);args=p.parse_args()
    good,g=server('good');bad,b=server('bad');child=None;reader=None;metrics=queue.Queue()
    try:
        child,port=start(args.binary,good,('--slots','4','--route',f'localhost|/bad|127.0.0.1:{bad.server_port}','--failure-threshold','2','--failure-cooldown-ms','500','--metrics-ms','1000'))
        def collect():
            for line in child.stderr:metrics.put(line)
        reader=threading.Thread(target=collect,daemon=True);reader.start()
        status(port,'/bad/one',502,'POST',b'once');status(port,'/bad/two',502);status(port,'/bad/never',503)
        status(port,'/good',200)
        assert records==[('bad','/bad/one','POST',b'once'),('bad','/bad/two','GET',b''),('good','/good','GET',b'')],records
        time.sleep(.6)
        with lock:healthy=True
        with socket.create_connection(('127.0.0.1',port),timeout=3) as probe:
            probe.settimeout(3);probe.sendall(req('/bad/probe'));assert held.wait(1.5)
            status(port,'/bad/other',503);status(port,'/good/two',200)
            release.set()
            with probe.makefile('rb') as r:assert read_head(r)[0]==200 and r.read()==b'ok'
        status(port,'/bad/recovered',200)
        assert [r[1] for r in records]==['/bad/one','/bad/two','/good','/bad/probe','/good/two','/bad/recovered'],records
        until=time.monotonic()+3;observed=False
        while time.monotonic()<until:
            line=metrics.get(timeout=max(.1,until-time.monotonic()))
            if not line.startswith('metrics '):continue
            values=dict(x.split('=',1) for x in line.split()[1:])
            if values['completed']=='4':
                expected={'requests':'8','admitted':'6','rejected':'2','completed':'4','failures':'2','origin_health_rejected':'2','origin_health_blocking_routes':'0'}
                assert all(values.get(k)==v for k,v in expected.items()),values;observed=True;break
        assert observed
        invalid=subprocess.run([str(args.binary.resolve()),'--upstream',f'127.0.0.1:{good.server_port}','--mode','serial','--failure-threshold','1'],capture_output=True,timeout=3)
        assert invalid.returncode==2
        print('passive health: two failures open only matching route, no POST replay, 503 no origin, one held half-open probe, independent good route, successful recovery')
    finally:
        release.set();stop(child)
        if reader:reader.join(1)
        good.shutdown();bad.shutdown();good.server_close();bad.server_close();g.join(3);b.join(3)
if __name__=='__main__':main()
