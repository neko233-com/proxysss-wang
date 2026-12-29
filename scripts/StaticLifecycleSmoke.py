#!/usr/bin/env python3
"""Bounded static local drain/observability, trusted fixture-owned clients only."""
from pathlib import Path
import http.client, json, os, queue, socket, subprocess, sys, tempfile, threading, time
from StaticRangeSmoke import request

class Process:
    def __init__(self,binary,root,file,*args):
        self.p=subprocess.Popen([str(binary),"127.0.0.1:0",file,*args],cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        self.lines=[];self.q=queue.Queue()
        def collect():
            for line in self.p.stderr:
                line=line.strip();self.lines.append(line);self.q.put(line)
        self.reader=threading.Thread(target=collect,daemon=True);self.reader.start()
        line=self.p.stdout.readline().strip()
        if not line.startswith("ready 127.0.0.1:"):
            self.close();raise AssertionError(line)
        self.port=int(line.rsplit(":",1)[1])
    def wait(self,predicate,seconds=4,start=0):
        until=time.monotonic()+seconds
        while time.monotonic()<until:
            for line in self.lines[start:]:
                if predicate(line):return line
            try:self.q.get(timeout=.03)
            except queue.Empty:pass
        raise AssertionError(self.lines)
    def state(self,state):return self.wait(lambda line: line.startswith("{") and json.loads(line).get("kind")=="readiness" and json.loads(line).get("state")==state)
    def outcome(self,status,reason):return self.wait(lambda line: line.startswith("{") and json.loads(line).get("kind")=="request_outcome" and json.loads(line).get("status")==status and json.loads(line).get("reason")==reason)
    def records(self):return [json.loads(line) for line in self.lines if line.startswith("{")]
    def close(self):
        if self.p.poll() is None:self.p.terminate()
        try:self.p.wait(timeout=3)
        except subprocess.TimeoutExpired:self.p.kill();self.p.wait(timeout=2)
        self.reader.join(2);self.p.stdout.close();self.p.stderr.close()

# Explicit sparse pressure, bounded physical storage. A small receive buffer
# is not enough on Linux: the sender can queue an entire 1MiB response.
def sparse_pressure(path):
    length=8*1024*1024
    with path.open("wb") as file:
        os.ftruncate(file.fileno(),length)
        os.pwrite(file.fileno(),b"P",length-1)
    stat=path.stat()
    assert stat.st_size==length and stat.st_blocks*512<=131072,(stat.st_size,stat.st_blocks)
    return length

def slow_request(port):
    c=socket.socket(socket.AF_INET,socket.SOCK_STREAM);c.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,4096);c.settimeout(3);c.connect(("127.0.0.1",port))
    c.sendall(f"GET /asset HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n".encode())
    r=http.client.HTTPResponse(c,method="GET");r.begin();assert r.status==200
    return c,r

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-static-lifecycle-") as temp:
        root=Path(temp);asset=root/"asset.bin";asset.write_bytes(b"sample")
        p=Process(binary,root,asset.name,"--observe")
        partial=[]
        try:
            p.state("ready")
            assert request(p.port,headers=[("X-Debug","SECRET-FIXTURE-A")])[2]==b"sample"
            p.outcome(200,"completed")
            assert request(p.port,target="/SECRET-FIXTURE-B")[0]==404;p.outcome(404,"completed")
            for _ in range(4):
                c=socket.create_connection(("127.0.0.1",p.port),timeout=2);c.sendall(b"GET /asset HTTP/1.1\r\n");partial.append(c)
            p.state("saturated");partial[0].close()
            p.outcome(0,"client_close");p.outcome(0,"header_timeout")
            for c in partial:c.close()
            asset.unlink();p.state("unavailable");assert request(p.port)[0]==503;p.outcome(503,"completed")
            asset.write_bytes(b"sample")
            # New ready report after unavailable, no untrusted labels.
            seen=p.lines.index(p.state("unavailable"));p.wait(lambda x:x.startswith("{") and json.loads(x).get("state")=="ready",start=seen+1)
            outcomes=[r for r in p.records() if r["kind"]=="request_outcome"];ids=[r["id"] for r in outcomes];assert len(ids)==len(set(ids)) and min(ids)==1
            assert all(set(r)=={"kind","id","status","reason","elapsed_ms","body_bytes_sent"} for r in outcomes)
            assert "SECRET-FIXTURE" not in "\n".join(p.lines) and str(root) not in "\n".join(p.lines)
            print("static observe readiness/saturation/unavailable, exact local outcomes/timeout/no raw labels PASS")
        finally:
            for c in partial:c.close()
            p.close()
        p=Process(binary,root,asset.name)
        try:assert request(p.port)[2]==b"sample";time.sleep(.05);assert not p.records()
        finally:p.close()
        # 1 MiB bounded writer; tiny receive window keeps response active.
        payload=bytes(range(256))*4096;asset.write_bytes(payload)
        for force in (False,True):
            marker="forced.marker" if force else "graceful.marker";ms="100" if force else "3000"
            # Only the forced case needs guaranteed backpressure beyond the
            # OS send queue. Keep the original bounded snapshot graceful case.
            options=["--observe","--drain-file",marker,"--drain-ms",ms]
            if force:
                length=sparse_pressure(asset);options.append("--stream")
            else:length=len(payload)
            p=Process(binary,root,asset.name,*options)
            c=partial_client=None
            try:
                c,r=slow_request(p.port);assert int(r.getheader("Content-Length"))==length
                partial_client=socket.create_connection(("127.0.0.1",p.port),timeout=2);partial_client.sendall(b"GET /asset HTTP/1.1\r\n")
                (root/marker).write_text("operator")
                p.wait(lambda x:x=="draining");p.state("draining")
                try:
                    unexpected=socket.create_connection(("127.0.0.1",p.port),timeout=.2);unexpected.close();raise AssertionError("admitted after drain")
                except OSError:pass
                assert partial_client.recv(1)==b""
                p.outcome(0,"drain_cancel")
                if force:
                    p.wait(lambda x:x=="drain complete forced=1");outcome=json.loads(p.outcome(200,"forced_drain"))
                    assert 0<outcome["body_bytes_sent"]<length,outcome
                else:
                    c.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,262144)
                    assert r.read()==payload
                    p.wait(lambda x:x=="drain complete forced=0");o=json.loads(p.outcome(200,"completed"));assert o["body_bytes_sent"]==len(payload)
                p.state("stopped");assert p.p.wait(timeout=3)==0 and (root/marker).read_text()=="operator"
                print("static marker active/partial/new admission "+("forced" if force else "graceful exact body")+" PASS")
            finally:
                if c:c.close()
                if partial_client:partial_client.close()
                p.close()
        asset.write_bytes(payload) # restore bounded non-stream fixture for startup markers
        for marker in ("stale.marker","dangling.marker"):
            m=root/marker
            if marker.startswith("stale"):m.write_text("operator")
            else:m.symlink_to(root/"missing")
            p=Process(binary,root,asset.name,"--observe","--drain-file",marker,"--drain-ms","100")
            try:
                p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
                if marker.startswith("dangling"):assert m.is_symlink() and "drain marker invalid; fail closed" in p.lines
                else:assert m.read_text()=="operator"
            finally:p.close()
        print("static disabled observation, stale/dangling marker retained PASS")
if __name__=="__main__":main()
