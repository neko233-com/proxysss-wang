# Persistent readiness integrity and bounded scale

Target Wang 1.0.11, explicit CWANG=0; no fallback to a user C compiler.
The optional native persistent readiness TCP tunnel is distinct from the
portable default and from HTTP/UDP protocol engines.

Each compact returned record must belong to the exact owner wait and
currently registered logical socket at its slot. Validate the returned
prefix length, 16-byte record shape, unique slot, positive full little-endian
logical handle, legal mask and its READ/WRITE interest bits before any stream
step. Terminal HUP/ERROR/INVALID bits are separate; terminal listener failure
closes the owner before dispatch. A bad batch cannot become a step on a
different logical socket; the native owner remains responsible for kernel
registration generation/lifetime and raw-descriptor reuse. No readiness
record or hash table allocation in this helper.

One owner supports at most 256 registrations. For this fixed duplex tunnel,
one listener plus two records per connection gives 127 optional persistent
slots (255 records), default32 unchanged; portable remains 1..32. Each
connection has two 65,536-byte preallocated payload windows; max persistent
window payload 16,646,144 bytes, default4,194,304 bytes. Config-only validates
and reports the exact arithmetic without binding, connecting, writing or
materializing windows. This is payload bytes, not total process RSS,
kernel buffers or observed concurrency throughput.

## Long-term high concurrency design (not implemented)

127 is a current single-owner profile, not the target architecture ceiling.
For thousands of long-lived game connections, do not increase a flat
preallocated slot array blindly. A production design needs:

- Bounded independently owned reactor shards, exact typed socket ownership
  transfer at admission, and bounded wake queues with cancellation/generation
  checks. A single logical socket cannot be registered to two owners.
- Explicit memory budget independent of connection count: lazy pooled small
  windows that grow only on admitted pressure, bounded aggregate queued bytes,
  backpressure stopping only the blocked direction, and per-owner timer wheel
  or deadline heap rather than per-idle-connection scans.
- Coroutine-aware I/O scheduling where the runtime admits exact typed
  nonblocking wait/transfer and root-local lifetimes. Never create an OS thread
  for each connection or call a blocking wait from a supposedly asynchronous
  task. One reactor may multiplex many connections; more cores are an
  independent scheduling/admission decision.
- Virtual capacity arithmetic and small malformed/stale/foreign/cancellation
  controls before real pressure tests. Separately measure matched workloads,
  CPU, RSS, FD and kernel buffers using exact compiler/provider/host/inputs;
  no current 10k or throughput claim.

Current core TcpReady owner limit, transfer constraints and native platforms
remain explicit. This phase does not alter the native runtime or claim
cross-platform M:N scheduling. No public bind, arbitrary destination, replay,
external network or default protocol/provider switch.

## Official 1.0.11 scoped actual receipt (2026-12-30)

Compiler: official Apple ARM64 target, product wang-mig source
`4491d07a67493b749f6df4d2ac8d5968e13a9c49`, scoped target receipt
`7515e74d6a7ef41d7eb8e1fe5eaf632147aa6381407702826cabdab5a163d860`,
compiler SHA-256
`da1e03b7ec26f5a51114ba8cb23aaad987791f16a361fcdc2c4cd2a0422f9f9b`.
This is not a statement that all official Wang targets qualified.

- Baseline unmodified proxy main: strict HTTP and readiness entrypoints,
  ownership diagnostics 0; pure VM 67/67. Affected final portable/readiness
  entrypoints and record test strict ownership diagnostics 0 (74/77/10
  functions respectively).
- Affected new record tests 3/3 independently in each source VM, WBC and
  native mode, no unsupported or skipped cases. Both final native builds
  CWANG=0, empty tool PATH, plugins off; real ARM64 Mach-O executables.
- Both actual configuration models: occupied bind structural only,
  no origin connection or writes, 14 malformed options and stale regular,
  dangling symlink and directory marker refusal. Explicit persistent
  127 gives 255 logical registrations / 16,646,144 payload bytes, 128
  refuses; portable 33 refuses. The large boundary was config-only,
  not allocated or exercised in network tests. Occupied real listener
  returns checked AddressInUse and exit 2, not a trap.
- Real local synthetic persistent kqueue: 256 KiB exact each direction,
  2 MiB actual stalled origin response with held/fast isolation, client
  and origin FIN/reverse completion, idle deadline/slot reuse, explicit
  forced drain; no external network or provider fallback. One small
  bounded functional probe, not a throughput, latency distribution or
  thousands-of-connections measurement. The initial harness-wide sandbox
  override changed cwd-relative marker resolution; the intended default
  per-child cwd sandbox yielded the exact successful controls below.
  No provider/security rule was weakened.

Reproduction identity (SHA-256; source files in this checkpoint):

- `src/ReadyRecords.wang`: `881cc8b31405d4bc63e28cba5d5558bfd1e0351b1decd732e3951f03a6e9c338`
- `src/MainTunnelReady.wang`: `468d19cd183d917b49bad8d55ec0ea68621e3f0bb372d99b6e06c9eae27e2d9b`
- `src/TunnelLaunch.wang`: `b5d68356ae05d877994be57c5ffbfa7e032f32d7acbe746f435073ab840863a9`
- `tests/ReadyRecords.test.wang`: `893bbf223003bed61cb1cf252bee2732333be3b1c2d83e394615456acbaddf52`
- `scripts/TunnelConfigSmoke.py`: `ce6657fe7f02a6825a4c191792741bd10302bdd36e4066d1d4fe4c39c972dce1`
- `scripts/TunnelSmoke.py`: `d73d1eed3856b37317853b530e948a53a93d64aa8137bb3878ec0a0bc71b82fa`
- `wang-toolchain.toml`: `393ee1301547e9c5fb952f9daa9531eef91db7ae57c2796e5238b7bf45282af3`

Exact retained local evidence SHA-256 (all final outputs exited zero):

- `ready-final-strict.out`: `bfaf40c262f53516190ef704ebca74fd11c02c3ca3e9a62d8ccbb1b5536be569`
- `portable-final-strict.out`: `badb1791eba6c2c2d6a9ea260354b25efb55973f3cda73c315477518cba7690e`
- `records-final-strict.out`: `a1626d252d585e67a1dfb398e70389ec362d7f03df6be60caf71643027b00ef6`
- `records-final-vm.out`: `10d5a84cf8c31336b7152ac3f8f2c20d8147e542b944290d3df85ab80523446a`
- `records-final-wbc.out`: `33ffa09e6473ca4bdd77a0b4991e2019b60d3183953dacd9a599e88a9d07dc8c`
- `records-final-native.out`: `23745db381bb685acfff738464dc57ca3f89987408f3f967037348c39e2543c3`
- `ready-config-default.out`: `6d85b26f08d262222068be224a0918b64cfd7eedc6ca9bfae5fccfab67b90d82`
- `portable-config-default.out`: `6d85b26f08d262222068be224a0918b64cfd7eedc6ca9bfae5fccfab67b90d82`
- `ready-loopback.out`: `ab4570820ddb35d69249187ad811e921adff296f61bbb38c244520cc3d7b2947`

Native executable SHA-256:

- `ready-out/proxysss-wang`: `03e1b956da247f6a1ce75e5513f103a4dda36b539a4a0e7e9f9a0851e7e5efee`
- `portable-out/proxysss-wang`: `a1b73472f32e6d4af2f701e8404ebff016a37c31904e6f8fb6b41ae7a01acece`
