#!/usr/bin/env python3
"""Scoped fixed-file asset range acceptance, isolated local fixture files."""
from pathlib import Path
import http.client, os, socket, subprocess, sys, tempfile, time

def request(port, method="GET", target="/asset", headers=(), host=None):
    c=socket.create_connection(("127.0.0.1",port),timeout=2)
    with c:
        raw=f"{method} {target} HTTP/1.1\r\nHost: {host or f'127.0.0.1:{port}'}\r\nConnection: close\r\n"
        raw+="".join(f"{k}: {v}\r\n" for k,v in headers)+"\r\n"
        c.sendall(raw.encode("ascii"))
        r=http.client.HTTPResponse(c,method=method)
        r.begin(); body=r.read(1048577)
        return r.status,dict(r.getheaders()),body

def launch(binary,path):
    p=subprocess.Popen([str(binary),"127.0.0.1:0",path.name],cwd=path.parent,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        line=p.stdout.readline().strip()
        assert line.startswith("ready 127.0.0.1:"),(line,p.poll(),p.stderr.read() if p.poll() is not None else "")
        return p,int(line.rsplit(":",1)[1])
    except BaseException:
        p.kill();p.wait(timeout=2);raise

def close(p):
    p.terminate()
    try:p.wait(timeout=2)
    except subprocess.TimeoutExpired:p.kill();p.wait(timeout=2)
    p.stdout.close();p.stderr.close()

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-static-range-") as directory:
        root=Path(directory);small=root/"small.bin";content=bytes(range(251))*16;small.write_bytes(content)
        p,port=launch(binary,small)
        try:
            status,h,b=request(port);assert status==200 and b==content and int(h["Content-Length"])==len(content) and h["Cache-Control"]=="no-store"
            status,h,b=request(port,"HEAD",headers=[("Range","bytes=1-2")]);assert status==200 and b==b"" and int(h["Content-Length"])==len(content)
            for spec,start,end in [("bytes=0-0",0,0),("bytes=12-17",12,17),("bytes=4014-",4014,4015),("bytes=-7",4009,4015),("bytes=4014-9999",4014,4015)]:
                status,h,b=request(port,headers=[("Range",spec)])
                assert status==206 and h["Content-Range"]==f"bytes {start}-{end}/{len(content)}" and b==content[start:end+1],(spec,status,h,b)
            for spec in ("bytes=4016-","bytes=-0"):
                status,h,b=request(port,headers=[("Range",spec)])
                assert status==416 and h["Content-Range"]==f"bytes */{len(content)}" and b==b""
            for spec in ("bytes=1-0","bytes=1-2,4-5","bytes=9223372036854775808-","bytes=1 -2"):
                assert request(port,headers=[("Range",spec)])[0]==400,spec
            assert request(port,headers=[("Range","bytes=0-0"),("Range","bytes=1-1")])[0]==400
            assert request(port,headers=[("If-Range",'"x"'),("Range","bytes=1-2")])[0]==400
            assert request(port,headers=[("Accept-Encoding","gzip")])[0]==406
            assert request(port,target="/asset/else")[0]==404
            assert request(port,target="/asset?x=1")[0]==404
            assert request(port,host="wrong.invalid")[0]==404
            assert request(port,method="POST")[0]==405
            # One partial header must not block a second connection.
            slow=socket.create_connection(("127.0.0.1",port),timeout=2)
            with slow:
                slow.sendall(b"GET /asset HTTP/1.1\r\n")
                assert request(port,headers=[("Range","bytes=1-2")])[2]==content[1:3]
            # A changed/missing operator file is refused, never mapped elsewhere.
            small.unlink();assert request(port)[0]==503
        finally:close(p)
        # Sparse logical offset beyond 32-bit; enforce actual physical cap
        # before running. Never write a large body.
        big=root/"sparse.bin"
        # Verify sparse support using a tiny logical preflight before 4 GiB seek.
        with big.open("wb") as f:os.ftruncate(f.fileno(),8*1024*1024+1);os.pwrite(f.fileno(),b"x",8*1024*1024)
        sparse=big.stat().st_blocks*512<=131072
        offset=4294967296 if sparse else 1048576
        if not sparse:print("sparse preflight not physical-small; skip >32-bit filesystem probe; use 1MiB boundary")
        with big.open("wb") as f:os.ftruncate(f.fileno(),offset+7);os.pwrite(f.fileno(),b"RANGE64",offset)
        st=big.stat();assert st.st_size==offset+7 and st.st_blocks*512<=(131072 if sparse else 2097152)
        p,port=launch(binary,big)
        try:
            status,h,b=request(port,"HEAD");assert status==200 and b==b"" and int(h["Content-Length"])==offset+7
            assert request(port)[0]==413
            status,h,b=request(port,headers=[("Range",f"bytes={offset}-{offset+6}")])
            assert status==206 and h["Content-Range"]==f"bytes {offset}-{offset+6}/{offset+7}" and b==b"RANGE64"
            assert request(port,headers=[("Range","bytes=-7")])[2]==b"RANGE64"
            assert request(port,headers=[("Range","bytes=0-1048576")])[0]==413
            print(f"static sparse logical={st.st_size} physical={st.st_blocks*512} bytes, exact offset/suffix and range cap PASS")
        finally:close(p)
        link=root/"link";link.symlink_to(big)
        p=subprocess.run([str(binary),"127.0.0.1:0",link.name],cwd=link.parent,capture_output=True,timeout=2)
        assert p.returncode==2
        print("fixed static asset full/HEAD/206/416/malformed/duplicate/if-range/encoding/path/host/method/slow peer/missing/symlink PASS")
if __name__=="__main__":main()
