# Wang gateway parity plan

## Verified baseline

- [x] Independent local project. Public Rust `neko233-com/proxysss` main observed `ff232396937f09bca33e7d4524086831c85e5df4` is a contract reference, not changed or copied.
- [x] Bounded HTTP/1.1 byte-exact reverse proxy; exact host and path segment matching, one fixed loopback IPv4 origin, strict framing and failure isolation. Native macOS synthetic protocol smoke and 4/4 parser tests VM/native.
- [x] Static Linux x64 serial mode: replaced initial FFI failure with Wang native recoverable networking. Kiri 5,000 sequential requests all success, RSS 5,672 KiB, cgroup OOM counters zero.
- [x] Fixed-slot event loop slow-peer isolation, cap, deadline and slot reuse on Mac and Kiri. Initial timer-based event loop failed C1/C8 performance; retained historical evidence only.
- [x] Readiness event mode with caller-owned `Net.TcpPoll` records, bounded monotonic deadlines, rotating slot fairness, write interest only for pending output. Exact benchmark candidate `5ca0d17e7addc3110875b3649dbbed3b8f8408b0` with Wang `8883c00f`. Kiri C1/8/32 Wang 6,917/15,443/16,540 QPS vs same-run minimal Go 6,279/13,361/13,684; P95 .180/.830/3.100 ms vs .214/1.163/4.242 ms; zero errors; 5,000 requests RSS stable ~15 MiB; slow peer isolated. See [receipts](bench/README.md) for actual conditions. Default 32-slot readiness mode now matches the tested settings, `--mode serial` remains available with lower RSS.

## P0: production fundamentals

- [x] Downstream event-mode HTTP/1.1 keep-alive (64 exchange cap) and exact bounded FIFO pipeline carry, per-message/idle deadlines; Mac VM/native 5/5 and mixed GET/binary POST/HEAD, partial carry, cap, idle isolation and close smoke pass. Linux Kiri feature gate passed exact cf7ff1ab (64/65 cap, FIFO pipeline, 76 origin exchanges, slow peer 1.350 ms); old close sweep C1/8/32 7,217/15,310/16,474 QPS vs Go 5,933/13,359/13,567, zero errors. See bench receipt.
- [ ] Bounded upstream keep-alive pool, correct response framing/reuse, stale close handling and safe idempotent retry policy. No automatic replay of POST. Validate no cross-request bytes or ambiguous framing.
- [x] Event Content-Length body relay above 256 KiB with fixed 64 KiB receive/send windows, backpressure via alternating states, 64 MiB declared cap, exact remaining counts and per-phase deadlines. Mac 300 KiB synthetic early producer/consumer gates, binary fidelity, pipeline/keepalive tails, late truncation close, oversized declaration and previous 5/5 parser/smoke pass; exact Kiri gate pending. Small buffered lane retains prevalidated 502 on truncated responses. No body-sized allocations or automatic replay.
- [ ] Strict chunked-transfer parser/relay and trailer policy, malformed chunks, bounded metadata, no CL+TE ambiguity; further streaming backpressure, deadline and cancellation acceptance.
- [x] Event async connect start/poll/finish with owned pending handle, WRITE readiness, 100 ms connect deadline and cancellation by closing the handle; Wang a21cc046 VM/native + Kiri runtime tests. Mac event gateway smoke and exact Kiri 03b290a2 reset/refused 502, four parallel pending 502 in 106.685ms and abandoned client deadline cleanup (FD11→11, OOM0) passed. No claim immediate cancellation on client disconnect. Serial retains recoverable bounded blocking open.
- [ ] Native readiness scale: first measure handle lookup/dup/poll syscall costs; evaluate epoll (Linux), kqueue (macOS), IOCP (Windows) with ownership-safe registration and stale completion rejection, not unconditional platform abstractions. Structured coroutine task cancellation, deadline timer queue, bounded admission and fair scheduling; compare against current fixed-slot reference with equivalent byte/framing contract.
- [ ] TLS termination and verified upstream TLS (certificate/SNI/trust, bounded handshake, expiry and rotation; no bypass); security review before any non-loopback listener. Explicit host/path/config validation, virtual-host routing, reload with rollback and scoped config permissions.
- [ ] Rate and connection limits (per route/peer, max headers/body/in-flight, handshake/idle budget), bounded failure behavior, no secret leakage. Test malformed/duplicate headers, abusive slow peers, reset, backpressure and overload with small controlled samples.
- [ ] Observability: structured logs excluding credentials and bodies; request ID handling, counters, latency buckets, current/peak connections, errors/timeout/overload, memory and FD counts; local health and readiness. Avoid unbounded labels or per-request retained state.
- [ ] Sustained Linux x64 load and mixed keepalive/streaming acceptance with exact artifacts, matched Go and real Rust proxysss/native nginx where feasible, fixed source/settings, RSS/CPU/FD and tail latency. No production parity inferred from current short emulated loopback test. Windows/macOS/mobile policy separately.

## P1: protocol and operation

- [ ] HTTP/2 (multiplexing, per-stream flow control, HPACK bounds, cancellation); HTTP/3/QUIC only after TLS and HTTP/2 correctness / review, use mature interoperable primitives, not handwritten crypto. Validate interoperability and resource caps before performance claims.
- [ ] WebSocket bounded duplex forwarding and TCP/UDP routes with explicit destinations, idle limits, backpressure and authorization. No open relay.
- [ ] Multi-route pools, health/weighted routing, bounded retries, graceful drain/reload; static sites/ranges, caching and compression with explicit resource budgets.
- [ ] Optional scripts/plugins and administration only after sandbox, audit permissions and configuration safety are defined. Rust YAML/configuration/operations migration checklist; no full nginx/Rust replacement claim before contract and acceptance gates.

No public deployment, release, GitHub Actions or paid service is authorized by this checklist. 本阶段只验证回环负载，后续优先连接复用、流式转发、真异步连接、TLS、限流与可观测性；未经安全验收不开放公网。
