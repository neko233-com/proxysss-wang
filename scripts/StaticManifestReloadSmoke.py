#!/usr/bin/env python3
"""Bounded versioned manifest reload, independent local clients; tiny files."""
from pathlib import Path
import http.client, json,socket,subprocess,sys,tempfile
from StaticLifecycleSmoke import Process
from StaticRangeSmoke import request


def slow(port,target):
    c=socket.socket(socket.AF_INET,socket.SOCK_STREAM);c.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,4096);c.settimeout(5);c.connect(("127.0.0.1",port))
    c.sendall(f"GET {target} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n".encode());r=http.client.HTTPResponse(c,method="GET");r.begin();assert r.status==200;return c,r

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-manifest-reload-") as td, socket.socket() as occupied:
        root=Path(td);old=bytes(range(256))*4096+b"TAIL123";(root/"old.bin").write_bytes(old);(root/"new.bin").write_bytes(b"new world");(root/"meta.bin").write_bytes(b"meta")
        manifest=root/"catalog.txt";row=lambda uri,file,cap=9223372036854775807,mime="":f"asset={uri}|{file}|-|stream|{cap}"+("|"+mime if mime else "")+"\n"
        rows1=row("/world","old.bin")+row("/gone","meta.bin")
        rows2=row("/world","new.bin",9223372036854775807,"text/plain")+row("/meta","meta.bin",4)+row("/alias","new.bin",3)
        def publish(version,rows,format=2):
            tmp=root/"publish.tmp";tmp.write_text(f"STATIC-MANIFEST/{format}\n"+(f"version={version}\n" if format==2 else "")+rows);tmp.replace(manifest)
        occupied.bind(("127.0.0.1",0));occupied.listen(1);bind=f"127.0.0.1:{occupied.getsockname()[1]}"
        def preflight(ok):
            p=subprocess.run([str(binary),"--check-config",bind,"--manifest",manifest.name,"--manifest-reload"],cwd=root,capture_output=True,text=True,timeout=4)
            assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr);j=json.loads(p.stdout);assert j["ok"]==ok and not j["network_verified"] and not j["bind_verified"];return j
        publish(0,rows1,1);preflight(False);publish(1,rows1);j=preflight(True);assert j["manifest_version"]==1 and j["manifest_reload"] and j["asset_routes"]==2
        p=Process(binary,root,"--manifest",manifest.name,"--manifest-reload","--observe","--drain-file","stop.marker","--drain-ms","1000")
        old_client=partial=None
        try:
            p.state("ready");old_client,r=slow(p.port,"/world");assert r.getheader("Content-Type")=="application/octet-stream"
            # Header not complete at swap = no admission; selection occurs on
            # fully parsed HTTP request, not accepted TCP socket.
            partial=socket.create_connection(("127.0.0.1",p.port),timeout=3);partial.sendall(b"GET /world HTTP/1.1\r\n")
            publish(2,rows2);p.wait(lambda x:x=="manifest reload committed version=2")
            partial.sendall(f"Host: 127.0.0.1:{p.port}\r\nConnection: close\r\n\r\n".encode());pr=http.client.HTTPResponse(partial,method="GET");pr.begin();assert pr.status==200 and pr.getheader("Content-Type")=="text/plain" and pr.getheader("X-Content-Type-Options")=="nosniff" and pr.read()==b"new world";partial.close();partial=None
            status,h,b=request(p.port,target="/world");assert status==200 and b==b"new world" and h["Content-Type"]=="text/plain";assert request(p.port,target="/gone")[0]==404;assert request(p.port,target="/meta")[2]==b"meta";assert request(p.port,target="/alias")[0]==413;assert request(p.port,target="/alias",headers=[("Range","bytes=0-2")])[2]==b"new"
            # An admitted held descriptor retains its old object even after
            # the old configured path disappears. No in-place mutation claim.
            (root/"old.bin").unlink();old_client.setsockopt(socket.SOL_SOCKET,socket.SO_RCVBUF,262144);assert r.read()==old;old_client.close();old_client=None
            p.wait(lambda x:x.startswith("{") and json.loads(x).get("manifest_version")==1 and json.loads(x).get("body_bytes_sent")==len(old))
            p.wait(lambda x:x.startswith("{") and json.loads(x).get("manifest_version")==2 and json.loads(x).get("body_bytes_sent")==len(b"new world"))
            print("manifest reload held old exact1MiB+7, new/partial-header admissions version2, removed route/alias cap/Range PASS")
            (root/"linked.bin").symlink_to("new.bin")
            bad=((2,rows2+row("/extra","meta.bin"),"stale_version"),(3,rows2+row("/world","new.bin"),"descriptor_policy"),(4,rows2+row("/world/child","new.bin"),"descriptor_policy"),(5,rows2+row("/bad","missing.bin"),"representation_unavailable"),(6,rows2+row("/bad","linked.bin"),"representation_unavailable"),(7,rows2+row("/bad","catalog.txt"),"descriptor_policy"))
            for ver,rows,reason in bad:
                seen=len(p.lines);publish(ver,rows);p.wait(lambda x:x=="manifest reload rejected reason="+reason,start=seen);assert request(p.port,target="/world")[2]==b"new world" and request(p.port,target="/extra")[0]==404
            seen=len(p.lines);manifest.unlink();p.wait(lambda x:x=="manifest reload rejected reason=descriptor_unavailable",start=seen);assert request(p.port,target="/world")[2]==b"new world"
            publish(8,row("/world","meta.bin",4));p.wait(lambda x:x=="manifest reload committed version=8");assert request(p.port,target="/world")[2]==b"meta" and request(p.port,target="/meta")[0]==404
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
            assert str(root) not in "\n".join(p.lines) and "linked.bin" not in "\n".join(p.lines)
            print("manifest reload stale/duplicates/prefix/missing/symlink/control/absent retain old, higher version recovers, drain PASS")
        finally:
            if old_client:old_client.close()
            if partial:partial.close()
            p.close()
if __name__=="__main__":main()
