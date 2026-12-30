#!/usr/bin/env python3
"""Bounded TCP config-only and no-follow explicit operator drain marker."""
from pathlib import Path
import json, select, socket, subprocess, sys, tempfile
from ChunkSmoke import stop

def main():
    binary=Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="proxy-tunnel-config-") as td, socket.socket() as occupied, socket.socket() as origin:
        root=Path(td);occupied.bind(("127.0.0.1",0));occupied.listen(1);origin.bind(("127.0.0.1",0));origin.listen(4);origin.setblocking(False)
        bind=f"127.0.0.1:{occupied.getsockname()[1]}";target=f"127.0.0.1:{origin.getsockname()[1]}";base=["--listen",bind,"--upstream",target]
        def check(args,ok=True):
            before=set(root.iterdir())
            p=subprocess.run([str(binary),"--check-config",*args],cwd=root,text=True,capture_output=True,timeout=3)
            assert p.returncode==(0 if ok else 2) and p.stderr=="" and len(p.stdout)<2048 and p.stdout.count("\n")==1,(p.returncode,p.stdout,p.stderr)
            r=json.loads(p.stdout);assert r["ok"]==ok and not r["bind_verified"] and not r["network_verified"] and set(root.iterdir())==before
            assert bind not in p.stdout and target not in p.stdout and str(root) not in p.stdout and "SECRET-FIXTURE.marker" not in p.stdout
            if not ok:assert r["code"]=="invalid_config" and r["reason"]
            return r
        flags=["--slots","4","--idle-ms","1200","--lifetime-ms","5000","--metrics-ms","1000","--drain-file","SECRET-FIXTURE.marker","--drain-ms","500"]
        good=check(base+flags)
        persistent=len(sys.argv)>2
        if persistent:
            assert good["readiness_backend"]==sys.argv[2] and not good["readiness_verified"],good
            edge=check(base+["--slots","127"])
            assert edge["connection_capacity"]==127 and edge["readiness_record_capacity"]==255 and edge["preallocated_window_payload_bytes"]==16646144,edge
        default=check(base);assert default["connection_capacity"]==32 and default["readiness_record_capacity"]==65 and default["preallocated_window_payload_bytes"]==4194304,default
        assert good["readiness_record_capacity"]==9 and good["preallocated_window_payload_bytes"]==524288,good
        assert good["mode"]=="tcp_tunnel" and good["connection_capacity"]==4 and good["window_bytes_per_direction"]==65536 and good["idle_ms"]==1200 and good["lifetime_ms"]==5000 and good["metrics_ms"]==1000 and good["drain_marker"] and good["drain_ms"]==500 and good["fixed_loopback_origin"] and good["half_close"] and not good["automatic_retry"]
        for bad in (["--listen","0.0.0.0:0","--upstream",target],["--upstream","127.0.0.1:0"],["--listen",bind,"--upstream",f"127.0.0.1:0{occupied.getsockname()[1]}"],base+["--upstream",target],base+["--slots","0"],base+["--slots","128" if persistent else "33"],base+["--idle-ms","99"],base+["--lifetime-ms","600001"],base+["--metrics-ms","999"],base+["--drain-file",""],base+["--drain-file","../bad"],base+["--drain-ms","500"],base+["--unknown","x"],base+["--slots"]):
            check(bad,False)
        regular=root/"stale.marker";regular.write_text("operator");dangling=root/"dangling.marker";dangling.symlink_to("absent-target");directory=root/"directory.marker";directory.mkdir()
        for path in (regular,dangling,directory):check(base+["--drain-file",path.name],False)
        try:origin.accept()[0].close();raise AssertionError("config-only connected to origin")
        except BlockingIOError:pass
        # Actual runtime returns a recoverable checked bind result and exit2;
        # structural preflight deliberately does not certify availability.
        actual=subprocess.run([str(binary),*base],cwd=root,text=True,capture_output=True,timeout=3)
        assert actual.returncode==2 and "ready " not in actual.stdout and "TCP listener bind failed: AddressInUse" in actual.stdout and actual.stderr==""
        for suffix in ("symlink","directory"):
            marker=root/f"runtime-{suffix}.marker";p=subprocess.Popen([str(binary),"--upstream",target,"--drain-file",marker.name,"--slots","1","--drain-ms","500"],cwd=root,text=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
            try:
                assert select.select([p.stdout],[],[],5)[0] and p.stdout.readline().startswith("ready 127.0.0.1:")
                if suffix=="symlink":marker.symlink_to("missing-file")
                else:marker.mkdir()
                assert p.wait(timeout=3)==0;log=p.stderr.read();assert "drain marker invalid; fail closed" in log and "drain complete forced=0" in log
                assert marker.is_symlink() if suffix=="symlink" else marker.is_dir()
            finally:
                stop(p);p.stdout.close();p.stderr.close()
        try:origin.accept()[0].close();raise AssertionError("idle runtime connected to origin")
        except BlockingIOError:pass
        print("TCP tunnel config-only occupied bind/no write/no origin+14 malformed/duplicate/stale-marker refusal; runtime dangling and invalid directory drain fail closed retained; actual occupied TCP listen recoverable AddressInUse exit2 PASS")
if __name__=="__main__":main()
