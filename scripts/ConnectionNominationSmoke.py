#!/usr/bin/env python3
"""Fixed HTTP1 security policy against silent removal of end-to-end fields."""
from pathlib import Path
import socketserver, sys, tempfile, threading
from ChunkSmoke import raw
from GatewayReloadSmoke import Process, call, until

class Origin(socketserver.ThreadingTCPServer):
    daemon_threads=True;allow_reuse_address=True
    def __init__(self):
        super().__init__(("127.0.0.1",0),Handler);self.lock=threading.Lock();self.records=[];self.accepts=0;self.health="bad";self.probes=[]
        self.worker=threading.Thread(target=self.serve_forever,daemon=True);self.worker.start()
    def endpoint(self):return f"127.0.0.1:{self.server_address[1]}"
    def close(self):self.shutdown();self.server_close();self.worker.join(2)
    def set_health(self,mode):
        with self.lock:self.health=mode
class Handler(socketserver.StreamRequestHandler):
    def handle(self):
        o=self.server;self.connection.settimeout(3)
        with o.lock:o.accepts+=1
        try:
            first=self.rfile.readline(8192)
            if not first:return
            method,path,proto=first.decode("ascii").strip().split(" ");fields={}
            while True:
                line=self.rfile.readline(8192)
                if not line:return
                if line==b"\r\n":break
                key,value=line.split(b":",1);fields.setdefault(key.lower(),[]).append(value.strip())
            if method=="HEAD":
                with o.lock:mode=o.health;o.probes.append(mode)
                bad=b"Connection: close, Cache-Control\r\nCache-Control: private\r\n"
                good=b"Connection: close, TE\r\nTE: trailers\r\nCache-Control: private\r\n"
                self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n"+(bad if mode=="bad" else good)+b"\r\n");return
            with o.lock:o.records.append((path,fields))
            if path=="/bad-response":
                self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close, Content-Security-Policy, CONTENT-SECURITY-POLICY\r\nContent-Security-Policy: fixture-secret\r\n\r\nok");return
            if path=="/bad-custom":
                self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close, X-Custom-Policy\r\nX-Custom-Policy: fixture-secret\r\n\r\nok");return
            self.wfile.write(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close, Proxy-Authenticate, proxy-authenticate, absent\r\nProxy-Authenticate: fixture-secret\r\nContent-Security-Policy: default-src 'none'\r\nSet-Cookie: a=1\r\nSet-Cookie: b=2\r\nCache-Control: private\r\n\r\nok")
        except (OSError,ValueError):pass

def wire(path="/",extra=b"",close=True):
    return b"GET "+path.encode()+b" HTTP/1.1\r\nHost: localhost\r\n"+(b"Connection: close\r\n" if close else b"")+extra+b"\r\n"

def main():
    binary=Path(sys.argv[1]).resolve();origin=Origin()
    try:
        with tempfile.TemporaryDirectory(prefix="proxy-nomination-") as td:
            root=Path(td);p=Process(binary,root,"--upstream",origin.endpoint(),"--slots","2","--origin-pool","1","--observe","1")
            try:
                good=raw(p.port,wire("/good",b"Connection: TE, te, X-Forwarded-For, absent\r\nTE: trailers\r\nX-Forwarded-For: fixture-secret\r\nAuthorization: fixture-secret\r\nCookie: a=1\r\nCookie: b=2\r\n"))
                assert good.startswith(b"HTTP/1.1 200 ") and good.endswith(b"ok")
                assert b"Content-Security-Policy: default-src 'none'\r\n" in good and b"Set-Cookie: a=1\r\nSet-Cookie: b=2\r\n" in good and b"Cache-Control: private\r\n" in good and b"fixture-secret" not in good
                with origin.lock:
                    path,h=origin.records[-1];assert path=="/good" and h[b"authorization"]==[b"fixture-secret"] and h[b"cookie"]==[b"a=1",b"b=2"] and b"te" not in h and b"x-forwarded-for" not in h
                    before=origin.accepts
                for name in (b"Authorization",b"Cookie",b"Origin",b"Content-Type",b"Content-Encoding",b"Cache-Control",b"X-Custom-Policy"):
                    r=raw(p.port,wire("/bad",b"Connection: "+name.lower()+b", "+name.upper()+b"\r\n"+name+b": fixture-secret\r\n"))
                    assert r.startswith(b"HTTP/1.1 400 ") and b"fixture-secret" not in r
                r=raw(p.port,wire("/bad-first",b"Connection: X-Game-Session\r\nX-Game-Session: fixture-secret\r\n",False)+wire("/never"));assert r.startswith(b"HTTP/1.1 400 ") and r.count(b"HTTP/1.1 ")==1
                with origin.lock:assert origin.accepts==before and len(origin.records)==1,origin.records
                for path in ("/bad-response","/bad-custom"):
                    r=raw(p.port,wire(path));assert r.startswith(b"HTTP/1.1 502 ") and r.count(b"HTTP/1.1 ")==1 and b"fixture-secret" not in r
                assert call(p.port,"/recovered")== (200,b"ok")
                with origin.lock:assert [x[0] for x in origin.records]==["/good","/bad-response","/bad-custom","/recovered"]
                assert "fixture-secret" not in "\n".join(p.lines)
            finally:p.close()
            # Independent active HEAD validation must fail closed even on
            # otherwise valid 2xx syntax, then recover only a clean probe.
            p=Process(binary,root,"--upstream",origin.endpoint(),"--slots","2","--health-probe-path","/health","--health-probe-ms","1000")
            try:
                until(lambda:origin.probes.count("bad")>=1)
                assert call(p.port,"/blocked")[0]==503
                origin.set_health("good")
                until(lambda:origin.probes.count("good")>=1,2.0)
                until(lambda:call(p.port,"/healthy")[0]==200,.4)
                origin.set_health("bad")
                until(lambda:origin.probes.count("bad")>=2,2.0)
                until(lambda:call(p.port,"/blocked-again")[0]==503,.4)
                origin.set_health("good")
                until(lambda:origin.probes.count("good")>=2,2.0)
                until(lambda:call(p.port,"/healthy-again")[0]==200,.4)
                with origin.lock: assert "/blocked" not in [x[0] for x in origin.records]
            finally:p.close()
        print("HTTP1 nomination both directions reject actual end-to-end/custom fields, valid auth/cookie/CSP unchanged, no origin replay/log secret, active HEAD 2xx malformed fail-closed/recovery PASS")
    finally:origin.close()
if __name__=="__main__":main()
