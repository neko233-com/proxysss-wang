# proxysss-wang

An experimental Wang-native reverse proxy for web and game API workloads. It is not yet a replacement for the full Rust proxysss feature set.

```sh
../wang/target/debug/wang build-bin src/Main.wang --backend native --no-plugins -o build
./build/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:3000 --host localhost --path /api --mode event --slots 16
python3 scripts/Smoke.py build/proxysss-wang
```

Source-built Wang 1.0.9 with `const`, PascalCase annotations, recoverable TCP windows and native nonblocking socket support is required. The listener prints `ready 127.0.0.1:PORT`; use an exact Host header (including port if configured). The initial entrypoint binds IPv4 loopback only and accepts one explicitly configured loopback origin. Ports are normalized numerically to forbid self-upstreams. The route matches a path segment boundary. No runtime-selected destinations, DNS, CONNECT, upgrade, or open forward proxy. The origin is trusted and receives a rewritten Host and validated X-Forwarded-Host/Proto, but no asserted client IP. The gateway is a single-request-per-connection, fixed-slot nonblocking HTTP/1.1 implementation using statically linked Wang native networking. The opt-in event loop (`--mode event`) preallocates 16 reusable frames (`--slots 1..32`), each with one bounded receive buffer, header output and metadata slots: 16 KiB header, 256 KiB body, bounded deadlines, explicit Content-Length, HEAD, 204, 304. Transfer-Encoding, duplicate Content-Length/Host, folded headers, forbidden control bytes, unsupported targets, ambiguous encoded and parameterized path segments, malformed upstream framing and excess bytes already read are rejected. Both sockets close after each exchange, so later pipeline bytes are never interpreted as another request. Hop-by-hop and spoofable routing identity headers are removed; repeated end-to-end response headers are preserved. No TLS/public ingress yet. Body windows are sent directly without per-request body copies. The rotating event loop allows up to eight accepts per round, at most 64 KiB progress per slot step, bounded readiness waits to the nearest absolute phase deadline, and write interest only while data is pending, and no per-client threads. Origin open remains synchronously bounded at 100 ms and only permitted to loopback IPv4. Readiness uses `Net.TcpPoll` and a single preallocated caller-owned record window. Serious production use still requires asynchronous connect, security and sustained validation. The default `--mode serial` preserves the verified blocking baseline until the opt-in event mode passes the performance gate.

## Verification

```sh
../wang/target/debug/wang test tests --strict --quiet -j 1
../wang/target/debug/wang test tests --strict --quiet --native -j 1
```

The synthetic loopback smoke also checks binary bodies, HEAD, 204, repeated Set-Cookie, route rejection, malicious framing, upstream failure and response truncation. No live traffic, secrets or paid calls. See [API and limitations](docs/API.md) and [PLAN](PLAN.md).

## 中文

这是 Wang 原生 HTTP 反向代理的最小可验证版本，重点是 Web 与游戏服务端。仅监听回环地址、固定上游，按 Host 与路径边界路由；转发二进制请求和响应，处理 HEAD、204、304；拒绝歧义长度、非法首部、编码路径歧义和恶意转发标识。当前仅 HTTP/1.1 短连接、有限缓冲；默认串行基准；`--mode event` 启用 16 个预分配连接槽、就绪等待、非阻塞状态机与轮转调度，尚不支持公网/TLS/HTTP2/UDP/WebSocket/脚本。不得作为生产公开网关部署。Rust 原仓库未改动。
