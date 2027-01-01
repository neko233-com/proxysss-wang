#!/usr/bin/env python3
"""Tiny independent TLS1.3 peer. OpenSSL is fixture generation only, never runtime."""
import argparse
import pathlib
import socket
import ssl
import subprocess
import tempfile
import threading
import time

NEW = b"GATEWAY/1\nversion=2\nroute=localhost|/|127.0.0.1:7011|0|0\n"
OLD = b"GATEWAY/1\nversion=1\nroute=localhost|/|127.0.0.1:7010|0|0\n"
BAD = b"GATEWAY/1\nversion=2\nroute=localhost|/|127.0.0.1:7000|0|0\n"

def certificate(root):
    def openssl(*args):
        subprocess.run(["openssl", *args], cwd=root, check=True, capture_output=True, timeout=10)
    for name in ("ca", "other"):
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                "-subj", "/CN=fixture-ca", "-addext", "basicConstraints=critical,CA:TRUE",
                "-keyout", name+".key", "-out", name+".pem")
        openssl("x509", "-in", name+".pem", "-outform", "DER", "-out", name+".der")
    (root/"leaf.ext").write_text("basicConstraints=critical,CA:FALSE\nsubjectAltName=DNS:localhost\nextendedKeyUsage=serverAuth\n")
    openssl("req", "-new", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=localhost",
            "-keyout", "leaf.key", "-out", "leaf.csr")
    openssl("x509", "-req", "-in", "leaf.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
            "-CAcreateserial", "-days", "1", "-extfile", "leaf.ext", "-out", "leaf.pem")
    context=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.minimum_version=context.maximum_version=ssl.TLSVersion.TLSv1_3
    context.set_alpn_protocols(["http/1.1"])
    context.load_cert_chain(root/"leaf.pem",root/"leaf.key")
    return context

def response(body,extra=b"",status=b"200 OK",length=None):
    n=len(body) if length is None else length
    return b"HTTP/1.1 "+status+b"\r\nContent-Length: "+str(n).encode()+b"\r\n"+extra+b"Connection: close\r\n\r\n"+body

def case(binary,root,context,mode,expected):
    accepted=[];requests=[];errors=[]
    with socket.socket() as listener:
        listener.bind(("127.0.0.1",0));listener.listen(2);listener.settimeout(3)
        port=listener.getsockname()[1]
        def serve():
            try:
                client,_=listener.accept();accepted.append(1);client.settimeout(1)
                with client:
                    if mode=="stall":
                        time.sleep(0.35);return
                    try:
                        secure=context.wrap_socket(client,server_side=True)
                    except ssl.SSLError:
                        if mode not in ("wrong_ca","wrong_name"):raise
                        return
                    with secure:
                        assert mode not in ("wrong_ca","wrong_name")
                        assert secure.selected_alpn_protocol()=="http/1.1"
                        data=b""
                        while not data.endswith(b"\r\n\r\n"):
                            part=secure.recv(256);assert part;data+=part;assert len(data)<=1024
                        requests.append(data)
                        assert data==("GET /routes?key=fixture HTTP/1.1\r\nHost: localhost:"+str(port)+"\r\nAccept-Encoding: identity\r\nConnection: close\r\n\r\n").encode()
                        payload={
                            "good":response(NEW),
                            "redirect":response(b"",b"Location: https://localhost:"+str(port).encode()+b"/again\r\n",b"302 Found"),
                            "oversize":response(b"",length=8193),
                            "encoding":response(NEW,b"Content-Encoding: gzip\r\n"),
                            "duplicate_length":response(NEW,b"Content-Length: "+str(len(NEW)).encode()+b"\r\n"),
                            "malformed":response(BAD),
                            "stale":response(OLD),
                            "truncated":response(NEW[:-3],length=len(NEW)),
                        }[mode]
                        secure.sendall(payload[:17]);time.sleep(0.01);secure.sendall(payload[17:])
                        # For the truncated case close TCP without completing the frame.
                        if mode=="truncated":secure.shutdown(socket.SHUT_WR)
            except (Exception,) as error:
                errors.append(type(error).__name__)
        thread=threading.Thread(target=serve,daemon=True);thread.start()
        trust=root/("other.der" if mode=="wrong_ca" else "ca.der")
        name="wrong.example.test" if mode=="wrong_name" else "localhost"
        process=subprocess.run([str(binary),"127.0.0.1:"+str(port),str(trust),name,expected,mode],
                               cwd=root,capture_output=True,timeout=5)
        thread.join(4);assert not thread.is_alive()
        assert process.returncode==0 and process.stdout==expected.encode()+b"\n" and not process.stderr,(mode,process.returncode)
        assert accepted==[1] and not errors,(mode,errors)
        assert len(requests)==(0 if mode in ("wrong_ca","wrong_name","stall") else 1)
        listener.settimeout(0.08)
        try:
            extra,_=listener.accept();extra.close();raise AssertionError("unexpected replay or redirect")
        except TimeoutError:
            pass
    print("PASS",mode)

def main():
    parser=argparse.ArgumentParser();parser.add_argument("binary",type=pathlib.Path);args=parser.parse_args()
    binary=args.binary.resolve(strict=True)
    with tempfile.TemporaryDirectory(prefix="proxy-subscription-") as directory:
        root=pathlib.Path(directory);context=certificate(root)
        for mode,expected in (
            ("good","ok"),("redirect","response_rejected"),("oversize","response_rejected"),
            ("encoding","response_rejected"),("duplicate_length","response_rejected"),
            ("malformed","candidate_rejected"),("stale","candidate_rejected"),
            ("truncated","response_rejected"),("wrong_ca","handshake_failed"),
            ("wrong_name","handshake_failed"),("stall","handshake_failed")):
            case(binary,root,context,mode,expected)

if __name__=="__main__":
    main()
