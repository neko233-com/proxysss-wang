#!/usr/bin/env python3
"""Tiny fixture-owned static metrics lifecycle on ephemeral numeric loopback."""
import http.client
import json
from pathlib import Path
import queue
import re
import socket
import subprocess
import sys
import tempfile
import threading
import time

PAYLOAD=b"sample"
LABEL="LOCAL-FIXTURE-LABEL"

def request(port,method="GET",target="/asset"):
    with socket.create_connection(("127.0.0.1",port),timeout=2) as c:
        c.sendall(f"{method} {target} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nX-Debug: {LABEL}\r\nConnection: close\r\n\r\n".encode("ascii"))
        r=http.client.HTTPResponse(c,method=method);r.begin();data=r.read(128)
        return r.status,data

class Server:
    def __init__(self,binary,root,*options):
        self.root=root;self.lines=[];self.errors=[];self.events=queue.Queue()
        self.p=subprocess.Popen([str(binary),"127.0.0.1:0","asset.bin","--drain-file","stop.marker","--drain-ms","1000",*options],cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
        self.reader=threading.Thread(target=self.collect,daemon=True);self.reader.start()
        try:
            import select
            assert select.select([self.p.stdout],[],[],3)[0],"ready-timeout"
            ready=self.p.stdout.readline(128)
            assert re.fullmatch(rb"ready 127\.0\.0\.1:[1-9][0-9]{0,4}\n",ready),"ready-format"
            self.port=int(ready.split(b":")[-1]);assert 1<=self.port<=65535
        except BaseException:
            self.close();raise
    def collect(self):
        while True:
            raw=self.p.stderr.readline(4097)
            if not raw:break
            if len(raw)>4096 or not raw.endswith(b"\n") or len(self.lines)>=64:
                self.errors.append("stderr-bound");break
            try:line=raw.decode("utf-8").rstrip("\n")
            except UnicodeError:self.errors.append("stderr-encoding");break
            self.lines.append(line);self.events.put(line)
    def records(self):return [json.loads(x) for x in self.lines if x.startswith("{")]
    def wait(self,predicate,seconds=2):
        end=time.monotonic()+seconds
        while time.monotonic()<end:
            for row in self.records():
                if predicate(row):return row
            try:self.events.get(timeout=.03)
            except queue.Empty:pass
        raise AssertionError("missing-selected-record")
    def stop(self):
        (self.root/"stop.marker").write_bytes(b"stop")
        assert self.p.wait(timeout=3)==0,"drain-exit"
        self.reader.join(2);assert not self.reader.is_alive() and not self.errors,"stderr-reader"
        assert self.p.stdout.read(128)==b"","extra-stdout"
        assert LABEL not in "\n".join(self.lines) and str(self.root) not in "\n".join(self.lines),"raw-label"
        assert (self.root/"stop.marker").read_bytes()==b"stop","marker-retained"
        assert [x for x in self.lines if not x.startswith("{")]==["draining","drain complete forced=0"],"old-drain-lines"
    def close(self):
        if self.p.poll() is None:
            self.p.terminate()
            try:self.p.wait(timeout=2)
            except subprocess.TimeoutExpired:self.p.kill();self.p.wait(timeout=2)
        self.reader.join(2);self.p.stdout.close();self.p.stderr.close()

KEYS={"kind","final","accepted","retired","completed","interrupted","status_none","status_2xx","status_3xx","status_4xx","status_5xx","status_other","body_bytes_accepted","active","capacity"}
def final_row(records,accepted,completed,interrupted,status_none,status2xx,status4xx,body):
    rows=[r for r in records if r.get("kind")=="static_metrics"]
    assert rows and all(set(r)==KEYS for r in rows),"metrics-schema"
    assert len([r for r in rows if r["final"] is True])==1 and rows[-1]["final"] is True,"final-once"
    for r in rows:
        assert type(r["final"]) is bool and all(type(r[k]) is int and 0<=r[k]<=2**63-1 for k in KEYS-{"kind","final"}),"metrics-types"
        assert r["capacity"]==4 and r["active"]<=4,"metric-capacity"
    for a,b in zip(rows,rows[1:]):
        for k in KEYS-{"kind","final","active","capacity"}:assert a[k]<=b[k],"metric-monotonic"
    assert rows[-1]=={"kind":"static_metrics","final":True,"accepted":accepted,"retired":accepted,"completed":completed,"interrupted":interrupted,"status_none":status_none,"status_2xx":status2xx,"status_3xx":0,"status_4xx":status4xx,"status_5xx":0,"status_other":0,"body_bytes_accepted":body,"active":0,"capacity":4},"final-counters"

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-static-metrics-") as td:
        root=Path(td).resolve();(root/"asset.bin").write_bytes(PAYLOAD)
        def config(*flags):
            p=subprocess.run([str(binary),"--check-config","127.0.0.1:0","asset.bin",*flags],cwd=root,capture_output=True,timeout=3)
            return p.returncode,json.loads(p.stdout),p.stderr
        code,plain,err=config();assert code==0 and not err and "metrics" not in plain and plain["observe"] is False
        code,enabled,err=config("--metrics");assert code==0 and not err and enabled==dict(plain,metrics=True)
        code,duplicate,err=config("--metrics","--metrics");assert code==2 and not err and duplicate["reason"]=="unknown or duplicate static option"
        for options in ((),("--observe",),("--metrics","--observe")):
            p=Server(binary,root,*options)
            try:
                assert request(p.port)==(200,PAYLOAD),"old-response"
                if "--observe" in options:
                    p.wait(lambda r:r.get("kind")=="request_outcome")
                p.stop();rows=p.records()
                if "--observe" in options:
                    out=[r for r in rows if r.get("kind")=="request_outcome"]
                    assert len(out)==1 and set(out[0])=={"kind","id","status","reason","elapsed_ms","body_bytes_sent"} and out[0]["id"]==1 and out[0]["status"]==200 and out[0]["reason"]=="completed" and out[0]["body_bytes_sent"]==len(PAYLOAD),"old-observe-outcome"
                    assert any(r.get("kind")=="readiness" and r["state"]=="stopped" for r in rows),"old-readiness"
                if "--metrics" in options:final_row(rows,1,1,0,0,1,0,len(PAYLOAD))
                else:assert not any(r.get("kind")=="static_metrics" for r in rows),"default-off"
                if not options:assert rows==[],"default-no-json"
            finally:p.close()
            (root/"stop.marker").unlink()
        p=Server(binary,root,"--metrics");partial=None
        try:
            p.wait(lambda r:r.get("kind")=="static_metrics" and r["accepted"]==0)
            assert request(p.port)==(200,PAYLOAD),"metric-get"
            assert request(p.port,"HEAD")== (200,b""),"metric-head"
            assert request(p.port,target="/missing")== (404,b""),"metric-404"
            partial=socket.create_connection(("127.0.0.1",p.port),timeout=2)
            partial.sendall(b"GET /asset HTTP/1.1\r\n")
            active=p.wait(lambda r:r.get("kind")=="static_metrics" and r["accepted"]==4 and r["retired"]==3 and r["active"]==1)
            assert active["body_bytes_accepted"]==len(PAYLOAD),"active-bytes"
            p.stop();rows=p.records();assert all(r.get("kind")=="static_metrics" for r in rows),"metrics-no-perrequest"
            final_row(rows,4,3,1,1,2,1,len(PAYLOAD))
            partial.settimeout(1)
            try:assert partial.recv(1)==b"","partial-retired"
            except ConnectionResetError:pass
        finally:
            if partial:partial.close()
            p.close()
    print("static aggregate metrics tiny local smoke ok: default/observe/both/metrics retirement")

if __name__=="__main__":main()
