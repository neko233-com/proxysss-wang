#!/usr/bin/env python3
"""Tiny independent offline WAMRK001 operator-mode test; no socket."""
import hashlib
import json
from pathlib import Path
import struct
import subprocess
import sys
import tempfile

CHUNK = 65536

def digest(text):
    return hashlib.sha256(bytes.fromhex(text)).hexdigest()

def make(raw):
    leaves = max(1, (len(raw) + CHUNK - 1) // CHUNK)
    padded = 1 << (leaves - 1).bit_length()
    nodes = [""] * (2 * padded)
    for i in range(padded):
        data = raw[i * CHUNK:(i + 1) * CHUNK]
        nodes[padded + i] = digest("00" + struct.pack(">QI", i, len(data)).hex() + data.hex())
    for i in range(padded - 1, 0, -1):
        nodes[i] = digest("01" + nodes[2 * i] + nodes[2 * i + 1])
    root = digest("02" + struct.pack(">QIQ", len(raw), CHUNK, leaves).hex() + nodes[1])
    header = b"WAMRK001" + struct.pack(">QIIQ", len(raw), CHUNK, 0, leaves) + bytes.fromhex(root)
    return root, header + b"".join(bytes.fromhex(n) for n in nodes[1:])

def main():
    tool = Path(sys.argv[1]).resolve()
    assert make(b"")[0] == "03cdbdc77dda36315700a9115a629c342c5c9c38f08a2be590b8dfd4275c7c27", "oracle-empty-golden"
    with tempfile.TemporaryDirectory(prefix="proxy-merkle-large-") as work:
        root = Path(work).resolve()
        def call(*args, reason=None):
            p = subprocess.run([str(tool), *args], cwd=root, capture_output=True, text=True, timeout=12)
            assert not p.stderr and str(root) not in p.stdout, "operator-stdio"
            result = json.loads(p.stdout)
            assert result["schema"] == "wang-asset-merkle/1", "operator-schema"
            if reason is not None:
                assert p.returncode == 2 and result == {"schema":"wang-asset-merkle/1","ok":False,"reason":reason}, "operator-refusal-"+reason
            else:
                assert p.returncode == 0 and result["ok"] is True, "operator-success-"+args[0]
            return result
        for size in (0, CHUNK, CHUNK+1, 2*CHUNK+7):
            data = bytes(i%251 for i in range(size))
            path = root / "asset.bin"
            path.write_bytes(data)
            expected_root, proof = make(data)
            dest = f"proof-{size}.bin"
            small = call("generate", path.name)
            assert small["root"] == expected_root and bytes.fromhex(small["sidecar_hex"]) == proof, "old-oracle-"+str(size)
            large = call("generate-large-to", path.name, dest)
            assert large == {"schema":"wang-asset-merkle/1","ok":True,"length":size,"root":expected_root,"sidecar_bytes":len(proof),"published":True}, "large-result-"+str(size)
            assert (root/dest).read_bytes() == proof, "large-proof-"+str(size)
            checked = call("verify-large", path.name, dest, str(size), expected_root)
            assert checked == {k:v for k,v in large.items() if k!="published"}, "large-verify-"+str(size)
            assert call("verify", path.name, dest, str(size), expected_root) == checked, "old-verify-"+str(size)
            call("generate-large-to", path.name, dest, reason="destination_exists")
            assert (root/dest).read_bytes() == proof and path.read_bytes() == data, "no-replace-"+str(size)
            call("verify-large", path.name, dest, str(size), "0"*64, reason="integrity_mismatch")
            (root/dest).write_bytes(proof[:-1]+bytes([proof[-1]^1]))
            call("verify-large", path.name, dest, str(size), expected_root, reason="integrity_mismatch")
        call("verify-large", "asset.bin", dest, "4294967297", expected_root, reason="invalid_arguments")
        call("verify", "asset.bin", dest, "67108865", expected_root, reason="invalid_arguments")
        for value in ("4294967296", "67108865"):
            call("verify-large", "asset.bin", dest, value, expected_root, reason="asset_size_rejected")
        call("generate-large-to", "asset.bin", "ASSET.BIN", reason="invalid_arguments")
        assert not (root/"ASSET.BIN").exists() or (root/"ASSET.BIN").read_bytes() == data, "source-no-replace"
    print("asset Merkle large operator tiny smoke ok: 4 exact sizes; no large physical data")

if __name__ == "__main__":
    main()
