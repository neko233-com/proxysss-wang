# Wang gateway parity plan

- [x] Independent project; upstream Rust `neko233-com/proxysss` is a contract/performance comparison, not copied or modified.
- [x] Native macOS baseline, bounded HTTP/1.1 bytes, exact host and segment path route, fixed loopback origin, failure isolation and synthetic smoke.
- [ ] Static Linux x64 gateway: Linux musl cannot dynamically load `libc.so.6` from the current FFI-based TCP transport; replace with recoverable Wang native networking APIs and verify identical smoke on Kiri.
- [ ] Fair baseline benchmarks with exact artifacts, fixed 1 KiB response, C=1/8/32 and matched connection life cycles. No Rust or nginx performance superiority claimed.
- [ ] Reactor/worker ownership and backpressure, bounded concurrency, deadlines/cancellation; no per-connection unbounded processes; measurable latency and peak memory.
- [ ] Zero-copy or bounded streaming HTTP body forwarding, chunked framing, persistent connection pools and WebSocket upgrade with protocol invariants.
- [ ] Strict multi-route configuration, hostname/path normalization policy, explicit origins, graceful reload and health/weighted routing. Add access logs without credential/body disclosure.
- [ ] TLS termination and upstream trust, HTTP/2/3 where justified, TCP/UDP forwarding, rate/connection/memory limits, security review and adversarial tests.
- [ ] Static sites/ranges, caching, compression, optional scripts/plugins, administration/observability; compare Rust configuration and deployment semantics.
- [ ] Production Linux x64 acceptance and sustained resource/throughput validation; Windows/macOS parity second. No deployment or release before security and reliability gates.
