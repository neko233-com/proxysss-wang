---
name: proxysss-wang
description: Build, configure, test, profile, or extend the Wang-native fixed loopback HTTP, TLS, TCP, WebSocket and UDP proxysss gateway. Use for its CLI modes, routing/framing, native transport, resource ownership, Kiri acceptance, and performance comparisons.
---

# proxysss-wang agent guide

## Start here

1. Confirm the exact checkout, branch, and current changes. Read `PLAN.md` and `docs/ACCEPTANCE.md` for what has actually passed and the final acceptance matrix; `README.md` and `docs/API.md` for the current CLI/API, and `bench/README.md` for source/artifact hashes, limits, and actual measurements.
2. Use the source-built Wang compiler, not an old installed compiler. The most recent dependent runtime features are pinned in PLAN and receipts (UDP core API: Wang commit `38a40195b2ddb277d152f3b6b04ed106d54f023d`). If concurrently updating Wang, copy the built CLI into an owned scratch directory before comparing artifacts, hash before/after, and record any source-pin uncertainty.
3. Keep changes narrowly owned. Reuse incremental compiler/cache state; no unrelated repository cleanup, forced git reset, concurrent shared checkout edits or mass regression tests mid-feature. Keep English code and PascalCase Wang annotations/file names, descriptive identifiers and `const`/`var`. Use bounded jobs and timeouts; only remove owned ephemeral artifacts and processes.

## Select the correct native entrypoint

Every lane uses explicitly configured fixed loopback destinations; no public bind, forward proxy, arbitrary targets or credential logging. Each prints `ready 127.0.0.1:PORT` on stdout. Do not mix outputs, since native package binaries share the name `proxysss-wang`.

| Entry | Scope | Focused real socket gate |
|---|---|---|
| `src/Main.wang` | HTTP/1.1 event default or serial baseline; fixed exact Host and longest segment route, strict framing/trailers, streams/pipeline, per-route pool/rate/passive+active health, marker drain | `Smoke.py`, `ChunkSmoke.py`, `TrailerSmoke.py`, `PoolSmoke.py`, `RouteSmoke.py`, `WeightedOriginSmoke.py`, `MultiRateSmoke.py`, `HealthSmoke.py`, `ActiveHealthSmoke.py`, `DrainSmoke.py`, `PolicySmoke.py` (choose changed contract) |
| `src/MainTls.wang` | Separate static Linux x64 serial verified TLS origin lane, explicit CA/name | `bash scripts/RunTlsGate.sh` |
| `src/MainTlsEvent.wang` | Bounded event TLS origin or ingress/dual, TLS1.3/HTTP1.1, explicit DER cert/key/CA; no insecure fallback | `bash scripts/RunTlsGate.sh --event` / `--listener` / `--dual` / `--drain` |
| `src/MainTunnel.wang` | Fixed TCP duplex, two 64 KiB windows/slot, nonblocking connect, true half-close/FIN, bounded idle/lifetime and marker drain | `TunnelSmoke.py` |
| `src/MainWebSocket.wang` | Fixed HTTP/1.1 WebSocket upgrade, strict key/accept/subprotocol, optional exact Origin allowlist, then opaque TCP duplex | `WebSocketSmoke.py` |
| `src/MainWss.wang` | Separate static Linux x64 WSS TLS1.3/HTTP1.1 ingress, exact explicit cert/key and WS policy, fixed plaintext or explicit verified TLS origin, authenticated close_notify | `bash scripts/RunTlsGate.sh --wss` / `--wss-dual` |
| `src/MainUdp.wang` | Fixed loopback IPv4 UDP, max4096-byte exact packets including zero, 32 active+retired, exact peer and dedicated upstream socket, bounded cumulative packet+byte reply credits and finite port quarantine | `UdpSmoke.py` / independent `bench/UdpGate.go` |

Example independent native build and smoke (switch entry/test together):

```sh
WANG_BIN="${WANG_BIN:-wang}"
"$WANG_BIN" build-bin src/MainUdp.wang --backend native --no-plugins -o build/udp
PYTHONDONTWRITEBYTECODE=1 python3 scripts/UdpSmoke.py build/udp/proxysss-wang
./build/udp/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --slots 4
```

HTTP/TCP/WS use `--listen`, required `--upstream`, and `--slots 1..32`; HTTP/WS select exact `--host` and `--path`. Active HEAD only plain event: `--health-probe-path /health --health-probe-ms 1000`; initial fail closed, strict2xx, independent bounded probe per fixed origin (max16) and generation-safe pool. TLS/serial reject. Independent Linux static grouped/active fixture `bench/WeightedGate.go` verified in Kiri 1CPU/128MiB; no production throughput claim. HTTP extra `--route "HOST|PATH|127.0.0.1:PORT|RATE|BURST"` creates immutable separate route policy (max eight total); plain event supports fixed grouped UPSTREAM list `127.0.0.1:9000@3,127.0.0.1:9001@1`, max4 per route and16 total origins, weight1..100, separate pool/health and no replay; serial/TLS grouped reject. optional pool/rate/metrics are event-only. WS `--allow-origin` max eight exact HTTP(S) origins, `--allow-no-origin true` permits missing Origin only with an explicit allowlist. Authentication remains upstream. UDP `--idle-ms`, `--quarantine-ms`, optional `--metrics-ms` and `--stop-file` regular cwd marker (immediate stop, no queue). TCP/HTTP/WS `--drain-file` and `--drain-ms` are opt-in bounded marker drain, not OS signal/reload. Verify exact TLS CLI in README; don't improvise certificate paths or bypass trust.

## Contract-focused checks

```sh
"$WANG_BIN" test tests/UdpAssociations.test.wang --strict --quiet -j 1
"$WANG_BIN" test tests/UdpAssociations.test.wang --strict --quiet --native -j 1
```

Replace the test with `Http.test.wang`, `Chunks.test.wang`, `TrafficPolicy.test.wang`, `OriginHealth.test.wang`, `ActiveHealth.test.wang`, `WeightedOrigins.test.wang` or `WebSocketHandshake.test.wang` as appropriate. After a small parser/policy change, use strict targeted tests plus its independent native socket fixture. Tests must exercise the real entrypoint for transport changes, not only mock descriptors. Ensure source, exact payloads, boundary errors, timeout/cancellation, no replay, and process/socket cleanup.

- HTTP framing: reject ambiguous CL/TE, duplicate or nominated fields, unsupported target encodings, malformed chunk extensions/trailers; after partial response close rather than send a second status. Never retry an ambiguous or partially sent request.
- TCP/WS: owner owns reusable windows and sockets; no overwrite of pending bytes, bounded readiness bursts, preserve reverse stream after FIN, validated handshake before adopting sockets. No frame-level WebSocket enforcement or compression. Invalid Origin never reaches origin when policy configured.
- UDP: `Net.TryUdpRecvFrom`/`TryUdpSendTo` use exact independent 8-byte IPv4 peer window; 0 valid datagram, -1 would block, -2 error, -3 truncation consumed/drop. Never use payload or peer from failed receive. `Net.UdpPoll` UDP only. A successful upstream whole datagram grants capped credit; exact configured source+handle plus credit must authorize reply, spent even if send drops. Retired sockets held then exactly closed/reclaimed; finite grace, not indefinite late-packet security. No arbitrary server push, reliability/DTLS/QUIC or public exposure.
- TLS: exact CA/name verification, explicit scoped DER/key files, ephemeral disposable certs only in test scratch, no secrets in logs or commits, no plaintext fallback. Native opt-in Linux x64 current scope; no broad platform, TLS pooling, public WSS, mTLS or rotation claims. Dual WSS requires exact explicit upstream CA/name and at most eight slots. Fixed WSS ingress is separate and Linux-only; require trusted explicit DER TLS cert/key and scope all closure and handshake evidence. No frame enforcement or WSS throughput claim.

- Fixed H2C: `src/MainH2.wang` opt-in Linux x64 musl exact updated Wang core `f24c4270`, trusted H2/unwind archives required. Fixed loopback authority, rewrite only to fixed origin, GET/HEAD/POST, reject ambiguous forwarded fields, 4 dual sessions/8 streams each/96KiB directional bounded queue. Use H2NextEventWithEnd semantic header code bit0 and forward terminal initial HEADERS end=true; ignore duplicate END. Lazy fixed origin only after first valid live stream, no origin TCP for idle/handshake/invalid. Drive downstream during async connect; no replay. Map stream IDs, acknowledge DATA credit only after actual outgoing accepted bytes; no replay/fallback. Independent Go both peers `scripts/RunH2Gate.sh`; `scripts/RunH2TlsGate.sh --lazy` proves clear/secure idle and three invalid 400 zero raw origin TCP accepts, two valid one origin. All H2 TLS test keys generated inside isolated container; no mounts, exact held/fast and 256KiB/trailers/reset/authority policy pass. Separate secure TLS ALPN H2 lane exists below; no H3, full header policy, public production or throughput claim.
- Dual TLS H2: `MainH2Tls.wang` exact combined core `f24c4270`, explicit CA/name and DER cert/key, never log or commit credentials. Authenticate exact TLS1.3/h2 on both legs before H2 bytes. Shared stream map/credit and no replay, 4 dual connections; bounded best-effort close_notify, raw unauthenticated EOF fails. Actual `scripts/RunH2TlsGate.sh`: independent symmetric 256KiB, simultaneous held/fast, trailers/reset, local rejection and five upstream trust/ALPN/plaintext negatives one TCP/zero app. Clear H2C standalone affected regression passed. Operator H2 marker drain now separately verified both modes: `--drain-file FILE --drain-ms 100..60000`, nofollow basename, stop admission and GOAWAY, existing streams finish and bounded local TLS close_notify flush; forced timeout, stale file/dangling symlink, marker preserved. `scripts/RunH2TlsGate.sh --drain` needs both trusted archives, actual8/8. H2 pressure `scripts/RunH2TlsGate.sh --pressure` actual40/40 header-only each; 24 held (8×3) fourth active8/8, ninth/fifth no app, close exactly fixture-owned raw client sockets after cancellation and FD baseline recover. 4MiB bounded streamed cap, actual producer64KiB. Preserve exact policy/limits; no signal/reciprocal TLS/public/sustained throughput claim.

- Fixed H3: `src/MainH3.wang` standalone native Linux x64 musl core `bf9b53b5`, explicit H3/unwind archive, no mixed H2/TLS. Lazy origin only after valid localhost authority/method/forwarding policy. 3 app sessions (listener + three origin endpoints cap4), 8 streams, DATA8KiB/queue96KiB24, explicit logical IDs. QUIC already releases credit on poll; hold subsequent receive until actual accepted outgoing DATA. TLS1.3 exact h3 CA/name, no datagram/0RTT/fallback/replay. `scripts/RunH3GatewayGate.sh` uses trusted source and compiler, ephemeral keys generated inside Kiri (no private key mounts). Actual separate same mature Rust peers 256KiB held/fast/trailers/reset, 3 policy 400s no upstream UDP and 4 upstream trust/ALPN negatives zero app. Optional trusted basename marker `--drain-file FILE --drain-ms 100..60000` no-follow/invalid fail-closed, GOAWAY stops admission, existing exchange/peer drain and absolute force deadline; marker retained. `scripts/RunH3GatewayGate.sh --lifecycle` actual 16 held/8 fast/reset/recovery, FD18→30→18, active32KiB/trailer and force300ms/idle/stale/symlink. No independent-stack, OS-signal, public/production or sustained throughput claim.

## Local Linux x64 Kiri gates

Use cached Kiri only, coordinate other workers; no GitHub Actions and no external network. Example UDP static acceptance:

```sh
set -e
scratch=$(mktemp -d /tmp/proxy-udp-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
cp -c "$WANG_BIN" "$scratch/wang" # Mac APFS clone; cp on other hosts
shasum -a 256 "$scratch/wang"
"$scratch/wang" build-bin src/MainUdp.wang --backend native --no-plugins --target linux -o "$scratch/udp"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/udp-gate" bench/UdpGate.go
shasum -a 256 "$scratch/udp/proxysss-wang" "$scratch/udp-gate"
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 128m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch",dst=/proof,readonly ubuntu:24.04 timeout -k 3s 25s /proof/udp-gate /proof/udp/proxysss-wang
```

TLS script builds its explicitly opted-in archive offline, makes disposable certificates, uses bounded isolated Kiri, cleans scratch. Run `--wss` for independent Go validated TLS trust/name, Origin/101 policy, 256KiB honest duplex and both close_notify/FIN orders; `--wss-dual` runs both ingress and verified upstream TLS including CA/name/plaintext rejection (one TCP attempt, zero HTTP). no throughput or public claim. TCP/WS benchmark `bench/GameTunnelGate.go` takes tunnel and WS binaries plus optional baseline tunnel, runs functional Linux gates then exact 32-peer persistent load (25 idle, two stalled, four low-rate, one active). Revised slow stream is 32 MiB/peer from one fixed 64 KiB pattern; producer completion before/during measurement invalidates result. Use one frozen compiler for candidate/baseline A/B, mirrored order, 2CPU/384MiB, 300MiB safety stop. Do not allocate 32 MiB bodies or massive disk files. Keep compiler/harness/ELF hashes, exact error count, latency/CPU/FD/RSS and test source; benchmark native artifacts, not a description.

## Evidence and release discipline

- Read current receipts rather than recycling headline numbers. The measured short-close plain HTTP C32 15s sample beat its same-run minimal Go reference (14,726 vs 10,634 QPS); not TLS/persistent game performance. Latest matched raw game eager-send candidate improved 21,322 to 27,924 msgs/s but same-run Go 40,840, still 31.6% slower. Persistent game performance gate remains failed. Linux/Mac UDP correctness gates passed; separate matched mixed 32-peer UDP fixture `bench/UdpPerf.go` measured 24,733 vs Go 39,664 active msgs/s (-37.6%), no production throughput sign-off. Cached readiness/same-clock A/B subsequently improved 9,712→14,522 (+49.5%) but same-run Go22,880 (host variability, -36.5%); no cross-run causation. Reference lacks expiration/quarantine beyond measured scope. Optimize only with exact source/expiry/credit proof.
- Never silently weaken a safety or formal contract to make a test pass. Mark failed, blocked, unverified, disabled, or out-of-scope honestly; a local compilation does not close a runtime contract; physical x64 and emulated Kiri are different evidence.
- Keep `PLAN.md`, relevant bilingual README/API, and benchmark receipts updated with exact scopes and residual work. Commit only relevant stable files; no test credentials/binaries/cache, no unrelated cleanup. Push normal main only when the user has authorized the destination. Verify remote main equals committed SHA. No automatic releases or public deployment.


- Fixed static asset lane: `src/MainStatic.wang`, `127.0.0.1:<port> <trusted immutable cwd basename>` only; exact numeric Host + `/asset` GET/HEAD, no directory request mapping/symlink, bounded 1MiB single-range/full GET, 413 cap, 206/416 exact, HEAD ignores Range. Strict rejects duplicate/malformed/conditional/multiple; optional `--gzip <matching immutable basename>` negotiates bounded q/identity/wildcard, Vary, gzip HEAD/exact length, identity-only Range and 406 if forbidden; matching variant operator contract, magic only startup. Actual independent gzip decode bytes exact and policy VM/native4/4. No dynamic compression/shared cache/zero-copy. Optional `--snapshot` captures each ≤1MiB representation once, exact strong variant-specific SHA256 ETag and revalidation, weak/list/wildcard If-None-Match304, matching strong If-Range206 otherwise full, exact captured bytes unaffected by disk replacement; no large-file snapshot. Actual Mac independent hashlib and VM/native3/3. Non-snapshot raw read once per response, pre/post size/mtime check not atomic and conditionals refused. Four slots + 2.5s deadlines; body allocation bounded. Optional `--observe` local JSON per accepted socket outcome and readiness (no raw labels, generated ID, selected status/body bytes accepted not delivered). Saturation is capacity not unaccepted backlog. Default off synchronous stderr; no public endpoint. `--drain-file FILE --drain-ms 100..30000` no-follow marker stop acceptance/cancel partial/active finish or force and retain marker; actual `scripts/StaticLifecycleSmoke.py` Mac 1MiB/force100ms/saturation/timeouts/recovery/stale/dangling. Unit `tests/StaticRange.test.wang` VM/native and actual `scripts/StaticRangeSmoke.py` Mac. Sparse physical guard before >32-bit file; fallback tiny 1MiB+7 actually tested because guard failed. Linux static link only pending isolated execution; no full site or public production claim.


- Static snapshot transactional reload: `--snapshot --reload-file active.manifest`, initial version0, operator atomic rename exact ASCII `STATIC/1\nversion=N\nidentity=Asset.bin\ngzip=Asset.gz|-\n` (literal final LF). ≤1KiB descriptor, monotonic positive int64 version, trusted basenames, both ≤1MiB captures/strong tags, exact descriptor digest recheck before single event-loop swap. Active previously selected response owns old bytes, later requests new; rejection retains old generation and no repeated retry of unchanged descriptor bytes. Publish immutable files first, then descriptor; bump version to retry or point back to old immutable assets. Actual VM/native2/2 and Mac `scripts/StaticReloadSmoke.py` active old1MiB/new ETag/gzip/rejections/recovery. No public config endpoint or broader gateway config/linearizable disk mutation claim; Linux linked only.
