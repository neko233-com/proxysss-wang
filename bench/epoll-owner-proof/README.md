# Isolated Linux epoll readiness prototype (not shipped)

This is a native C proof independent of Wang compiler lowering. It uses the
actual POSIX logical TCP registry from Wang public main
`38a40195b2ddb277d152f3b6b04ed106d54f023d` as a hash-checked input and a
small patch (owner backreference, mode/namespace guard, logical close hook).
The header is a draft, not currently part of Wang's runtime or a gateway mode.

Reproduce in an owned temporary directory with existing Zig and the cached
Linux x64 Kiri image. No downloads, external traffic, private keys or file
fixtures are required. Do not run alongside user CI.

```sh
set -eu
D=$(mktemp -d /tmp/epoll-owner-proof.XXXXXX)
trap 'rm -f "$D/Proof.c" "$D/registry.inc" "$D/posix_ready_owner.inc" "$D/proof"; rmdir "$D"' EXIT
WANG_ROOT=/path/to/wang
git -C "$WANG_ROOT" show 38a40195b2ddb277d152f3b6b04ed106d54f023d:crates/wang-aot/src/posix_net_registry.inc > "$D/registry.inc"
echo 'ebd32ec8559e8006e7e432b0fed5ce33f3db6a8c569bf9e84415017920fda880  '"$D/registry.inc" | shasum -a 256 -c
patch -d "$D" -p0 < bench/epoll-owner-proof/registry.patch
cp bench/epoll-owner-proof/Proof.c bench/epoll-owner-proof/posix_ready_owner.inc "$D/"
(cd "$D"; zig cc -target x86_64-linux-musl -static -O2 -UNDEBUG -pthread -Wall -Wextra -Werror -Wno-unused-function Proof.c -o proof)
docker --context kiri run --rm --pull never --platform linux/amd64 --network none --cpus=1 --memory=128m --pids-limit=64 --mount type=bind,source="$D/proof",target=/proof,readonly ubuntu:24.04 timeout 10s /proof
```

Exact actual 2026-12-29 Kiri Linux x64 result (0.21s container):

```text
epoll checked TCP owner PASS close-wake64/64 owner-close64/64 exact reused-fd=64 fd=8->8
```

- Exact source SHA256: Proof.c
  `f6719707b90961d20a76b13f9caa933bf83cdab4b2148cdf1cca3f625edae9e2`;
  patched registry `6b6d5507991bccb82688cf0849913718f949d41ff33e2b5da19cb1738af666b5`;
  draft adapter `07975487b699939c9e132b625e8c15507ee8965bc8c5f909d687eb01e7f96610`.
- ELF hash `5d0bb29ade1c4d242c597e9f5cd92af719ccb2da49b5e6f8466f42740642e18d`
  (original filename proof.c, toolchain path/debug metadata may differ on rebuild).
- Idle bounded timeout and unchanged zero-result bytes, simultaneous exact
  read identities, write modify/remove, listener and real pending connection
  (fixture directly changes checked kind after SO_ERROR; not Wang connect
  finish), independent owner duplicate/UDP/blocking-mode rejection, true
  half-close and reverse data, owner cap16, compact records/stale handles.
- First gate passed close-wake64/64 and owner-close64/64 but naturally
  reused zero descriptor numbers. The final fixture deliberately uses its
  own unused descriptor100, verifies it is unused before dup3, then recycles
  that exact descriptor after logical close in all 64 iterations. All
  returned logical IDs differ across reuse; old INVALID is consumed before
  fresh registration. Both runs kept FD baseline8->8. No other process's
  descriptors involved; all resources belong to disposable test.
- This is not the actual Wang API, Mac/Windows backend, scheduler, gateway
  throughput, or production signoff. Wang native frontend and real socket
  gateway acceptance are separate future stages.
