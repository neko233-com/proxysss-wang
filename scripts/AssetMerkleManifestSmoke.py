#!/usr/bin/env python3
"""Read-only tiny operator manifest verification, independent binary tree oracle."""
import gzip
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import sys
import tempfile

CHUNK=65536
def make(raw):
    n=max(1,(len(raw)+CHUNK-1)//CHUNK);p=1<<(n-1).bit_length()
    tree=[b""]*(2*p)
    for i in range(p):
        chunk=raw[i*CHUNK:(i+1)*CHUNK]
        tree[p+i]=hashlib.sha256(b"\x00"+struct.pack(">QI",i,len(chunk))+chunk).digest()
    for i in range(p-1,0,-1):tree[i]=hashlib.sha256(b"\x01"+tree[2*i]+tree[2*i+1]).digest()
    root=hashlib.sha256(b"\x02"+struct.pack(">QIQ",len(raw),CHUNK,n)+tree[1]).digest()
    return root.hex(),b"WAMRK001"+struct.pack(">QIIQ",len(raw),CHUNK,0,n)+root+b"".join(tree[1:])

def main():
    exe=Path(sys.argv[1]).resolve()
    assert make(b"")[0]=="03cdbdc77dda36315700a9115a629c342c5c9c38f08a2be590b8dfd4275c7c27","oracle-empty"
    with tempfile.TemporaryDirectory(prefix="proxy-verify-manifest-") as td:
        work=Path(td).resolve();manifest=work/"catalog.txt"
        payload=b"local manifest sample\x00\xff"
        gz=gzip.compress(payload,mtime=0)
        root,proof=make(payload);zroot,zproof=make(gz)
        for name,raw in (("a.bin",payload),("a.proof",proof),("a.gz",gz),("z.proof",zproof)):(work/name).write_bytes(raw)
        def row(uri,asset="a.bin",side="a.proof",size=None,digest=None,compressed=True):
            size=len(payload) if size is None else size
            digest=root if digest is None else digest
            suffix=f"{len(gz)}|z.proof|{zroot}" if compressed else "-|-|-"
            return f"asset={uri}|{asset}|{'a.gz' if compressed else '-'}|stream|1|application/octet-stream|{size}|{side}|{digest}|{suffix}\n"
        def put(rows,version=7):
            raw=(f"STATIC-MANIFEST/2\nversion={version}\n"+rows).encode("ascii");manifest.write_bytes(raw);return raw
        def snapshot():
            result={}
            for p in work.rglob("*"):
                name=p.relative_to(work).as_posix()
                if p.is_symlink():result[name]=("symlink",str(p.readlink()))
                elif p.is_file():result[name]=("file",hashlib.sha256(p.read_bytes()).hexdigest())
                elif p.is_dir():result[name]=("dir","")
                else:raise AssertionError("unexpected-file-kind")
            return result
        def call(mode="verify-manifest",name="catalog.txt",reason=None):
            before=snapshot()
            p=subprocess.run([str(exe),mode,name],cwd=work,capture_output=True,text=True,timeout=8)
            assert not p.stderr and str(work) not in p.stdout,"operator-stdio"
            assert snapshot()==before,"read-only-inventory"
            r=json.loads(p.stdout);assert r["schema"]=="wang-asset-merkle-manifest/1","schema"
            if reason is not None:
                assert p.returncode==2 and r=={"schema":"wang-asset-merkle-manifest/1","ok":False,"reason":reason},"refusal-"+reason
            else:assert p.returncode==0 and r["ok"] is True,"success"
            return r
        good=put(row("/a")+row("/alias"))
        expected={"schema":"wang-asset-merkle-manifest/1","ok":True,"version":7,"manifest_sha256":hashlib.sha256(good).hexdigest(),"representations":4,"unique_representations":2,"asset_bytes":len(payload)+len(gz),"sidecar_bytes":len(proof)+len(zproof)}
        assert call()==expected and call("verify-manifest-large")==expected,"alias-two-rep"
        (work/"z.proof").write_bytes(zproof[:-1]+bytes([zproof[-1]^1]))
        call(reason="representation_mismatch");(work/"z.proof").write_bytes(zproof)
        (work/"a.bin").write_bytes(payload[:-1]+bytes([payload[-1]^1]))
        call(reason="representation_mismatch");(work/"a.bin").write_bytes(payload)
        put(row("/a",digest="0"*64));call(reason="representation_mismatch")
        put(row("/a",size=len(payload)+1));call(reason="representation_mismatch")
        put("asset=/a|a.bin|-|stream|1\n");call(reason="manifest_policy_rejected")
        put(row("/a",asset="catalog.txt",compressed=False));call(reason="manifest_policy_rejected")
        put(row("/a",side="CATALOG.TXT",compressed=False));call(reason="manifest_policy_rejected")
        put(row("/a",asset="missing-a.bin",side="missing-a.proof",size=67108864,compressed=False)+row("/b",asset="missing-b.bin",side="missing-b.proof",size=1,compressed=False));call(reason="manifest_policy_rejected")
        put(row("/a",asset="missing-a.bin",side="missing-a.proof",size=4294967296,compressed=False)+row("/b",asset="missing-b.bin",side="missing-b.proof",size=1,compressed=False));call("verify-manifest-large",reason="manifest_policy_rejected")
        (work/"link.bin").symlink_to("a.bin");put(row("/a",asset="link.bin",compressed=False));call(reason="representation_mismatch")
        (work/"link.proof").symlink_to("a.proof");put(row("/a",side="link.proof",compressed=False));call(reason="representation_mismatch")
        manifest.write_bytes(good);(work/"linked.txt").symlink_to("catalog.txt");call(name="linked.txt",reason="manifest_read_failed")
        invalid=b"not-gzip";badroot,badproof=make(invalid)
        (work/"a.gz").write_bytes(invalid);(work/"z.proof").write_bytes(badproof)
        put(f"asset=/a|a.bin|a.gz|stream|1|application/octet-stream|{len(payload)}|a.proof|{root}|{len(invalid)}|z.proof|{badroot}\n")
        call(reason="representation_mismatch")
    print("verify manifest tiny read-only smoke ok: exact aliases, representations, logical budgets and refusals")

if __name__=="__main__":main()
