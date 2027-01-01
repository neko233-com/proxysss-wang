#!/usr/bin/env python3
"""Tiny offline candidate validation, no sockets or operator writes."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile

BOUND="127.0.0.1:7000"
RAW=b"GATEWAY/1\nversion=8\nroute=localhost|/a|127.0.0.1:7010,127.0.0.1:7011|0|0\nroute=localhost|/b|127.0.0.1:7012|2|3\n"
def main():
    exe=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-subscription-offline-") as td:
        root=Path(td).resolve();candidate=root/"candidate.routes"
        def snapshot():
            result={}
            for p in root.iterdir():
                if p.is_symlink():result[p.name]=("symlink",str(p.readlink()))
                elif p.is_file():result[p.name]=("file",hashlib.sha256(p.read_bytes()).hexdigest())
                else:raise AssertionError("unexpected-inventory")
            return result
        def call(bound=BOUND,pool="2",current="7",name="candidate.routes",reason=None):
            before=snapshot()
            p=subprocess.run([str(exe),bound,pool,current,name],cwd=root,capture_output=True,text=True,timeout=5)
            assert not p.stderr and str(root) not in p.stdout and BOUND not in p.stdout and "localhost" not in p.stdout,"output-boundary"
            assert snapshot()==before,"read-only-inventory"
            r=json.loads(p.stdout);assert r["schema"]=="proxy-subscription-check/1","schema"
            if reason:
                assert p.returncode==2 and r=={"schema":"proxy-subscription-check/1","ok":False,"reason":reason},"refusal-"+reason
            else:assert p.returncode==0 and r["ok"] is True,"success"
            return r
        candidate.write_bytes(RAW)
        expected={"schema":"proxy-subscription-check/1","ok":True,"current_version_supplied":7,"candidate_version":8,"descriptor_sha256":hashlib.sha256(RAW).hexdigest(),"routes":2,"origins":3,"pool_slots":6}
        assert call()==expected,"exact-candidate"
        assert call(pool="0",current="0")==dict(expected,current_version_supplied=0,pool_slots=0),"zero-pool"
        call(current="8",reason="descriptor_rejected");call(pool="16",reason="descriptor_rejected")
        for raw in (
            b"GATEWAY/1\nversion=8\nroute=localhost|/|127.0.0.1:7000|0|0\n",
            b"GATEWAY/1\nversion=8\nroute=localhost|/|127.0.0.1:7010|0|0\nroute=LOCALHOST|/|127.0.0.1:7011|0|0\n",
            b"GATEWAY/1\nversion=8\nroute=localhost|/../x|127.0.0.1:7010|0|0\n",
            b"GATEWAY/1\nversion=8\nroute=localhost|/|127.0.0.1:7010|1|0\n",
            RAW.replace(b"\n",b"\r\n"),RAW[:-1]):
            candidate.write_bytes(raw);call(reason="descriptor_rejected")
        candidate.write_bytes(b"x"*8193);call(reason="descriptor_read_failed")
        candidate.write_bytes(b"");call(reason="descriptor_read_failed")
        candidate.write_bytes(RAW)
        (root/"linked.routes").symlink_to("candidate.routes");call(name="linked.routes",reason="descriptor_read_failed")
        call(name="absent.routes",reason="descriptor_read_failed")
        call(name="../candidate.routes",reason="invalid_arguments")
        call(pool="33",reason="invalid_arguments");call(pool="02",reason="invalid_arguments");call(current="9223372036854775808",reason="invalid_arguments")
        call(bound="127.0.0.1:0",name="absent.routes",reason="context_rejected")
        call(bound="127.0.0.1:07000",reason="context_rejected")
        assert call()==expected,"final-candidate-unchanged"
    print("offline subscription candidate tiny smoke ok: exact digest, counts, policy and read-only refusals")

if __name__=="__main__":main()
