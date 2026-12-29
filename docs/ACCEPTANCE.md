# Final acceptance matrix / 最终验收矩阵

This is the feature-closed release checklist, not a declaration that production is ready. Consult [PLAN](../PLAN.md) and [exact receipts](../bench/README.md). Prior passing evidence refers to its recorded revision/compiler; rerun the combined gate after the final feature freeze. During development, run only affected tests. Use the user's source-built compiler, exact commit/hash, local or isolated Kiri Linux x64 (no GitHub Actions, public network, credentials, or paid services), bounded jobs, sequential Kiri lanes and owned scratch cleanup.

## Current functional gates (prior receipts)

| Scope | Final commands/fixture | Prior verified scope |
|---|---|---|
| Strict HTTP framing, chunks/trailers, traffic policy and health, WS and UDP policies | For each `tests/*.test.wang`: `wang test FILE --strict --quiet -j 1`; same `--native`. | Focused VM/native affected tests passed |
| Plain HTTP native event + serial | `wang build-bin src/Main.wang --backend native --no-plugins -o build/accept-http`; `Smoke.py`, `ChunkSmoke.py`, `TrailerSmoke.py`, `PolicySmoke.py`, `PoolSmoke.py`, `RouteSmoke.py`, `WeightedOriginSmoke.py`, `MultiRateSmoke.py`, `HealthSmoke.py`, `ActiveHealthSmoke.py`, `DrainSmoke.py` with built path | Actual Mac and bounded Linux gate receipts, strict framing, stream/pipeline, pools, route policy, passive health and marker drain; active HEAD and weighted Mac plus independent Linux x64 grouped held-probe/no replay/recovery |
| Raw TCP native | Build `MainTunnel.wang` into distinct dir; `scripts/TunnelSmoke.py BINARY` | Real pressure, idle, both FIN orders, forced marker drain |
| Plain WS native | Build `MainWebSocket.wang`; `scripts/WebSocketSmoke.py BINARY` | Real 128KiB/Origin/handshake/FIN |
| UDP native | Build `MainUdp.wang`; `scripts/UdpSmoke.py BINARY` | Real exact egress/source/credits/truncation/zero/expiry/quarantine/stop |
| Linux static weighted+active | Build `Main.wang --backend native --no-plugins --target linux`; compile `bench/WeightedGate.go` to static Go/Linux x86_64; run loopback Kiri 1CPU/128MiB timeout40s. | Exact grouped weighted 15/5, rate deny/no replay, active/passive recovery/held probe, all-down503 passed |
| Linux static TCP/WS/UDP | Freeze compiler; native `--target linux` builds of 3 entrypoints into owned distinct dirs. Offline `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build` for `bench/GameTunnelGate.go` (tunnel, ws) and `bench/UdpGate.go` (udp). Run cached Ubuntu Kiri loopback only with 2CPU/384MiB game cap and 1CPU/128MiB UDP cap. | Independent exact Linux packet/stream and WS/FIN gates passed, game fixture includes matched performance |
| TLS HTTP static | `bash scripts/RunTlsGate.sh`, then `--event`, `--listener`, `--dual`, `--drain` at freeze. These build explicit offline TLS archive, use temporary certs and bounded Kiri. | Actual Linux serial/event/upstream/ingress/dual/marker gates passed in separate receipts |
| Dual TLS/H2 static fixed route | `bash scripts/RunH2TlsGate.sh` with exact trusted combined archive/compiler. | Actual independent Linux x64 Go TLS1.3 ALPN h2 both sides, one TCP each, 256KiB multiplex/trailers/reset/rejection, 5 upstream negatives one TCP/zero app/no replay; affected clear gate passed |
| H2C static fixed route | `bash scripts/RunH2Gate.sh` with exact trusted explicit archives and compiler. | Actual independent Linux x64 Go client + origin, one TCP each side, held/fast multiplex, 256KiB duplex, trailers, rejection, cancellation and no replay |
| WSS static ingress and dual | `bash scripts/RunTlsGate.sh --wss-dual` runs both modes and upstream negatives from one archive. | Actual exact TLS/WS both peers, 256KiB, close orders, failed CA/name/cleartext, origin policy |

For all Python fixtures run with `PYTHONDONTWRITEBYTECODE=1`; do not keep large generated test data, binaries or keys. The existing `scripts/RunTlsGate.sh` is intentionally offline and uses bounded Kiri. Do not execute unrelated full suites at each incremental stage.

## Performance and remaining gates — not completed

- Plain HTTP fixed-close benchmark: prior limited same-run 15s C32 Wang14,726 vs minimal Go10,634 QPS; no full Rust/nginx parity or production throughput signoff.
- Persistent TCP/game: revised 32-peer bounded pressure fixture `bench/GameTunnelGate.go` requires two real stalled producers that remain incomplete through timing, 32MiB per slow peer from fixed reusable 64KiB pattern; optional third baseline binary argument mirrors baseline/candidate/Go. Latest eager send candidate +31.0% vs matched Wang baseline, still 31.6% below same-run Go; gate failed. No extrapolation to WSS/TLS.
- UDP mixed peers: `bench/UdpPerf.go relay [baseline-relay]` mirrors same measured source/packet/credit workload, 32 peers with one active/four low/27 idle and post-idle original source; latest cached readiness +49.5% versus baseline, still 36.5% below same-run Go, variable host. Gate failed; Go reference does not implement expiry/quarantine outside timed scope. No public game traffic performance claim.
- WSS-specific marker/long soak, TLS mTLS/rotation and production public security audit still open; native Linux x64 emulation is not proof of Windows/macOS or physical hardware.
- General HTTP/2 including broader policies/malformed/pressure/graceful drain, HTTP/3, QUIC/DTLS, signal-based graceful drain, safe config reload, static/ranges/cache/compression, scripts/admin, production security and full feature/operational migration remain in PLAN. Do not claim them because a previous mode supports HTTP/1.1.
- The final release decision requires explicit per-contract evidence against a frozen source/CLI/build, exact failures retained, all worker processes and ephemeral files cleaned, and public main SHA verified after the user-authorized push. A finite staging plan does not mean 100% production stability.
