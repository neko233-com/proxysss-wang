"""Bounded declared trailer forwarding and late failure; owned loopback only."""
import argparse
import http.server
import socket
import threading
from pathlib import Path
from ChunkSmoke import read_head, start, stop, raw

upload_terminal=b'0;done\r\nContent-Digest: sha-256=:YWJj:\r\nrepr-digest: sha-256=:ZGVm:\r\n\r\n'
download_terminal=b'0\r\nContent-Digest: sha-256=:eHl6:\r\n\r\n'
header=b'Trailer: Content-Digest, Repr-Digest\r\n'
upload_prefix=b'3\r\nabc\r\n'
download_prefix=b'3\r\nxyz\r\n'
received=[]
partial=threading.Event()
release=threading.Event()
late=threading.Event()

class Origin(http.server.BaseHTTPRequestHandler):
    protocol_version='HTTP/1.1'
    def log_message(self,*args):pass
    def respond(self):
        self.connection.settimeout(4)
        received.append((self.path,'header',self.headers.get('Trailer')))
        if self.path in ('/upload','/bad-upload'):
            if self.rfile.read(len(upload_prefix))!=upload_prefix:return
            partial.set()
            actual=self.rfile.read(len(upload_terminal))
            if actual!=upload_terminal:
                self.close_connection=True;return
            received.append((self.path,'complete',actual))
        if self.path in ('/download','/bad-download'):
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: Content-Digest\r\nConnection: close\r\n\r\n'+download_prefix)
            if self.path=='/download':
                if release.wait(2):self.connection.sendall(download_terminal)
            else:
                if late.wait(2):self.connection.sendall(b'0\r\nAuthorization: secret\r\n\r\n')
            self.close_connection=True;return
        if self.path=='/bad-response-header':
            self.connection.sendall(b'HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nTrailer: Authorization\r\n\r\n0\r\n\r\n')
            self.close_connection=True;return
        self.send_response(200);self.send_header('Content-Length','2');self.end_headers();self.wfile.write(b'ok')
    do_GET=do_POST=respond

def post(path,fields=header):
    return b'POST '+path+b' HTTP/1.1\r\nHost: localhost\r\nTransfer-Encoding: chunked\r\n'+fields+b'\r\n'

def main():
    parser=argparse.ArgumentParser();parser.add_argument('binary',type=Path);args=parser.parse_args()
    origin=http.server.ThreadingHTTPServer(('127.0.0.1',0),Origin);owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start()
    child=None
    tail=b'GET /tail HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n'
    try:
        child,port=start(args.binary,origin,('--slots','4','--origin-pool','2'))
        with socket.create_connection(('127.0.0.1',port),timeout=4) as client:
            client.settimeout(4)
            with client.makefile('rb') as reader:
                client.sendall(post(b'/upload')+upload_prefix)
                assert partial.wait(1.5)
                client.sendall(upload_terminal[:-1]);client.sendall(upload_terminal[-1:]+tail)
                assert read_head(reader)[0]==200 and reader.read(2)==b'ok'
                assert read_head(reader)[0]==200 and reader.read(2)==b'ok' and reader.read(1)==b''
        assert ('/upload','header','Content-Digest, Repr-Digest') in received
        assert ('/upload','complete',upload_terminal) in received
        with socket.create_connection(('127.0.0.1',port),timeout=4) as client:
            client.settimeout(4)
            with client.makefile('rb') as reader:
                client.sendall(b'GET /download HTTP/1.1\r\nHost: localhost\r\n\r\n'+tail)
                status,fields=read_head(reader)
                assert status==200 and fields[b'trailer']==[b'Content-Digest']
                assert reader.read(len(download_prefix))==download_prefix;release.set()
                assert reader.read(len(download_terminal))==download_terminal
                assert read_head(reader)[0]==200 and reader.read(2)==b'ok' and reader.read(1)==b''
        before=len(received)
        for name in (b'Content-Length',b'Authorization',b'Host',b'Transfer-Encoding',b'Connection',b'Set-Cookie'):
            assert raw(port,post(b'/forbidden',b'Trailer: '+name+b'\r\n')+b'0\r\n\r\n').startswith(b'HTTP/1.1 400 ')
        assert len(received)==before
        partial.clear()
        with socket.create_connection(('127.0.0.1',port),timeout=4) as client:
            client.settimeout(4)
            with client.makefile('rb') as reader:
                client.sendall(post(b'/bad-upload')+upload_prefix);assert partial.wait(1.5)
                client.sendall(b'0\r\nAuthorization: secret\r\n\r\n')
                assert read_head(reader)[0]==400
                assert b'Bad Request' in reader.read()
        assert not any(x[:2]==('/bad-upload','complete') for x in received)
        assert sum(x[:2]==('/bad-upload','header') for x in received)==1
        with socket.create_connection(('127.0.0.1',port),timeout=4) as client:
            client.settimeout(4)
            with client.makefile('rb') as reader:
                client.sendall(b'GET /bad-download HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n')
                assert read_head(reader)[0]==200 and reader.read(len(download_prefix))==download_prefix
                late.set();assert reader.read()==b''
        assert raw(port,b'GET /bad-response-header HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n').startswith(b'HTTP/1.1 502 ')
        assert raw(port,tail).endswith(b'ok')
        print('trailers: exact upload/download terminal + split and FIFO tails, forbidden declarations no origin, late invalid upload 400/no replay, late invalid response closes without terminal or second status, recovery')
    finally:
        release.set();late.set();stop(child);origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__':main()
