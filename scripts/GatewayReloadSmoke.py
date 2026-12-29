#!/usr/bin/env python3
"""Independent local HTTP origins for two-generation plain event reload."""
from pathlib import Path
import http.client, os, queue, socket, socketserver, subprocess, sys, tempfile, threading, time

class Origin(socketserver.ThreadingTCPServer):
    daemon_threads=True;allow_reuse_address=True
    def __init__(self,label):
        super().__init__(("127.0.0.1",0), Handler);self.label=label;self.lock=threading.Lock();self.live=0;self.accepts=0;self.paths=[];self.held=threading.Event();self.release=threading.Event()
        self.worker=threading.Thread(target=self.serve_forever,daemon=True);self.worker.start()
    def endpoint(self):return f"127.0.0.1:{self.server_address[1]}"
    def count(self,path):
        with self.lock:return self.paths.count(path)
    def active(self):
        with self.lock:return self.live
    def close(self):self.release.set();self.shutdown();self.server_close();self.worker.join(2)
class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        o=self.server
        with o.lock:o.live+=1;o.accepts+=1
        self.connection.settimeout(4)
        try:
            while True:
                first=self.rfile.readline(8192)
                if not first:return
                _,path,_=first.decode("ascii").strip().split(" ")
                while True:
                    line=self.rfile.readline(8192)
                    if not line:return
                    if line==b"\r\n":break
                with o.lock:o.paths.append(path)
                if path=="/hold":
                    o.held.set()
                    if not o.release.wait(2.5):return
                body=f"{o.label}:{path}".encode("ascii")
                self.wfile.write(f"HTTP/1.1 200 OK\r\nContent-Length: {len(body)}\r\nConnection: keep-alive\r\n\r\n".encode()+body);self.wfile.flush()
        except (OSError,ValueError):pass
        finally:
            with o.lock:o.live-=1

class Process:
    def __init__(self,binary,root,*args):
        self.p=subprocess.Popen([str(binary),*args],cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True);self.lines=[];self.q=queue.Queue()
        def read():
            for line in self.p.stderr:self.lines.append(line.strip());self.q.put(line.strip())
        self.reader=threading.Thread(target=read,daemon=True);self.reader.start()
        line=self.p.stdout.readline().strip()
        if not line.startswith("ready 127.0.0.1:"):self.close();raise AssertionError(line)
        self.port=int(line.rsplit(":",1)[1])
    def await_line(self,s,start=0,seconds=4):
        until=time.monotonic()+seconds
        while time.monotonic()<until:
            if s in self.lines[start:]:return
            try:self.q.get(timeout=.025)
            except queue.Empty:pass
        raise AssertionError((s,self.lines))
    def close(self):
        if self.p.poll() is None:self.p.terminate()
        try:self.p.wait(timeout=3)
        except subprocess.TimeoutExpired:self.p.kill();self.p.wait(2)
        self.reader.join(2);self.p.stdout.close();self.p.stderr.close()

def until(test,seconds=2):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        if test():return
        time.sleep(.01)
    assert test()
def rss(pid):return int(subprocess.check_output(["ps","-o","rss=","-p",str(pid)],text=True).strip())
def call(port,path="/",host="localhost"):
    c=http.client.HTTPConnection("127.0.0.1",port,timeout=3)
    try:c.request("GET",path,headers={"Host":host,"Connection":"close"});r=c.getresponse();return r.status,r.read()
    finally:c.close()
def write(root,version,routes):
    text="GATEWAY/1\nversion="+str(version)+"\n"+"".join("route="+route+"\n" for route in routes)
    publish(root,text.encode())
def publish(root,data):
    tmp=root/"candidate.tmp";tmp.write_bytes(data);os.replace(tmp,root/"routes.manifest")
def main():
    binary=Path(sys.argv[1]).resolve();a,b,c=Origin("A"),Origin("B"),Origin("C")
    with tempfile.TemporaryDirectory(prefix="proxy-route-reload-") as td:
        root=Path(td)
        p=Process(binary,root,"--listen","127.0.0.1:0","--upstream",a.endpoint(),"--route",f"localhost|/hold|{a.endpoint()}","--slots","8","--origin-pool","4","--metrics-ms","1000","--reload-file","routes.manifest","--drain-file","stop.marker","--drain-ms","1000")
        hold=None;idle=None
        try:
            before=rss(p.p.pid)
            assert call(p.port,"/idle")== (200,b"A:/idle");until(lambda:a.active()==1)
            # Keep an unadmitted downstream open separately. It must close at
            # swap, not route a stale version on a later request.
            idle=socket.create_connection(("127.0.0.1",p.port),timeout=2);idle.sendall(b"GET /idle HTTP/1.1\r\n")
            hold=socket.create_connection(("127.0.0.1",p.port),timeout=3);hold.sendall(b"GET /hold HTTP/1.1\r\nHost: localhost\r\nConnection: keep-alive\r\n\r\n")
            assert a.held.wait(1);until(lambda:a.active()==2)
            v1=[f"localhost|/|{b.endpoint()}|0|0",f"localhost|/limited|{c.endpoint()}|1|1",f"localhost|/weighted|{b.endpoint()}@3,{c.endpoint()}@1|0|0"]
            write(root,1,v1);p.await_line("reload committed version=1");overlap=rss(p.p.pid)
            until(lambda:a.active()==1) # actual old idle upstream closed
            assert idle.recv(1)==b"";idle.close();idle=None
            assert call(p.port,"/fast")== (200,b"B:/fast")
            assert call(p.port,"/limited")== (200,b"C:/limited")
            assert call(p.port,"/limited")[0]==429 and c.count("/limited")==1
            got=[call(p.port,"/weighted")[1] for _ in range(4)];assert got.count(b"B:/weighted")==3 and got.count(b"C:/weighted")==1
            # A second descriptor cannot create a third generation while A
            # has active work. New requests still use version1 until A ends.
            v2=[f"localhost|/|{c.endpoint()}|0|0"];write(root,2,v2);time.sleep(.6)
            assert "reload committed version=2" not in p.lines and call(p.port,"/still")== (200,b"B:/still")
            a.release.set();r=http.client.HTTPResponse(hold,method="GET");r.begin();assert r.status==200 and r.read()==b"A:/hold";assert r.getheader("Connection")=="close";hold.close();hold=None
            p.await_line("reload retired version=0");p.await_line("reload final metrics version=0");p.await_line("reload committed version=2");after=rss(p.p.pid)
            assert a.count("/hold")==1 and call(p.port,"/new")== (200,b"C:/new")
            print(f"HTTP1 reload old admitted exact/no replay, idle pool retired, partial downstream closed, new rate/weighted, third generation deferred PASS; sampled RSS KiB initial/overlap/new={before}/{overlap}/{after}")
            def rejected(reason,operation):
                start=len(p.lines);operation();p.await_line("reload rejected reason="+reason,start)
                assert call(p.port,"/last")== (200,b"C:/last")
            rejected("descriptor_policy",lambda:publish(root,b"GATEWAY/1\nversion=3\nnot-a-route\n"))
            rejected("route_policy",lambda:write(root,3,["localhost|/|192.0.2.1:80|0|0"]))
            rejected("self_origin",lambda:write(root,4,[f"localhost|/|127.0.0.1:{p.port}|0|0"]))
            rejected("duplicate_route",lambda:write(root,5,[f"localhost|/|{b.endpoint()}|0|0",f"LocalHost|/|{c.endpoint()}|0|0"]))
            # Four fixed origins per route; five routes exceed aggregate16.
            many="127.0.0.1:1,127.0.0.1:2,127.0.0.1:3,127.0.0.1:4"
            rejected("origin_capacity",lambda:write(root,6,[f"localhost|/p{i}|{many}|0|0" for i in range(5)]))
            rejected("origin_capacity",lambda:write(root,7,[f"localhost|/q{i}|127.0.0.1:1,127.0.0.1:2,127.0.0.1:3|0|0" for i in range(3)]))
            rejected("stale_version",lambda:write(root,2,[f"localhost|/|{b.endpoint()}|0|0"]))
            rejected("descriptor_size",lambda:publish(root,b"x"*8193))
            def symlink():
                (root/"routes.manifest").unlink();(root/"routes.manifest").symlink_to(root/"missing")
            rejected("descriptor_invalid",symlink)
            (root/"stop.marker").write_text("operator");p.await_line("drain complete forced=0");assert p.p.wait(timeout=3)==0
            print("HTTP1 reload malformed/self/nonloopback/duplicate/cap/stale/oversize/symlink reject prior generation; operator drain PASS")
        finally:
            if hold:hold.close()
            if idle:idle.close()
            a.release.set();p.close()
        for flags in (["--mode","serial"],["--failure-threshold","1"],["--health-probe-path","/health"],["--tls-name","localhost","--tls-ca","none"]):
            x=subprocess.run([str(binary),"--upstream",a.endpoint(),"--reload-file","routes.manifest",*flags],cwd=root,capture_output=True,timeout=2);assert x.returncode==2
    for o in (a,b,c):o.close()
if __name__=="__main__":main()
