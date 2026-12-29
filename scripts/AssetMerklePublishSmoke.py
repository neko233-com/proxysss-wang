#!/usr/bin/env python3
"""Actual bounded atomic no-replace proof publication and gateway consume."""
from pathlib import Path
import concurrent.futures, json, subprocess, sys, tempfile, threading
from StaticIntegritySmoke import make, CHUNK
from StaticLifecycleSmoke import Process
from StaticRangeSmoke import request

def main():
    tool,gateway=map(lambda p:Path(p).resolve(),sys.argv[1:3])
    with tempfile.TemporaryDirectory(prefix="proxy-merkle-publish-") as td:
        root=Path(td)
        data=[bytes(i%251 for i in range(CHUNK))+b"\x00\xffA",bytes((i+11)%251 for i in range(CHUNK))+b"\x00\xffB"]
        names=["a.bin","b.bin"]
        for name,raw in zip(names,data):(root/name).write_bytes(raw)
        def invoke(*args):
            p=subprocess.run([str(tool),*args],cwd=root,capture_output=True,text=True,timeout=8)
            assert p.returncode in (0,2) and p.stderr=="" and str(root) not in p.stdout
            r=json.loads(p.stdout);assert r["schema"]=="wang-asset-merkle/1" and r["ok"]==(p.returncode==0)
            return p.returncode,r
        def failed(*args,reason=None):
            status,r=invoke(*args);assert status==2 and set(r)=={"schema","ok","reason"},r
            if reason:assert r["reason"]==reason,r
        existing=root/"existing.proof";existing.write_bytes(b"DO NOT REPLACE")
        failed("generate-to","a.bin","existing.proof",reason="destination_exists");assert existing.read_bytes()==b"DO NOT REPLACE"
        failed("generate-to","a.bin","a.bin",reason="invalid_arguments");assert (root/"a.bin").read_bytes()==data[0]
        failed("generate-to","a.bin","A.BIN",reason="invalid_arguments")
        failed("generate-to","a.bin","../escaped.proof",reason="invalid_arguments")
        (root/"real").mkdir();(root/"linked").symlink_to("real",target_is_directory=True)
        failed("generate-to","a.bin","linked/no.proof");assert not (root/"real"/"no.proof").exists()
        (root/"dangling.proof").symlink_to("absent.proof");failed("generate-to","a.bin","dangling.proof");assert (root/"dangling.proof").is_symlink() and not (root/"absent.proof").exists()
        (root/"existing-link.proof").symlink_to("existing.proof");failed("generate-to","a.bin","existing-link.proof");assert (root/"existing-link.proof").is_symlink() and existing.read_bytes()==b"DO NOT REPLACE"
        (root/"source-link.bin").symlink_to("a.bin");failed("generate-to","source-link.bin","no.proof");assert not (root/"no.proof").exists()
        # Concurrent launch from two independent threads, two different assets,
        # exact one winner and byte-level independent oracle.
        barrier=threading.Barrier(3)
        def racer(name):
            barrier.wait(timeout=3);return invoke("generate-to",name,"winner.proof")
        before=set(root.iterdir())
        with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
            futures=[pool.submit(racer,name) for name in names];barrier.wait(timeout=3);results=[f.result(timeout=10) for f in futures]
        assert sorted(s for s,_ in results)==[0,2],results
        winner=next(i for i,(status,_) in enumerate(results) if status==0);loser=1-winner
        assert results[loser][1]["reason"]=="destination_exists",results
        desired,proof=make(data[winner]);report=results[winner][1]
        assert report=={"schema":"wang-asset-merkle/1","ok":True,"length":len(data[winner]),"root":desired,"sidecar_bytes":len(proof),"published":True},report
        assert (root/"winner.proof").read_bytes()==proof and set(root.iterdir())==before|{root/"winner.proof"}
        assert invoke("verify",names[winner],"winner.proof",str(len(data[winner])),desired)[0]==0
        failed("generate-to",names[loser],"winner.proof",reason="destination_exists");assert (root/"winner.proof").read_bytes()==proof
        manifest=root/"assets.manifest";manifest.write_text(f"STATIC-MANIFEST/2\nversion=1\nasset=/winner|{names[winner]}|-|stream|200000|application/octet-stream|{len(data[winner])}|winner.proof|{desired}|-|-|-\n")
        p=Process(gateway,root,"--manifest",manifest.name,"--observe","--drain-file","stop.marker","--drain-ms","1000")
        try:
            p.state("ready");assert request(p.port,target="/winner")[2]==data[winner]
            assert request(p.port,target="/winner",headers=[("Range","bytes=65534-65538")])[2]==data[winner][65534:65539]
            (root/"stop.marker").write_text("operator");p.wait(lambda x:x=="drain complete forced=0");assert p.p.wait(timeout=2)==0
        finally:p.close()
        assert all((root/name).read_bytes()==raw for name,raw in zip(names,data))
    print("Merkle generate-to native atomic exact one concurrent winner, no replace/alias/symlink/path or leftovers, independently verified winner specific proof served by gateway PASS")
if __name__=="__main__":main()
