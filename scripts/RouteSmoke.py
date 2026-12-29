"""Immutable multi-route selection, bounded route-local pools and isolation."""
import argparse
import http.server
import socket
import subprocess
import threading
from pathlib import Path
from ChunkSmoke import read_head,start,stop,raw

lock=threading.Lock()
records=[]
class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def setup(self):
        super().setup()
        self.connection.settimeout(4)
        with lock:
            self.server.identity+=1;self.identity=self.server.identity
    def log_message(self,*args):pass
    def do_GET(self):
        assert self.headers['Host']==f'127.0.0.1:{self.server.server_port}',self.headers
        with lock:records.append((self.server.label,self.identity,self.path,self.headers.get('X-Forwarded-Host')))
        body=self.server.label.encode()
        self.send_response(200);self.send_header('Content-Length',str(len(body)));self.end_headers();self.wfile.write(body)
    def do_HEAD(self):
        self.send_response(200);self.send_header('Content-Length','1');self.end_headers()

def server(label):
    s=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin);s.label=label;s.identity=0
    worker=threading.Thread(target=s.serve_forever,daemon=True);worker.start()
    return s,worker

def req(path,host='localhost',close=True):
    return f'GET {path} HTTP/1.1\r\nHost: {host}\r\n'+('Connection: close\r\n' if close else '')+'\r\n'

def response(reader,body):
    status,headers=read_head(reader)
    assert status==200 and int(headers[b'content-length'][0])==len(body) and reader.read(len(body))==body

def main():
    p=argparse.ArgumentParser();p.add_argument('binary',type=Path);args=p.parse_args()
    one,w1=server('A');two,w2=server('B')
    child=serial=None
    try:
        second=f'127.0.0.1:{two.server_port}';first=f'127.0.0.1:{one.server_port}'
        with socket.socket() as dead:
            dead.bind(('127.0.0.1',0));dead_address=f'127.0.0.1:{dead.getsockname()[1]}'
            routes=('--route',f'localhost|/api/v2|{second}','--route',f'games.local|/|{second}','--route',f'localhost|/broken|{dead_address}')
            child,port=start(args.binary,one,routes+('--slots','4','--origin-pool','2'))
            with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
                conn.settimeout(4)
                with conn.makefile('rb') as reader:
                    conn.sendall((req('/api/v2/a','LOCALHOST',False)+req('/api/v2x','localhost',False)+req('/game','games.local',False)+req('/api/v2/b')).encode())
                    for body in (b'B',b'A',b'B',b'B'):response(reader,body)
                    assert reader.read(1)==b''
            assert [r[2] for r in records]==['/api/v2/a','/api/v2x','/game','/api/v2/b'],records
            assert records[0][1]==records[3][1] and records[2][1]!=records[0][1],records
            assert records[0][3]=='LOCALHOST' and records[2][3]=='games.local',records
            assert raw(port,req('/no','unknown.local').encode()).startswith(b'HTTP/1.1 404 ')
            assert raw(port,req('/broken').encode()).startswith(b'HTTP/1.1 502 ')
            assert raw(port,req('/recovered').encode()).endswith(b'A')
            serial,serial_port=start(args.binary,one,routes+('--mode','serial'))
            assert raw(serial_port,req('/api/v2/a').encode()).endswith(b'B')
            base=[str(args.binary.resolve()),'--upstream',first]
            bad=[
                (['--route',f'LOCALHOST|/|{second}'],b'duplicate route'),
                (['--route',f'localhost|/bad/|{second}'],b'invalid route'),
                (['--route','localhost|/bad|example.com:80'],b'invalid route'),
                (['--route',f'localhost|/bad|{second}','--rate','1','--burst','1'],b'multi-route rate'),
                (['--route',f'localhost|/bad|{second}','--origin-pool','17'],b'total idle'),
                (['--listen','127.0.0.1:12345','--route','localhost|/bad|127.0.0.1:012345'],b'self upstream'),
                (sum((['--route',f'h{i}.local|/|{second}'] for i in range(8)),[]),b'at most 8'),
            ]
            for options,reason in bad:
                result=subprocess.run(base+options,capture_output=True,timeout=3)
                assert result.returncode==2 and reason in result.stdout,(options,result.stdout,result.stderr)
        print('multi-route: longest segment boundary, exact host, pipelined route switch, separate pools on same origin, reuse, explicit failure isolation, serial and bounded config rejection')
    finally:
        stop(serial);stop(child)
        one.shutdown();two.shutdown();one.server_close();two.server_close();w1.join(3);w2.join(3)
if __name__=='__main__':main()
