#!/usr/bin/env python3
"""Independent held-reader static streaming test; tiny actual files only."""
from pathlib import Path
import gzip, http.client, json, os, socket, subprocess, sys, tempfile, time
from StaticLifecycleSmoke import Process, sparse_pressure
from StaticRangeSmoke import request

def get(port,path="/asset",headers=()):
    c=http.client.HTTPConnection("127.0.0.1",port,timeout=5)
    h={"Host":f"127.0.0.1:{port}","Connection":"close"};h.update(dict(headers))
    c.request("GET",path,headers=h);r=c.getresponse();return c,r
def slow(port):
    c=socket.socket(socket.AF_INET,socket.SOCK_STREAM);c.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,4096);c.settimeout(4);c.connect(("127.0.0.1",port))
    c.sendall(f"GET /asset HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n".encode());r=http.client.HTTPResponse(c,method="GET");r.begin();assert r.status==200;return c,r

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-held-stream-") as td:
        root=Path(td);asset=root/"asset.bin";old=bytes(range(256))*4096+b"TAIL123";asset.write_bytes(old)
        compressed=gzip.compress(old,mtime=0);(root/"asset.gz").write_bytes(compressed)
        p=Process(binary,root,asset.name,"--stream","--gzip","asset.gz","--observe","--stream-idle-ms","2500","--stream-max-ms","10000")
        client=None
        try:
            c,r=get(p.port);assert r.status==200 and int(r.getheader("Content-Length"))==len(old) and r.read()==old;c.close()
            c,r=get(p.port,headers=[("Range","bytes=0-1048582")]);assert r.status==206 and r.read()==old;c.close()
            status,h,body=request(p.port,"HEAD");assert status==200 and int(h["Content-Length"])==len(old) and body==b""
            c,r=get(p.port,headers=[("Accept-Encoding","gzip")]);assert r.getheader("Content-Encoding")=="gzip" and gzip.decompress(r.read())==old;c.close()
            # Held descriptor retains old object after atomic path replacement.
            client,r=slow(p.port);replacement=root/"next.tmp";replacement.write_bytes(b"new");os.replace(replacement,asset)
            c,new=get(p.port);assert new.read()==b"new";c.close()
            client.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,262144);assert r.read()==old;client.close();client=None
            print("held static full/range >1MiB exact, HEAD/gzip, slow peer/new pathname old held bytes PASS")
            # External same-inode truncate deliberately demonstrates non-snapshot.
            asset.write_bytes(old);client,r=slow(p.port);asset.write_bytes(b"")
            client.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,262144)
            try:r.read();raise AssertionError("late truncate should close")
            except http.client.IncompleteRead as e:assert len(e.partial)<len(old)
            client.close();client=None
            p.outcome(200,"asset_truncated")
            print("held same inode truncation late closes without second status PASS")
            asset.write_bytes(b"z")
            # Exceed the reader registry cap cumulatively with tiny completed
            # requests; any leaked descriptor eventually breaks fresh admission.
            for _ in range(70):assert request(p.port,headers=[("Range","bytes=0-0")])[2]==b"z"
            print("held reader gateway 70 sequential tiny range requests, cap not leaked PASS")
        finally:
            if client:client.close()
            p.close()
        # Independent bounded idle/absolute and forced-drain windows.
        pressure=sparse_pressure(asset)
        for idle,maxms,reason in (("100","10000","write_timeout"),("60000","1000","stream_lifetime")):
            p=Process(binary,root,asset.name,"--stream","--observe","--stream-idle-ms",idle,"--stream-max-ms",maxms);client=None
            try:
                client,r=slow(p.port);assert int(r.getheader("Content-Length"))==pressure
                outcome=json.loads(p.outcome(200,reason));assert 0<outcome["body_bytes_sent"]<pressure,outcome
            finally:
                if client:client.close()
                p.close()
        p=Process(binary,root,asset.name,"--stream","--observe","--drain-file","force.marker","--drain-ms","100");client=None
        try:
            client,r=slow(p.port);assert int(r.getheader("Content-Length"))==pressure
            (root/"force.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=1");outcome=json.loads(p.outcome(200,"forced_drain"));assert 0<outcome["body_bytes_sent"]<pressure,outcome;assert p.p.wait(timeout=2)==0
        finally:
            if client:client.close()
            p.close()
        check=subprocess.run([str(binary),"--check-config","127.0.0.1:0",asset.name,"--stream"],cwd=root,capture_output=True,text=True,timeout=3);assert check.returncode==0 and json.loads(check.stdout)["held_reader_verified"]
        denied=subprocess.run([str(binary),"--check-config","127.0.0.1:0",asset.name,"--stream","--snapshot"],cwd=root,capture_output=True,text=True,timeout=3);assert denied.returncode==2
        print("held stream idle/absolute/forced close and dry-run preflight PASS")
        # Physical sparse guard before logical >32-bit; avoid large disk.
        big=root/"sparse.bin"
        with big.open("wb") as f:os.ftruncate(f.fileno(),8*1024*1024+1);os.pwrite(f.fileno(),b"x",8*1024*1024)
        sparse=big.stat().st_blocks*512<=131072;offset=4294967296 if sparse else 1048576
        if not sparse:print("not physical-small sparse preflight; skip >32-bit actual")
        with big.open("wb") as f:os.ftruncate(f.fileno(),offset+7);os.pwrite(f.fileno(),b"RANGE64",offset)
        st=big.stat();assert st.st_blocks*512<=(131072 if sparse else 2097152)
        p=Process(binary,root,big.name,"--stream","--observe","--drain-file","stop.marker","--drain-ms","100")
        client=None
        try:
            status,h,b=request(p.port,headers=[("Range",f"bytes={offset}-{offset+6}")]);assert status==206 and b==b"RANGE64" and h["Content-Range"]==f"bytes {offset}-{offset+6}/{offset+7}"
            # Do not start full transfer for sparse logical >4GiB; test bounded
            # 1MiB range under forced drain using the ordinary tiny asset.
            print(f"held static logical={st.st_size} physical={st.st_blocks*512} exact offset range PASS")
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0")
        finally:
            if client:client.close()
            p.close()
if __name__=="__main__":main()
