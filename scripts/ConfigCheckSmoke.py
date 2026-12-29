#!/usr/bin/env python3
"""Config-only dry run: occupied bind port, zero upstream accepts, no secrets."""
from pathlib import Path
import gzip, json, os, socket, subprocess, sys, tempfile

def run(command,args,root,ok=True,env=None):
    p=subprocess.run([*map(str,command),"--check-config",*args],cwd=root,env=env,capture_output=True,text=True,timeout=10)
    assert p.returncode==(0 if ok else 2),(p.returncode,p.stdout,p.stderr)
    rows=p.stdout.strip().splitlines();assert len(rows)==1,(p.stdout,p.stderr)
    report=json.loads(rows[0]);assert report["ok"]==ok and report["network_verified"] is False and report["bind_verified"] is False
    assert "SECRET-FIXTURE" not in p.stdout+p.stderr and str(root) not in p.stdout+p.stderr
    if not ok:assert report["code"]=="invalid_config" and report["reason"]
    return report
def main():
    native_only=len(sys.argv)==4 and sys.argv[1]=="--native-only"
    if native_only:plain,static=(Path(x).resolve() for x in sys.argv[2:])
    else:plain,static,wang,secure_source=(Path(x).resolve() for x in sys.argv[1:])
    with tempfile.TemporaryDirectory(prefix="proxy-config-check-") as directory, socket.socket() as occupied, socket.socket() as origin:
        root=Path(directory);occupied.bind(("127.0.0.1",0));occupied.listen(1);origin.bind(("127.0.0.1",0));origin.listen(8);origin.setblocking(False)
        bind=f"127.0.0.1:{occupied.getsockname()[1]}";target=f"127.0.0.1:{origin.getsockname()[1]}"
        base=["--listen",bind,"--upstream",target]
        report=run([plain],base+["--route",f"localhost|/game|{target}@3,127.0.0.1:9@1|1|2","--origin-pool","2","--observe","1","--failure-threshold","1","--health-probe-path","/health"],root)
        assert report["routes"]==2 and report["origins"]==3 and report["idle_pool_capacity"]==6 and report["weighted_routes"]==1 and report["active_health"] and report["passive_health"] and report["observe"]
        for flags in (["--listen","0.0.0.0:80"],["--route",f"localhost|/|{target}"],["--rate","1"],["--origin-pool","32","--route",f"localhost|/x|{target}"],["--upstream",bind],["--tls-name","localhost","--tls-ca","SECRET-FIXTURE-ca.der"]):
            run([plain],base+list(flags),root,False)
        descriptor=root/"routes.manifest";descriptor.write_text(f"GATEWAY/1\nversion=7\nroute=localhost|/|{target}|0|0\n")
        report=run([plain],base+["--reload-file",descriptor.name,"--health-probe-path","/health"],root)
        assert report["reload_descriptor"]=="valid" and report["reload_version"]==7 and report["reload_routes"]==1
        descriptor.write_text("malformed");run([plain],base+["--reload-file",descriptor.name],root,False)
        descriptor.unlink();assert run([plain],base+["--reload-file",descriptor.name],root)["reload_descriptor"]=="absent"
        (root/"stop.marker").write_text("operator");run([plain],base+["--drain-file","stop.marker"],root,False)
        if not native_only:
            # Explicit secure entrypoint source VM config-only; fake credential
            # bytes make metadata-only scope observable. No DER/key load/trust.
            ca=root/"SECRET-FIXTURE-ca.der";cert=root/"SECRET-FIXTURE-cert.der";key=root/"SECRET-FIXTURE-key.der"
            for f in (ca,cert,key):f.write_bytes(b"SECRET-FIXTURE-content")
            key.chmod(0o600)
            secure=[wang,"run",secure_source,"--"];env=os.environ.copy();env["WANG_SANDBOX"]=str(root)
            tls=base+["--tls-name","localhost","--tls-ca",ca.name,"--tls-cert",cert.name,"--tls-key",key.name,"--slots","8"]
            report=run(secure,tls,root,env=env)
            assert report["tls_upstream"] and report["tls_downstream"] and report["tls_scope"]=="single_fixed_route_metadata_only" and report["tls_material_verified"] is False
            run(secure,tls+["--route",f"localhost|/x|{target}"],root,False,env)
            run(secure,tls+["--tls-name","bad:name"],root,False,env)
            key.chmod(0o644);run(secure,tls,root,False,env);key.chmod(0o600)
        # Static checks capture bounded asset bytes and selected candidate only.
        asset=root/"SECRET-FIXTURE-asset.bin";asset.write_bytes(b"small")
        variant=root/"SECRET-FIXTURE-asset.gz";variant.write_bytes(gzip.compress(b"small",mtime=0))
        manifest=root/"assets.manifest";manifest.write_text(f"STATIC/1\nversion=2\nidentity={asset.name}\ngzip={variant.name}\n")
        report=run([static],[bind,asset.name,"--gzip",variant.name,"--snapshot","--observe","--reload-file",manifest.name,"--drain-file","stop.marker"],root)
        assert report["snapshot_verified"] and report["reload_snapshot_verified"] and report["reload_version"]==2 and report["gzip_variant"] and report["would_drain_immediately"]
        manifest.write_text("bad");run([static],[bind,asset.name,"--snapshot","--reload-file",manifest.name],root,False)
        run([static],[bind,asset.name,"--reload-file",manifest.name],root,False)
        (root/"big.bin").write_bytes(b"x"*1048577);run([static],[bind,"big.bin","--snapshot"],root,False)
        (root/"bad.gz").write_bytes(b"not-gzip");run([static],[bind,asset.name,"--gzip","bad.gz"],root,False)
        (root/"link.bin").symlink_to(asset);run([static],[bind,"link.bin"],root,False)
        # Neither preflight opened the occupied listener nor sent any upstream
        # TCP connection (including pretend TLS credential bytes).
        try:
            unexpected,_=origin.accept();unexpected.close();raise AssertionError("config preflight opened origin")
        except BlockingIOError:pass
        print("config preflight plain/routes/pool/health/reload, static capture/descriptor, occupied bind no network, no secret labels PASS" if native_only else "config preflight plain/routes/pool/health/reload, secure metadata-only VM, static capture/descriptor, occupied bind no network, no secret labels PASS")
if __name__=="__main__":main()
