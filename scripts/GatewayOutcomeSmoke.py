#!/usr/bin/env python3
"""Independent request outcomes and readiness; no user-derived labels logged."""
from pathlib import Path
import http.client, json, socket, socketserver, sys, tempfile, threading, time
from GatewayReloadSmoke import Process, call, write, until

class Origin(socketserver.ThreadingTCPServer):
    daemon_threads=True;allow_reuse_address=True
    def __init__(self,label):
        super().__init__(("127.0.0.1",0),Handler);self.label=label;self.paths=[];self.lock=threading.Lock();self.held=threading.Event();self.release=threading.Event()
        self.worker=threading.Thread(target=self.serve_forever,daemon=True);self.worker.start()
    def endpoint(self):return f"127.0.0.1:{self.server_address[1]}"
    def count(self,path):
        with self.lock:return self.paths.count(path)
    def close(self):self.release.set();self.shutdown();self.server_close();self.worker.join(2)
class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        o=self.server;self.connection.settimeout(4)
        try:
            first=self.rfile.readline(8192)
            if not first:return
            _,path,_=first.decode("ascii").strip().split(" ")
            while True:
                line=self.rfile.readline(8192)
                if not line:return
                if line==b"\r\n":break
            with o.lock:o.paths.append(path)
            if path=="/reset":return
            if path=="/late":
                self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 307200\r\nConnection: close\r\n\r\n"+b"x"*4096);self.wfile.flush();return
            if path=="/hold":
                o.held.set();o.release.wait(3)
            body=f"{o.label}:{path}".encode()
            self.wfile.write(f"HTTP/1.1 200 OK\r\nContent-Length: {len(body)}\r\nConnection: close\r\n\r\n".encode()+body);self.wfile.flush()
        except OSError:pass
def records(p,kind):
    result=[]
    for line in p.lines:
        if line.startswith("{"):
            row=json.loads(line)
            if row.get("kind")==kind:result.append(row)
    return result
def await_record(p,predicate,seconds=4):
    out=[]
    def check():
        for row in records(p,"request_outcome")+records(p,"readiness"):
            if predicate(row):out.append(row);return True
        return False
    until(check,seconds);return out[-1]
def raw(port,data):
    c=socket.create_connection(("127.0.0.1",port),timeout=5);c.sendall(data);return c
def response(c):
    r=http.client.HTTPResponse(c,method="GET");r.begin();return r.status,r.read()
def main():
    binary=Path(sys.argv[1]).resolve();a=Origin("A");b=Origin("B")
    try:
        with tempfile.TemporaryDirectory(prefix="proxy-http-outcomes-") as directory:
            root=Path(directory)
            p=Process(binary,root,"--upstream",a.endpoint(),"--host","localhost","--path","/ok","--route",f"localhost|/rate|{a.endpoint()}|1|1","--route",f"localhost|/reset|{a.endpoint()}","--route",f"localhost|/late|{b.endpoint()}","--route",f"localhost|/hold|{a.endpoint()}","--slots","4","--failure-threshold","1","--failure-cooldown-ms","5000","--observe","1","--drain-file","stop.marker","--drain-ms","100")
            socks=[];keep=None
            try:
                await_record(p,lambda x:x.get("state")=="ready")
                keep=http.client.HTTPConnection("127.0.0.1",p.port,timeout=3)
                for _ in range(2):
                    keep.request("GET","/ok",headers={"Host":"localhost","Connection":"keep-alive","X-Secret":"PRIVATE-FIXTURE-A"})
                    r=keep.getresponse();assert r.status==200 and r.read()==b"A:/ok"
                keep.close();keep=None
                assert call(p.port,"/PRIVATE-FIXTURE-B")[0]==404
                with raw(p.port,b"GET /ok HTTP/1.1\r\nHost: localhost\r\nContent-Length: 0\r\nContent-Length: 0\r\nConnection: close\r\n\r\n") as c:assert response(c)[0]==400
                assert call(p.port,"/rate")== (200,b"A:/rate");assert call(p.port,"/rate")[0]==429 and a.count("/rate")==1
                assert call(p.port,"/reset")[0]==502;assert call(p.port,"/reset")[0]==503 and a.count("/reset")==1
                await_record(p,lambda x:x.get("state")=="degraded")
                with raw(p.port,b"GET /late HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n") as client:
                    r=http.client.HTTPResponse(client,method="GET");r.begin();assert r.status==200
                    try:r.read();raise AssertionError("late body not truncated")
                    except http.client.IncompleteRead as e:assert e.partial==b"x"*4096
                await_record(p,lambda x:x.get("reason")=="origin_truncated" and x.get("status")==200 and not x.get("completed"))
                for _ in range(4):socks.append(raw(p.port,b"GET /ok HTTP/1.1\r\n"))
                await_record(p,lambda x:x.get("state")=="saturated")
                for client in socks:assert response(client)[0]==400;client.close()
                socks.clear()
                # Drain partial request and force admitted no-response request.
                hold=raw(p.port,b"GET /hold HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n");socks.append(hold);assert a.held.wait(1)
                partial=raw(p.port,b"GET /ok HTTP/1.1\r\n");socks.append(partial);time.sleep(.05)
                (root/"stop.marker").write_text("operator");p.await_line("drain complete forced=1")
                await_record(p,lambda x:x.get("state")=="stopped")
                rows=records(p,"request_outcome");assert len(rows)==15,rows
                keys=[(x["generation"],x["id"]) for x in rows];assert len(keys)==len(set(keys)) and set(keys)=={(0,i) for i in range(1,16)}
                expected={(200,"completed",True):3,(404,"route_missing",True):1,(400,"bad_request",True):1,(429,"rate_limited",True):1,(502,"upstream_failure",True):1,(503,"health_unavailable",True):1,(200,"origin_truncated",False):1,(400,"timeout",True):4,(0,"drain_cancel",False):1,(0,"forced_drain",False):1}
                actual={}
                for row in rows:
                    k=(row["status"],row["reason"],row["completed"]);actual[k]=actual.get(k,0)+1
                    assert set(row)=={"kind","generation","id","status","reason","elapsed_ms","completed"}
                assert actual==expected,(actual,expected)
                assert "PRIVATE-FIXTURE" not in "\n".join(p.lines) and str(root) not in "\n".join(p.lines)
                assert p.p.wait(timeout=2)==0
                print("HTTP1 observed exact15 outcomes incl keepalive/404/400/429/502/503/late body/timeout/drain; readiness and no raw labels PASS")
            finally:
                a.release.set()
                if keep:keep.close()
                for x in socks:x.close()
                p.close()
        # Generation-scoped IDs remain unique composite even though each
        # generation starts at 1. Old active response retains old config ID.
        a.held.clear();a.release.clear()
        with tempfile.TemporaryDirectory(prefix="proxy-outcome-reload-") as directory:
            root=Path(directory);p=Process(binary,root,"--upstream",a.endpoint(),"--observe","1","--reload-file","routes.manifest","--slots","3")
            c=None
            try:
                c=raw(p.port,b"GET /hold HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n");assert a.held.wait(1)
                write(root,1,[f"localhost|/|{b.endpoint()}|0|0"]);p.await_line("reload committed version=1")
                assert call(p.port,"/new")== (200,b"B:/new")
                a.release.set();assert response(c)==(200,b"A:/hold")
                until(lambda:len(records(p,"request_outcome"))==2)
                rows=records(p,"request_outcome");assert {(x["generation"],x["id"],x["status"],x["reason"]) for x in rows}=={(0,1,200,"completed"),(1,1,200,"completed")}
                print("HTTP1 old active outcome generation0/new generation1 exact PASS")
            finally:
                a.release.set()
                if c:c.close()
                p.close()
        with tempfile.TemporaryDirectory(prefix="proxy-observe-disabled-") as directory:
            p=Process(binary,Path(directory),"--upstream",a.endpoint())
            try:assert call(p.port,"/ok")== (200,b"A:/ok");time.sleep(.05);assert not records(p,"request_outcome") and not records(p,"readiness")
            finally:p.close()
        print("HTTP1 default observe disabled PASS")
    finally:a.close();b.close()
if __name__=="__main__":main()
