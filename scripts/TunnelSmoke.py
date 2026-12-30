"""Owned loopback raw TCP tunnel: duplex, pressure, isolation, deadlines, drain."""
import argparse
import queue
import select
import socket
import socketserver
import subprocess
import tempfile
import threading
import time
from pathlib import Path
from ChunkSmoke import stop

duplex=bytes(range(256))*1024
slow=bytes(range(256))*8192
echo=b'game\x00\xff'
started=threading.Event();slow_done=threading.Event()
received=[];lock=threading.Lock()
def exact(conn,n):
    out=bytearray()
    while len(out)<n:
        b=conn.recv(min(65536,n-len(out)))
        if not b:raise AssertionError(f'EOF {len(out)}/{n}')
        out.extend(b)
    return bytes(out)

class Origin(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(5)
        try:
            mode=self.request.recv(1)
            if mode==b'D':
                errors=[]
                def send():
                    try:self.request.sendall(duplex[::-1])
                    except Exception as e:errors.append(e)
                sender=threading.Thread(target=send,daemon=True);sender.start()
                body=exact(self.request,len(duplex));sender.join(4)
                assert not sender.is_alive() and not errors and body==duplex
                with lock:received.append(mode)
                self.request.recv(1) # keep both directions open until client done
            elif mode==b'S':
                self.request.setsockopt(socket.SOL_SOCKET,socket.SO_SNDBUF,4096)
                started.set();self.request.sendall(slow);slow_done.set()
                with lock:received.append(mode)
                self.request.recv(1)
            elif mode==b'F':
                parts=[]
                while True:
                    b=self.request.recv(65536)
                    if not b:break
                    parts.append(b)
                assert b''.join(parts)==duplex
                self.request.sendall(duplex[::-1]);self.request.shutdown(socket.SHUT_WR)
                with lock:received.append(mode)
            elif mode==b'R':
                self.request.sendall(echo);self.request.shutdown(socket.SHUT_WR)
                assert exact(self.request,len(duplex))==duplex
                assert self.request.recv(1)==b''
                with lock:received.append(mode)
            elif mode==b'E':
                assert exact(self.request,len(echo))==echo;self.request.sendall(echo)
                with lock:received.append(mode)
                self.request.recv(1)
        except (ConnectionError,TimeoutError):pass

class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address=True
    daemon_threads=True

def begin(binary,origin,folder,*extra):
    child=subprocess.Popen([str(binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_address[1]}','--slots','4',*extra],cwd=folder,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        assert select.select([child.stdout],[],[],5)[0]
        line=child.stdout.readline().strip();assert line.startswith('ready 127.0.0.1:'),line
        lines=queue.Queue()
        def collect():
            for line in child.stderr:lines.put(line.strip())
        reader=threading.Thread(target=collect,daemon=True);reader.start()
        return child,int(line.rsplit(':',1)[1]),lines,reader
    except BaseException:stop(child);raise
def connect(port):
    c=socket.create_connection(('127.0.0.1',port),timeout=3);c.settimeout(5);return c
def fast(port):
    with connect(port) as c:
        c.sendall(b'E'+echo);assert exact(c,len(echo))==echo
def wait_line(lines,prefix,timeout=3):
    until=time.monotonic()+timeout
    while time.monotonic()<until:
        line=lines.get(timeout=max(.05,until-time.monotonic()))
        if line.startswith(prefix):return line
    raise AssertionError(prefix)
def eof(c):
    try:assert c.recv(1)==b''
    except ConnectionResetError:pass
def main():
    p=argparse.ArgumentParser();p.add_argument('binary',type=Path);p.add_argument('--persistent',action='store_true');args=p.parse_args()
    origin=Server(('127.0.0.1',0),Origin);owner=threading.Thread(target=origin.serve_forever,daemon=True);owner.start()
    child=None;reader=None
    try:
        with tempfile.TemporaryDirectory(prefix='proxy-tunnel-') as directory:
            child,port,lines,reader=begin(args.binary,origin,directory,'--drain-file','stop.marker','--drain-ms','500','--metrics-ms','1000')
            with connect(port) as c:
                c.sendall(b'D')
                sender=threading.Thread(target=lambda:c.sendall(duplex),daemon=True);sender.start()
                assert exact(c,len(duplex))==duplex[::-1];sender.join(3);assert not sender.is_alive()
            with socket.socket(socket.AF_INET,socket.SOCK_STREAM) as c:
                c.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,4096);c.settimeout(5);c.connect(('127.0.0.1',port));c.sendall(b'S')
                assert started.wait(1.5)
                # Prove actual pressure: 2 MiB cannot all leave the origin
                # while this receive window remains deliberately stalled.
                assert not slow_done.wait(.1),'fixture did not create pressure'
                before=time.monotonic();fast(port);elapsed=time.monotonic()-before
                assert elapsed<1.5 and not slow_done.is_set(),'independent peer blocked or pressure fixture released'
                assert exact(c,len(slow))==slow
            assert slow_done.wait(1)
            with connect(port) as c:
                c.sendall(b'F'+duplex);c.shutdown(socket.SHUT_WR)
                assert exact(c,len(duplex))==duplex[::-1] and c.recv(1)==b''
            with connect(port) as c:
                c.sendall(b'R');assert exact(c,len(echo))==echo and c.recv(1)==b''
                c.sendall(duplex);c.shutdown(socket.SHUT_WR)
            until=time.monotonic()+1
            while b'R' not in received and time.monotonic()<until:time.sleep(.01)
            assert b'F' in received and b'R' in received,received
            # Force a bounded drain while one raw peer remains open.
            with connect(port) as idle:
                marker=Path(directory)/'stop.marker';marker.write_text('operator')
                assert wait_line(lines,'draining')=='draining'
                try:
                    with connect(port):raise AssertionError('listener accepted after drain')
                except OSError:pass
                assert child.wait(2)==0;eof(idle)
                assert wait_line(lines,'drain complete')=='drain complete forced=1'
                assert marker.read_text()=='operator'
            reader.join(1);child=None
            assert b'D' in received and b'S' in received and b'E' in received,received
            print(f'tunnel pressure: duplex={len(duplex)} each direction, stalled origin {len(slow)} exact, independent peer {elapsed*1000:.3f} ms, forced drain')
        with tempfile.TemporaryDirectory(prefix='proxy-tunnel-idle-') as directory:
            child,port,lines,reader=begin(args.binary,origin,directory,'--idle-ms','200','--lifetime-ms','2000')
            with connect(port) as c:eof(c)
            fast(port)
            base=[str(args.binary.resolve()),'--upstream',f'127.0.0.1:{origin.server_address[1]}']
            for flags in (['--listen','0.0.0.0:0'],['--slots','128' if args.persistent else '33'],['--idle-ms','0'],['--drain-file','../escape']):
                invalid=subprocess.run(base+flags,capture_output=True,timeout=3)
                assert invalid.returncode==2,(flags,invalid.stdout)
            stop(child);reader.join(1);child=None
        print('tunnel idle deadline and slot reuse, invalid public/config rejection; true client-first and origin-first FIN propagation, reverse completion')
    finally:
        stop(child)
        if reader:reader.join(1)
        origin.shutdown();origin.server_close();owner.join(3)
if __name__=='__main__':main()
