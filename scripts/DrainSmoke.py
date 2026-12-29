"""Explicit operator marker drain; no signals, network admin endpoint or file deletion."""
import argparse
import http.server
import queue
import select
import socket
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from ChunkSmoke import read_head,raw,stop

lock=threading.Lock();records=[];live=0
active_seen=threading.Event();active_release=threading.Event();hang_seen=threading.Event();hang_release=threading.Event()
class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def setup(self):
        super().setup();global live
        self.connection.settimeout(4)
        with lock:live+=1
    def finish(self):
        global live
        try:super().finish()
        finally:
            with lock:live-=1
    def log_message(self,*args):pass
    def do_GET(self):
        with lock:records.append(self.path)
        if self.path=='/active':active_seen.set();active_release.wait(3)
        if self.path=='/hang':hang_seen.set();hang_release.wait(3);self.close_connection=True;return
        try:self.send_response(200);self.send_header('Content-Length','2');self.end_headers();self.wfile.write(b'ok')
        except (ConnectionError,TimeoutError):pass

def start(binary,origin,directory,deadline):
    process=subprocess.Popen([str(binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_port}','--slots','4','--origin-pool','2','--drain-file','stop.marker','--drain-ms',str(deadline)],cwd=directory,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        assert select.select([process.stdout],[],[],5)[0];line=process.stdout.readline().strip();assert line.startswith('ready 127.0.0.1:'),line
        messages=queue.Queue()
        def collect():
            for item in process.stderr:messages.put(item.strip())
        reader=threading.Thread(target=collect,daemon=True);reader.start()
        return process,int(line.rsplit(':',1)[1]),messages,reader
    except BaseException:stop(process);raise
def wait_line(messages,prefix,timeout=3):
    until=time.monotonic()+timeout
    while time.monotonic()<until:
        line=messages.get(timeout=max(.05,until-time.monotonic()))
        if line.startswith(prefix):return line
    raise AssertionError(prefix)
def refused(port):
    try:
        with socket.create_connection(('127.0.0.1',port),timeout=.3):raise AssertionError('listener accepted after drain observation')
    except OSError:pass
def eof(conn):
    conn.settimeout(2)
    try:assert conn.recv(1)==b''
    except ConnectionResetError:pass
def request(path,close=False):
    return f'GET {path} HTTP/1.1\r\nHost: localhost\r\n'+('Connection: close\r\n' if close else '')+'\r\n'

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin);owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start()
    child=None;reader=None
    try:
        with tempfile.TemporaryDirectory(prefix='proxy-drain-') as directory:
            marker=Path(directory)/'stop.marker'
            child,port,lines,reader=start(args.binary,origin,directory,1500)
            assert raw(port,request('/warm',True).encode()).endswith(b'ok')
            with socket.create_connection(('127.0.0.1',port),timeout=2) as idle, socket.create_connection(('127.0.0.1',port),timeout=2) as partial, socket.create_connection(('127.0.0.1',port),timeout=2) as active:
                partial.sendall(b'GET /not-admitted HTTP/1.1\r\nHost:')
                active.sendall((request('/active')+request('/must-not-admit',True)).encode());assert active_seen.wait(1.5)
                marker.write_text('operator owns this marker')
                assert wait_line(lines,'draining')=='draining';refused(port);eof(idle);eof(partial)
                active_release.set();active.settimeout(2)
                with active.makefile('rb') as r:
                    status,headers=read_head(r);assert status==200 and headers[b'connection']==[b'close'] and r.read(2)==b'ok' and r.read()==b''
                assert child.wait(2)==0 and wait_line(lines,'drain complete')=='drain complete forced=0'
                assert marker.read_text()=='operator owns this marker'
            reader.join(1);child=None
            assert records==['/warm','/active'],records
            until=time.monotonic()+1
            while live and time.monotonic()<until:time.sleep(.02)
            assert live==0,live
            base=[str(args.binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_port}']
            for opts in (['--drain-file','stop.marker'],['--drain-file','../escape'],['--drain-ms','100'],['--drain-file','new.marker','--mode','serial']):
                invalid=subprocess.run(base+opts,cwd=directory,capture_output=True,timeout=3)
                assert invalid.returncode==2 and b'ready ' not in invalid.stdout,(opts,invalid.stdout)
        with tempfile.TemporaryDirectory(prefix='proxy-drain-timeout-') as directory:
            child,port,lines,reader=start(args.binary,origin,directory,200)
            with socket.create_connection(('127.0.0.1',port),timeout=2) as slow:
                slow.sendall(request('/hang').encode());assert hang_seen.wait(1.5)
                startTime=time.monotonic();(Path(directory)/'stop.marker').write_bytes(b'stop')
                wait_line(lines,'draining');refused(port)
                assert child.wait(1.5)==0 and wait_line(lines,'drain complete')=='drain complete forced=1'
                assert time.monotonic()-startTime<1.5;eof(slow)
            reader.join(1);child=None;hang_release.set()
            assert records==['/warm','/active','/hang'],records
        print('graceful drain: closes listener, idle/partial and pool, completes one active exchange without admitting pipelined tail, deadline cancels one stuck exchange, clean exit, operator marker retained and invalid startup rejected')
    finally:
        active_release.set();hang_release.set();stop(child)
        if reader:reader.join(1)
        origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__':main()
