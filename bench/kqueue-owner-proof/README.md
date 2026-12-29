# Isolated Apple arm64 kqueue readiness prototype

Actual Mac native proof, **not yet integrated Wang support**. Same bounded
owner/slot/token/close state as public Wang Linux readiness
`65e6d65f778cdf8aa5486ff6b3dc23f7a8e5d3ea`, with platform queue operations
split into common lifecycle plus Linux epoll and Apple kqueue backend.
No shared compiler source changed in this prototype.

Reproduce on Mac arm64 using owned scratch and exact local Wang Git object:
```sh
set -eu
D=$(mktemp -d /tmp/kqueue-owner-proof.XXXXXX)
trap 'rm -f "$D/Proof.c" "$D/posix_net_registry.inc" "$D/posix_ready_owner.inc" "$D/proof"; rmdir "$D"' EXIT
WANG_ROOT=/path/to/wang
for f in posix_net_registry.inc posix_ready_owner.inc; do
  git -C "$WANG_ROOT" show "65e6d65f778cdf8aa5486ff6b3dc23f7a8e5d3ea:crates/wang-aot/src/$f" > "$D/$f"
  patch -d "$D" -p0 < "bench/kqueue-owner-proof/$f.patch"
done
cp bench/kqueue-owner-proof/Proof.c "$D/"
(cd "$D"; clang -O2 -UNDEBUG -pthread -Wall -Wextra -Werror -Wno-unused-function Proof.c -o proof; ./proof)
```

Actual 2026-12-29 Mac arm64 native output, 0.75s final compile/run:
```text
kqueue checked TCP owner PASS close-wake64/64 owner-close64/64 merged READ+WRITE, EINTR bounded, two INVALID, exact reused-fd=64 fd=4->4
```

- Source SHA256 Proof `eccd8ce3cf6f13845c393f53555db5b040ed8e53540ee4105eb0cff712971438`;
  patched registry `7f2f964d297ef662dfc500c84fa30ab90f435ff819027abf60025b7d8ac3a9f4`;
  common backend header `ba4936b56b36ef71e4e321b1d16d3547278c0dfd4629194e727857383034b74b`;
  native Mach-O `7be1604d42a66ffd828532bf75708942ca07f128b5a898e3a7912f0499b5e78b`
  (original filename proof.c; debug metadata/toolchain may vary).
- Same exact positive capacity/timeout/invalid/duplicate/UDP/blocking-mode
  checks, listener and real pending connection (fixture direct checked kind
  promotion, not Wang finish), WRITE modification/removal, actual true
  half-close/reverse and full HUP4, 64 socket-close wake and 64 owner-close
  wake; fixture's own verified-unused fd100 deliberately recycled with
  fresh logical ID all64; FD4→4, queue FD_CLOEXEC.
- New actual Mac-specific merged READ+WRITE filters one logical record,
  stale WRITE removal no spurious readiness, actual harmless SIGUSR1 into
  fixture-owned waiting thread with monotonic100ms timeout still bounded,
  two close invalidations consumed exactly then no repeats.
- First native fixture failed because nonblocking listener accept can race
  on Mac after blocking client connect; bounded actual listener readiness
  before accept repaired the fixture, not the platform owner lifecycle.
  Final proof used no timing skip or weakened assertions.
- kqueue uses EVFILT_USER wake and EV_RECEIPT bounded change batches; any
  failed/missing receipt may represent partial application, so owner fails
  closed. EVFILT_READ+WRITE level filters share token and compact output.
  A read-filter EV_EOF is not full HUP; rare terminal-state events use the
  same guarded exact descriptor in zero-timeout poll to preserve OS HUP4
  semantics without treating one FIN as full close. No hot all-FD scan,
  no descriptor duplicates or retained socket pin. No claim of performance,
  Wang native frontend, Mac gateway, Windows, or scheduler until separately
  integrated and tested.
