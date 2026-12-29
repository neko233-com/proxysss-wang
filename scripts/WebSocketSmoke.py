"""Independent raw WebSocket peer; handshake + transparent duplex frames."""
import argparse
import base64
import hashlib
import queue
import select
import socket
import socketserver
import struct
import subprocess
import threading
import time
from pathlib import Path
from ChunkSmoke import read_head,stop

key=b'dGhlIHNhbXBsZSBub25jZQ=='
accept=base64.b64encode(hashlib.sha1(key+b'258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest())
binary=bytes(range(256))*512
received=[];lock=threading.Lock();held=threading.Event();release=threading.Event()
def frame(opcode,payload,masked=False,fin=True):
    n=len(payload);head=bytes([(128 if fin else 0)|opcode])
    mask=128 if masked else 0
    if n<126:head+=bytes([mask|n])
    elif n<65536:head+=bytes([mask|126])+struct.pack('!H',n)
    else:head+=bytes([mask|127])+struct.pack('!Q',n)
    if masked:
        k=b'1234';return head+k+bytes(b^k[i%4] for i,b in enumerate(payload))
    return head+payload
def exact(reader,n):
    data=reader.read(n);assert len(data)==n,(len(data),n);return data
def decode(reader,expect_mask):
    a,b=exact(reader,2);assert bool(b&128)==expect_mask
    n=b&127
    if n==126:n=struct.unpack('!H',exact(reader,2))[0]
    elif n==127:n=struct.unpack('!Q',exact(reader,8))[0]
    assert n<=len(binary)+16
    mask=exact(reader,4) if expect_mask else None
    data=exact(reader,n)
    if mask:data=bytes(x^mask[i%4] for i,x in enumerate(data))
    return a&15,bool(a&128),data
def request(path=b'/game/room?name=x',host=b'LOCALHOST',extra=b''):
    return b'GET '+path+b' HTTP/1.1\r\nHost: '+host+b'\r\nConnection: keep-alive, Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: '+key+b'\r\nSec-WebSocket-Protocol: game, chat\r\nSec-WebSocket-Extensions: permessage-deflate\r\nOrigin: https://example.invalid\r\nCookie: a=b\r\nX-Forwarded-For: spoof\r\n'+extra+b'\r\n'
class Origin(socketserver.BaseRequestHandler):
    def handle(self):
        c=self.request;c.settimeout(4)
        try:
            with c.makefile('rb') as r:
                first=r.readline();assert first.startswith(b'GET /game'),first
                path=first.split(b' ')[1];fields={}
                while True:
                    line=r.readline();assert line
                    if line==b'\r\n':break
                    k,v=line.split(b':',1);fields[k.lower()]=v.strip()
                assert fields[b'host']==f'127.0.0.1:{self.server.server_address[1]}'.encode()
                assert fields[b'x-forwarded-host']==b'LOCALHOST' and fields[b'x-forwarded-proto']==b'http'
                assert fields[b'cookie']==b'a=b'
                if path==b'/game/native-no-origin':assert b'origin' not in fields
                else:assert fields[b'origin']==b'https://example.invalid'
                assert fields[b'sec-websocket-key']==key and fields[b'sec-websocket-protocol']==b'game, chat'
                assert b'sec-websocket-extensions' not in fields and b'x-forwarded-for' not in fields
                with lock:received.append(path)
                if path==b'/game/hold':held.set();assert release.wait(2)
                checksum=accept if path!=b'/game/badaccept' else b'wrong'
                selected=b'game' if path!=b'/game/badprotocol' else b'injected'
                extra=b'Sec-WebSocket-Extensions: permessage-deflate\r\n' if path==b'/game/badext' else b''
                c.sendall(b'HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: '+checksum+b'\r\nSec-WebSocket-Protocol: '+selected+b'\r\n'+extra+b'\r\n'+frame(2,b'early\x00\xff'))
                if path in (b'/game/badaccept',b'/game/badprotocol',b'/game/badext'):return
                if path!=b'/game/room?name=x':return
                assert decode(r,True)==(1,False,b'frag')
                assert decode(r,True)==(9,True,b'p')
                c.sendall(frame(10,b'p'))
                assert decode(r,True)==(0,True,b'ment')
                assert decode(r,True)==(2,True,binary)
                c.sendall(frame(2,binary))
                assert decode(r,True)==(8,True,b'\x03\xe8')
                c.sendall(frame(8,b'\x03\xe8'));c.shutdown(socket.SHUT_WR)
                assert r.read()==b''
        except (ConnectionError,TimeoutError):pass
class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address=True
    daemon_threads=True
def launch(binary,origin,*extra):
    child=subprocess.Popen([str(binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_address[1]}','--slots','4',*extra],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        assert select.select([child.stdout],[],[],5)[0];line=child.stdout.readline().strip();assert line.startswith('ready 127.0.0.1:'),line
        return child,int(line.rsplit(':',1)[1])
    except BaseException:stop(child);raise
def connect(port):
    c=socket.create_connection(('127.0.0.1',port),timeout=3);c.settimeout(4);return c
def upgraded(reader):
    status,fields=read_head(reader);assert status==101 and fields[b'sec-websocket-accept']==[accept] and fields[b'sec-websocket-protocol']==[b'game']
    assert b'sec-websocket-extensions' not in fields;assert decode(reader,False)==(2,True,b'early\x00\xff')
def failure(port,wire,code):
    with connect(port) as c:
        c.sendall(wire)
        with c.makefile('rb') as r:assert read_head(r)[0]==code and r.read()==b''
def main():
    p=argparse.ArgumentParser();p.add_argument('binary',type=Path);args=p.parse_args()
    origin=Server(('127.0.0.1',0),Origin);owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start();child=None
    try:
        child,port=launch(args.binary,origin,"--allow-origin","https://example.invalid")
        with connect(port) as c:
            c.sendall(request())
            with c.makefile('rb') as r:
                upgraded(r)
                c.sendall(frame(1,b'frag',True,False)+frame(9,b'p',True)+frame(0,b'ment',True))
                assert decode(r,False)==(10,True,b'p')
                c.sendall(frame(2,binary,True));assert decode(r,False)==(2,True,binary)
                c.sendall(frame(8,b'\x03\xe8',True));assert decode(r,False)==(8,True,b'\x03\xe8') and r.read()==b''
                c.shutdown(socket.SHUT_WR)
        before=len(received)
        failure(port,request(host=b'wrong'),404)
        failure(port,request(path=b'/game2'),404)
        failure(port,request(extra=b'Content-Length: 0\r\n'),400)
        failure(port,request().replace(key,b'bad'),400)
        failure(port,request().replace(b'keep-alive, Upgrade',b'X-Foo, Upgrade'),400)
        failure(port,request()+frame(2,b'optimistic',True),400)
        failure(port,request().replace(b'https://example.invalid',b'https://wrong.invalid'),403)
        failure(port,request().replace(b'https://example.invalid',b'null'),403)
        failure(port,request().replace(b'Origin: https://example.invalid\r\n',b''),403)
        failure(port,request(extra=b'Origin: https://example.invalid\r\n'),400)
        assert len(received)==before,received
        for path in (b'/game/badaccept',b'/game/badprotocol',b'/game/badext'):failure(port,request(path),502)
        with connect(port) as slow:
            slow.sendall(request(b'/game/hold'));assert held.wait(1.5)
            start=time.monotonic()
            with connect(port) as fast:
                fast.sendall(request(b'/game/fast'))
                with fast.makefile('rb') as r:upgraded(r)
            elapsed=time.monotonic()-start;assert elapsed<1.5
            release.set()
            with slow.makefile('rb') as r:upgraded(r)
        stop(child);child=None
        child,port=launch(args.binary,origin,"--allow-origin","https://example.invalid","--allow-no-origin","true")
        with connect(port) as c:
            c.sendall(request(b'/game/native-no-origin').replace(b'Origin: https://example.invalid\r\n',b''))
            with c.makefile('rb') as r:upgraded(r)
        print(f'WebSocket gate: Origin allowlist denial (missing/wrong/null), duplicates rejected, explicit native no-Origin pass; RFC upgrade/accept, early origin bytes, masked fragmented/control/binary {len(binary)} exact, close FIN, bad requests no origin, bad origin 502 before upgrade, held handshake peer {elapsed*1000:.3f} ms')
    finally:
        release.set();stop(child);origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__':main()
