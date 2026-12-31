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

## Opt-in lazy raw tunnel data windows (Linux x86_64 scoped actual)

The default fixed-window profile and previous configuration report remain unchanged. Raw portable and persistent entrypoints accept explicit `--lazy-windows 1` (default/explicit 0 is fixed). No change to connection, readiness, lifetime or idle-timeout caps. This option is **raw TCP tunnel only**; WebSocket/WSS continue using the existing fixed `Tunnel.NewSlot`/`NewWindow` factories and are not requalified here.

An optional slot starts with two zero-length owned payload arrays. Before the first eligible receive attempt in each direction, the owner allocates its final 65536-byte window and calls the existing nonblocking receive directly into it. A first spurious EAGAIN or EOF may also reserve storage. No shared scratch, new payload copy or per-segment reallocation. Cursor Clear, send pending, half-close/FIN and interest handling retain existing behavior. Only the raw owner observes inactive and both windows empty after portable Update or persistent Sync, then releases extra payload storage. Existing ordinary Close and public Window/Slot field shapes are unchanged; explicit inactive release refuses pending data. Persistent owner failure/forced shutdown closes registration ownership before sockets/storage. Existing public direct Window construction remains supported; previously invalid zero-length storage can now grow before an operation, valid small direct Load stays bounded. Internal raw `TunnelLaunch.Launch` configuration gains `lazyWindows`; the two in-repository consumers use Prepare. External code constructing that configuration literal directly should add `lazyWindows:false` to preserve fixed behavior. This is not a blanket public class-shape compatibility claim.

Config-only default report still gives the existing `preallocated_window_payload_bytes` at fixed ceiling. Lazy report explicitly gives preallocated 0, `lazy_windows:true` and `maximum_window_payload_bytes` at the same old cap (portable32 =4194304, persistent127 =16646144 payload bytes). These are virtual config limits, not actual 32/127 allocated or network-tested sessions. With existing metrics enabled and lazy opt-in, separate global `tunnel_window_capacity` reports actual owned array lengths active/idle/total and maximum ceiling; no default extra gauge scan or change to old tunnel metrics. Capacity excludes pending-byte count, object overhead, kernel buffers, allocator retention and RSS. No throughput or backpressure-saturation benchmark.

Actual official Wang 1.1.0 Linux x86_64 SHA256 `63412b8b59ceaf38681620231b38f37ca93f5346ed38fa10aa49f06042dce6fc`, preexisting isolated cloud compiler (no download, no Mac/Kiri), explicit CWANG=0, empty PATH, one worker, exact base `b2fc685729e925f786b38ee377ef3f5c75263a74`. Tunnel Git `80bd74a0159831365da540c8bbb4044b23dac853`, Launch `d9c6643f8a9a368ec88f5dc890b58e4b46fbcd9a`, portable `afbe07116bb2b49fd642a48408bb026eee32c057`, persistent `9814347d9f4e470152b0c48c1ab276fc96a73c55`, selected test `f481e05400fde0861af7085eb78e677cbe90ef6a`, real fixture `009c73bf0d06c88afc699d511afdf734f8d26d3c`. Nine staged input hashes exact.

Strict selected 50 functions/2 modules/0 diagnostics. Two new selected tests passed each Source/WBC/Native (6 actual executions, no failures/skipped/unsupported), including direct public construction with small valid existing storage, additive empty growth and pending-release refusal. Strict portable 82/6/0 and persistent 85/6/0. Both six-module native builds succeeded with plugins off: portable SHA256 `99acc66d5f4834517d5f87dbff98d349e09f2769e2b57f6c0be1308c4260aae4`, persistent SHA256 `dee759d31f5a1a395221212831e535e181d07bc4855a50a4c260efcb0d9dfe18`.

Each actual native raw driver ran exactly one synthetic one-slot loopback exchange, independently checking config default/fixed ceiling, lazy startup0/ceiling, invalid flag/over-cap refusal (virtual max only), startup measured0, one-direction active measured65536, retired measured0. Five exact binary bytes each direction, client FIN propagated only after upstream send, reverse bytes then origin FIN propagated, exact old counters accepted=connected=1, failures=timeouts=0, peer_eof=2, sent_up=sent_down=5 and peak/capacity=1. Both stdout results: `portable lazy raw windows: startup=0 active=65536 retired=0; exact FIN both directions; cap=32 config only` and the corresponding persistent line with cap127. All ten parent commands exit0, empty stderr, owned scratch removed. No old suite, actual WS/WSS/TLS, other platform, independent installed consumer, external traffic or sustained throughput/RSS claim. Existing 1.0.11 declared toolchain, version and historical release unchanged.

```sh
CWANG=0 wang test tests/TunnelLazyWindows.test.wang --strict --jobs 1
CWANG=0 wang test tests/TunnelLazyWindows.test.wang --strict --jobs 1 --wbc
CWANG=0 wang test tests/TunnelLazyWindows.test.wang --strict --jobs 1 --native
CWANG=0 wang build-bin src/MainTunnel.wang --backend native --no-plugins -o build/portable
CWANG=0 wang build-bin src/MainTunnelReady.wang --backend native --no-plugins -o build/persistent
python3 -B scripts/TunnelLazySmoke.py build/portable/proxysss-wang portable
python3 -B scripts/TunnelLazySmoke.py build/persistent/proxysss-wang persistent
```

中文：原始 TCP 的可选 `--lazy-windows 1` 保持默认固定窗口和 WS/WSS 行为，首次有效读取尝试前直接分配最终64KiB数据窗口（EAGAIN/EOF 也可能分配），不经共享暂存或额外复制；独立所有者在套接字退役并确认无待发数据后才释放。单槽实际 Linux x86_64 两种原生驱动均测得启动0、单向活动65536、退役0，双向各5字节及 FIN 精确；32/127 仅配置算术，未真实分配并发规模。旧 Window/Slot 构造字段不变；直接构造内部 Launch 配置的调用方须补 lazyWindows:false 保持默认。无 RSS、吞吐、实际背压饱和、TLS/WS/WSS 或跨端结论。
