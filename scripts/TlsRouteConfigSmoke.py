#!/usr/bin/env python3
"""Secure route trust metadata policy only; no TLS operation or network."""
from pathlib import Path
import os, socket, sys, tempfile
from ConfigCheckSmoke import run


def main():
    wang, source = (Path(s).resolve() for s in sys.argv[1:])
    command=[wang,"run",source,"--"]
    with tempfile.TemporaryDirectory(prefix="proxy-secure-route-config-") as tmp, socket.socket() as occupied, socket.socket() as origin:
        root=Path(tmp);env=os.environ.copy();env["WANG_SANDBOX"]=str(root)
        occupied.bind(("127.0.0.1",0));occupied.listen(1);origin.bind(("127.0.0.1",0));origin.listen(8);origin.setblocking(False)
        bind=f"127.0.0.1:{occupied.getsockname()[1]}";target=f"127.0.0.1:{origin.getsockname()[1]}"
        for name in ("SECRET-FIXTURE-a.der","SECRET-FIXTURE-b.der","cert.der","key.der"):
            (root/name).write_bytes(b"not a real certificate")
        (root/"key.der").chmod(0o600);(root/"linked.der").symlink_to("SECRET-FIXTURE-b.der");(root/"big.der").write_bytes(b"x"*16385)
        base=["--listen",bind,"--upstream",target,"--host","localhost","--path","/alpha","--tls-name","alpha.test","--tls-ca","SECRET-FIXTURE-a.der","--slots","4"]
        def route(path="/beta",endpoint=target,server="beta.test",ca="SECRET-FIXTURE-b.der",suffix=""):
            return f"localhost|{path}|{endpoint}|{server}|{ca}"+suffix
        good=run(command,base+["--tls-route",route(suffix="|1|2")],root,env=env)
        assert good["routes"]==2 and good["origins"]==2 and good["tls_upstream_trusts"]==2 and good["tls_scope"]=="fixed_route_isolated_trust_metadata_only" and good["tls_material_verified"] is False and good["traffic_policy"]
        dual=run(command,base+["--tls-route",route(),"--tls-cert","cert.der","--tls-key","key.der"],root,env=env)
        assert dual["tls_downstream"] and dual["tls_upstream_trusts"]==2
        maximum=run(command,base+["--tls-route",route(),"--tls-route",route("/gamma"),"--tls-route",route("/delta")],root,env=env)
        assert maximum["routes"]==4 and maximum["tls_upstream_trusts"]==4
        for flags in (
            ["--tls-route",route("/alpha")], ["--tls-route",route(endpoint=bind)],
            ["--tls-route",route(endpoint="1.2.3.4:443")], ["--tls-route",route(endpoint=target+"@1")],
            ["--tls-route",route(endpoint=target+",127.0.0.1:9")], ["--tls-route",route(server="wrong:name")],
            ["--tls-route",route(ca="missing.der")], ["--tls-route",route(ca="linked.der")],
            ["--tls-route",route(ca="big.der")], ["--tls-route",route(suffix="|1|0")],
            ["--tls-route",route(),"--origin-pool","1"], ["--tls-route",route(),"--route",f"localhost|/plain|{target}"],
            ["--tls-route",route(),"--health-probe-path","/health"], ["--tls-route",route(),"--reload-file","routes.manifest"],
            ["--tls-route",route(),"--mode","serial"], ["--tls-route",route(),"--tls-route",route("/gamma"),"--tls-route",route("/delta"),"--tls-route",route("/extra")],
            ["--tls-route",route(),"--tls-cert","cert.der","--tls-key","key.der","--slots","9"],
        ):run(command,base+flags,root,False,env)
        run(command,["--upstream",target,"--tls-route",route(),"--slots","4"],root,False,env)
        single=run(command,base,root,env=env);assert single["tls_scope"]=="single_fixed_route_metadata_only" and single["tls_upstream_trusts"]==1
        try:
            unexpected,_=origin.accept();unexpected.close();raise AssertionError("config preflight opened origin")
        except BlockingIOError:pass
        print("TLS route isolated metadata preflight single/dual/four cap + 18 invalid, occupied bind + zero origin accepts, no credential contents PASS")
if __name__=="__main__":main()
