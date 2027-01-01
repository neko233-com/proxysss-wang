---
name: proxysss-wang
description: Build, configure, test, profile, or extend the Wang-native fixed loopback HTTP, TLS, TCP, WebSocket and UDP proxysss gateway. Use for its CLI modes, routing/framing, native transport, resource ownership, Kiri acceptance, and performance comparisons.
---

# proxysss-wang agent guide

## Start here

1. Confirm the exact checkout, branch, and current changes. Read `PLAN.md` and `docs/ACCEPTANCE.md` for what has actually passed and the final acceptance matrix; `README.md` and `docs/API.md` for the current CLI/API, and `bench/README.md` for source/artifact hashes, limits, and actual measurements.
2. Use the source-built Wang compiler, not an old installed compiler. The most recent dependent runtime features are pinned in PLAN and receipts (UDP core API: Wang commit `38a40195b2ddb277d152f3b6b04ed106d54f023d`). If concurrently updating Wang, copy the built CLI into an owned scratch directory before comparing artifacts, hash before/after, and record any source-pin uncertainty.
3. Keep changes narrowly owned. Reuse incremental compiler/cache state; no unrelated repository cleanup, forced git reset, concurrent shared checkout edits or mass regression tests mid-feature. Keep English code and PascalCase Wang annotations/file names, descriptive identifiers and `const`/`var`. Use bounded jobs and timeouts; only remove owned ephemeral artifacts and processes.

## Native toolchain policy

Use explicit `CWANG=0` for every ordinary build/test/verification (including VM/WBC). No automatic retry with `CWANG=1`, no user-system C tool discovery or dependency acquisition. The bounded stock compiler providers do not yet prove all gateway entrypoints; report unsupported stock failures as such. The first official TLS/H2/H3/QUIC Linux x64 musl stock0 provider is public Wang `72c7ea10`, the physical Apple arm64 provider `495e8e7f`; both actual H1/H2/H3 scoped gates. Use `RunStockSecureLinuxAcceptance.sh` or `RunStockSecureAppleAcceptance.sh h1|h2|h3|all` (optional `--build-only`), exact frozen compiler and target prebuilt peer manifest pin. No external archive env. Existing archive-adapter drivers are historical `CWANG=1` diagnostics only, explicitly gated by `WANG_EXTERNAL_PROVIDER_DIAGNOSTIC=1`; not stock evidence. Historical hosted benchmark/acceptance receipts remain historical.

## Select the correct native entrypoint

Every lane uses explicitly configured fixed loopback destinations; no public bind, forward proxy, arbitrary targets or credential logging. Each prints `ready 127.0.0.1:PORT` on stdout. Do not mix outputs, since native package binaries share the name `proxysss-wang`.

| Entry | Scope | Focused real socket gate |
|---|---|---|
| `src/Main.wang` | HTTP/1.1 event default or serial baseline; fixed exact Host and longest segment route, strict framing/trailers, streams/pipeline, per-route pool/rate/passive+active health, marker drain | `Smoke.py`, `ChunkSmoke.py`, `TrailerSmoke.py`, `PoolSmoke.py`, `RouteSmoke.py`, `WeightedOriginSmoke.py`, `MultiRateSmoke.py`, `HealthSmoke.py`, `ActiveHealthSmoke.py`, `DrainSmoke.py`, `PolicySmoke.py` (choose changed contract) |
| `src/MainTls.wang` | Separate static Linux x64 serial verified TLS origin lane, explicit CA/name | `bash scripts/RunStockSecureLinuxAcceptance.sh h1` |
| `src/MainTlsEvent.wang` | Bounded event TLS origin or ingress/dual, TLS1.3/HTTP1.1, explicit DER cert/key/CA; no insecure fallback | `bash scripts/RunTlsGate.sh --event` / `--listener` / `--dual` / `--drain` |
| `src/MainTunnel.wang` | Fixed TCP duplex, two 64 KiB windows/slot, nonblocking connect, true half-close/FIN, bounded idle/lifetime and marker drain | `TunnelSmoke.py` |
| `src/MainWebSocket.wang` | Fixed HTTP/1.1 WebSocket upgrade, strict key/accept/subprotocol, optional exact Origin allowlist, then opaque TCP duplex | `WebSocketSmoke.py` |
| `src/MainWss.wang` | Separate static Linux x64 WSS TLS1.3/HTTP1.1 ingress, exact explicit cert/key and WS policy, fixed plaintext or explicit verified TLS origin, authenticated close_notify | `bash scripts/RunTlsGate.sh --wss` / `--wss-dual` |
| `src/MainUdp.wang` | Fixed loopback IPv4 UDP, max4096-byte exact packets including zero, 32 active+retired, exact peer and dedicated upstream socket, bounded cumulative packet+byte reply credits and finite port quarantine | `UdpSmoke.py` / independent `bench/UdpGate.go` |

Example independent native build and smoke (switch entry/test together):

```sh
WANG_BIN="${WANG_BIN:-wang}"
CWANG=0 "$WANG_BIN" build-bin src/MainUdp.wang --backend native --no-plugins -o build/udp
PYTHONDONTWRITEBYTECODE=1 python3 scripts/UdpSmoke.py build/udp/proxysss-wang
./build/udp/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --slots 4
```

HTTP/TCP/WS use `--listen`, required `--upstream`, and `--slots 1..32`; HTTP/WS select exact `--host` and `--path`. Active HEAD only plain event: `--health-probe-path /health --health-probe-ms 1000`; initial fail closed, strict2xx, independent bounded probe per fixed origin (max16) and generation-safe pool. TLS/serial reject. Independent Linux static grouped/active fixture `bench/WeightedGate.go` verified in Kiri 1CPU/128MiB; no production throughput claim. HTTP extra `--route "HOST|PATH|127.0.0.1:PORT|RATE|BURST"` creates immutable separate route policy (max eight total); plain event supports fixed grouped UPSTREAM list `127.0.0.1:9000@3,127.0.0.1:9001@1`, max4 per route and16 total origins, weight1..100, separate pool/health and no replay; serial/TLS grouped reject. optional pool/rate/metrics are event-only. WS `--allow-origin` max eight exact HTTP(S) origins, `--allow-no-origin true` permits missing Origin only with an explicit allowlist. Authentication remains upstream. UDP `--idle-ms`, `--quarantine-ms`, optional `--metrics-ms` and `--stop-file` regular cwd marker (immediate stop, no queue). TCP/HTTP/WS `--drain-file` and `--drain-ms` are opt-in bounded marker drain, not OS signal/reload. Verify exact TLS CLI in README; don't improvise certificate paths or bypass trust.

## Contract-focused checks

```sh
CWANG=0 "$WANG_BIN" test tests/UdpAssociations.test.wang --strict --quiet -j 1
CWANG=0 "$WANG_BIN" test tests/UdpAssociations.test.wang --strict --quiet --native -j 1
```

Replace the test with `Http.test.wang`, `Chunks.test.wang`, `TrafficPolicy.test.wang`, `OriginHealth.test.wang`, `ActiveHealth.test.wang`, `WeightedOrigins.test.wang` or `WebSocketHandshake.test.wang` as appropriate. After a small parser/policy change, use strict targeted tests plus its independent native socket fixture. Tests must exercise the real entrypoint for transport changes, not only mock descriptors. Ensure source, exact payloads, boundary errors, timeout/cancellation, no replay, and process/socket cleanup.

- HTTP framing: reject ambiguous CL/TE, duplicate or nominated fields, unsupported target encodings, malformed chunk extensions/trailers; after partial response close rather than send a second status. Never retry an ambiguous or partially sent request.
- TCP/WS: owner owns reusable windows and sockets; no overwrite of pending bytes, bounded readiness bursts, preserve reverse stream after FIN, validated handshake before adopting sockets. No frame-level WebSocket enforcement or compression. Invalid Origin never reaches origin when policy configured.
- UDP: `Net.TryUdpRecvFrom`/`TryUdpSendTo` use exact independent 8-byte IPv4 peer window; 0 valid datagram, -1 would block, -2 error, -3 truncation consumed/drop. Never use payload or peer from failed receive. `Net.UdpPoll` UDP only. A successful upstream whole datagram grants capped credit; exact configured source+handle plus credit must authorize reply, spent even if send drops. Retired sockets held then exactly closed/reclaimed; finite grace, not indefinite late-packet security. No arbitrary server push, reliability/DTLS/QUIC or public exposure.
- TLS: exact CA/name verification, explicit scoped DER/key files, ephemeral disposable certs only in test scratch, no secrets in logs or commits, no plaintext fallback. Native opt-in Linux x64 current scope; no broad platform, TLS pooling, public WSS, mTLS or rotation claims. Dual WSS requires exact explicit upstream CA/name and at most eight slots. Fixed WSS ingress is separate and Linux-only; require trusted explicit DER TLS cert/key and scope all closure and handshake evidence. No frame enforcement or WSS throughput claim.

- Fixed H2C: `src/MainH2.wang` opt-in Linux x64 musl exact updated Wang core `f24c4270`, official stock0 bundled provider available on Linux x64 musl; original archive receipt historical. Fixed loopback authority, rewrite only to fixed origin, GET/HEAD/POST, reject ambiguous forwarded fields, 4 dual sessions/8 streams each/96KiB directional bounded queue. Use H2NextEventWithEnd semantic header code bit0 and forward terminal initial HEADERS end=true; ignore duplicate END. Lazy fixed origin only after first valid live stream, no origin TCP for idle/handshake/invalid. Drive downstream during async connect; no replay. Map stream IDs, acknowledge DATA credit only after actual outgoing accepted bytes; no replay/fallback. Independent Go both peers `scripts/RunH2Gate.sh`; `scripts/RunH2TlsGate.sh --lazy` proves clear/secure idle and20 invalid 400 zero raw origin TCP accepts, two valid exact opaque query one origin; valid-wire late request/response forbidden policy trailers CANCEL8 exact and exact digest recovery, five business on same one origin; malformed protocol still engine error. All H2 TLS test keys generated inside isolated container; no mounts, exact held/fast and 256KiB/trailers/reset/authority policy pass. Separate secure TLS ALPN H2 lane exists below; no H3, full header policy, public production or throughput claim.
- Dual TLS H2: `MainH2Tls.wang` exact combined core `f24c4270`, explicit CA/name and DER cert/key, never log or commit credentials. Authenticate exact TLS1.3/h2 on both legs before H2 bytes. Shared stream map/credit and no replay, 4 dual connections; bounded best-effort close_notify, raw unauthenticated EOF fails. Actual `scripts/RunH2TlsGate.sh`: independent symmetric 256KiB, simultaneous held/fast, trailers/reset, local rejection and five upstream trust/ALPN/plaintext negatives one TCP/zero app. Clear H2C standalone affected regression passed. Operator H2 marker drain now separately verified both modes: `--drain-file FILE --drain-ms 100..60000`, nofollow basename, stop admission and GOAWAY, existing streams finish and bounded local TLS close_notify flush; forced timeout, stale file/dangling symlink, marker preserved. `scripts/RunH2TlsGate.sh --drain` needs both trusted archives, actual8/8. H2 pressure `scripts/RunH2TlsGate.sh --pressure` actual40/40 header-only each; 24 held (8×3) fourth active8/8, ninth/fifth no app, close exactly fixture-owned raw client sockets after cancellation and FD baseline recover. 4MiB bounded streamed cap, actual producer64KiB. Preserve exact policy/limits; no signal/reciprocal TLS/public/sustained throughput claim.

- Fixed H3: `src/MainH3.wang` standalone native Linux x64 musl core `bf9b53b5`, official stock0 bundled provider also Apple arm64 `495e8e7f` with actual scoped drain; original standalone archive receipt historical. Lazy origin only after valid localhost authority/method/forwarding policy. 3 app sessions (listener + three origin endpoints cap4), 8 streams, DATA8KiB/queue96KiB24, explicit logical IDs. QUIC already releases credit on poll; hold subsequent receive until actual accepted outgoing DATA. TLS1.3 exact h3 CA/name, no datagram/0RTT/fallback/replay. `scripts/RunH3GatewayGate.sh` uses trusted source and compiler, ephemeral keys generated inside Kiri (no private key mounts). Actual separate same mature Rust peers 256KiB held/fast/trailers/reset, 20 policy local400s no upstream UDP, late trailer prior prefix both directions then reset/no spoof and exact digest recovery same connection with3 origin requests/no replay, and4 upstream trust/ALPN negatives zero app. Optional trusted basename marker `--drain-file FILE --drain-ms 100..60000` no-follow/invalid fail-closed, GOAWAY stops admission, existing exchange/peer drain and absolute force deadline; marker retained. `scripts/RunH3GatewayGate.sh --lifecycle` actual 16 held/8 fast/reset/recovery, FD18→30→18, active32KiB/trailer and force300ms/idle/stale/symlink. No independent-stack, OS-signal, public/production or sustained throughput claim.

## Local Linux x64 Kiri gates

Use cached Kiri only, coordinate other workers; no GitHub Actions and no external network. Example UDP static acceptance:

```sh
set -e
scratch=$(mktemp -d /tmp/proxy-udp-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
cp -c "$WANG_BIN" "$scratch/wang" # Mac APFS clone; cp on other hosts
shasum -a 256 "$scratch/wang"
CWANG=0 "$scratch/wang" build-bin src/MainUdp.wang --backend native --no-plugins --target linux -o "$scratch/udp"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/udp-gate" bench/UdpGate.go
shasum -a 256 "$scratch/udp/proxysss-wang" "$scratch/udp-gate"
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 128m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch",dst=/proof,readonly ubuntu:24.04 timeout -k 3s 25s /proof/udp-gate /proof/udp/proxysss-wang
```

TLS script builds its explicitly opted-in archive offline, makes disposable certificates, uses bounded isolated Kiri, cleans scratch. Run `--wss` for independent Go validated TLS trust/name, Origin/101 policy, 256KiB honest duplex and both close_notify/FIN orders; `--wss-dual` runs both ingress and verified upstream TLS including CA/name/plaintext rejection (one TCP attempt, zero HTTP). no throughput or public claim. TCP/WS benchmark `bench/GameTunnelGate.go` takes tunnel and WS binaries plus optional baseline tunnel, runs functional Linux gates then exact 32-peer persistent load (25 idle, two stalled, four low-rate, one active). Revised slow stream is 32 MiB/peer from one fixed 64 KiB pattern; producer completion before/during measurement invalidates result. Use one frozen compiler for candidate/baseline A/B, mirrored order, 2CPU/384MiB, 300MiB safety stop. Do not allocate 32 MiB bodies or massive disk files. Keep compiler/harness/ELF hashes, exact error count, latency/CPU/FD/RSS and test source; benchmark native artifacts, not a description.

## Evidence and release discipline

- Read current receipts rather than recycling headline numbers. The measured short-close plain HTTP C32 15s sample beat its same-run minimal Go reference (14,726 vs 10,634 QPS); not TLS/persistent game performance. Prior matched raw game eager-send candidate improved 21,322 to 27,924 msgs/s but same-run Go 40,840, still 31.6% slower. Later retained prior-compiler matched early-ready-record scan candidate regressed7.99%, rejected. Baseline34,543 vs Go34,251 mean (noisy, not current parity); baseline child CPU61.56% vs43.43%, scoped RSS9732 vs51624KiB peak mean. Persistent game production performance remains unverified. Linux/Mac UDP correctness gates passed; separate matched mixed 32-peer UDP fixture `bench/UdpPerf.go` measured 24,733 vs Go 39,664 active msgs/s (-37.6%), no production throughput sign-off. Cached readiness/same-clock A/B subsequently improved 9,712→14,522 (+49.5%) but same-run Go22,880 (host variability, -36.5%); no cross-run causation. Reference lacks expiration/quarantine beyond measured scope. Optimize only with exact source/expiry/credit proof.
- Never silently weaken a safety or formal contract to make a test pass. Mark failed, blocked, unverified, disabled, or out-of-scope honestly; a local compilation does not close a runtime contract; physical x64 and emulated Kiri are different evidence.
- Keep `PLAN.md`, relevant bilingual README/API, and benchmark receipts updated with exact scopes and residual work. Commit only relevant stable files; no test credentials/binaries/cache, no unrelated cleanup. Push normal main only when the user has authorized the destination. Verify remote main equals committed SHA. No automatic releases or public deployment.


- Fixed static asset lane: `src/MainStatic.wang`, `127.0.0.1:<port> <trusted immutable cwd basename>` only; exact numeric Host + `/asset` GET/HEAD, no directory request mapping/symlink, bounded 1MiB single-range/full GET, 413 cap, 206/416 exact, HEAD ignores Range. Strict rejects duplicate/malformed/conditional/multiple; optional `--gzip <matching immutable basename>` negotiates bounded q/identity/wildcard, Vary, gzip HEAD/exact length, identity-only Range and 406 if forbidden; matching variant operator contract, magic only startup. Actual independent gzip decode bytes exact and policy VM/native4/4. No dynamic compression/shared cache/zero-copy. Optional `--snapshot` captures each ≤1MiB representation once, exact strong variant-specific SHA256 ETag and revalidation, weak/list/wildcard If-None-Match304, matching strong If-Range206 otherwise full, exact captured bytes unaffected by disk replacement; no large-file snapshot. Actual Mac independent hashlib and VM/native3/3. Non-snapshot raw read once per response, pre/post size/mtime check not atomic and conditionals refused. Four slots + 2.5s deadlines; body allocation bounded. Optional `--observe` local JSON per accepted socket outcome and readiness (no raw labels, generated ID, selected status/body bytes accepted not delivered). Saturation is capacity not unaccepted backlog. Default off synchronous stderr; no public endpoint. `--drain-file FILE --drain-ms 100..30000` no-follow marker stop acceptance/cancel partial/active finish or force and retain marker; actual `scripts/StaticLifecycleSmoke.py` Mac 1MiB/force100ms/saturation/timeouts/recovery/stale/dangling. Unit `tests/StaticRange.test.wang` VM/native and actual `scripts/StaticRangeSmoke.py` Mac. Sparse physical guard before >32-bit file; fallback tiny 1MiB+7 actually tested because guard failed. Linux static link only pending isolated execution; no full site or public production claim.


- Static snapshot transactional reload: `--snapshot --reload-file active.manifest`, initial version0, operator atomic rename exact ASCII `STATIC/1\nversion=N\nidentity=Asset.bin\ngzip=Asset.gz|-\n` (literal final LF). ≤1KiB descriptor, monotonic positive int64 version, trusted basenames, both ≤1MiB captures/strong tags, exact descriptor digest recheck before single event-loop swap. Active previously selected response owns old bytes, later requests new; rejection retains old generation and no repeated retry of unchanged descriptor bytes. Publish immutable files first, then descriptor; bump version to retry or point back to old immutable assets. Actual VM/native2/2 and Mac `scripts/StaticReloadSmoke.py` active old1MiB/new ETag/gzip/rejections/recovery. No public config endpoint or broader gateway config/linearizable disk mutation claim; Linux linked only.


- Plain event route hot reload `--reload-file routes.manifest` (TLS/serial rejected; startup-fixed passive/active health options supported): exact ≤8KiB ASCII `GATEWAY/1\nversion=N\nroute=HOST|PATH|UPSTREAMS|RATE|BURST\n`, up to8 rows/16 origins, loopback/duplicate/self/weighted/rate and fixed `--origin-pool` aggregate≤32 validated. Descriptor digest recheck before one commit, at most two generations and defer third while old active. Retire old idle pools/partial downstream; pinned admitted response old through finish then close, new admissions new state, no replay. Rate/weighted/optional metrics generation-scoped, operator atomic rename and higher version retry, unchanged rejected bytes skipped. Actual Mac `scripts/GatewayReloadSmoke.py` and VM/native2/2, affected default weighted/pool/drain passed; Linux linked only. Fresh health per candidate, active fail-closed until own HEAD2xx, passive-only fresh available, retired probes stop, old pinned tokens never reused. Actual `scripts/GatewayHealthReloadSmoke.py` Mac new503/zero business then recover, old reset once/new unaffected, same endpoint old passive breaker not inherited. No public admin/TLS or runtime health settings reload claim.


- HTTP1 event `--observe 1` default off local JSON stderr outcome once per actual HTTP attempt, generation+generated ID, selected status/elapsed/fixed reason/completed. No raw labels/body/auth, no client-delivery acknowledgment; empty idle and pre-HTTP handshake not HTTP outcome. Readiness ready/degraded/unavailable/saturated/draining/stopped with global occupied slots and current blocking routes; unchanged report ≤1/s, no unaccepted backlog count. Synchronous stderr output must be drained; serial refused. Actual Mac `scripts/GatewayOutcomeSmoke.py` exact15 incl keepalive/error/rate/health/late truncate/timeout/drain and reload old0/new1, default disabled; affected health/reload/drain passed. TLS shared strict only, Linux linked only, no performance claim.


- Operator preflight `--check-config` **first** before ordinary flags for HTTP1/plain/explicit secure/static modes, one bounded JSON stdout exit0/2, no bind/origin connect/probe or raw configured values. Existing reload descriptor checked if present; static bounded snapshot actual capture but no network, stale marker reports would_drain_immediately. Secure entrypoint checks supported fixed-route fields/lexical name/regular bounded CA/cert/private-key metadata only; no material read/trust/ALPN verification, plain binary rejects TLS check. `network_verified:false`, `bind_verified:false`, secure `tls_material_verified:false`; real startup still needed. Actual Mac `scripts/ConfigCheckSmoke.py <plain> <static> <wang> src/MainTlsEvent.wang` occupied bind/zero origin accepts and no secret labels, source VM secure metadata-only. Linux linked only.

- Static large-asset opt-in `--stream` requires Wang checked held-byte reader; one response descriptor + 64KiB window, four slots, initial size and signed64 range/full/HEAD/gzip, non-snapshot no conditional, no arbitrary path/bind. Default idle2.5s/absolute1h, explicit bounded override, no second status on late truncate, close every path incl drain/cancellation. Atomic pathname replacement preserves the held object, external in-place mutation remains visible; never call it an immutable snapshot. `scripts/StaticStreamSmoke.py` Mac actual1MiB+7, old/new object, 70 tiny requests, idle/absolute/forced and config-only; VM/native2/2 arithmetic incl >TiB. No huge physical file, Linux link only until independent CI idle.

- URI policy: route only exact validated ASCII path (no percent escape, encoded slash, dot traversal, repeated separators, backslash/fragment/parameterized segments); query never changes route. Query `%` requires two hex digits, escaped C0/DEL reject; valid escapes incl UTF-8 remain opaque unchanged (no decoded normalization claim). `Http.test.wang QueryPercentGrammar` VM/native 256 byte cases and `UriRoutingSmoke.py` Mac raw valid/invalid/pipeline zero-origin. Other shared secure/WS/H2/H3/static strict source only, Kiri pending.

- Fixed static startup manifest `MainStatic LISTEN --manifest FILE` (`STATIC-MANIFEST/1` + `asset=URI|relative/file|gzip-or--|bounded-or-stream|max-GET-bytes`, ≤8KiB/16 rows). Exact URI/GUID mapping no query/prefix collision, safe relative component grammar and checked held descriptor admission, shared files allowed; no directory scanning/request-derived path. Both modes held64KiB windows/four slots; bounded cap≤1MiB, stream cap≤signed64 max, HEAD metadata, identity Range/gzip. No config reload/snapshot/global variant/--stream flags. Dry-run route counts only, marker drain/observe; immutable mapping not file content. `StaticManifestSmoke.py` actual Mac 3 routes/GUID1MiB+7/alias cap/range/gzip/query/host/traversal/missing+degraded recovery/70 cleanup; VM/native2/2, adjacent static actual green, Linux link-only.

- Versioned manifest `--manifest-reload`: `STATIC-MANIFEST/2` + positive increasing version, same ≤8KiB/16 rows, operator atomic descriptor rename, 500ms full candidate validation/held reps + exact digest re-read before swap, active pinned version/type, partial selects current at full parse, stale/invalid/absent retain old, unchanged rejected skipped. Optional sixth exact allowlisted MIME default binary, no HTML/SVG/parameters/guessing; nosniff existing. Actual Mac Wang1.0.10 `StaticManifestReloadSmoke.py`/`StaticManifestSmoke.py` old/new/partial1MiB+7/version/MIME/invalid/recovery/drain, VM/native4/4, adjacent actual pass; Linux link only. No FS transaction/content snapshot/public admin.

- UDP first-flag `--check-config`: strict fixed loopback/nonself/unique flags, association/credit/window/deadline caps and accessible absent no-follow `--stop-file`; bounded non-sensitive JSON exit0/2, no bind/peer/datagrams. Occupied port structural preflight valid; actual checked Wang dadc5357 TryUdpBind Result returns startup exit2 fixed AddressInUse (Mac), no trap or raw labels. Per-association recoverable bind failure drops before publish/credit and increments bind_drops, no replay; do not claim actual forced exhaustion (normal actual bind_drops0). Dangling marker runtime fail closed retained. `UdpConfigSmoke.py` and existing `UdpSmoke.py` actual Mac Wang1.0.10 green; Linux link only, no perf claim.

- Optional version2 trusted Merkle rows exactly12 fields: existing6 + identity length/relative proof sidecar/lowercase root + gzip length/proof/root (all three `-` if no gzip). 64KiB whole selected chunk + bounded ≤47 siblings (fixed32B each), authenticate before same owned slice sent, first failure503/late close only prior verified prefix, no unverified variant fallback, two held descriptors per slot, HEAD/preflight metadata not whole file, explicit root not publisher authentication or immutable snapshot. Read `docs/ASSET-INTEGRITY.md`; use `tests/AssetMerklePolicy.test.wang` VM/native and `scripts/StaticIntegritySmoke.py` actual local independent tiny oracle. Linux pending; do not generate giant test files.

- Mac verified read-only Wang sidecar operator CLI `src/MainAssetMerkle.wang`: `generate relativeAsset` returns bounded canonical JSON root/length/sidecar_hex; `verify relativeAsset relativeProof length root` recomputes exact full tree and compares every sidecar byte. 64MiB input cap/65,568B packed tree, 64KiB reads, generate/verify never write. Explicit generate-to SOURCE DEST atomically creates only a new proof through Wang090eaf29 checked binary no-replace; no implicit manifest write or overwrite. Agent verifies against explicit trusted root before publishing versioned manifest. See `docs/ASSET-INTEGRITY.md` and `AssetMerkleToolSmoke.py`; native tool/gateway independent small oracle actual, Linux pending; actual Mac bounded generate-to exact concurrent winner verified, no TB generator yet.

- Fixed HTTP1 Connection nomination deliberately fail-closes when actual matching field is not already known hop-only or request spoof-filtered; custom extension nominations with present fields rejected to prevent arbitrary end-to-end auth/cookie/CSP/cache/representation policy erasure. Framing/Host/Connection/Trailer forbidden regardless presence, unknown absent token tolerated, valid repeats case-insensitive. Actual Mac ConnectionNominationSmoke.py request400/no origin, response502/no leak/replay, regular end-to-end unchanged, malformed2xx HEAD fails and recovers; event/serial adjacent actual and VM/native9/9, secure/mux/static strict-source only, Linux pending. Do not relax to generic HTTP extension proxy without reviewed explicit policy.

- MainTlsEvent opt-in: extra --tls-route HOST|PATH|UPSTREAM|NAME|CA[|RATE|BURST], default trusted route plus max3 extras, fixed loopback numeric endpoint and unique host/path. Individually explicit CA/name configured before bind and selected by route; no pooling/plain mixed/weighted/reload/active health, no fallback/replay; max16 one-sided/8 dual. Actual Linux Kiri isolated Go A6/B6 separate trust, negatives and recovery/drain; WSS dual/ingress actual pass; initial adjacent HTTP1 22s combined timeout then targeted original40s full PASS. Mac VM metadata check occupied/no network18 invalid. Use RunTlsRouteGate.sh with explicit frozen compiler/trusted archive, guest-only ephemeral keys; check Kiri idle, no performance claim.

- Shared MuxRequestPolicy exact bounded TLV16/32, max16KiB/128 fields, pseudo uniqueness/order and exact path/query grammar, explicit identity/forwarded/override denial before origin. Late ordinary end-to-end metadata forwarded unchanged except framing/routing/auth/hop/cookie/conditional/content processing/control fields and duplicate digest/gRPC singleton. H2 valid framing policy refusal uses CANCEL8 (not protocol error); original PROTOCOL_ERROR caused Go client retirement, corrected actual one origin both modes. Prior bytes may already arrive; no second status, replay, semantic digest/auth assurance. H3 actual separate same-stack policy proof also passed20 invalid zero UDP and late both-directions reset/no spoof+digest same session/3 business, not independent interoperability.

- Grouped Linux secure acceptance driver scripts/RunPendingSecureLinuxAcceptance.sh selects only tls-route, tls-regression, tls-http1-regression-only, h2-policy or h3-policy. Requires explicit verified frozen compiler hash, exact archive source commit and owner-approved current idle Kiri, no network/key mounts/pulls, offline Rust archives, post-build idle/clone hash checks. Candidate source hashes printed; do not infer public source from dirty checkout. Actual staged TLS/H2/H3 gates above.

- Raw TCP tunnel first-flag --check-config exact bounded structured dry-run (no bind/connect/write/labels, bind_verified/network_verified false), unique flags, fixed loopback/nonself and slot/windows/deadline/metrics/drain limits. No-follow drain marker must be absent startup; dangling/nonregular/error runtime fail closed retained. Actual Mac TunnelConfigSmoke.py and TunnelSmoke.py pressure/FIN/idle/forced pass. Actual occupied legacy TcpListen traps; do not imply graceful bind recovery. Linux pending.

- Mac current stable TCP diagnostic only: build bench/GameTunnelGate.go and run game-profile profile-mac <exact tunnel> <new owned scratch sample path>. Samples only the fixture-created exact PID during bounded 32-peer real stalled pressure, 3s/1ms; no root privileges/name lookup or other process sampling. Actual stable65f34bc/b0f, 2021 wall stacks poll1540/recv259/send132, getter/bytes tiny; blocked time included, not on-CPU profile or QPS. See bench/README.md; prioritize measured persistent readiness/syscall I/O work after core coordination rather than speculative scan micro-tunes; no raw sample publication.

- Persistent readiness remains an explicit opt-in, not the portable default. Read
  `docs/READINESS-OWNER-DESIGN.md`; the isolated Linux C proof
  `bench/epoll-owner-proof/README.md` actually verified 64/64 socket and
  owner close wakes, exact same owned FD recycle64/64 and FD8→8. Do not
  substitute this for checked Wang AOT support or a gateway benchmark.

- Linux x64 / Apple arm64 explicit persistent readiness gateway: `src/MainTunnelReady.wang`,
  Wang core `a9bc9476` (initial Linux `65e6d65f`), same config/Slot windows as portable default.
  `--check-config` adds `readiness_backend: epoll` or `kqueue`, `readiness_verified:false`; no bind/connect, no
  platform fallback. Actual independent Go `ready-gate` and mirrored
  `ready-ab` (candidate,current portable,original portable,Go): CPU mean
  35.06% vs58.81%, active mean26,859 vs23,559 but noisy, Go45,491.
  Keep portable default, no production or throughput parity claim. Read
  `bench/README.md` exact receipts before repeating or optimizing.

- The optional own-child GNU libc diagnostic `bench/TcpReadyLibcCounters.c`
  + `GameTunnelGate ready-trace` uses only exact disposable synthetic
  child preload/counter page; never attach to user processes, use system
  preload or record payloads. Actual established phase: portable 62 poll
  records/wait, epoll zero ctl mutations; both exactly 2 recv+2 send and
  ~2 readiness waits/message, 0 retry/error. Go direct syscalls not counted;
  timings under interposition are not throughput evidence. See exact receipt.

- Apple arm64 readiness prototype actual C proof
  `bench/kqueue-owner-proof/README.md`: same bounded native owner and
  64/64 close/reuse gates, FD4→4, merged kqueue filters, bounded EINTR and
  true half-close/full HUP. The later integrated Wang a9bc9476 and actual
  Mac gateway config/256KiB duplex/2MiB stalled/FIN/drain passed separately;
  Intel Mac/Win/VM/WBC unsupported, no Mac throughput claim. See design receipt.

- Shared WS/WSS bounded first-flag `--check-config` uses
  `WebSocketConfig.wang`: no bind/connect/write, repeated distinct
  Origin only; duplicate scalar/empty or stale marker refused. WSS regular
  explicit cert/CA/key metadata≤16KiB, private mode and complete dual trust
  cap8, `tls_validated:false` (not crypto/held descriptor proof).
  Runtime no-follow dangling/dir marker drains fail-closed and retained.
  Actual Mac WS config/upgrade and Linux native WSS config/drain+dual
 256KiB/close_notify/trust/no replay passed, guest-only certificate fixture.

- Shared TLS held material `TlsFiles.wang` used serial/event HTTP1 and WSS:
  Wang63487788 private same-descriptor euid/mode/ACL and bounded exact
  owner read≤16KiB; public cert/CA exact held bounded EOF/size. Always close,
  wipe local key bytes after handoff (do not clone for var borrow), no path
  stat/whole-read fallback. Actual Mac loader1/1 each VM/WBC/native +72
  repetitions, guest-only Linux six ACL/foreign UID/linked CA denials and
  all affected serial/dual HTTP1/WSS actual gates. No all-memory/immutable
  snapshot/security signoff. H2/H3 reuse separately.

- H2TLS/H3 now reuse same held TLS material loader too: H2 local trust
  config/SNI syntax before private read, immediate direct key wipe after
  server config; H3 wipe immediately after H3Listen before serving.
  Separate actual guest ACL/foreign UID/linked CA startup negatives and
  independent Go H2 / same-stack H3 real multiplex/trailer/reset/trust
  passed. No independent H3 implementation or broad production claim.

- Published Linux x64 native functional cohort: `scripts/RunPublishedLinuxAcceptance.sh all`
  (or `static-pressure` only after affected test change). Exact frozen compiler/public
  archive, cached image Python3.11.2, no pull/install, network-none/read-only,
  1CPU256MiB/tmpfs64MiB, explicit idle coordination. 16 original PASS, two
  tests expected stall but Linux queued entire1MiB; corrected only two
  physically sparse8MiB≤128KiB, asserted incomplete bytes and reason, both
  actual PASS. Do not claim original18/18, secure VM/TLS/H2/H3 or overall
  platform/performance. See `docs/PUBLISHED-LINUX-ACCEPTANCE.md`; no broad
  repeat until feature closure.

- All TCP entrypoints require checked Wang `db54b244` `Net.TryTcpListen`:
  occupied listener bounded AddressInUse exit2, no Trap/no labels/origin,
  explicit acquired TLS provider cleanup; H2 RunWith returns status before
  owner shutdown. Actual Mac plain/static/tunnel/ready/WS5 and native Linux
  TLS serial/event/WSS dual/H2C/H2TLS5, original listener intact then fresh
  bind, H2 idle drain exit0; adjacent Mac kqueue both FIN. H3 UDP unchanged.
  Reproduce exact [startup receipt](../../../docs/TCP-LISTENER-STARTUP.md).
  Normal gateway no user C FFI or explicit archive; the older startup receipt
  predates stock0 enforcement. The new official Linux x64 provider has its
  separate exact stock0 H1/H2/H3 receipt; do not relabel historical tests.

- Current secure stock0 public core `72c7ea10`: exact direct clean8/8 (5 outputs and 3 negatives), independent Go H1/TLS1.3+H2 TLS/ALPN/credit/duplex/cancel, H3 same-stack drain/32KiB/marker. See [stock secure gate receipt](../../../docs/STOCK-SECURE.md). Normal runner consumes verified *prebuilt* peer manifest (optional explicit `PrepareStockSecurePeers.sh` uses existing offline Go only for test peers, never user native build). `--build-only` uses empty PATH and isolated HOME/WANG_HOME; no Cargo, user archives or hosted fallback.

- Apple secure stock0 current bounded actual `495e8e7f`: exact signed Mach-O
  H1 independent Go TLS1.3/32KiB, H2 independent Go one TCP/256KiB/held-fast/
  trailers/reset/wrong trust/ALPN/plaintext no replay, H3 same-stack
  32KiB graceful/forced/stale/dangling marker with exact fixture exit0.
  New `scripts/RunStockSecureAppleAcceptance.sh` cold source archive
  build-only all four artifacts byte-identical to independently actual
  receipts, targeted H1 runner actual. Exact prebuilt optional offline
  `PrepareStockSecureApplePeers.sh` peer manifest reproduced bytes; no user
  Go/Python/CC/SDK/archive/hosted dependency. H3 test-only relative scratch
  and Bash3 trap adaptation retains exact protocol assertions; no filesystem
  permission weakening. Apple other gateway modes, Win secure, mixed
  GUI+secure, independent H3 and throughput not claimed. See [receipt](../../../docs/STOCK-SECURE.md#physical-apple-arm64-stock0-secure-receipt-and-runner).

Current canonical primary Mac source: all 13 `src/Main*.wang` entrypoints, two H3 probes and API generator strict ownership checked (compiler `1975465df82c77aa5a1f0f45088ec0c3f355f11a955b85b089da4dc1e821930b`, `CWANG=0`), 67/67 affected source VM tests and small independent loopback H1 reuse, duplicate Content-Length refusal before upstream dispatch, reset POST exactly once/no replay. Reproduce with `python3 -B scripts/CanonicalSmoke.py <reviewed Wang compiler>`. H2/H3/TLS/other target and benchmark receipts below are historical source-specific evidence, not re-run or promoted to current production qualification. No external endpoint, paid traffic, real credential or throughput claim.


- Use exact official Wang 1.0.11 scoped target package and wang-toolchain.toml; no version or CWANG fallback. Canonical generic declarations use List<T> = ....
- Optional persistent MainTunnelReady.wang one owner supports slots1..127 (default32), portable1..32. Before any per-slot Step, parse only the returned compact prefix and validate full exact registered logical socket, slot, legal interest-masked readiness and no duplicate. Keep listener terminal failure fail-closed and preserve independent FIN/backpressure. Config-only reports checked record count and payload window bytes; use TunnelConfigSmoke.py <binary> kqueue|epoll and TunnelSmoke.py <binary> --persistent only on isolated loopback under authorization. Scope and future bounded shard/queue strategy in docs/ReadinessScale.md; no 10k or throughput guarantee, no one thread per connection.

- Raw tunnel optional `--lazy-windows 1` starts with zero-length payload arrays, reserves the final 64KiB direction buffer on first eligible recv attempt (even EAGAIN/EOF), direct receive/no extra copy, retains until explicit inactive owner retirement. Fixed default and WS/WSS factories unchanged. `--check-config` lazy reports startup0 and maximum payload ceiling separately; actual Linux x64 one-slot FIN both directions and measured capacity only, 32/127 caps virtual. Use only `tests/TunnelLazyWindows.test.wang` and `scripts/TunnelLazySmoke.py` with portable/persistent entrypoint for this gate. No real throughput/RSS or other transport claim.

- WebSocket bounded header parsing preserves existing strict grammar and opaque colon-rich values. Preflight CRLF/field count, start-line and relevant comma caps before splitting; direct offer selection compares ASCII bytes without token substring allocation, no new direct cap. Run only `tests/WebSocketBoundedFields.test.wang` in affected source/WBC/native and isolated plain native `scripts/WebSocketBoundedFieldsSmoke.py`; actual Linux loopback scope, WSS strict-only, not TLS/RSS/throughput. See docs/WebSocketHandshakeBounds.md.

- Optional authenticated HTTPS route subscription: `SubscriptionPolicy.New` owns detached versioned bytes; `SubscriptionFetch.Refresh` accepts an explicitly trusted numeric endpoint, separate TLS name/DER CA, strict target and bounded deadline. One native GET, no redirect/replay/downgrade, valid 200 fixed CL ≤8192 with no Content-Encoding, shared route policy; previous snapshot preserved. Snapshot selection is not active gateway publication. Use exact scoped README evidence, selected policy/rate cases and tiny independent TLS fixture, not a whole gateway suite.
- New raw TLS tunnel entry `src/MainTlsTunnel.wang` is an independent opt-in fixed loopback listener and authenticated no-ALPN upstream, never an automatic fallback or arbitrary forward proxy. Retained separate ciphertext/application windows, full-duplex readiness and verified close_notify semantics passed the independent local Mac 1.1.0 scoped fixture `bench/RawTlsTunnelGate.go` (nine modes/four invalid CLI controls; prior pressure assumption red corrected with observed incomplete 507,904/524,288 bytes). Use `pressure-tail` for only that group after relevant fixture changes, never infer all-target qualification; no public endpoints/real credentials, no user OS VPN state, no production all-target or throughput claim. Go is a developer peer only, never Wang runtime.
