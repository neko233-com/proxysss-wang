#!/usr/bin/env python3
"""Owned synthetic Mac credential loader proof; no actual private key files."""
import argparse,getpass,pathlib,shutil,subprocess,tempfile
def main():
    a=argparse.ArgumentParser();a.add_argument("wang",type=pathlib.Path);args=a.parse_args()
    wang=str(args.wang.resolve());repo=pathlib.Path(__file__).resolve().parent.parent
    with tempfile.TemporaryDirectory(prefix="proxy-tls-files-") as td:
        root=pathlib.Path(td);raw=bytes([0,255,17,128])
        for name,data,mode in (("public.der",raw,0o644),("key.der",raw,0o600),("unsafe.der",raw,0o644),("acl.der",raw,0o600),("empty.der",b"",0o600),("large.der",b"x"*16385,0o600)):
            p=root/name;p.write_bytes(data);p.chmod(mode)
        subprocess.run(["chmod","+a",getpass.getuser()+" allow read",str(root/"acl.der")],check=True)
        assert (root/"acl.der").stat().st_mode&0o077==0
        (root/"link.der").symlink_to("key.der")
        source=root/"TlsFiles.test.wang";source.write_text((repo/"tests/fixtures/TlsFiles.test.wang.txt").read_text());shutil.copyfile(repo/"src/TlsFiles.wang",root/"TlsFiles.wang")
        for mode in ("VM","WBC"):
            command=[wang,"test",str(source),"--strict","-j","1"]
            if mode=="WBC":command.append("--wbc")
            subprocess.run(command,cwd=root,check=True,timeout=20)
        subprocess.run([wang,"build",str(source),"-o",str(root/"native")],cwd=root,check=True)
        subprocess.run([str(root/"native/TlsFiles_test")],cwd=root,check=True,timeout=10)
if __name__=="__main__":main()
