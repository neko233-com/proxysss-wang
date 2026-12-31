# Agent workflow

Before modifying or using this project, read the repository skill at [.agents/skills/proxysss-wang/SKILL.md](.agents/skills/proxysss-wang/SKILL.md). Read [PLAN.md](PLAN.md) for current checked contracts and [bench/README.md](bench/README.md) for exact receipts. The verified feature scope is intentionally narrower than production proxysss.

Develop on the user-approved main checkout, preserve unrelated edits, validate only the changed contract until the integrated release gate, update evidence, and push each verified stable stage when authorized. Prefer explicitly authorized free standard public runners for actual qualification; bounded local fixtures only when authorized. Do not use paid/larger/private-minute infrastructure or repeat unrelated full gates.

## Native toolchain policy

Use the exact official Wang 1.0.11 target package from wang-toolchain.toml (external version declaration until native enforcement exists). Verify target archive/sums/receipt and compiler identity. Do not silently use an older Wang or a different backend.

All ordinary validation must explicitly use `CWANG=0`, including VM/WBC/native, build, and release verification. Do not silently retry with `CWANG=1`, download a compiler, or use installed C tools to hide a stock-provider failure. The current bounded stock providers do not establish full gateway compatibility. Report a rejected case as unsupported/pending and improve Wang. Official TLS/H2/H3/QUIC has initial verified Linux x64 musl stock0 (`72c7ea10`) and Apple arm64 (`495e8e7f`) providers; exact direct H1/H2/H3 actual receipts, other modes and Windows remain unverified. Use `scripts/RunStockSecureLinuxAcceptance.sh` or `scripts/RunStockSecureAppleAcceptance.sh` with exact target-specific prebuilt independent peers. H3 is same-stack only. No default maintainer tools/archives; `--build-only` does not require peers. Historical `CWANG=1` adapter drivers are disabled unless `WANG_EXTERNAL_PROVIDER_DIAGNOSTIC=1` is explicitly set, never default or proof of stock acceptance.

Persistent readiness changes: [ReadinessScale.md](docs/ReadinessScale.md). Default32, portable1..32, explicit native persistent1..127 only; validate exact owner registration identity/interest and compact prefix before connection steps, no generic scheduler or throughput claim.

## Text and protocol line endings

Handle LF and CRLF in repository text according to declared checkout rules; preserve raw bytes for byte-exact fixtures, binary data, hashes and signatures. Do not bulk-normalize a checkout. HTTP/1 wire header and chunk framing requires CRLF, not repository text normalization: bare CR/LF must never become accepted delimiters, and request/response body and pipelined carry bytes remain opaque and unchanged. Use small affected cases for split delimiters, malformed line endings, binary payload fidelity and origin isolation; record only actual verified scope, not inferred protocol or platform coverage.

- Wire framing regression: [WireLineEndings.md](docs/WireLineEndings.md). Direct parser bounds and exact CRLF sentinel are security checks, not a text normalization step. Run only the affected fixture and actual local Main gate; the scoped Mac 1.1.0 receipt does not migrate the declared 1.0.11 toolchain or establish Linux acceptance.

- [EventBuffers.md](docs/EventBuffers.md): event payload starts at one 64KiB window and grows only after checked buffered framing, with exact owned prefix/capacity and retirement shrink. Preserve full-small-body prebuffer policy, streaming/carry and serial/probe; TLS source check is not TLS runtime acceptance. Current max32 theoretical ~6.50MiB payload capacity, never infer RSS or throughput from capacity arithmetic.

- The opt-in `frame_capacity` line reports global owned frame data lengths at existing metrics cadence/final drain; keep the original `metrics` line unchanged and no default scan. Include allocated header bytes, exclude RSS/allocator/transient/other buffers. The tiny two-slot actual fixture (`scripts/FrameCapacitySmoke.py`) demonstrates capacity/cap/retire/fairness, not throughput. TLS and reload runtime remain separately qualified.

- Failure retirement check `scripts/FrameFailureRetirementSmoke.py`: one tiny owned local slot, partial-body abort and existing admitted upstream timeout, exact capacity reclaim/no replay. Do not change the scheduler or timeout policy to fit the fixture; preserve byte-identical source and only rerun affected cases.

- Raw TCP `--lazy-windows 1` is opt-in only; fixed default and WS/WSS factories remain. Allocate direct owned receive storage before first read attempt, no extra payload copy or per-segment allocation; release only after inactive/empty and readiness retirement, including failure/drain. Config ceiling is virtual; actual one-slot data capacity/FIN only, not RSS or throughput. `TunnelLaunch.Launch` gains `lazyWindows`; prefer its wrapper factory or explicit false for direct config literals. See [ReadinessScale.md](docs/ReadinessScale.md#opt-in-lazy-raw-tunnel-data-windows-linux-x86_64-scoped-actual).

- WebSocket handshake: validate complete CRLF and ≤100 breaks before line splitting; first colon only, existing token/space/comma caps before split; preserve colon-rich values and direct Response token-membership behavior (byte comparisons, no new offer cap). Affected tests `tests/WebSocketBoundedFields.test.wang` and tiny local `scripts/WebSocketBoundedFieldsSmoke.py`; WSS strict-only scope does not prove TLS runtime. No throughput/RSS claim. See [WebSocketHandshakeBounds.md](docs/WebSocketHandshakeBounds.md).
