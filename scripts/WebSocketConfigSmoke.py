#!/usr/bin/env python3
"""Bounded WS/WSS config-only metadata, exact no-follow WS marker gate."""
import argparse
import json
from pathlib import Path
import select
import socket
import subprocess
import tempfile
from ChunkSmoke import stop

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument("ws",type=Path)
    parser.add_argument("--wang",type=Path)
    parser.add_argument("--wss-binary",type=Path)
    args=parser.parse_args()
    ws=[str(args.ws.resolve())]
    wss=None
    if args.wss_binary:wss=[str(args.wss_binary.resolve())]
    elif args.wang:wss=[str(args.wang.resolve()),"run",str((Path(__file__).resolve().parent.parent/"src/MainWss.wang")),"--"]
    with tempfile.TemporaryDirectory(prefix="proxy-ws-config-") as td,socket.socket() as occupied,socket.socket() as origin:
        root=Path(td)
        occupied.bind(("127.0.0.1",0));occupied.listen(1)
        origin.bind(("127.0.0.1",0));origin.listen(8);origin.setblocking(False)
        bind=f"127.0.0.1:{occupied.getsockname()[1]}"
        target=f"127.0.0.1:{origin.getsockname()[1]}"
        base=["--listen",bind,"--upstream",target]
        flags=["--host","private-host.invalid","--path","/private-route","--slots","4",
               "--allow-origin","https://first.invalid","--allow-origin","https://second.invalid",
               "--allow-no-origin","true","--idle-ms","1200","--lifetime-ms","5000","--metrics-ms","1000",
               "--drain-file","PRIVATE.marker","--drain-ms","500"]
        secret=("private-host.invalid","/private-route","first.invalid","second.invalid","PRIVATE.marker",bind,target,str(root),"fake-cert.der","fake-key.der","fake-ca.der","tls-name.invalid")
        def check(command, options, good=True):
            before={p.name for p in root.iterdir()}
            p=subprocess.run([*command,"--check-config",*options],cwd=root,text=True,capture_output=True,timeout=6)
            assert p.returncode==(0 if good else 2) and p.stderr=="" and p.stdout.count("\n")==1 and len(p.stdout)<2048,(p.returncode,p.stdout,p.stderr)
            r=json.loads(p.stdout)
            assert r["ok"]==good and not r["network_verified"] and not r["bind_verified"]
            assert before=={p.name for p in root.iterdir()} and all(word not in p.stdout for word in secret),p.stdout
            if not good:assert r["code"]=="invalid_config" and r["reason"]
            return r
        r=check(ws,base+flags)
        assert r["mode"]=="websocket" and r["connection_capacity"]==4 and r["window_bytes_per_direction"]==65536 and r["origin_allowlist_count"]==2 and r["allow_no_origin"] and r["idle_ms"]==1200 and r["lifetime_ms"]==5000 and r["metrics_ms"]==1000 and r["drain_marker"] and r["drain_ms"]==500 and not r["tls_ingress"] and not r["tls_origin"] and not r["tls_validated"] and not r["automatic_retry"]
        negatives=[
            base+["--upstream",target],base+["--host","a","--host","b"],base+["--slots","1","--slots","2"],base+["--allow-no-origin","true"],
            base+["--allow-origin","https://first.invalid","--allow-origin","HTTPS://FIRST.INVALID"],base+["--allow-origin","*"],
            base+["--slots","33"],base+["--idle-ms","99"],base+["--metrics-ms","999"],base+["--drain-file",""],
            base+["--drain-file","../bad"],base+["--drain-ms","500"],base+["--tls-cert","fake-cert.der"],
            base+["--path","/bad/"],base+["--path","/bad%2fpath"],base+["--upstream"],base+["--unknown","x"]]
        for bad in negatives:check(ws,bad,False)
        stale=root/"regular.marker";stale.write_text("operator")
        dangling=root/"dangling.marker";dangling.symlink_to("missing")
        directory=root/"directory.marker";directory.mkdir()
        for marker in (stale,dangling,directory):
            check(ws,base+["--drain-file",marker.name],False)
            p=subprocess.run([*ws,*base,"--drain-file",marker.name],cwd=root,text=True,capture_output=True,timeout=3)
            assert p.returncode==2 and "ready " not in p.stdout and "drain marker" in p.stdout,p.stdout
        # Runtime no-follow must detect a newly dangling symlink and invalid
        # directory, retain operator object, and stop without origin traffic.
        for kind in ("symlink","directory"):
            marker=root/f"runtime-{kind}.marker"
            child=subprocess.Popen([*ws,"--upstream",target,"--slots","1","--drain-file",marker.name,"--drain-ms","150"],cwd=root,text=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
            try:
                assert select.select([child.stdout],[],[],5)[0] and child.stdout.readline().startswith("ready 127.0.0.1:")
                if kind=="symlink":marker.symlink_to("missing-runtime")
                else:marker.mkdir()
                assert child.wait(timeout=3)==0
                log=child.stderr.read();assert "drain marker invalid; fail closed" in log and "drain complete forced=0" in log,log
                assert marker.is_symlink() if kind=="symlink" else marker.is_dir()
            finally:
                stop(child);child.stdout.close();child.stderr.close()
        if wss:
            cert=root/"fake-cert.der";key=root/"fake-key.der";ca=root/"fake-ca.der"
            cert.write_bytes(b"not ASN.1");key.write_bytes(b"not a private key");key.chmod(0o600);ca.write_bytes(b"not a CA")
            tls=["--tls-cert",cert.name,"--tls-key",key.name]
            r=check(wss,base+tls+flags)
            assert r["mode"]=="wss" and r["tls_ingress"] and not r["tls_origin"] and not r["tls_validated"] and r["origin_allowlist_count"]==2
            dual=["--tls-upstream-ca",ca.name,"--tls-upstream-name","tls-name.invalid"]
            r=check(wss,base+tls+dual+["--slots","8"]);assert r["tls_ingress"] and r["tls_origin"] and not r["tls_validated"]
            for bad in (base,base+tls+["--tls-cert",cert.name],base+tls+["--tls-upstream-ca",ca.name],base+tls+["--tls-upstream-name","tls-name.invalid"],base+tls+dual+["--slots","9"],base+tls+["--drain-file",dangling.name],base+tls+["--drain-file",directory.name],base+tls+["--drain-file",stale.name]):
                check(wss,bad,False)
            key.chmod(0o644);check(wss,base+tls,False);key.chmod(0o600)
            key.write_bytes(b"x"*16385);check(wss,base+tls,False);key.write_bytes(b"not a private key")
            link=root/"linked-key";link.symlink_to(key.name)
            check(wss,base+["--tls-cert",cert.name,"--tls-key",link.name],False)
            absent=root/"absent-ca";absent.symlink_to("missing-ca")
            check(wss,base+tls+["--tls-upstream-ca",absent.name,"--tls-upstream-name","tls-name.invalid"],False)
            print("WSS metadata-only config: fake non-DER accepted as metadata (TLS unverified), dual cap, scalar duplicate, missing/private/oversize/symlink/stale markers rejected; no payload/path output")
        try:origin.accept()[0].close();raise AssertionError("config/idle marker contacted origin")
        except BlockingIOError:pass
        print("WS native config-only: occupied bind/no write/no origin, 17 invalid option sets, startup stale/dangling/dir reject, runtime invalid no-follow marker drained and retained")
if __name__=="__main__":main()
