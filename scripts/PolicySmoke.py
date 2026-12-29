"""Tiny fixed-route rate admission and aggregate metrics fixture, local only."""
import argparse
import http.server
import queue
import select
import socket
import struct
import subprocess
import threading
import time
from pathlib import Path

received=[]
class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*args):pass
    def response(self):
        body=self.rfile.read(int(self.headers.get('Content-Length','0')))
        received.append((self.path,self.command,body))
        if self.path.endswith('/stall'):
            time.sleep(2.8);self.close_connection=True;return
        if self.path.endswith('/reset'):
            self.connection.setsockopt(socket.SOL_SOCKET,socket.SO_LINGER,struct.pack('ii',1,0));self.close_connection=True;return
        self.send_response(200);self.send_header('Content-Length','2');self.send_header('Connection','close');self.end_headers();self.wfile.write(b'ok');self.close_connection=True
    do_GET=do_HEAD=do_POST=response

def request(port,path,method='GET',body=b''):
    with socket.create_connection(('127.0.0.1',port),timeout=3) as conn:
        conn.settimeout(3)
        head=f'{method} {path} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: {len(body)}\r\n\r\n'.encode()
        conn.sendall(head+body);chunks=[]
        while True:
            chunk=conn.recv(4096)
            if not chunk:break
            chunks.append(chunk)
    header,body=b''.join(chunks).split(b'\r\n\r\n',1);status=int(header.split(b' ')[1]);
    if status==429: assert b'\r\nRetry-After: 1' in header,header
    return status,body

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin)
    owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start()
    child=None;metrics=queue.Queue();reader=None
    try:
        base=[str(args.binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_port}','--path','/api']
        invalid=subprocess.run(base+['--mode','serial','--rate','1','--burst','1'],capture_output=True,timeout=3)
        assert invalid.returncode==2 and b'require event mode' in invalid.stdout
        invalid=subprocess.run(base+['--rate','1'],capture_output=True,timeout=3)
        assert invalid.returncode==2
        child=subprocess.Popen(base+['--slots','2','--rate','1','--burst','1','--metrics-ms','1000'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        def collect():
            for line in child.stderr: metrics.put(line)
        reader=threading.Thread(target=collect,daemon=True);reader.start()
        assert select.select([child.stdout],[],[],5)[0]
        ready=child.stdout.readline().strip();assert ready.startswith('ready 127.0.0.1:'),ready;port=int(ready.rsplit(':',1)[1])
        assert request(port,'/other')[0]==404
        assert request(port,'/api/first')==(200,b'ok')
        assert request(port,'/api/limited','HEAD')==(429,b'')
        assert received==[('/api/first','GET',b'')],received
        time.sleep(1.1)
        assert request(port,'/api/reset','POST',b'abc')[0]==502
        time.sleep(1.1)
        assert request(port,'/api/last','POST',b'xy')==(200,b'ok')
        deadline=time.monotonic()+3.0;final=None
        while time.monotonic()<deadline:
            line=metrics.get(timeout=max(0.1,deadline-time.monotonic()))
            if not line.startswith('metrics '):continue
            values=dict(word.split('=',1) for word in line.strip().split()[1:]);final=values
            if values.get('completed')=='2' and values.get('failures')=='1':break
        expected={'requests':'5','admitted':'3','limited':'1','rejected':'1','completed':'2','failures':'1','request_body_bytes':'5','completed_response_body_bytes':'4','status_2xx':'2','status_5xx':'0'}
        assert final is not None and all(final.get(k)==v for k,v in expected.items()),final
        assert received==[('/api/first','GET',b''),('/api/reset','POST',b'abc'),('/api/last','POST',b'xy')],received
        assert sum(int(v) for k,v in final.items() if k.startswith('latency_ms_'))==2 and final['admitted_timeouts']=='0',final
        assert final['active_connections']=='0' and 1<=int(final['peak_connections'])<=2 and final['connection_capacity']=='2',final
        with socket.create_connection(('127.0.0.1',port),timeout=3) as first, socket.create_connection(('127.0.0.1',port),timeout=3) as second:
            until=time.monotonic()+2;observed=False
            while time.monotonic()<until:
                line=metrics.get(timeout=max(.1,until-time.monotonic()))
                if not line.startswith('metrics '): continue
                values=dict(word.split('=',1) for word in line.strip().split()[1:])
                if values.get('active_connections')=='2':
                    assert values['peak_connections']=='2' and values['connection_capacity']=='2';observed=True;break
            assert observed,'two simultaneously occupied slots were not visible'
        assert request(port,'/api/stall')[0]==502
        until=time.monotonic()+3;observed=False
        while time.monotonic()<until:
            line=metrics.get(timeout=max(.1,until-time.monotonic()))
            if not line.startswith('metrics '):continue
            values=dict(word.split('=',1) for word in line.strip().split()[1:])
            if values.get('admitted_timeouts')=='1':
                assert values['failures']=='2' and values['completed']=='2' and sum(int(v) for k,v in values.items() if k.startswith('latency_ms_'))==2,values
                observed=True;break
        assert observed,'actual admitted deadline missing'
        print('fixed-route policy passed: completion latency buckets and admitted deadline,  Retry-After and connection gauges, cap/refill + 429 HEAD, no denied origin traffic, 502 admitted failure once, exact byte/status metrics, serial cannot bypass')
    finally:
        if child is not None:
            child.terminate()
            try:child.wait(3)
            except subprocess.TimeoutExpired:child.kill();child.wait(3)
        if reader is not None:reader.join(1)
        origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__':main()
