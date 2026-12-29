"""Independent real fixed-loopback datagram gateway security/pressure gate."""
import argparse
import select
import socket
import subprocess
import tempfile
import time
from pathlib import Path
from ChunkSmoke import stop


def peer():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.bind(("127.0.0.1", 0))
    s.settimeout(2)
    return s


def empty(s, seconds=.08):
    assert not select.select([s], [], [], seconds)[0], "unexpected datagram"


def receive(s, expected, source=None):
    data, addr = s.recvfrom(65536)
    assert data == expected, (len(data), len(expected))
    if source is not None:
        assert addr == source, (addr, source)
    return addr


def launch(binary, origin, folder):
    child = subprocess.Popen([
        str(binary.resolve()), "--upstream", f"127.0.0.1:{origin[1]}",
        "--slots", "2", "--idle-ms", "1000", "--quarantine-ms", "1200",
        "--metrics-ms", "1000", "--stop-file", "stop.marker",
    ], cwd=folder, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    try:
        assert select.select([child.stdout], [], [], 5)[0]
        line = child.stdout.readline().strip()
        assert line.startswith("ready 127.0.0.1:"), line
        return child, ("127.0.0.1", int(line.rsplit(":", 1)[1]))
    except BaseException:
        stop(child)
        raise


def main():
    p = argparse.ArgumentParser()
    p.add_argument("binary", type=Path)
    args = p.parse_args()
    child = None
    with peer() as origin, peer() as a, peer() as b, peer() as c, peer() as wrong:
        with tempfile.TemporaryDirectory(prefix="proxy-udp-") as directory:
            try:
                child, gateway = launch(args.binary, origin.getsockname(), directory)
                data = bytes(range(256)) * 16
                assert a.sendto(data, gateway) == len(data)
                upstream_a = receive(origin, data)
                assert upstream_a != a.getsockname() and upstream_a != gateway
                origin.sendto(data, upstream_a)
                receive(a, data, gateway)
                b.sendto(b"", gateway)
                upstream_b = receive(origin, b"")
                assert upstream_b != upstream_a and upstream_b != gateway
                origin.sendto(b"", upstream_b)
                receive(b, b"", gateway)

                # Disjoint clients and datagrams (not a byte stream).
                a.sendto(b"first", gateway)
                assert receive(origin, b"first") == upstream_a
                b.sendto(b"second", gateway)
                assert receive(origin, b"second") == upstream_b
                origin.sendto(b"second", upstream_b)
                receive(b, b"second", gateway)
                origin.sendto(b"first", upstream_a)
                receive(a, b"first", gateway)

                # Capacity and configured origin cannot admit as client.
                c.sendto(b"third", gateway)
                empty(origin)
                origin.sendto(b"origin-as-client", gateway)
                empty(origin)

                # Truncation consumed, wrong upstream sender denied, packet
                # and byte credit enforced before forwarding. Failed checks
                # must not consume valid legitimate reply credit.
                a.sendto(b"x" * 4097, gateway)
                empty(origin)
                a.sendto(b"credit", gateway)
                assert receive(origin, b"credit") == upstream_a
                wrong.sendto(b"credit", upstream_a)
                empty(a)
                origin.sendto(b"x" * 4097, upstream_a)
                empty(a)
                origin.sendto(b"excess!", upstream_a)
                empty(a)
                origin.sendto(b"credit", upstream_a)
                receive(a, b"credit", gateway)
                origin.sendto(b"", upstream_a)
                empty(a)

                # Keep B's activity anchored with a correct whole exchange.
                b.sendto(b"renew", gateway)
                assert receive(origin, b"renew") == upstream_b
                origin.sendto(b"renew", upstream_b)
                receive(b, b"renew", gateway)
                time.sleep(1.12)
                origin.sendto(b"late", upstream_a)
                origin.sendto(b"late", upstream_b)
                empty(a); empty(b)
                # Both old source ports must remain occupied during finite
                # quarantine even though no client association is active.
                c.sendto(b"still-full", gateway)
                empty(origin)
                for address in (upstream_a, upstream_b):
                    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as check:
                        try:
                            check.bind(address)
                        except OSError:
                            pass
                        else:
                            raise AssertionError("retired port released too early")
                time.sleep(1.25)
                c.sendto(b"new", gateway)
                upstream_c = receive(origin, b"new")
                origin.sendto(b"new", upstream_c)
                receive(c, b"new", gateway)
                empty(a); empty(b)

                # Explicit marker closes all owned sockets, no file deletion.
                marker = Path(directory) / "stop.marker"
                marker.write_text("operator")
                assert child.wait(3) == 0
                log = child.stderr.read()
                assert "udp stopped" in log, log
                assert marker.read_text() == "operator"
                last = [line for line in log.splitlines() if line.startswith("udp_metrics ")][-1]
                fields = dict(part.split("=", 1) for part in last.split()[1:])
                assert int(fields["forwarded"]) == 7, last
                assert int(fields["replied"]) == 7, last
                assert int(fields["oversized"]) == 2, last
                assert int(fields["denied"]) >= 4, last
                assert int(fields["capacity_drops"]) >= 2, last
                assert int(fields["bind_drops"]) == 0, last
                assert int(fields["send_drops"]) == 0, last
                for address in (gateway, upstream_c):
                    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as check:
                        check.bind(address)
                print("UDP real gate: 4096/zero/split datagrams exact, disjoint sources, wrong peer, truncation, credit, capacity, expiry/quarantine, late-drop, owned marker clean stop; " + last)
            finally:
                stop(child)
        base = [str(args.binary.resolve()), "--upstream", f"127.0.0.1:{origin.getsockname()[1]}"]
        for options in (["--listen", "0.0.0.0:0"], ["--slots", "33"], ["--idle-ms", "0"], ["--stop-file", "../escape"]):
            bad = subprocess.run(base + options, capture_output=True, timeout=3)
            assert bad.returncode == 2, (options, bad.returncode)


if __name__ == "__main__":
    main()
