#!/usr/bin/env python3
"""Opt-in lazy raw tunnel configuration/half-close capacity witness; loopback only."""
import json
import queue
import select
import socket
import subprocess
import sys
import threading
import time
from pathlib import Path

WINDOW = 65536
UP = b"\0\xff\r\n\t"
DOWN = b"\xff\0\n\rZ"
forward_eof = threading.Event()
release_reverse = threading.Event()
origin_done = threading.Event()
origin_errors = []


def config(binary, args, expected_exit=0):
    result = subprocess.run(
        [str(binary), "--check-config", "--upstream", "127.0.0.1:9", *args],
        capture_output=True, timeout=3,
    )
    assert result.returncode == expected_exit and not result.stderr, result
    value = json.loads(result.stdout)
    assert value["ok"] == (expected_exit == 0)
    assert not value["network_verified"] and not value["bind_verified"]
    return value


def config_profile(binary, maximum):
    fixed = config(binary, ["--slots", str(maximum)])
    assert fixed["connection_capacity"] == maximum
    assert fixed["preallocated_window_payload_bytes"] == maximum * 2 * WINDOW
    assert "lazy_windows" not in fixed and "maximum_window_payload_bytes" not in fixed
    lazy = config(binary, ["--slots", str(maximum), "--lazy-windows", "1"])
    assert lazy["connection_capacity"] == maximum
    assert lazy["lazy_windows"] is True
    assert lazy["preallocated_window_payload_bytes"] == 0
    assert lazy["maximum_window_payload_bytes"] == maximum * 2 * WINDOW
    assert lazy["readiness_record_capacity"] == fixed["readiness_record_capacity"]
    config(binary, ["--slots", str(maximum + 1), "--lazy-windows", "1"], 2)
    config(binary, ["--lazy-windows", "2"], 2)


def origin_peer(listener):
    try:
        conn, _ = listener.accept()
        with conn:
            conn.settimeout(6)
            data = bytearray()
            while True:
                part = conn.recv(32)
                if not part:
                    break
                data.extend(part)
                assert len(data) <= len(UP)
            assert bytes(data) == UP
            forward_eof.set()
            assert release_reverse.wait(4), "reverse release timeout"
            conn.sendall(DOWN)
            conn.shutdown(socket.SHUT_WR)
    except Exception as exc:
        origin_errors.append(repr(exc))
    finally:
        origin_done.set()


def fields(line, kind):
    assert line.startswith(kind + " ")
    values = {}
    for item in line.strip().split()[1:]:
        key, value = item.split("=", 1)
        assert key not in values
        values[key] = value
    return values


def wait_pair(lines, active, timeout):
    until = time.monotonic() + timeout
    metrics = None
    while time.monotonic() < until:
        line = lines.get(timeout=max(0.01, until - time.monotonic()))
        if line.startswith("tunnel_metrics "):
            metrics = fields(line, "tunnel_metrics")
        elif line.startswith("tunnel_window_capacity "):
            capacity = fields(line, "tunnel_window_capacity")
            assert metrics is not None
            assert capacity["scope"] == "global" and capacity["slot_capacity"] == "1"
            assert int(capacity["active_slots"]) + int(capacity["idle_slots"]) == 1
            assert int(capacity["total_window_payload_bytes"]) == (
                int(capacity["active_window_payload_bytes"]) + int(capacity["idle_window_payload_bytes"])
            )
            assert int(capacity["maximum_window_payload_bytes"]) == 2 * WINDOW
            assert metrics["active"] == capacity["active_slots"] and metrics["capacity"] == "1"
            if int(capacity["active_slots"]) == active:
                return metrics, capacity
            metrics = None
    raise AssertionError("metric snapshot timeout")


def idle_check(capacity):
    assert capacity["active_slots"] == "0" and capacity["idle_slots"] == "1"
    assert capacity["active_window_payload_bytes"] == "0"
    assert capacity["idle_window_payload_bytes"] == "0"
    assert capacity["total_window_payload_bytes"] == "0"


def main():
    assert len(sys.argv) == 3 and sys.argv[2] in ("portable", "persistent")
    binary = Path(sys.argv[1]).resolve(strict=True)
    mode = sys.argv[2]
    maximum = 32 if mode == "portable" else 127
    config_profile(binary, maximum)
    listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    listener.bind(("127.0.0.1", 0))
    listener.listen(1)
    listener.settimeout(8)
    owner = threading.Thread(target=origin_peer, args=(listener,), daemon=True)
    owner.start()
    child = None
    reader = None
    lines = queue.Queue(maxsize=64)
    overflow = threading.Event()
    try:
        child = subprocess.Popen(
            [str(binary), "--listen", "127.0.0.1:0", "--upstream",
             f"127.0.0.1:{listener.getsockname()[1]}", "--slots", "1", "--lazy-windows", "1",
             "--idle-ms", "6000", "--lifetime-ms", "10000", "--metrics-ms", "1000"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        def drain_metrics():
            for line in child.stderr:
                try:
                    lines.put_nowait(line)
                except queue.Full:
                    overflow.set()
                    break
        reader = threading.Thread(target=drain_metrics, daemon=True)
        reader.start()
        assert select.select([child.stdout], [], [], 5)[0], "readiness timeout"
        ready = child.stdout.readline().strip()
        assert ready.startswith("ready 127.0.0.1:"), ready
        port = int(ready.rsplit(":", 1)[1])
        assert 1 <= port <= 65535
        metrics, startup = wait_pair(lines, 0, 2.5)
        idle_check(startup)
        assert metrics["accepted"] == "0"
        with socket.create_connection(("127.0.0.1", port), timeout=4) as client:
            client.sendall(UP)
            client.shutdown(socket.SHUT_WR)
            assert forward_eof.wait(2), "forward data/half-close not propagated"
            metrics, capacity = wait_pair(lines, 1, 2)
            active_bytes = int(capacity["active_window_payload_bytes"])
            # A spurious first reverse readable attempt can reserve the
            # other window even without data; allocation is by attempt.
            assert active_bytes in (WINDOW, 2 * WINDOW), capacity
            assert capacity["idle_window_payload_bytes"] == "0"
            assert metrics["sent_up"] == str(len(UP)) and metrics["sent_down"] == "0"
            assert metrics["peer_eof"] == "1"
            release_reverse.set()
            result = bytearray()
            while True:
                part = client.recv(32)
                if not part:
                    break
                result.extend(part)
                assert len(result) <= len(DOWN)
            assert bytes(result) == DOWN
        metrics, retired = wait_pair(lines, 0, 3)
        idle_check(retired)
        exact = {"accepted":"1","connected":"1","failures":"0","timeouts":"0",
                 "peer_eof":"2","sent_up":str(len(UP)),"sent_down":str(len(DOWN)),
                 "active":"0","peak":"1","capacity":"1"}
        assert all(metrics[k] == value for k, value in exact.items()), metrics
        assert origin_done.wait(2) and not origin_errors, origin_errors
        assert not overflow.is_set()
        print(f"{mode} lazy raw windows: startup=0 active={active_bytes} retired=0; exact FIN both directions; cap={maximum} config only")
    finally:
        release_reverse.set()
        if child is not None:
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait(timeout=3)
            if reader is not None:
                reader.join(3)
                assert not reader.is_alive()
            child.stdout.close()
            child.stderr.close()
        listener.close()
        owner.join(2)
        assert not owner.is_alive()


if __name__ == "__main__":
    main()
