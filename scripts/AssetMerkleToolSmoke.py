#!/usr/bin/env python3
"""Independent tool/native gateway roundtrip using only tiny local artifacts."""
from pathlib import Path
import gzip, json, subprocess, sys, tempfile
from StaticIntegritySmoke import make, CHUNK
from StaticLifecycleSmoke import Process
from StaticRangeSmoke import request

def main():
    tool,gateway=map(lambda p:Path(p).resolve(),sys.argv[1:3])
    with tempfile.TemporaryDirectory(prefix="proxy-merkle-tool-") as td:
        root=Path(td)
        content=bytes(i%251 for i in range(CHUNK))+bytes((i+17)%251 for i in range(CHUNK))+b"\x00\xffTAIL!"
        compressed=gzip.compress(content,mtime=0)
        def invoke(*args,ok=True):
            p=subprocess.run([str(tool),*args],cwd=root,capture_output=True,text=True,timeout=8)
            assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr)
            assert p.stderr=="" and str(root) not in p.stdout
            assert len(p.stdout)<140000
            r=json.loads(p.stdout);assert r["schema"]=="wang-asset-merkle/1" and r["ok"]==ok
            if not ok: assert set(r)=={"schema","ok","reason"}
            return r
        def produce(name,raw):
            asset=root/name;asset.write_bytes(raw);before=set(root.iterdir())
            result=invoke("generate",name);assert set(root.iterdir())==before and asset.read_bytes()==raw
            expect,proof=make(raw);assert result=={"schema":"wang-asset-merkle/1","ok":True,"length":len(raw),"root":expect,"sidecar_bytes":len(proof),"sidecar_hex":proof.hex()}
            assert invoke("generate",name)==result
            # Independent fixture establishes explicit create-new publication,
            # the Wang generator itself has no file-writing authority.
            nameProof=name+".proof"
            with (root/nameProof).open("xb") as f:f.write(bytes.fromhex(result["sidecar_hex"]))
            verified=invoke("verify",name,nameProof,str(len(raw)),expect)
            assert verified=={k:v for k,v in result.items() if k!="sidecar_hex"}
            return f"{len(raw)}|{nameProof}|{expect}",proof,expect
        ident,proof,expected=produce("world.bin",content)
        variant,_,_=produce("world.gz",compressed)
        empty,_,_=produce("empty.bin",b"")
        single,_,_=produce("single.bin",b"x")
        leaf,_,_=produce("boundary.bin",content[:CHUNK])
        verify=("verify","world.bin","world.bin.proof",str(len(content)),expected)
        for args in ((),("bogus","world.bin"),("generate","../world.bin"),("generate","missing.bin"),("verify","world.bin","world.bin.proof","67108865",expected),("verify","world.bin","world.bin.proof","0131079",expected),("verify","world.bin","world.bin","131079",expected),(*verify[:-1],expected.upper()),(*verify[:-1],"0"*64),(*verify[:-2],"131080",expected)):
            invoke(*args,ok=False)
        side=root/"world.bin.proof"
        for raw in (proof[:-1],proof+b"x",proof[:224]+bytes([proof[224]^1])+proof[225:]):
            side.write_bytes(raw);assert invoke(*verify,ok=False)["reason"]=="integrity_mismatch"
        side.write_bytes(proof)
        (root/"symlink.bin").symlink_to("world.bin");invoke("generate","symlink.bin",ok=False)
        (root/"proof-link").symlink_to("world.bin.proof");invoke("verify","world.bin","proof-link",str(len(content)),expected,ok=False)
        asset=root/"world.bin";asset.write_bytes(b"x"+content[1:]);invoke(*verify,ok=False);asset.write_bytes(content)
        manifest=root/"assets.manifest";manifest.write_text("STATIC-MANIFEST/2\nversion=1\n"+"asset=/world|world.bin|world.gz|stream|250000|application/octet-stream|"+ident+"|"+variant+"\n"+"asset=/empty|empty.bin|-|stream|1|application/octet-stream|"+empty+"|-|-|-\n")
        p=Process(gateway,root,"--manifest",manifest.name,"--observe","--drain-file","stop.marker","--drain-ms","1000")
        try:
            p.state("ready")
            assert request(p.port,target="/world")[2]==content
            assert request(p.port,target="/world",headers=[("Range","bytes=65529-65542")])[2]==content[65529:65543]
            assert request(p.port,target="/world",headers=[("Accept-Encoding","gzip")])[2]==compressed
            assert request(p.port,target="/empty")[2]==b""
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
        finally:p.close()
    print("Wang Merkle generator/verifier exact independent bytes (5 sizes/encodings), deterministic read-only, tampered asset/tree/size/root/path rejects, generated manifests served by actual gateway PASS")
if __name__=="__main__":main()
