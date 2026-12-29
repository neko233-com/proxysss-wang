#!/usr/bin/env python3
"""UDP config-only, occupied bind, no datagram, and no-follow stop marker."""
from pathlib import Path
import json, select, socket, subprocess, sys, tempfile
from UdpSmoke import peer,empty,launch
from ChunkSmoke import stop

def main():
    binary=Path(sys.argv[1]).resolve()
    with peer() as occupied, peer() as origin, tempfile.TemporaryDirectory(prefix="proxy-udp-config-") as td:
        root=Path(td);bind=f"127.0.0.1:{occupied.getsockname()[1]}";target=f"127.0.0.1:{origin.getsockname()[1]}";base=["--listen",bind,"--upstream",target]
        def check(args,ok=True):
            p=subprocess.run([str(binary),"--check-config",*args],cwd=root,capture_output=True,text=True,timeout=3);assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr)
            r=json.loads(p.stdout);assert r["ok"]==ok and not r["network_verified"] and not r["bind_verified"] and bind not in p.stdout+p.stderr and target not in p.stdout+p.stderr and str(root) not in p.stdout+p.stderr
            if not ok:assert r["code"]=="invalid_config" and r["reason"]
            return r
        r=check(base+["--slots","2","--idle-ms","1000","--quarantine-ms","1200","--metrics-ms","1000","--stop-file","SECURITY-FIXTURE.marker"])
        assert r["mode"]=="udp" and r["association_capacity"]==2 and r["maximum_datagram_bytes"]==4096 and r["maximum_credit_packets"]==64 and r["maximum_credit_bytes"]==65536 and r["idle_ms"]==1000 and r["quarantine_ms"]==1200 and r["metrics_ms"]==1000 and r["stop_marker"] and r["fixed_loopback_origin"] and r["exact_source_identity"] and not r["automatic_retry"] and not r["send_queue"]
        for bad in (["--listen","0.0.0.0:0","--upstream",target],["--upstream","127.0.0.1:0"],["--listen",bind,"--upstream",f"127.0.0.1:0{occupied.getsockname()[1]}"],base+["--upstream",target],base+["--slots","0"],base+["--slots","33"],base+["--idle-ms","99"],base+["--quarantine-ms","60001"],base+["--metrics-ms","999"],base+["--stop-file",""],base+["--stop-file","../bad"],base+["--unknown","x"],base+["--slots"]):check(bad,False)
        for marker in ("stale.marker","dangling.marker"):
            path=root/marker
            if marker.startswith("stale"):path.write_text("operator")
            else:path.symlink_to("missing-target")
            check(base+["--stop-file",marker],False)
        empty(origin);empty(occupied)
        # Occupied port structurally validates; checked startup emits a fixed typed error and exit2.
        actual=subprocess.run([str(binary),*base],cwd=root,capture_output=True,text=True,timeout=3);assert actual.returncode==2 and actual.stdout.strip()=="proxysss-wang-udp: UDP listener bind failed: AddressInUse" and actual.stderr==""
        print("UDP check-config valid occupied bind/credit/cap/deadlines, invalid/duplicate/stale/dangling refusal, no datagrams; actual occupied bind refuses with recoverable AddressInUse and exit2 PASS")
        child,_=launch(binary,origin.getsockname(),td)
        try:
            (root/"stop.marker").symlink_to("missing-target");assert child.wait(timeout=3)==0;stderr=child.stderr.read();assert "stop marker invalid; fail closed" in stderr and "udp stopped" in stderr and (root/"stop.marker").is_symlink();empty(origin)
            print("UDP runtime dangling stop marker fail closed, retained no traffic PASS")
        finally:stop(child)
if __name__=="__main__":main()
