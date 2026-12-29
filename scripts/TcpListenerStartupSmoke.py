#!/usr/bin/env python3
"""Independent bounded occupied listener and fresh bind gate; no origin traffic."""
import argparse, os, select, socket, subprocess, tempfile, time
from pathlib import Path
from ChunkSmoke import stop

MODES = ("plain", "static", "tunnel", "ready", "ws", "tls-serial", "tls-event", "wss", "h2", "h2tls")
SECURE = ("tls-serial", "tls-event", "wss", "h2tls")

def options(mode, listen, origin):
    base=["--listen", listen, "--upstream", origin]
    if mode=="static":return [listen,"asset.bin"]
    if mode=="h2":return [listen,origin,"--drain-file","listener-stop.marker","--drain-ms","100"]
    if mode=="h2tls":return [listen,origin,"server.der","server-key.der","ca.der","localhost","--drain-file","listener-stop.marker","--drain-ms","100"]
    if mode=="tls-serial":return base+["--tls-name","localhost","--tls-ca","ca.der"]
    if mode=="tls-event":return base+["--tls-name","localhost","--tls-ca","ca.der","--tls-cert","server.der","--tls-key","server-key.der","--slots","4"]
    if mode=="wss":return base+["--tls-cert","server.der","--tls-key","server-key.der","--tls-upstream-ca","ca.der","--tls-upstream-name","localhost","--slots","4"]
    return base

def no_origin(origin):
    try:peer,_=origin.accept();peer.close();raise AssertionError("unexpected origin contact")
    except BlockingIOError:pass

def endpoint(sock):return f"127.0.0.1:{sock.getsockname()[1]}"

def ready(child, listen):
    deadline=time.monotonic()+5
    while time.monotonic()<deadline:
        if select.select([child.stdout],[],[],max(0,deadline-time.monotonic()))[0]:
            line=child.stdout.readline().strip()
            if line==f"ready {listen}":return
            if not line and child.poll() is not None:break
    raise AssertionError(("fresh startup missing ready",child.poll()))

def gate(mode, binary, root):
    with socket.socket() as held, socket.socket() as origin:
        held.bind(("127.0.0.1",0));held.listen(2);held.settimeout(2)
        origin.bind(("127.0.0.1",0));origin.listen(4);origin.setblocking(False)
        listen=endpoint(held);target=endpoint(origin);command=[str(binary),*options(mode,listen,target)]
        before=set(root.iterdir());result=subprocess.run(command,cwd=root,text=True,capture_output=True,timeout=5)
        text=result.stdout+result.stderr
        assert result.returncode==2 and "TCP listener bind failed: AddressInUse" in text,(mode,result.returncode,text)
        assert len(text)<512 and "ready " not in text and "E_TRAP" not in text and all(v not in text for v in (listen,target,str(root),"server-key.der","ca.der")),(mode,text)
        assert set(root.iterdir())==before;no_origin(origin)
        # Original occupied listener still belongs to the fixture and accepts
        # independently. The client closes write first, so server port is not
        # held in TIME_WAIT by the fixture when testing fresh admission.
        with socket.create_connection(held.getsockname(),timeout=2) as client:
            peer,_=held.accept()
            with peer:
                client.shutdown(socket.SHUT_WR);assert peer.recv(1)==b""
                peer.sendall(b"held");received=bytearray()
                while len(received)<4:
                    piece=client.recv(4-len(received));assert piece;received.extend(piece)
                assert received==b"held"
        held.close()
        child=subprocess.Popen(command,cwd=root,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        try:
            ready(child,listen);no_origin(origin)
            if mode in ("h2","h2tls"):
                marker=root/"listener-stop.marker";marker.write_text("fixture")
                tail,diagnostic=child.communicate(timeout=5)
                assert child.returncode==0 and "drain complete forced=0 aborted=0" in diagnostic,(mode,child.returncode,diagnostic)
                assert marker.read_text()=="fixture";marker.unlink()
        finally:
            if child.poll() is None:stop(child)
            child.stdout.close();child.stderr.close()
        assert set(root.iterdir())==before;no_origin(origin)
        print(f"listener {mode}: occupied exit2, no trap/ready/origin/labels, original listener intact, same endpoint fresh ready PASS",flush=True)

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument("--mode",nargs=2,action="append",required=True,metavar=("MODE","BINARY"))
    parser.add_argument("--cert-generator",type=Path,help="fixture-only guest generator; never use operator keys")
    args=parser.parse_args();modes=[m for m,_ in args.mode]
    assert len(modes)==len(set(modes)) and all(m in MODES for m in modes)
    with tempfile.TemporaryDirectory(prefix="proxy-listen-startup-") as path:
        root=Path(path);(root/"asset.bin").write_bytes(b"fixture")
        if any(m in SECURE for m in modes):
            assert args.cert_generator is not None,"synthetic guest certificate generator required"
            # The existing generator creates a fresh directory (not an
            # already-existing mkdtemp root). Rename its own six synthetic
            # files within this guest-only root, preserving private modes.
            certs=root/"certs"
            subprocess.run([str(args.cert_generator.resolve()),"--certgen",str(certs)],check=True,timeout=5)
            expected={"ca.der","untrusted.der","server.der","server-key.der","server.pem","server.key"}
            assert {f.name for f in certs.iterdir()}==expected
            for name in expected:(certs/name).rename(root/name)
            certs.rmdir();assert (root/"server-key.der").stat().st_mode&0o077==0
        for mode, binary in args.mode:gate(mode,Path(binary).resolve(),root)
        print(f"checked TCP listener startup {len(modes)}/{len(modes)} actual PASS")

if __name__=="__main__":main()
