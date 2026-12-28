# proxysss-wang

An experimental Wang-native reverse proxy for web and game API workloads. It is not yet a replacement for the full Rust proxysss feature set.

```sh
../wang/target/debug/wang build-bin src/Main.wang --backend native --no-plugins -o build
./build/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:3000 --host localhost --path /api
python3 scripts/Smoke.py build/proxysss-wang
python3 scripts/PoolSmoke.py build/proxysss-wang
```

Source-built Wang 1.0.9 with `const`, PascalCase annotations, recoverable TCP windows and native nonblocking socket support is required. The listener prints `ready 127.0.0.1:PORT`; use an exact Host header (including port if configured). The initial entrypoint binds IPv4 loopback only and accepts one explicitly configured loopback origin. Ports are normalized numerically to forbid self-upstreams. The route matches a path segment boundary. No runtime-selected destinations, DNS, CONNECT, upgrade, or open forward proxy. The origin is trusted and receives a rewritten Host and validated X-Forwarded-Host/Proto, but no asserted client IP. The gateway is a fixed-slot nonblocking HTTP/1.1 implementation using statically linked Wang native networking. The default readiness-driven event loop (`--mode event`) preallocates 32 reusable frames (`--slots 1..32`), each with one bounded receive buffer, header output and metadata slots: 16 KiB header, 256 KiB fully buffered body lane, event Content-Length cap 64 MiB with larger bodies streamed in reusable 64 KiB windows, bounded deadlines, explicit Content-Length, HEAD, 204, 304. Transfer-Encoding, duplicate Content-Length/Host, folded headers, forbidden control bytes, unsupported targets, ambiguous encoded and parameterized path segments, malformed upstream framing and excess bytes already read are rejected. Event mode supports downstream HTTP/1.1 keep-alive (up to 64 exchanges per client) and sequential FIFO pipelining with a fixed 16 KiB+4 read-ahead carry. An explicitly closing request with surplus is rejected; the 64th response advertises close and discards any following pipelined bytes. By default the origin closes after every exchange. Optional event `--origin-pool 1..32` enables bounded idle origin reuse; `0` (default) disables it. Reuse requires a fully framed response without `Connection: close`, an idle nonblocking probe with no unexpected bytes, at most 64 exchanges per origin and expiry after 2.5 seconds. No automatic replay on any failure. Chunked transfer is not implemented yet. Event bodies larger than 256 KiB stream through a fixed buffer, with exact declared-length reads, read/write backpressure, and no body-sized allocation. Once any streamed response is sent, a late upstream truncation closes the client socket instead of emitting a second status; incomplete streamed uploads close the origin and return an error, with no automatic replay. Idle persistent connections close after a bounded 2.5 s wait; partial request timeout sends 400 and closes. Serial mode remains one buffered exchange per client, capped at 256 KiB body. Hop-by-hop and spoofable routing identity headers are removed; repeated end-to-end response headers are preserved. No TLS/public ingress yet. Body windows are sent directly without per-request body copies. The rotating event loop allows up to eight accepts per round, at most 64 KiB progress per slot step, bounded readiness waits to the nearest absolute phase deadline, and write interest only while data is pending, and no per-client threads. Event origin open is asynchronous (`Net.TryTcpOpenStart`/`Finish`), with WRITE readiness and a 100 ms connect deadline inside the exchange deadline; only loopback IPv4 is permitted. Readiness uses `Net.TcpPoll` and a single preallocated caller-owned record window. Serious production use still requires chunked framing, further pool interoperability/security and sustained validation. Use `--mode serial` to retain the verified blocking baseline when minimizing RSS is preferred. The benchmarked event configuration is the default 32-slot mode.

## Verification

Kiri isolated Linux x64 (emulated; fixed 1 KiB origin response, connection close, short loopback sample) found the 32-slot readiness candidate at 6,917 / 15,443 / 16,540 requests/s at C=1/8/32, versus 6,279 / 13,361 / 13,684 for the same-run minimal Go reference, with zero errors. RSS stayed about 15 MiB over 5,000 successful sequential requests; prior serial RSS was 5.54 MiB. The serial reference was slightly faster at C1 in its separate run. See the [exact benchmark receipt](bench/README.md); this is not a sustained workload, nginx comparison, physical x64 or full Rust proxysss feature parity.

Kiri 隔离 Linux x64 模拟环境、小响应、短连接实测：32 槽就绪模式 C1/8/32 为 6,917 / 15,443 / 16,540 QPS，同轮 Go 参考为 6,279 / 13,361 / 13,684，零错误。5,000 顺序请求期间 RSS 约 15 MiB；串行基准约 5.54 MiB。低并发且重视内存时可选串行模式。该测试不代表生产长期负载、物理 x64 或完整 Rust/nginx 对比。


```sh
../wang/target/debug/wang test tests --strict --quiet -j 1
../wang/target/debug/wang test tests --strict --quiet --native -j 1
```

The synthetic loopback smoke also checks binary bodies, HEAD, 204, repeated Set-Cookie, route rejection, malicious framing, upstream failure and response truncation. No live traffic, secrets or paid calls. See [API and limitations](docs/API.md) and [PLAN](PLAN.md).

## 中文

这是 Wang 原生 HTTP 反向代理的最小可验证版本，重点是 Web 与游戏服务端。仅监听回环地址、固定上游，按 Host 与路径边界路由；转发二进制请求和响应，处理 HEAD、204、304；拒绝歧义长度、非法首部、编码路径歧义和恶意转发标识。当前支持 HTTP/1.1 下游长连接（每连接最多 64 次顺序请求）与有界流水线，固定 16 KiB+4 前读缓存；上游默认短连接；可选 `--origin-pool 1..32` 固定空闲连接池，响应边界完整才允许复用，每连接最多 64 次交换，空闲 2.5 秒回收，无自动重试；事件模式支持 256 KiB 以上固定长度流式体（64 MiB 声明上限、64 KiB 复用窗口），串行模式保持 256 KiB 缓冲。尚不支持分块编码。空闲 2.5 秒关闭；默认 32 个预分配连接槽，就绪等待、非阻塞状态机与轮转调度；`--mode serial` 保留低内存串行模式，尚不支持公网/TLS/HTTP2/UDP/WebSocket/脚本。不得作为生产公开网关部署。Rust 原仓库未改动。
