#!/usr/bin/env python3
"""Independent tiny Merkle builder/oracle and real held static HTTP gate."""
from pathlib import Path
import gzip, hashlib, http.client, json, socket, struct, subprocess, sys, tempfile
from StaticLifecycleSmoke import Process
from StaticRangeSmoke import request

CHUNK = 65536
def digest(raw): return hashlib.sha256(raw).digest()
def make(data):
    n = max(1,(len(data)+CHUNK-1)//CHUNK)
    p = 1 << (n-1).bit_length()
    tree = [b""]*(2*p)
    for i in range(p):
        chunk = data[i*CHUNK:(i+1)*CHUNK]
        tree[p+i] = digest(b"\x00"+struct.pack(">QI",i,len(chunk))+chunk)
    for i in range(p-1,0,-1): tree[i] = digest(b"\x01"+tree[2*i]+tree[2*i+1])
    root = digest(b"\x02"+struct.pack(">QIQ",len(data),CHUNK,n)+tree[1])
    return root.hex(),b"WAMRK001"+struct.pack(">QIIQ",len(data),CHUNK,0,n)+root+b"".join(tree[1:])

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-integrity-") as td, socket.socket() as occupied:
        root=Path(td)
        content=bytes(i%251 for i in range(CHUNK))+bytes((i+17)%251 for i in range(CHUNK))+b"\x00\xffTAIL!"
        compressed=gzip.compress(content,mtime=0)
        def store(name,data):
            (root/name).write_bytes(data);expected,sidecar=make(data);(root/(name+".proof")).write_bytes(sidecar)
            return f"{len(data)}|{name}.proof|{expected}",sidecar
        ident,proof=store("asset.bin",content);gz,gzproof=store("asset.gz",compressed);empty,_=store("empty.bin",b"")
        row="asset=/asset|asset.bin|asset.gz|stream|250000|application/octet-stream|"+ident+"|"+gz+"\n"
        emptyrow="asset=/empty|empty.bin|-|stream|1|application/octet-stream|"+empty+"|-|-|-\n"
        manifest=root/"assets.manifest"; good="STATIC-MANIFEST/2\nversion=1\n"+row+emptyrow
        manifest.write_text(good)
        occupied.bind(("127.0.0.1",0));occupied.listen(1);bind=f"127.0.0.1:{occupied.getsockname()[1]}"
        def preflight(ok=True):
            p=subprocess.run([str(binary),"--check-config",bind,"--manifest",manifest.name],cwd=root,capture_output=True,text=True,timeout=4)
            assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr)
            r=json.loads(p.stdout);assert r["ok"]==ok and not r["network_verified"] and not r["bind_verified"]
            if ok: assert r["integrity_routes"]==2
        preflight()
        # Explicit length, lowercase root, missing variant proof, control or public sidecar alias, malformed header, short/missing/symlink sidecar.
        for bad in (good.replace(ident,ident.replace("131079","131080")),good.replace(ident,ident[:-1]+("0" if ident[-1]!="0" else "1")),good.replace(gz,"-|-|-"),good.replace("asset.bin.proof","assets.manifest"),good+"asset=/proof|asset.bin.proof|-|stream|1000\n",good.replace("STATIC-MANIFEST/2\nversion=1\n","STATIC-MANIFEST/1\n")):
            manifest.write_text(bad);preflight(False)
        manifest.write_text(good);side=root/"asset.bin.proof"
        for corrupted in (proof[:-1],b"X"+proof[1:],proof[:64]+b"X"+proof[65:]):
            side.write_bytes(corrupted);preflight(False)
        side.unlink();(root/"saved.proof").write_bytes(proof);side.symlink_to("saved.proof");preflight(False);side.unlink();side.write_bytes(proof)
        p=Process(binary,root,"--manifest",manifest.name,"--observe","--drain-file","stop.marker","--drain-ms","1000")
        try:
            p.state("ready")
            assert request(p.port)[2]==content
            assert request(p.port,"HEAD")[1]["Content-Length"]==str(len(content))
            assert request(p.port,target="/empty")[2]==b""
            assert request(p.port,headers=[("Range","bytes=65529-65542")])[2]==content[65529:65543]
            assert request(p.port,headers=[("Range","bytes=-7")])[2]==content[-7:]
            status,h,b=request(p.port,headers=[("Accept-Encoding","gzip")]);assert status==200 and b==compressed and gzip.decompress(b)==content and h["Content-Encoding"]=="gzip"
            # First selected chunk corrupt outside requested slice: no byte emitted, 503.
            asset=root/"asset.bin"; tampered=bytearray(content);tampered[99]^=1;asset.write_bytes(tampered)
            assert request(p.port,headers=[("Range","bytes=0-0")])[0]==503
            assert request(p.port,headers=[("Range","bytes=65536-65536")])[2]==content[65536:65537]
            asset.write_bytes(content)
            # Late failure after first complete authenticated chunk. Exact raw body,
            # no second status, no content from corrupted chunk.
            tampered=bytearray(content);tampered[CHUNK+99]^=1;asset.write_bytes(tampered)
            with socket.create_connection(("127.0.0.1",p.port),timeout=4) as c:
                c.sendall(f"GET /asset HTTP/1.1\r\nHost: 127.0.0.1:{p.port}\r\nConnection: close\r\n\r\n".encode())
                pieces=[]
                while True:
                    b=c.recv(65536)
                    if not b: break
                    pieces.append(b)
            head,body=b"".join(pieces).split(b"\r\n\r\n",1);assert head.startswith(b"HTTP/1.1 200 ") and body==content[:CHUNK],(len(body),head)
            p.wait(lambda x:x.startswith("{") and json.loads(x).get("reason")=="asset_integrity_error")
            asset.write_bytes(content)
            # Tampered proof sibling, correct header/root metadata; first range denied.
            changed=bytearray(proof);changed[192]^=1;side.write_bytes(changed)
            assert request(p.port,headers=[("Range","bytes=1-1")])[0]==503
            side.write_bytes(proof)
            gzf=root/"asset.gz";bad=bytearray(compressed);bad[-1]^=1;gzf.write_bytes(bad)
            assert request(p.port,headers=[("Accept-Encoding","gzip")])[0]==503
            assert request(p.port,headers=[("Range","bytes=1-1")])[2]==content[1:2]
            gzf.write_bytes(compressed)
            # Repeated successful and failed selection must release both handles.
            for i in range(70): assert request(p.port,headers=[("Range","bytes=1-1")])[2]==content[1:2]
            assert request(p.port)[2]==content
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
            assert str(root) not in "\n".join(p.lines) and ident.split("|")[-1] not in "\n".join(p.lines)
        finally:p.close()
    print("static Merkle exact independent binary/gzip/empty/partial proof, tamper no slice/late authenticated prefix only, bad metadata/paths, 70 repeat close/drain PASS")
if __name__=="__main__":main()
