"""Tiny independent loopback handshake allocation boundary; no external peer."""
import base64
import hashlib
import select
import socket
import subprocess
import sys
import threading
from pathlib import Path

KEY=b'dGhlIHNhbXBsZSBub25jZQ=='
ACCEPT=base64.b64encode(hashlib.sha1(KEY+b'258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest())
REQUEST=b'GET /game/a HTTP/1.1\r\nHost: localhost\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: '+KEY
RESPONSE=b'HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: '+ACCEPT
FIELD=b'X-Route: '+b'a:'*512+b'end'
PROTOCOLS=b','.join(f'p{i}'.encode() for i in range(16))

def head(sock):
    data=b''
    while b'\r\n\r\n' not in data:
        part=sock.recv(4096)
        assert part and len(data)+len(part)<32768
        data+=part
    return data.split(b'\r\n\r\n',1)[0]

def exchange(port, request, status):
    with socket.create_connection(('127.0.0.1',port),timeout=4) as connection:
        connection.settimeout(4)
        connection.sendall(request+b'\r\n\r\n')
        received=head(connection)
        assert received.startswith(b'HTTP/1.1 '+str(status).encode()+b' '),received[:120]
        return received

def main():
    with socket.socket() as origin:
        origin.bind(('127.0.0.1',0))
        origin.listen(2)
        origin.settimeout(5)
        received=[]
        errors=[]
        def serve():
            try:
                for index in range(2):
                    with origin.accept()[0] as peer:
                        peer.settimeout(4)
                        wire=head(peer)
                        received.append(wire)
                        if index==0:
                            assert FIELD in wire.split(b'\r\n')
                            assert b'Sec-WebSocket-Protocol: '+PROTOCOLS in wire.split(b'\r\n')
                            peer.sendall(RESPONSE+b'\r\n'+FIELD+b'\r\nSec-WebSocket-Protocol: p15\r\n\r\n')
                        else:
                            peer.sendall(RESPONSE+b'\r\nX-A: b'*98+b'\r\n\r\n')
            except BaseException as error:
                errors.append(error)
        worker=threading.Thread(target=serve,daemon=True)
        worker.start()
        child=subprocess.Popen([str(Path(sys.argv[1]).resolve()),'--upstream',f'127.0.0.1:{origin.getsockname()[1]}','--slots','1'],stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        try:
            assert select.select([child.stdout],[],[],5)[0]
            ready=child.stdout.readline().strip()
            assert ready.startswith('ready 127.0.0.1:'),ready
            port=int(ready.rsplit(':',1)[1])
            for bad in (REQUEST+b'\r\nX-A: b'*96,REQUEST+b'\r\nX-A: a\nb',REQUEST+b'\r\nSec-WebSocket-Protocol: '+PROTOCOLS+b',p16'):
                exchange(port,bad,400)
            assert not received
            valid=exchange(port,REQUEST+b'\r\n'+FIELD+b'\r\nSec-WebSocket-Protocol: '+PROTOCOLS,101)
            assert FIELD in valid.split(b'\r\n')
            assert b'Sec-WebSocket-Protocol: p15' in valid.split(b'\r\n')
            exchange(port,REQUEST,502)
            worker.join(5)
            assert not worker.is_alive() and not errors,errors
            assert len(received)==2
            print('WS bounded fields: three malformed requests 400 before origin; colon-rich field exact both ways, protocol16 selected; 101-field origin 502; two exact origin requests')
        finally:
            child.terminate()
            try: child.communicate(timeout=4)
            except subprocess.TimeoutExpired:
                child.kill()
                child.communicate(timeout=4)
if __name__=='__main__':main()
