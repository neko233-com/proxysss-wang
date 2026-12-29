#!/usr/bin/env python3
"""Independent tiny static manifest routing, isolation, caps and preflight."""
from pathlib import Path
import gzip, http.client, json, socket, subprocess, sys, tempfile
from StaticLifecycleSmoke import Process
from StaticRangeSmoke import request


def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-static-manifest-") as td, socket.socket() as occupied:
        root=Path(td);(root/"assets").mkdir();world=root/"assets"/"world.bin";data=bytes(range(256))*4096+b"TAIL123";world.write_bytes(data)
        meta=root/"meta.bin";small=b'{"name":"manifest"}';meta.write_bytes(small);(root/"meta.gz").write_bytes(gzip.compress(small,mtime=0))
        guid="/assets/123e4567-e89b-12d3-a456-426614174000";alias="/alias/world";metadata="/meta"
        row=lambda uri,identity,gz,mode,cap,mime="":f"asset={uri}|{identity}|{gz}|{mode}|{cap}"+("|"+mime if mime else "")+"\n"
        good="STATIC-MANIFEST/1\n"+row(guid,"assets/world.bin","-","stream",9223372036854775807)+row(alias,"assets/world.bin","-","bounded",4096)+row(metadata,"meta.bin","meta.gz","bounded",1048576,"application/json")
        manifest=root/"assets.manifest";manifest.write_text(good)
        occupied.bind(("127.0.0.1",0));occupied.listen(1);bind=f"127.0.0.1:{occupied.getsockname()[1]}"
        def preflight(ok=True,extra=()):
            p=subprocess.run([str(binary),"--check-config",bind,"--manifest",manifest.name,*extra],cwd=root,capture_output=True,text=True,timeout=4)
            assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr);r=json.loads(p.stdout);assert r["ok"]==ok and not r["network_verified"] and not r["bind_verified"]
            assert "world.bin" not in p.stdout+p.stderr and str(root) not in p.stdout+p.stderr;return r
        report=preflight();assert report["manifest_verified"] and report["held_reader_verified"] and report["asset_routes"]==3 and report["stream_routes"]==1 and report["gzip_routes"]==1 and report["typed_routes"]==1 and report["gzip_variant"] and report["stream_window_bytes"]==65536
        for flags in (("--snapshot",),("--stream",),("--gzip","meta.gz"),("--reload-file","reload.manifest"),("--drain-file",manifest.name)):
            preflight(False,flags)
        bad_rows=[row(guid,"meta.bin","-","bounded",9),row(guid+"/child","meta.bin","-","bounded",9),row("/other","../meta.bin","-","stream",9),row("/other","assets//world.bin","-","stream",9),row("/other","missing.bin","-","stream",9),row("/other",manifest.name,"-","bounded",9),row("/other","stop.marker","-","bounded",9),row("/other","meta.bin","world.bin","bounded",9)]
        (root/"stop.marker").write_text("operator");(root/"world.bin").symlink_to("assets/world.bin");(root/"linked").symlink_to("assets",target_is_directory=True)
        bad_rows.extend((row("/other","world.bin","-","stream",9),row("/other","linked/world.bin","-","stream",9)))
        for i,bad in enumerate(bad_rows):
            manifest.write_text(good+bad);preflight(False,("--drain-file","stop.marker") if i==6 else ())
        for mime in ("text/html","image/svg+xml","Text/plain","text/plain; charset=utf-8","text/plain\r\nX-Injected: yes"):
            manifest.write_text(good+row("/mime","meta.bin","-","bounded",9,mime));preflight(False)
        manifest.write_text("x"*8193);preflight(False);manifest.write_text(good);(root/"stop.marker").unlink()
        print("manifest dry-run occupied bind 3 routes/shared file+gzip, malformed/control/path/symlink/cap/refused flags PASS")
        p=Process(binary,root,"--manifest",manifest.name,"--observe","--drain-file","stop.marker","--drain-ms","1000")
        try:
            p.state("ready")
            c=http.client.HTTPConnection("127.0.0.1",p.port,timeout=4);c.request("GET",guid,headers={"Host":f"127.0.0.1:{p.port}","Connection":"close"});r=c.getresponse();assert r.status==200 and int(r.getheader("Content-Length"))==len(data) and r.getheader("Content-Type")=="application/octet-stream" and r.getheader("X-Content-Type-Options")=="nosniff" and r.read()==data;c.close()
            assert request(p.port,target=alias)[0]==413
            status,h,b=request(p.port,"HEAD",alias);assert status==200 and int(h["Content-Length"])==len(data) and b==b""
            status,h,b=request(p.port,target=alias,headers=[("Range","bytes=0-4095")]);assert status==206 and b==data[:4096] and h["Content-Range"]==f"bytes 0-4095/{len(data)}"
            assert request(p.port,target=alias,headers=[("Range","bytes=0-4096")])[0]==413
            status,h,b=request(p.port,target=metadata,headers=[("Accept-Encoding","gzip")]);assert status==200 and gzip.decompress(b)==small and h["Content-Encoding"]=="gzip" and h["Content-Type"]=="application/json" and h["X-Content-Type-Options"]=="nosniff"
            assert request(p.port,target=metadata,headers=[("Accept-Encoding","gzip, identity;q=0"),("Range","bytes=0-0")])[0]==406
            status,h,b=request(p.port,target=metadata);assert status==200 and b==small and h["Content-Type"]=="application/json"
            status,h,b=request(p.port,"HEAD",metadata);assert status==200 and b==b"" and h["Content-Type"]=="application/json" and h["X-Content-Type-Options"]=="nosniff"
            status,h,b=request(p.port,target=metadata,headers=[("Range","bytes=0-1")]);assert status==206 and b==small[:2] and h["Content-Type"]=="application/json" and h["X-Content-Type-Options"]=="nosniff"
            for bad in (guid+"/child",guid+"?x=1",guid+"x","/missing","/assets/world.bin"):
                assert request(p.port,target=bad)[0]==404,bad
            assert request(p.port,target="/assets/%2e%2e/meta.bin")[0]==400
            assert request(p.port,target=metadata,host="wrong")[0]==404
            # The startup mapping is immutable. Replacement/malformed contents
            # do not change authorization; only file contents remain mutable.
            manifest.write_text("malformed");assert request(p.port,target=metadata)[2]==small
            old=root/"assets"/"old.bin";world.rename(old);p.state("degraded");assert request(p.port,target=guid)[0]==503 and request(p.port,target=metadata)[2]==small
            seen=len(p.lines);old.rename(world);p.wait(lambda x:x.startswith("{") and json.loads(x).get("state")=="ready",start=seen)
            for _ in range(70):assert request(p.port,target=alias,headers=[("Range","bytes=1-1")])[2]==data[1:2]
            assert "world.bin" not in "\n".join(p.lines) and str(root) not in "\n".join(p.lines)
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
            print("manifest exact GUID URI full1MiB+7/shared alias cap/HEAD/Range/gzip/query/host, explicit MIME/HEAD/Range/gzip nosniff, immutable mapping, degraded/recovery and 70 tiny ranges cleanup PASS")
        finally:p.close()
if __name__=="__main__":main()
