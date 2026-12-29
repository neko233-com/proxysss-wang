"""Tiny socket fixtures for strict chunked relay and late-error semantics."""
import argparse
import http.server
import queue
import select
import socket
import subprocess
import threading
import time
from pathlib import Path

chunks_a=b'\x00\xffA\r\n';chunks_b=b'hello\x80';received=[];identity=0;release=threading.Event();sent_prefix=threading.Event();upload_first=threading.Event();lock=threading.Lock()

def read_head(reader):
    line=reader.readline();assert line.startswith(b'HTTP/1.1 '),line
    status=int(line.split(b' ')[1]);fields={}
    while True:
        line=reader.readline();assert line
        if line==b'\r\n':return status,fields
        key,value=line.split(b':',1);fields.setdefault(key.lower(),[]).append(value.strip())

def read_chunk(reader, expected_extension=False):
    line=reader.readline();assert line.endswith(b'\r\n') and line[:-2],line
    if expected_extension:assert line.endswith(b';note="exact"\r\n'),line
    length=int(line[:-2].split(b";",1)[0],16)
    if length==0:
        assert reader.read(2)==b'\r\n';return None
    data=reader.read(length);assert len(data)==length and reader.read(2)==b'\r\n';return data

def read_chunks(reader):
    parts=[]
    while True:
        chunk=read_chunk(reader)
        if chunk is None:return b''.join(parts)
        parts.append(chunk)

def wire_chunk(data):return f'{len(data):x};note="exact"\r\n'.encode()+data+b'\r\n'
class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def setup(self):
        super().setup();global identity
        self.connection.settimeout(4)
        with lock:identity+=1;self.identity=identity
    def log_message(self,*args):pass
    def respond(self):
        try:
            if self.headers.get('Transfer-Encoding','').lower()=='chunked':
                if self.path=='/upload':
                    first=read_chunk(self.rfile,True);assert first==chunks_a;upload_first.set();body=first+read_chunks(self.rfile)
                else:body=read_chunks(self.rfile)
            else:body=self.rfile.read(int(self.headers.get('Content-Length','0')))
        except (AssertionError,ValueError,ConnectionError,TimeoutError):self.close_connection=True;return
        with lock:received.append((self.path,self.identity,self.command,body,self.headers.get('Transfer-Encoding')))
        if self.path=='/late':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n1\r\nx\r\n0\r\nX: y\r\n\r\n');self.close_connection=True;return
        if self.path=='/truncated':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n4\r\nxy');self.close_connection=True;return
        if self.path=='/head-chunk':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n');self.close_connection=True;return
        if self.path=='/download':
            self.send_response(200);self.send_header('Transfer-Encoding','chunked');self.end_headers()
            self.wfile.write(wire_chunk(chunks_a));self.wfile.flush();sent_prefix.set()
            if release.wait(2):
                self.wfile.write(wire_chunk(chunks_b)+b'0\r\n\r\n');self.wfile.flush()
            else:self.close_connection=True
            return
        self.send_response(201 if self.command=='POST' else 200);self.send_header('Content-Length','2');self.end_headers()
        if self.command!='HEAD':self.wfile.write(b'ok');self.wfile.flush()
    do_GET=do_POST=do_HEAD=respond

def raw(port,request):
    with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
        conn.settimeout(4);conn.sendall(request);parts=[]
        while True:
            try:data=conn.recv(4096)
            except ConnectionResetError:break
            if not data:break
            parts.append(data)
    return b''.join(parts)

def start(binary,origin,extra=()):
    process=subprocess.Popen([str(binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_port}',*extra],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        assert select.select([process.stdout],[],[],5)[0]
        ready=process.stdout.readline().strip();assert ready.startswith('ready 127.0.0.1:'),ready
        return process,int(ready.rsplit(':',1)[1])
    except BaseException:
        stop(process);raise

def stop(process):
    if process is None:return
    process.terminate()
    try:process.wait(3)
    except subprocess.TimeoutExpired:process.kill();process.wait(3)

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin);worker=threading.Thread(target=origin.serve_forever,daemon=True);worker.start()
    child=None;serial=None;metric_reader=None;metrics=queue.Queue()
    close_get=b'GET /tail HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n'
    try:
        child,port=start(args.binary,origin,('--origin-pool','2','--slots','4','--metrics-ms','1000'))
        def collect():
            for line in child.stderr:metrics.put(line)
        metric_reader=threading.Thread(target=collect,daemon=True);metric_reader.start()
        with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
            conn.settimeout(4)
            with conn.makefile('rb') as reader:
                conn.sendall(b'POST /upload HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: chunked\r\n\r\n'+wire_chunk(chunks_a)[:2]);time.sleep(.02)
                conn.sendall(wire_chunk(chunks_a)[2:]);assert upload_first.wait(1.5), 'origin did not receive first chunk before request completed'
                conn.sendall(wire_chunk(chunks_b)+b'0\r\n\r');time.sleep(.02)
                conn.sendall(b'\n'+close_get)
                assert read_head(reader)[0]==201 and reader.read(2)==b'ok'
                assert read_head(reader)[0]==200 and reader.read(2)==b'ok' and reader.read(1)==b''
        assert received[0][0]=='/upload' and received[0][3]==chunks_a+chunks_b and received[0][4]=='chunked'
        with socket.create_connection(('127.0.0.1',port),timeout=4) as conn:
            conn.settimeout(4)
            with conn.makefile('rb') as reader:
                conn.sendall(b'GET /download HTTP/1.1\r\nHost: localhost\r\n\r\n')
                status,fields=read_head(reader);assert status==200 and fields[b'transfer-encoding']==[b'chunked']
                assert read_chunk(reader,True)==chunks_a and sent_prefix.is_set();release.set()
                assert read_chunks(reader)==chunks_b
                conn.sendall(close_get);assert read_head(reader)[0]==200 and reader.read(2)==b'ok' and reader.read(1)==b''
        assert received[0][1]==received[1][1]==received[2][1]==received[3][1],received
        # Completion metrics count decoded body bytes, never raw chunk metadata.
        until=time.monotonic()+3;values={}
        while time.monotonic()<until:
            line=metrics.get(timeout=max(.1,until-time.monotonic()))
            if not line.startswith('metrics '):continue
            values=dict(x.split('=',1) for x in line.split()[1:])
            if values.get('completed')=='4':break
        expected={'completed':'4','request_body_bytes':str(len(chunks_a+chunks_b)),'completed_response_body_bytes':str(6+len(chunks_a+chunks_b))}
        assert all(values.get(k)==v for k,v in expected.items()),values
        before=len(received)
        for fields in (b'Transfer-Encoding: chunked\r\nContent-Length: 0',b'Transfer-Encoding: chunked\r\nTransfer-Encoding: chunked',b'Transfer-Encoding: gzip, chunked',b'Transfer-Encoding: chunked\r\nTrailer: X',b'Transfer-Encoding: chunked\r\nConnection: Transfer-Encoding'):
            request=b'POST /bad HTTP/1.1\r\nHost: localhost\r\n'+fields+b'\r\n\r\n0\r\n\r\n'
            assert raw(port,request).startswith(b'HTTP/1.1 400 '),fields
        assert len(received)==before
        for body in (b'Q\r\n',b'1;=y\r\nx\r\n0\r\n\r\n',b'4000001\r\n',b'1\r\nx!\r\n',b'0\r\nX: y\r\n\r\n'):
            request=b'POST /bad HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nTransfer-Encoding: chunked\r\n\r\n'+body
            assert raw(port,request).startswith(b'HTTP/1.1 400 '),body
        assert len(received)==before
        late=raw(port,b'GET /late HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n')
        header,partial=late.split(b'\r\n\r\n',1);assert header.startswith(b'HTTP/1.1 200 ') and partial==b'1\r\nx\r\n',late
        truncated=raw(port,b'GET /truncated HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n');header,partial=truncated.split(b'\r\n\r\n',1);assert header.startswith(b'HTTP/1.1 200 ') and partial==b'4\r\nxy'
        head=raw(port,b'HEAD /head-chunk HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n');assert head.startswith(b'HTTP/1.1 502 ') and head.endswith(b'\r\n\r\n')
        assert raw(port,close_get).startswith(b'HTTP/1.1 200 ')
        serial,serial_port=start(args.binary,origin,('--mode','serial'))
        assert raw(serial_port,b'POST /upload HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\n').startswith(b'HTTP/1.1 400 ')
        print('chunk relay passed: split size/data/terminal, binary upload and early response prefix, persistent FIFO tails and pooled origin, decoded metrics, ambiguous framing/hex/malformed extensions/trailers reject, valid extension exact prefix, late invalid closes')
    finally:
        release.set();stop(serial);stop(child)
        if metric_reader is not None:metric_reader.join(1)
        origin.shutdown();origin.server_close();worker.join(3)
if __name__=='__main__':main()
