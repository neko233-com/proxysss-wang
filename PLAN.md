# Wang gateway parity plan

- [x] Independent project; upstream Rust `neko233-com/proxysss` main observed `ff232396937f09bca33e7d4524086831c85e5df4` is a contract/performance comparison, not copied or modified.
- [x] Native macOS baseline, bounded HTTP/1.1 bytes, exact host and segment path route, fixed loopback origin, failure isolation and synthetic smoke.
- [x] Fixed reusable frame parser: VM/native 4/4 on exact production parser; numeric self-loop guard; allocation-free monotonic timing.
- [x] Static Linux x64 serial gateway: Linux musl cannot dynamically load `libc.so.6` from the initial FFI-based TCP transport (`f626761`); replacement using recoverable native APIs passes Mac ownership, native/VM parser tests 4/4 each and actual localhost smoke; Kiri 5,000 sequential replies and fixed 5,672 KiB RSS with zero cgroup OOM; comparison C=1/8/32 all zero errors (see bench evidence).
- [ ] Fair baseline benchmarks with exact artifacts, fixed 1 KiB response, C=1/8/32 and matched connection life cycles. No Rust or nginx performance superiority claimed.
- [x] Fixed-slot event loop: native macOS slow client isolation, bounded cap, timeout and reuse; serial comparison mode retained.
- [x] Initial event loop Kiri: slow-client isolation, timeout and stable 15,332 KiB RSS for 5,000 requests. C=1/8/32: 348/2166/15420 req/s; low-concurrency performance gate failed. Keep serial default.
- [ ] Readiness-driven event mode with `Net.TcpPoll`, then exact Kiri performance/RSS and fairness; asynchronous connect, longer load and resource/FD acceptance. No unlimited per-client processes or threads.
- [ ] Zero-copy or bounded streaming HTTP body forwarding, chunked framing, persistent connection pools and WebSocket upgrade with protocol invariants.
- [ ] Strict multi-route configuration, hostname/path normalization policy, explicit origins, graceful reload and health/weighted routing. Add access logs without credential/body disclosure.
- [ ] TLS termination and upstream trust, HTTP/2/3 where justified, TCP/UDP forwarding, rate/connection/memory limits, security review and adversarial tests.
- [ ] Static sites/ranges, caching, compression, optional scripts/plugins, administration/observability; compare Rust configuration and deployment semantics.
- [ ] Production Linux x64 acceptance and sustained resource/throughput validation; Windows/macOS parity second. No deployment or release before security and reliability gates.
