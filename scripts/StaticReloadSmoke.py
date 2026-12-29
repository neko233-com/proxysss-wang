#!/usr/bin/env python3
"""Transactional static capture reload using local operator-owned descriptors."""
from pathlib import Path
import gzip, hashlib, os, subprocess, sys, tempfile, time
from StaticLifecycleSmoke import Process, slow_request
from StaticRangeSmoke import request

def publish(root,data):
    temp=root/"candidate.tmp";temp.write_bytes(data);os.replace(temp,root/"active.manifest")

def manifest(version,identity,gzip_name="-"):
    return f"STATIC/1\nversion={version}\nidentity={identity}\ngzip={gzip_name}\n".encode("ascii")

def tag(data,kind="identity"):return f'"sha256-{kind}-{hashlib.sha256(data).hexdigest()}"'

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-static-reload-") as temp:
        root=Path(temp);old=bytes(range(256))*4096;initial=root/"old.bin";initial.write_bytes(old)
        p=Process(binary,root,initial.name,"--snapshot","--observe","--reload-file","active.manifest")
        c=None
        try:
            status,h,b=request(p.port);assert status==200 and b==old and h["ETag"]==tag(old)
            c,r=slow_request(p.port);assert r.getheader("ETag")==tag(old)
            new=b"new snapshot\x00\xff"*32;compressed=gzip.compress(new,mtime=0)
            (root/"new.bin").write_bytes(new);(root/"new.gz").write_bytes(compressed)
            publish(root,manifest(1,"new.bin","new.gz"))
            p.wait(lambda x:x=="reload committed version=1")
            status,h,b=request(p.port);assert status==200 and b==new and h["ETag"]==tag(new)
            status,h,b=request(p.port,headers=[("Accept-Encoding","gzip")]);assert status==200 and b==compressed and h["ETag"]==tag(compressed,"gzip")
            status,h,b=request(p.port,headers=[("If-None-Match",tag(old))]);assert status==200 and b==new
            assert request(p.port,headers=[("If-None-Match",tag(new))])[0]==304
            # Existing response stays pinned after atomic replacement, while
            # newly admitted requests already use the complete new generation.
            c.setsockopt(__import__("socket").SOL_SOCKET,__import__("socket").SO_RCVBUF,262144);assert r.read()==old;c.close();c=None
            print("static reload active old1MiB exact while new identity/gzip+ETag independently served PASS")
            def rejected(reason,operation):
                start=len(p.lines);operation();p.wait(lambda x:x=="reload rejected reason="+reason,start=start)
                status,h,b=request(p.port);assert status==200 and b==new and h["ETag"]==tag(new)
                status,h,b=request(p.port,headers=[("Accept-Encoding","gzip")]);assert status==200 and b==compressed and h["ETag"]==tag(compressed,"gzip")
            rejected("descriptor_policy",lambda:publish(root,b"STATIC/1\nversion=2\nidentity=new.bin\n"))
            def bad_link():
                (root/"active.manifest").unlink();(root/"active.manifest").symlink_to(root/"missing")
            rejected("descriptor_invalid",bad_link)
            rejected("descriptor_size",lambda:publish(root,b"x"*1025))
            rejected("gzip_capture",lambda:publish(root,manifest(2,"new.bin","missing.gz")))
            (root/"bad-link.bin").symlink_to(root/"new.bin")
            rejected("identity_capture",lambda:publish(root,manifest(3,"bad-link.bin")))
            (root/"oversize.bin").write_bytes(b"x"*1048577)
            rejected("identity_capture",lambda:publish(root,manifest(4,"oversize.bin")))
            rejected("stale_version",lambda:publish(root,manifest(1,"old.bin")))
            final=b"third identity only";(root/"final.bin").write_bytes(final)
            publish(root,manifest(5,"final.bin"));p.wait(lambda x:x=="reload committed version=5")
            status,h,b=request(p.port,headers=[("Accept-Encoding","gzip")]);assert status==200 and b==final and "Content-Encoding" not in h and h["ETag"]==tag(final)
            (root/"final.bin").write_bytes(b"changed after capture")
            time.sleep(.65);assert request(p.port)[2]==final and p.lines.count("reload committed version=5")==1
            print("static reload malformed/oversize/symlink/missing/stale rejected old stable; new version removes gzip/retains captured bytes PASS")
        finally:
            if c:c.close()
            p.close()
        invalid=subprocess.run([str(binary),"127.0.0.1:0",initial.name,"--reload-file","active.manifest"],cwd=root,capture_output=True,timeout=2);assert invalid.returncode==2
        print("static reload requires bounded snapshot, no public config endpoint PASS")
if __name__=="__main__":main()
