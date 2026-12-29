#!/usr/bin/env python3
"""Local independent health probes/passive failures across route generations."""
from pathlib import Path
import http.client, socket, socketserver, sys, tempfile, threading, time
from GatewayReloadSmoke import Process, call, write, until

class Origin(socketserver.ThreadingTCPServer):
    daemon_threads=True;allow_reuse_address=True
    def __init__(self,label,healthy=True):
        super().__init__(("127.0.0.1",0),Handler);self.label=label;self.healthy=healthy;self.probes=0;self.probe_ok=0;self.users=[];self.held=threading.Event();self.release=threading.Event();self.lock=threading.Lock()
        self.thread=threading.Thread(target=self.serve_forever,daemon=True);self.thread.start()
    def endpoint(self):return f"127.0.0.1:{self.server_address[1]}"
    def close(self):self.release.set();self.shutdown();self.server_close();self.thread.join(2)
    def count(self,path):
        with self.lock:return self.users.count(path)
class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        o=self.server;self.connection.settimeout(4)
        try:
            while True:
                first=self.rfile.readline(8192)
                if not first:return
                method,path,proto=first.decode("ascii").strip().split(" ");headers={}
                while True:
                    line=self.rfile.readline(8192)
                    if not line:return
                    if line==b"\r\n":break
                    k,v=line.split(b":",1);headers[k.lower()]=v.strip()
                assert proto=="HTTP/1.1" and headers[b"host"]==o.endpoint().encode()
                if method=="HEAD":
                    assert path=="/health" and headers[b"x-forwarded-host"]==b"localhost" and headers[b"x-forwarded-proto"]==b"http"
                    with o.lock:o.probes+=1;ok=o.healthy
                    response=b"HTTP/1.1 200 OK" if ok else b"HTTP/1.1 503 Service Unavailable"
                    self.wfile.write(response+b"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n");self.wfile.flush()
                    if ok:
                        with o.lock:o.probe_ok+=1
                    return
                with o.lock:o.users.append(path)
                if path=="/hold-reset":
                    o.held.set();o.release.wait(2.4);return
                if path=="/reset":return
                body=f"{o.label}:{path}".encode()
                self.wfile.write(f"HTTP/1.1 200 OK\r\nContent-Length: {len(body)}\r\nConnection: keep-alive\r\n\r\n".encode()+body);self.wfile.flush()
        except OSError:pass

def main():
    binary=Path(sys.argv[1]).resolve();a=Origin("A");b=Origin("B",False)
    try:
        with tempfile.TemporaryDirectory(prefix="proxy-health-reload-") as directory:
            root=Path(directory)
            p=Process(binary,root,"--upstream",a.endpoint(),"--slots","3","--origin-pool","1","--failure-threshold","1","--failure-cooldown-ms","5000","--health-probe-path","/health","--health-probe-ms","1000","--reload-file","routes.manifest","--drain-file","stop.marker","--drain-ms","1000")
            hold=None
            try:
                until(lambda:a.probe_ok>=1)
                until(lambda:call(p.port,"/initial")== (200,b"A:/initial"))
                hold=socket.create_connection(("127.0.0.1",p.port),timeout=3);hold.sendall(b"GET /hold-reset HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n");assert a.held.wait(1)
                write(root,1,[f"localhost|/|{b.endpoint()}|0|0"]);p.await_line("reload committed version=1")
                until(lambda:b.probes>=1)
                assert call(p.port,"/blocked")[0]==503 and b.count("/blocked")==0
                time.sleep(.04);old_probes=a.probes
                with b.lock:b.healthy=True
                until(lambda:b.probe_ok>=1,1.7)
                until(lambda:call(p.port,"/recovered")== (200,b"B:/recovered"),.4)
                assert a.probes==old_probes, (a.probes,old_probes)
                a.release.set();r=http.client.HTTPResponse(hold,method="GET");r.begin();assert r.status==502;r.read();hold.close();hold=None
                assert a.count("/hold-reset")==1 and call(p.port,"/after-old-failure")== (200,b"B:/after-old-failure")
                p.await_line("reload retired version=0")
                (root/"stop.marker").write_text("operator");p.await_line("drain complete forced=0")
                print("HTTP1 health reload new active probe fail-closed/recovery, old probes retired and old failure isolated/no replay PASS")
            finally:
                a.release.set()
                if hold:hold.close()
                p.close()
        # Passive only: same endpoint, long open breaker on old generation;
        # fresh passive generation must not inherit the old mutable state.
        with tempfile.TemporaryDirectory(prefix="proxy-passive-reload-") as directory:
            root=Path(directory);p=Process(binary,root,"--upstream",a.endpoint(),"--slots","2","--failure-threshold","1","--failure-cooldown-ms","5000","--reload-file","routes.manifest")
            try:
                before=a.count("/reset")
                assert call(p.port,"/reset")[0]==502 and a.count("/reset")==before+1
                before_ok=a.count("/passive-blocked")
                assert call(p.port,"/passive-blocked")[0]==503 and a.count("/passive-blocked")==before_ok
                write(root,1,[f"localhost|/|{a.endpoint()}|0|0"]);p.await_line("reload committed version=1")
                assert call(p.port,"/fresh-passive")== (200,b"A:/fresh-passive") and a.count("/reset")==before+1
                print("HTTP1 passive reload same endpoint fresh generation not old open circuit PASS")
            finally:p.close()
    finally:a.close();b.close()
if __name__=="__main__":main()
