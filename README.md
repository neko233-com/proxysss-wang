# proxysss-wang

An experimental Wang-native reverse proxy for web and game API workloads. It is not yet a replacement for the full Rust proxysss feature set.

```sh
wang build-bin src/Main.wang --backend native --no-plugins -o build
./build/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:3000 --host localhost --path /api
python3 scripts/Smoke.py build/proxysss-wang
python3 scripts/PoolSmoke.py build/proxysss-wang
PYTHONDONTWRITEBYTECODE=1 python3 scripts/RouteSmoke.py build/proxysss-wang
PYTHONDONTWRITEBYTECODE=1 python3 scripts/MultiRateSmoke.py build/proxysss-wang
PYTHONDONTWRITEBYTECODE=1 python3 scripts/HealthSmoke.py build/proxysss-wang
PYTHONDONTWRITEBYTECODE=1 python3 scripts/DrainSmoke.py build/proxysss-wang
python3 scripts/PolicySmoke.py build/proxysss-wang
python3 scripts/ChunkSmoke.py build/proxysss-wang
PYTHONDONTWRITEBYTECODE=1 python3 scripts/TrailerSmoke.py build/proxysss-wang
```

Source-built Wang 1.0.9 with `const`, PascalCase annotations, recoverable TCP windows and native nonblocking socket support is required. The listener prints `ready 127.0.0.1:PORT`; use an exact Host header (including port if configured). The initial entrypoint binds IPv4 loopback only and accepts explicitly configured loopback origins only. Ports are normalized numerically to forbid self-upstreams. The default route uses --host/--path/--upstream; repeat `--route "HOST|PATH|127.0.0.1:PORT"` up to seven times (eight total) for immutable virtual routes. Exact case-insensitive Host and longest path segment prefix win; duplicate normalized host/path pairs reject. The original request path is preserved, with Host rewritten to that route's fixed upstream. A persistent client may select different routes in FIFO order. No runtime-selected destinations, DNS, CONNECT, upgrade, or open forward proxy. The origin is trusted and receives a rewritten Host and validated X-Forwarded-Host/Proto, but no asserted client IP. The gateway is a fixed-slot nonblocking HTTP/1.1 implementation using statically linked Wang native networking. The default readiness-driven event loop (`--mode event`) preallocates 32 reusable frames (`--slots 1..32`), each with one bounded receive buffer, header output and metadata slots: 16 KiB header, 256 KiB fully buffered body lane, event Content-Length cap 64 MiB with larger bodies streamed in reusable 64 KiB windows, bounded deadlines, explicit Content-Length, HEAD, 204, 304. Event mode accepts only a single exact `Transfer-Encoding: chunked` coding; Content-Length plus Transfer-Encoding, duplicate framing/Host, multiple codings, nominated Transfer-Encoding, folded headers, forbidden controls, unsupported targets and ambiguous encoded/parameterized path segments are rejected. Event mode supports downstream HTTP/1.1 keep-alive (up to 64 exchanges per client) and sequential FIFO pipelining with a fixed 16 KiB+4 read-ahead carry. An explicitly closing request with surplus is rejected; the 64th response advertises close and discards any following pipelined bytes. By default the origin closes after every exchange. Optional event `--origin-pool 1..32` enables bounded idle reuse per origin, with total configured idle capacity <=32 across all origins; `0` (default) disables it. Reuse requires a fully framed response without `Connection: close`, an idle nonblocking probe with no unexpected bytes, at most 64 exchanges per origin and expiry after 2.5 seconds. No automatic replay on any failure. Chunked relay preserves validated raw size/data/CRLF wire segments with a fixed 64 KiB relay buffer, a 64 MiB decoded cap, 65,536 nonzero chunk cap and 1..16 hex digits per size. Bounded ASCII chunk extensions (token or quoted-string, 1024-byte size line) are validated and forwarded unchanged. Only a single Trailer header declaring unique Content-Digest and/or Repr-Digest is accepted with chunked framing. Both directions preserve validated opaque ASCII values exactly; the gateway does not verify digests. Undeclared, duplicate, framing/routing/auth/hop-by-hop or other trailer names, conflicting same-name initial fields, connection nominations, and trailer sections over 4096 bytes are rejected. TE on HEAD/204/205/304 responses remains rejected. Terminal zero plus the entire bounded trailer section is validated before any terminal bytes are forwarded; request read-ahead remains bounded and FIFO. Event bodies larger than 256 KiB stream through a fixed buffer, with exact declared-length reads, read/write backpressure, and no body-sized allocation. Once any streamed response is sent, a late upstream truncation closes the client socket instead of emitting a second status; incomplete streamed uploads close the origin and return an error, with no automatic replay. Idle persistent connections close after a bounded 2.5 s wait; partial request timeout sends 400 and closes. Serial mode remains one buffered exchange per client, capped at 256 KiB body. Hop-by-hop and spoofable routing identity headers are removed; repeated end-to-end response headers are preserved. The default event gateway has no TLS/public ingress; see the separate verified-upstream comparison lane below. Body windows are sent directly without per-request body copies. The rotating event loop allows up to eight accepts per round, at most 64 KiB progress per slot step, bounded readiness waits to the nearest absolute phase deadline, and write interest only while data is pending, and no per-client threads. Event origin open is asynchronous (`Net.TryTcpOpenStart`/`Finish`), with WRITE readiness and a 100 ms connect deadline inside the exchange deadline; only loopback IPv4 is permitted. Readiness uses `Net.TcpPoll` and a single preallocated caller-owned record window. Serious production use still requires broader chunked extension/trailer interoperability, further pool/security and sustained validation. Use `--mode serial` to retain the verified blocking baseline when minimizing RSS is preferred. Optional event flags `--rate <requests/s> --burst <requests>` enable fixed independent route token buckets (both positive, defaults 0/0 disabled). Each configured route owns its independent bucket. Extra routes inherit the CLI rate/burst or use `--route "HOST|PATH|UPSTREAM|RATE|BURST"` to override both (0/0 explicitly disabled). Aggregate metrics count the already-decided route outcomes without spending a shared token budget. Matching requests denied before origin return 429 and close (Retry-After: 1, the exact ceiling for the CLI integer rate); invalid policy or clock fails closed. `--metrics-ms 1000..60000` emits bounded aggregate counters to stderr (default 0). Counters include attempts, explicit rejects, admitted failures, actual admitted request-body bytes and complete origin-response statuses/body bytes sent, active/peak downstream connections and configured capacity, noncumulative admission-to-response-complete latency buckets (0–1, 2–10, 11–50, 51–250, 251–1000, >1000 ms) and admitted deadline expiry; rate-limited attempts are separate. No IP/identity map, request data, credentials or metrics endpoint. Serial mode rejects enabled rate/metrics instead of bypassing controls. The benchmarked event configuration is the default 32-slot mode.

## Opt-in fixed H2C / 固定 HTTP/2 明文协议

Native Linux x64 musl only, separate `src/MainH2.wang` entrypoint. Explicit mature opt-in archive from Wang core `f24c427060baaaf1a2e7e99f08770c394766cd9a` ([native H2 docs](https://github.com/neko233-com/wang-mig/blob/f24c427060baaaf1a2e7e99f08770c394766cd9a/docs/native-h2.md)). Build with `WANG_H2_STATIC_ARCHIVE` and `WANG_H2_UNWIND_ARCHIVE` set to trusted local static archives, then:

```sh
wang build-bin src/MainH2.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o build/h2
build/h2/proxysss-wang 127.0.0.1:8080 127.0.0.1:9000
```

Prior-knowledge cleartext HTTP/2, fixed loopback routes only, lazy connection to the origin only after first valid live stream admitted, exact bound authority rewritten to operator-configured upstream numeric authority. GET/HEAD/POST allowed, invalid authority/method or alternative forwarded/Host/proxy-auth fields rejected locally (400), no arbitrary target, replay or insecure TLS fallback. Maximum four dual sessions, eight live stream maps per connection, native lifetime stream cap128, per-direction queue96KiB/24 records; overflow resets affected stream. Per-stream raw DATA credit returned only after outgoing acceptance, partial windows retained, trailers and cancellation mapped; 15s connection idle and 120s maximum lifetime, no automatic reconnection/retry. Currently 1ms bounded nonblocking scan, not a sustained performance claim. Full production header/rate policy, dynamic route groups, TLS ALPN, h2c HTTP/1.1 upgrade, H3 and signal-based drain not included; explicit marker drain below.

Independent Linux x64 Kiri actual gate: one client and one origin TCP, held upload and fast independent stream, exact 256KiB each direction, request/response trailers, rejection before origin, reset isolation and subsequent same-connection stream, exactly four origin requests. No public traffic or broad production claim. See [exact receipt](bench/README.md) and `scripts/RunH2Gate.sh`.

Actual H2C and secure H2 lazy admission: idle TCP/TLS handshake plus three invalid requests returned locally with zero origin TCP accepts, then two valid requests on exactly one origin connection. Downstream remains independently serviced during asynchronous connect.

中文：独立可选 H2C Linux x64 musl 原生入口，固定回环上下游、最多4双会话、每会话8并发流；独立 Go 客户端及源站实际验证双流流控、256KiB双向数据、双向尾部、非法请求隔离、重置和不重放。尚不支持 TLS ALPN、H3、公网生产、全量策略或持续吞吐验收。

## Opt-in dual TLS H2 / 双 TLS HTTP/2

Separate explicit native Linux x64 musl `src/MainH2Tls.wang` entrypoint using [combined Wang TLS/H2 archive](https://github.com/neko233-com/wang-mig/blob/f24c427060baaaf1a2e7e99f08770c394766cd9a/docs/native-h2-tls.md) (updated semantic header-end API required). Set `WANG_H2_TLS_STATIC_ARCHIVE` and `WANG_H2_TLS_UNWIND_ARCHIVE` (trusted local static archives):

```sh
wang build-bin src/MainH2Tls.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o build/h2tls
build/h2tls/proxysss-wang 127.0.0.1:8443 127.0.0.1:9443 server.der server-key.der upstream-ca.der localhost
```

Fixed numeric loopback origin; explicit DER server certificate/key and upstream CA/name, TLS1.3 exact ALPN h2 on both legs, HTTPS pseudo-scheme, no plaintext/HTTP1 fallback. Same bounded stream map and authority/method/forwarding policy as clear H2C; 4 dual connections, 8 streams per connection, no replay. Independent Go Linux x64 Kiri actually verified 256KiB duplex held/fast, request/response trailers, local policy rejection, reset isolation. Wrong upstream CA, name, HTTP1-only ALPN, absent ALPN and plaintext each one origin TCP attempt, zero application bytes. Clear H2C lane remains standalone. Optional operator marker drain uses bounded local TLS close_notify flush; reciprocal close, signal drain, maximum pressure and public trust/production audit remain open. See `scripts/RunH2TlsGate.sh` and receipts.

中文：双边 TLS1.3 严格 ALPN h2 独立可选入口，固定回环，显式 CA/主机名验证、双向 256KiB 实测、流隔离及五种上游错误拒绝（一次 TCP、零应用负载、无回退重放）。尚未签核公网生产、长期压力、H3 或完整优雅关闭。

## H2 operator marker drain / HTTP/2 操作员优雅停止

Append `--drain-file FILE --drain-ms MS` to either fixed H2 entrypoint. Filename is a simple working-directory basename (letters/digits/underscore/dot/hyphen, max128, neither . nor ..), deadline 100..60000ms. No network shutdown endpoint. Every ≤100ms no-follow stat; a preexisting regular marker immediately stops accepting, dangling symlink/other invalid metadata fails closed, no automatic deletion. Stop listener admission, mark existing connections no-new-stream and issue H2 GOAWAY for established downstream engines, allow already mapped streams to finish, then flush pending H2 wire and bounded local TLS close_notify in secure mode. Force cancel/close all slots at absolute deadline; report counts `drain complete forced=N aborted=N`. Never replay. Signal handlers, reciprocal TLS shutdown and general reload remain separate.

Independent Linux x64 Kiri actual 8/8 across clear and secure: admitted active + idle, no new listener/stream, exact 32KiB and trailer completed, forced300ms cancels stuck origin, stale file and dangling symlink stop before admission and remain. Affected clear/secure 256KiB multiplex, trailer/reset and five TLS negative origins still pass. No production soak or throughput sign-off.

中文：H2C 与双 TLS H2 可选操作员文件标记停止，立即停止接收新连接/新流并 GOAWAY，已有流按期限完成，TLS 本地 close_notify 有界发送，超时强制关闭，保留标记（含悬空符号链接拒绝）。Linux x64 两入口各4项独立 Go 实测，共8/8。信号处理、双边完整关闭及长期压测仍未签核。

## H2 header-end correctness and bounded pressure / 流控与容量

Current H2 requires Wang core `f24c4270` or compatible updated archives; use `Net.H2NextEventWithEnd` semantic code bit0 on initial headers. Forward end=true on terminal initial HEADERS and do not duplicate a later empty DATA FIN; old language API remains compatible. Independent immediate origin response GET/HEAD/204 40/40 each clear/secure (one origin TCP), no early reset.

Bounded pressure proof (Kiri emulated x64, 2CPU/384MiB) three clients ×8 held streams, fourth active8/8 small replies, cooperative client's ninth stream and fifth TCP backlog no application admission, all24 cancel and origin observes cancellation. Generated 4MiB maximum per producer, actual maximum preload only65,536 bytes; no allocated huge body. After explicitly closing four fixture-owned raw client sockets, exact baseline FD cleanup and recovered new connection. Clear FD10/18/10, RSS5576/8364/8320KiB, max active latency51.08ms; TLS FD11/19/11, RSS7516/12756/12564KiB, max60.26ms. This bounded isolation sample is not sustained throughput or a comparison; lazy upstream connect after valid request remains open (a canceled backlog peer may still create an origin TCP with zero app bytes). `scripts/RunH2TlsGate.sh --pressure` reproduces header-only and pressure tests.

中文：原生初始首部结束流语义防止迟发空 DATA FIN 触发早响应重置；独立 Go 两入口各40/40。三连接各8慢流、第四连接隔离快速请求、超并发无应用入源，24流取消，关闭测试持有原始连接后 FD 恢复。实际最大单生产者64KiB，非长期吞吐签核。

## Opt-in fixed HTTPS H3 / HTTP/3 QUIC 固定网关

Separate explicit Linux x64 musl native `src/MainH3.wang` with mature [Wang H3 runtime](https://github.com/neko233-com/wang-mig/blob/bf9b53b595eee752fa599275b2e35e16be7b3b4b/docs/native-h3.md). No combined H2/TLS archive or default dependency. Set `WANG_H3_STATIC_ARCHIVE` and `WANG_H3_UNWIND_ARCHIVE` to trusted standalone archives:
```sh
wang build-bin src/MainH3.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o build/h3
build/h3/proxysss-wang 127.0.0.1:8443 127.0.0.1:9443 server.der server-key.der upstream-ca.der localhost
```

Fixed numeric loopback only, downstream exact `localhost:<bound-port>` authority, upstream rewrite to explicit verified name/origin port. GET/HEAD/POST, reject alternative authority, spoofed forwarding and disallowed method locally400; origin opened lazily only after valid request. TLS1.3 exact ALPN h3 both legs, explicit CA/name, no 0-RTT/datagram/fallback/replay. Listener plus at most three admitted dual application sessions (global endpoint cap4), eight retained streams per connection, bounded per-direction queue96KiB/24 records, API DATA8KiB and one held receive event until outgoing accepted. QUIC transport credit already released when H3 read; application withholds subsequent receive until consumption, not exact transport-credit matching. Endpoint/connection/stream IDs checked; no hidden worker thread. H3 runtime idle5s, gateway 12s idle/120s total lifetime; Optional operator-only `--drain-file FILE --drain-ms 100..60000` uses a basename in the trusted working directory, checks no-follow metadata every 100ms, begins mature GOAWAY, stops new connections/stream admission, completes admitted exchanges with cooperative peers and force-closes at absolute deadline. Stale/invalid markers fail closed and are retained. Explicit marker, not OS signal; no peer delivery acknowledgment claim.

Actual Linux x64 Kiri separate mature Rust peers, same stack (not independent interop): held/fast multiplex, exact256KiB both directions, both trailers, reset and subsequent stream, four origin paths. Three invalid policy calls 400 and actual UDP observer zero upstream datagrams. Four wrong CA/name/ALPN/missing ALPN upstreams fail before app. Keys generated inside isolated container, no key mounts. See `scripts/RunH3GatewayGate.sh` with exact compiler and Wang source; Scoped lifecycle/capacity gate: 16 held streams + 8 independent completed requests, ninth stream/fourth app session rejected, all 16 canceled, recovery; FD18→30→18, RSS8008→12960→12236KiB, fast maximum90.272ms. Marker active32KiB/trailer, idle/new admission and forced300ms/stale/symlink cases passed. Reproduce with `--lifecycle`. No independent-stack, public, sustained performance or full protocol production claim.

中文：独立可选 H3 双边固定回环网关，严格 TLS1.3/h3、CA/名称验证；下游仅 localhost:端口，重写指定上游，合法请求后才连接源站。3应用会话×8流，有界队列，256KiB 双向、慢流隔离、尾部/重置及非法请求零上游 UDP 实测。两侧同成熟协议库，独立实现互通、H3 标记文件 GOAWAY 排空及有界并发压力已实测（16慢流/8快请求、清理与恢复）；独立实现互通、长期压测及公网生产尚未签核。

## Weighted fixed origins / 固定权重上游

Plain event mode only; up to four fixed loopback IPv4 endpoints per route and 16 total origins across up to eight immutable routes. A normal single `--upstream 127.0.0.1:9000` remains weight1. To explicitly group same-service replicas:

```sh
./build/proxysss-wang --upstream '127.0.0.1:9000@3,127.0.0.1:9001@1' --host localhost --path /api --origin-pool 1
# Additional immutable route: --route 'other.test|/api|127.0.0.1:9100@2,127.0.0.1:9101@1|RATE|BURST'
```

Each weight integer1..100; duplicate normalized endpoints within a route and invalid/over-cap/self endpoints reject before listener. Smooth weighted round-robin over eligible origins in exact configured order, clears scores whenever the eligible mask changes (no random choices or dynamic destinations). User request selects exactly once after its independent route rate admission; rate-denied requests do not advance rotation. Each origin has separate pool, passive breaker and optional active HEAD policy/generation, even if another route references the same endpoint. Total idle pool capacity = configured `--origin-pool` per-origin × total origins, limited to32. Host is rewritten to the exact selected fixed origin; failed/partially sent request is never replayed or retried against another origin. Only later requests can select a surviving healthy origin; all unavailable returns local503. Active and passive health both apply when enabled. Stale-generation sockets cannot re-enter a failed origin's pool; in-flight exchange may finish. Weighted origin group rejected in TLS/serial rather than pretending support.

Actual Mac native gate: smooth 3:1 exact sequence A,A,B,A ×5, 15/5 exact and one distinct reused upstream peer per origin. Rate-denied no rotation; non-idempotent POST reset on selected origin once, no second origin saw it; independent passive and active origin failover/recovery; all unhealthy503 without origin user request; bound/duplicate/unsupported-mode rejection. Strict pure weighted/availability VM/native3/3 each, existing route/pool/rate/passive/active native regressions, static Linux affected single-origin dual TLS HTTP regression passed. Independent static Linux x64 Kiri Go grouped/active gate also passed exact3:1, distinct pools, no denied rotation, one reset POST/no replay, passive recovery, held HEAD independent one user slot, malformed/non2xx all-down503 and recovery. No sustained weighted throughput/public claim.

中文：每路由最多4个固定上游、总16个，确定性平滑权重轮询（3:1 实测15/5），每源独立连接池、主动/被动健康代际，限流拒绝不消耗选源次序。失败请求绝不重放，只允许后续请求选择剩余健康源；全不可用本地503。仅明文事件模式，Mac 实测通过，Linux x64 Kiri 分组/主动探测也已实际通过。

## Optional active route health / 主动路由健康检查

Plain event mode only. `--health-probe-path /health --health-probe-ms 1000` enables one independent nonblocking HEAD probe per configured fixed origin (up to16 across 8 routes), initial unknown state fails closed until first valid 2xx. Interval 1000..60000ms (default1000 if path provided), exact safe path no query, canonical configured origin Host with route X-Forwarded-Host and trusted http scheme; no client headers/credentials. Each probe opens its own short-lived origin connection (100ms connect, absolute500ms total), reads only a bounded strict 16KiB HEAD response header, closes, schedules the next interval after completion. Malformed, truncation, non2xx, timeout or connect failure blocks only that origin; a grouped route continues through eligible origins and returns 503 before any user origin admission only when none are eligible. Next valid HEAD recovers the origin. No body, pooled probe, retry, dynamic destination or user-slot consumption. On healthy→unhealthy transition, close only that origin's idle pool and bump generation; existing admitted exchanges may finish but their stale-generation sockets cannot re-enter the pool even after recovery. Passive failure-threshold remains independent (both policies must admit when enabled). Marker drain cancels all outstanding probes first, preserves operator marker. No active probe on TLS or serial modes; reject such config rather than probe plaintext behind TLS.

Real Mac native validation with **one user slot and two separate route probes** passed slow/unknown/malformed/non2xx denial, independent route, recovery, idle pool close and stale-generation in-flight completion without reuse, marker drain; actual 14 probes (10 success/4 failure), 71 user attempts, 29 completed, 42 pre-origin health rejects, zero admitted failures/timeouts. Counts are fixture timings, not production rate. Strict header-only active policy VM/native2/2 each and existing HTTP7/7 each, passive/multi-route existing native tests passed. Independent Linux x64 Kiri grouped active probe gate passed held HEAD isolation, malformed/non2xx all-down503 and recovery; production health/weighted load remains unverified.

中文：可选独立 HEAD 主动健康检查，仅明文事件模式，每条固定路由独立探测、严格2xx、500ms总上限；失败只阻断本路由，清理空闲池并代际隔离旧请求，成功后恢复。Mac 与 Linux x64 单用户槽、独立探测实测通过，TLS/串行配置明确拒绝，无重放或公网承诺。

## Verification

Latest same-run plain HTTP fixed 1 KiB connection-close benchmark (Kiri emulated x64, two 2s rounds and one 15s C32 sample): two short round means Wang/Go C1 6,006/5,966, C8 12,794/10,781, C32 14,481/10,424 QPS. C32 sustained 15 s 14,726/10,634 QPS, P95 3.491/5.957 ms, peak RSS 18,260/58,916 KiB, zero errors or OOM. See exact receipt; no production or TLS throughput claim.

Kiri isolated Linux x64 (emulated; fixed 1 KiB origin response, connection close, short loopback sample) found the 32-slot readiness candidate at 6,917 / 15,443 / 16,540 requests/s at C=1/8/32, versus 6,279 / 13,361 / 13,684 for the same-run minimal Go reference, with zero errors. RSS stayed about 15 MiB over 5,000 successful sequential requests; prior serial RSS was 5.54 MiB. The serial reference was slightly faster at C1 in its separate run. See the [exact benchmark receipt](bench/README.md); this is not a sustained workload, nginx comparison, physical x64 or full Rust proxysss feature parity.

Kiri 隔离 Linux x64 模拟环境、小响应、短连接实测：32 槽就绪模式 C1/8/32 为 6,917 / 15,443 / 16,540 QPS，同轮 Go 参考为 6,279 / 13,361 / 13,684，零错误。5,000 顺序请求期间 RSS 约 15 MiB；串行基准约 5.54 MiB。低并发且重视内存时可选串行模式。该测试不代表生产长期负载、物理 x64 或完整 Rust/nginx 对比。


```sh
wang test tests --strict --quiet -j 1
wang test tests --strict --quiet --native -j 1
```

The synthetic loopback smoke also checks binary bodies, HEAD, 204, repeated Set-Cookie, route rejection, malicious framing, upstream failure and response truncation. No live traffic, secrets or paid calls. See [API and limitations](docs/API.md) and [PLAN](PLAN.md).

## 中文

这是 Wang 原生 HTTP 反向代理的最小可验证版本，重点是 Web 与游戏服务端。仅监听回环地址、固定上游，按精确 Host 与最长路径段前缀路由；支持最多 8 个不可变配置路由（重复 --route），各自独立连接池，总空闲容量不超过 32；转发二进制请求和响应，处理 HEAD、204、304；拒绝歧义长度、非法首部、编码路径歧义和恶意转发标识。当前支持 HTTP/1.1 下游长连接（每连接最多 64 次顺序请求）与有界流水线，固定 16 KiB+4 前读缓存；上游默认短连接；可选 `--origin-pool 1..32` 固定空闲连接池，响应边界完整才允许复用，每连接最多 64 次交换，空闲 2.5 秒回收，无自动重试；事件模式支持 256 KiB 以上固定长度流式体（64 MiB 声明上限、64 KiB 复用窗口），串行模式保持 256 KiB 缓冲。事件模式支持严格 chunked 分块流式传输，校验及原样转发 ASCII 扩展（尺寸行最多 1024 字节），仅允许显式声明的 Content-Digest / Repr-Digest 尾部字段（最多 4096 字节，按原样转发、不验证摘要，拒绝未声明/重复/鉴权/逐跳字段），CL+TE 一律拒绝；HEAD/204/205/304 带 TE 尚不支持。串行模式仍拒绝 TE。空闲 2.5 秒关闭；默认 32 个预分配连接槽，就绪等待、非阻塞状态机与轮转调度；`--mode serial` 保留低内存串行模式，尚不支持公网/TLS/HTTP2/UDP/WebSocket/脚本。不得作为生产公开网关部署。可选 `--rate` / `--burst` 各路由独立令牌桶限流（额外路由可独立覆盖速率与突发容量）和 `--metrics-ms` 聚合 stderr 指标；默认禁用，不使用不可信 IP 标识，不暴露管理端点。Rust 原仓库未改动。

## API reference / API 文档

[Generated bilingual HTML API reference](docs/API.html) · [Curated source](docs/API.md). Regenerate the deterministic HTML after updating the curated contracts: `wang run tools/GenerateApi.wang`. The generated guide is not a complete compiler inventory.

## Opt-in verified TLS origin / 可选上游 TLS

This separate static Linux x64 comparison entrypoint requires the native Wang TLS APIs introduced at [ab80d74](https://github.com/neko233-com/wang-mig/blob/ab80d74c1d5a927de72b31fea4d2f4af1062f222/docs/native-tls.md), pinned Rustls archive and libunwind. The normal `src/Main.wang` remains archive-free and unchanged in protocol mode. Use `scripts/RunTlsGate.sh` for the bounded offline Kiri socket gate; it creates ephemeral test certificates and cleans only its own scratch. For an operator-provided DER root in the working directory, build `src/MainTls.wang` with the explicit `WANG_TLS_STATIC_ARCHIVE` and `WANG_TLS_UNWIND_ARCHIVE` and `--target x86_64-unknown-linux-musl`, then:

```sh
./proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:8443 --tls-name localhost --tls-ca ca.der
```

One explicit loopback origin, plaintext loopback downstream, verified TLS 1.3 and ALPN http/1.1 with supplied root (single DER cert, max 16 KiB trusted local file), DNS hostname or IP SAN, SNI for DNS. No skip-verification switch, no fallback, one connection/exchange at a time and no replay. It reuses strict buffered Frames (max 256 KiB body, no chunked, no downstream keepalive, no pool, no multi-route). Fixed 16 KiB cipher and plaintext windows; monotonic connect/handshake/exchange deadlines bound the comparison lane. Complete authenticated HTTP framing is required; partial response returns 502 before client response. Local close_notify is best-effort within the existing deadline; no claim of reciprocal graceful close. Public TLS ingress/security review, certificate rotation, multi-root/system trust, sustained TLS performance remain open. The separate event-native TLS lane below shares the same HTTP state machine.

中文：独立可选的 Linux x64 TLS 上游比较通道已完成真实套接字验证；仅回环、单连接、单次请求，指定 DER CA 和域名/IP 验证，不跳过校验、不自动重放。正常事件网关仍不依赖 TLS，后续再合并事件传输、TLS 入站和并发验收。

### Opt-in event TLS origin / 非阻塞事件 TLS 上游

Compile `src/MainTlsEvent.wang` with the same pinned TLS archives, then pass `--slots 4 --tls-name localhost --tls-ca ca.der --upstream 127.0.0.1:8443`. Run `scripts/RunTlsGate.sh --event` for the actual Kiri socket gate. This opt-in binary **requires** explicit TLS options; no plaintext fallback. It shares the ordinary HTTP gateway state machine and supports the tested buffered/streamed Content-Length, chunked extensions and declared digest trailers, downstream FIFO/keepalive, existing route/admission/metrics behavior, without requiring a TLS archive for the default plaintext binary. TLS is currently restricted to a single fixed loopback route, 1–16 slots (max eight when both downstream and origin TLS are enabled), no origin pooling, no multi-route TLS, no serial flag. The default of this upstream-only invocation uses plaintext loopback downstream. Each admitted connection owns fixed cipher/plaintext windows; ciphertext output must be sent before plaintext acknowledgment, partial TLS records retained, handshake/read/write readiness participates in the existing poll loop. Best-effort close_notify; no guaranteed reciprocal shutdown.

Actual Go peer Kiri Linux x64: 300 KiB each direction fixed-length streaming, 32 KiB chunked digest trailers, 2 FIFO responses, 24 additional sequential TLS requests, held TLS handshake did not delay an independent peer (0.673 ms in the focused test), recovered held connection. FD 11 startup → 12 warm → 12 final, extra descriptor was the same listener inode during poll; RSS 8,808 → 9,296 KiB, no cgroup memory events. This is a small emulated loopback acceptance, not a throughput benchmark, public TLS listener, long-load or production sign-off.

### Explicit opt-in loopback TLS listener / 回环 TLS 入站

With the same `MainTlsEvent.wang` native binary, pass `--slots 4 --tls-cert server.der --tls-key server-key.der --upstream 127.0.0.1:8080` for a TLS listener to a fixed plaintext origin. Add `--tls-name localhost --tls-ca ca.der` for verified TLS in both directions (max eight slots, no origin pool/multi-route). The transport requires TLS 1.3 + ALPN HTTP/1.1, explicit single DER certificate and PKCS#8 DER key, regular trusted local files max 16 KiB, no group/world key permissions; no key logging or embedded key. Local key input window wiped after configuring Rustls, which owns required key material. Plain HTTP on this listener never falls back to plaintext. Trusted X-Forwarded-Proto is set to https only for authenticated TLS ingress. Listener remains 127.0.0.1, no public bind, no mTLS/client-certificate authentication or certificate rotation.

`scripts/RunTlsGate.sh --listener` accepts ingress-only and `--dual` accepts actual dual TLS through independent Go peer fixtures; disposable test keys remain in owned scratch and are deleted on exit. Both verified client DNS/IP SAN and trust; dual tests wrong client CA/name, wrong origin CA/name, no plaintext fallback, silent downstream handshake expiry with a successful independent request while the first socket was still open, authenticated close_notify after completed HTTP, streamed/chunked/FIFO and session cleanup. Close_notify is best effort if the TCP window is blocked; no guarantee of shutdown of all in-flight connections. This is loopback feature acceptance only; load, certificate rotation, public ingress review, signal-driven drain/reload and broader TLS pooling remain open.

## Explicit bounded graceful drain / 有界优雅停机

Event-mode operator opt-in `--drain-file stop.marker --drain-ms 1500` checks a simple filename in the process working directory every 100 ms. Deadline range 100–30,000 ms, default 3,000 ms; absent marker required at startup. Operator creates a regular file after startup, no contents consumed. The process never deletes it. Inaccessible or invalid/symlink marker causes fail-closed drain. No network admin endpoint, no polling cost when disabled, and serial mode rejects the setting.

On observation the gateway closes its listener, closes idle upstream pool and idle/partial/handshaking downstream slots, stops new exchanges including pipelined tails, disables persistence, and lets already-admitted transactions finish until a single absolute cap. A response already encoded may advertise keepalive before the socket closes; no further request is admitted. On deadline the remaining owned sockets/TLS sessions are closed (no replay); TLS provider configurations released. Emits stderr `draining` and `drain complete forced=N`, exits 0. Authenticated idle and completed TLS connections attempt close_notify; forced/failed/handshaking connections may close abruptly. `scripts/DrainSmoke.py` validates plain native; `scripts/RunTlsGate.sh --drain` validates actual dual TLS Kiri. OS signal-triggered drain and hot config reload are separate unimplemented contracts.

中文：操作员通过工作目录独立标记文件触发停机，100ms 内检查，停止接收和新请求；当前已接纳请求在统一截止时间内完成或取消，清理连接、空闲池和 TLS 配置；不会删除操作员文件。只支持显式文件触发，不宣称 SIGTERM/SIGINT 或热重载。

## Fixed raw TCP tunnel / 固定 TCP 游戏网关

An independent native entrypoint `src/MainTunnel.wang` is a fixed-route raw TCP duplex gateway. Build into a distinct output directory; the HTTP and TLS entrypoints remain unchanged.

```sh
wang build-bin src/MainTunnel.wang --backend native --no-plugins -o build/tunnel
./build/tunnel/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --slots 4
PYTHONDONTWRITEBYTECODE=1 python3 scripts/TunnelSmoke.py build/tunnel/proxysss-wang
```

Only a fixed operator-configured loopback IPv4 endpoint, no runtime destination selection, CONNECT/SOCKS/open relay or public bind. 1–32 slots, two reusable 64 KiB windows per slot, asynchronous connect (100 ms), simultaneous bounded read/write readiness in both directions, backpressure by stopping only the blocked direction's reads. Idle timeout 100–60,000 ms (30 seconds default), absolute lifetime 100–600,000 ms (300 seconds default). Optional bounded aggregate counters and the same explicit cwd marker drain (active tunnels finish or are forcibly closed by cap). True TCP half-close uses native Wang `Net.TryTcpShutdownWrite` from [8ac63ff](https://github.com/neko233-com/wang-mig/commit/8ac63ffad89912077e2caae14701b188de36e8a7): after a source FIN, flush that direction’s queued bytes then send FIN on the opposite write half; continue reverse reads/writes independently until both directions complete or a configured deadline expires. No retry/replay, no TLS tunnel or UDP in this stage.

Actual native socket smoke: 256 KiB binary each direction concurrently, 2 MiB bounded stalled origin response exact after release, independent peer 0.542 ms during real pressure; idle timeout and slot reuse, true client-first and origin-first FIN with reverse completion, forced drain and unsafe configuration refusal. This is correctness/isolation only, not sustained TCP throughput or public deployment.

中文：独立固定 TCP 游戏网关，回环原生、每槽双向各 64 KiB、异步连接与背压、有限并发/空闲/生命周期和显式停机。支持原生 TCP 半关闭及 FIN 后继续反向传输；本机双向二进制、2 MiB 背压和连接回收已验证，无公网承诺。

## Fixed WebSocket upgrade gateway / WebSocket 游戏网关

```sh
wang build-bin src/MainWebSocket.wang --backend native --no-plugins -o build/websocket
./build/websocket/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --host localhost --path /game --slots 4
PYTHONDONTWRITEBYTECODE=1 python3 scripts/WebSocketSmoke.py build/websocket/proxysss-wang
```

Separate opt-in loopback HTTP/1.1 WebSocket upgrade lane, fixed configured upstream and exact case-insensitive host + canonical path segment prefix. Bounded 16 KiB request/response handshakes, 100 ms async connect and 2.5 s handshake deadline, canonical version 13/key and RFC accept checksum, offered subprotocol verification. Connection/Upgrade values strictly checked, duplicates/framing/other connection nominations rejected; forwarded identity rebuilt, untrusted proxy headers removed; Optional repeated `--allow-origin https://example.invalid` (up to 8 exact case-insensitive HTTP(S) DNS/IPv4 host and optional port origins) rejects missing, opaque, or unmatched Origin before connecting upstream; duplicate Origin is always malformed. Explicit `--allow-no-origin true` permits native clients without Origin only alongside an allowlist. No wildcard, path, IPv6, credentials or default-port equivalence. With no allowlist, Origin remains delegated to the trusted fixed origin; Cookie/Authorization always remain its responsibility. Client extensions stripped and origin extension negotiation rejected (no compression); coalesced optimistic client frames rejected and origin coalesced first frames preserved. Invalid origin 101 or non-101 yields local 502 before upgrade. No arbitrary destination, proxy auth relay, public bind, TLS/WebSocket ingress, or gateway-level authentication. After verified handshake, data frames are transparent opaque bytes using the same bounded duplex/half-close tunnel; no frame-level validation at this gateway, no retransmit/replay. Existing idle/lifetime limits, finite slots, pressure behavior and local marker drain apply.

Actual native client/origin socket fixture passed RFC handshake, early origin frame, masked fragmented text, ping/pong, 128 KiB binary roundtrip, WebSocket close frames and TCP FIN; disallowed client headers/target/key rejected before origin, incorrect origin accept/subprotocol/extensions 502 before 101, independent peer during held origin handshake 0.373 ms. No throughput claim.

中文：独立固定 WebSocket 网关，严格校验升级握手和后端 101/摘要/子协议，拒绝歧义和未协商扩展；已验证升级后透明二进制双向、控制/分片/关闭序列、FIN 与慢握手隔离。仍仅回环、固定上游，可选精确 Origin 白名单（默认无白名单时委托后端，启用后默认拒绝缺失；原生客户端可显式放行缺失），鉴权仍由可信后端处理，非独立 WebSocket 帧解析器或公网 WSS。

**Persistent game transport performance caveat:** real static Linux x64 half-close and WS functional gates passed. The matched 32 persistent-connection raw TCP test (25 idle, 4 fixed low-rate, 2 stalled, 1 active 64-byte roundtrip) had zero errors but mean active throughput Wang 6,041 vs minimal Go 37,849 messages/s (-84%), Wang ~96–98% one-core CPU vs Go ~44–46%. This is a failed performance gate, not a winner claim; prior HTTP connection-close results do not apply. See [exact receipt](bench/README.md). Ownership-safe persistent readiness registration is the next priority.

## Fixed WSS ingress / WSS 游戏网关

A separate opt-in native static Linux x64 entrypoint, `src/MainWss.wang`, terminates TLS 1.3 with ALPN HTTP/1.1 then validates the WebSocket upgrade to a fixed loopback WS origin, plaintext by default or explicitly verified TLS upstream. It does not replace the existing plain HTTP/WS or TLS HTTP entrypoints. Reuse the explicit opt-in TLS archive build in `scripts/RunTlsGate.sh --wss` / `--wss-dual` (offline, bounded Kiri, disposable key materials removed). With a built TLS archive, explicitly configure private DER certificate/key files:

```sh
# WANG_TLS_STATIC_ARCHIVE and WANG_TLS_UNWIND_ARCHIVE must be set as documented in the TLS section.
wang build-bin src/MainWss.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o build/wss
./build/wss/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --tls-cert server.der --tls-key server-key.der --host localhost --path /game --allow-origin https://example.invalid --slots 4
```

Run the Linux binary inside the verified Linux runtime, not directly on unsupported host platforms. Trusted regular explicit DER cert and private PKCS#8 DER key only (each max16KiB, no group/world key permissions, no key logging or embedding). No TLS fallback to plaintext. Up to 16 slots (default8) with plaintext origin; dual TLS explicitly requires both `--tls-upstream-ca CA.der --tls-upstream-name localhost` (or exact expected DNS/IP name) and at most eight slots to cap total TLS sessions at 16. Upstream trust and name are verified before forwarding the upgrade and no retry/fallback occurs on failure. Bounded TLS cipher/read windows per peer and two 64KiB reusable application windows. TLS handshake/upgrade deadline 2.5s and 100ms async fixed origin connect; idle/lifetime caps as raw WS. Existing exact Host/path and optional Origin allowlist, key/accept/subprotocol validation and extension refusal apply. Only after TLS is established does the trusted origin request receive `X-Forwarded-Proto: https`; any client-supplied forwarding identity is stripped. Opaque frames after upgrade, no frame-level enforcement or compression. Readiness-driven bounded duplex preserves partial sends and authenticated TLS close_notify; propagate raw origin FIN only after authenticated client close and queued bytes drain, flush reverse data before server close_notify and TCP FIN. Dual TLS uses authenticated close_notify and ciphertext drain on each side before the corresponding raw TCP FIN, with independent reverse transfer. Missing authenticated TLS close on raw EOF fails closed rather than reporting normal FIN or replaying. Forced/failed/handshaking close may be abrupt. Optional marker drain and aggregate metrics are implemented as for WS; WSS-specific marker/soak acceptance remains open.

Actual static Linux x64 Kiri independent Go TLS client+plaintext WS origin passed TLS1.3/HTTP1.1, wrong CA/name and plaintext fallback refused, missing/wrong/opaque Origin denied before origin, invalid upstream 101 encrypted502, early frame and masked256KiB exact, origin-first close frames/close_notify/reverse FIN twice, client-first authenticated close reverse256KiB, raw truncation no replay, silent TLS handshake isolated independent peer 101.3ms. Plain native WebSocket regression gate also passed; no WSS throughput or public deployment claim. Final dual gate reran ingress and actual TLS1.3/HTTP1.1 on both peers, including client-first reverse256KiB; silent peer 106.8ms dual. Wrong upstream CA/name or plaintext origin each rejected with exactly one TCP attempt and zero HTTP requests, no fallback, max8 dual slots enforced. mTLS, certificate rotation, production security/physical load and broader OS support remain separate.

中文：独立 WSS 入口仅 Linux x64 静态原生与回环，显式证书/私钥、TLS1.3 后严格 WS 握手和 Origin 策略、固定上游（默认明文，也可显式 CA/主机名双向 TLS，最多8槽）；已由独立 Go 客户端实际验证证书拒绝、明文不回退、双向256KiB 与双顺序认证关闭、截断不重放、慢握手隔离。双 TLS 也已实际验证，错误上游 CA/名称或明文均只尝试一次且不发 HTTP。未宣称公网、吞吐或全平台。

## Fixed UDP datagram gateway / UDP 游戏网关

```sh
wang build-bin src/MainUdp.wang --backend native --no-plugins -o build/udp
./build/udp/proxysss-wang --listen 127.0.0.1:0 --upstream 127.0.0.1:9000 --slots 4 --idle-ms 30000 --quarantine-ms 3000 --metrics-ms 1000
PYTHONDONTWRITEBYTECODE=1 python3 scripts/UdpSmoke.py build/udp/proxysss-wang
```

Separate explicit loopback-only fixed IPv4 datagram relay using Wang source-aware nonblocking UDP APIs from [38a40195](https://github.com/neko233-com/wang-mig/commit/38a40195b2ddb277d152f3b6b04ed106d54f023d). At most 1–32 total active+retired associations, distinct bound upstream socket for each exact client peer, one reusable 4096-byte payload window and source record, preserved datagram boundaries including zero length. Overlimit/truncated datagrams are consumed/dropped; no send queue, retry or dynamic destination. Readiness bursts bound each upstream to four and listener to sixteen datagrams per tick, rotating reply order. Reply requires exact configured origin address/port and association handle plus bounded cumulative packet and payload byte credit granted only from successful forwarded datagrams (max 64 packets/65536 bytes). This is a conservative nonamplifying subset, not support for arbitrary server push or amplified game protocols; no per-message correlation or authenticity. Idle deadline/quarantine 100..60000ms (30s/3s defaults), retired ports remain reserved, not polled, until finite quarantine, mitigating port reuse only within that interval. `--stop-file` optional simple cwd marker terminates and closes all sockets immediately (no retransmission or pending Java/Go-style drain), preserves marker; `--metrics-ms` optional aggregate counters. No public bind/open proxy/DTLS/QUIC or public deployment.

Actual strict VM/native policy 3/3 each, independent Mac native Python and Linux x64 static Kiri Go real socket gates verified 4096/empty packets, exact distinct sources and packet boundaries, wrong source/oversize/credit/capacity, expiry finite quarantine and late drop, reclaim plus marker exit and rebind: 7 forwards/7 replies, 2 oversize/4 denied/2 capacity drops/0 send drops in each. Correctness only; UDP sustained load/performance, reliability/security protocol, public deployment not verified.

中文：原生固定 UDP 游戏网关仅本机回环，独立客户端源身份和专属上游套接字，保留包边界及空包，限长4096字节，严格回复来源与字节/包信用、有限容量/隔离期，超限/错误不转发、不重试。Mac 与 Linux x64 Kiri 都已实际验证，未宣称持续吞吐、公网或可靠传输。

Poll-pin candidate rerun (Wang 75fd5ca native core): current game active mean 10,784 vs same-run Go 27,680 msgs/s (-61.0%), previous separate Wang round 6,041. FD peak dropped 136→75 and CPU 96.9→69.7% of one core, but host conditions varied and low-rate P99 worsened. Functional gate zero errors; active game throughput remains a failed gate.

## Optional passive route circuit breaker / 路由被动熔断

Event mode `--failure-threshold 2 --failure-cooldown-ms 500` enables independent fixed-route origin transport health (default threshold 0 disabled, 1–100 enabled, cooldown 100–60,000 ms, default 2,000). Consecutive origin transport/framing failures open only that route. New matched requests during open/probe return local 503 **without contacting origin**; other routes continue. After cooldown one reservation can probe a real request, no implicit background traffic or retry. Success means fully framed origin response (even application HTTP 5xx); no client abort counted as origin failure. A lost probe releases its reservation by waiting another cooldown. Generation rejects stale in-flight outcomes, so an older success cannot close a newer open circuit. No automatic replay, including POST. Probe admission still obeys the route rate policy. Aggregate metrics report health rejected and blocking routes without request/peer labels. Native real reset/held-probe fixture proves two failures open one route, no denied origin traffic, isolated healthy route and recovery; exact 8 attempts / 6 admitted / 2 health rejected / 4 completed / 2 origin failures. Active health checks, weighted selection and retry behavior remain separate.


## Opt-in immutable fixed static asset / 固定静态资源 Range

`wang build-bin src/MainStatic.wang --backend native --no-plugins -o build/static` then run from a trusted working directory: `build/static/proxysss-wang 127.0.0.1:0 Asset.bin` (adjust executable path to cwd). One operator-chosen regular file basename, no directories, no request-derived filename, no symlinks, no arbitrary host or public bind. Exact `GET /asset` and `HEAD /asset` with actual bound numeric Host. Single inclusive/open/suffix `Range: bytes=...` for GET only; HEAD ignores Range and returns complete size. 206/416 exact Content-Range, malformed/duplicate/multiple requests and unsupported conditional requests rejected. Optional `--gzip Asset.bin.gz` is an operator-provided matching immutable precompressed representation; strict Accept-Encoding q values, wildcard/identity preference, 406 when unavailable, Vary and exact compressed Content-Length/HEAD. Range remains identity only when acceptable; no gzip range. Gzip magic checked at startup, operator ensures matching valid content. At most 1 MiB body/response, four slots, bounded header and 2.5s deadlines; larger full/selected GET returns413 (client can explicitly request bounded ranges). The file is published by operator as immutable. Every body read uses one held-descriptor raw range call, compares pre/post size/modified; this detects some changes, not an atomic file-version snapshot. Optional `--snapshot` captures each configured representation (each ≤1MiB) once at startup and computes strong variant-specific SHA256 ETag from exact captured bytes. Snapshot responses allow revalidation (`Cache-Control: no-cache`), weak/list/wildcard If-None-Match→304, only matching strong identity If-Range→206; stale/weak/date fallback full representation. Captured bytes do not reread the file, even if disk changes. Non-snapshot remains no-store and rejects conditionals. Optional `--observe` emits JSON stderr request outcomes (one per accepted socket, local monotonic ID, selected HTTP status or 0, bounded fixed reason, elapsed ms, body bytes accepted by socket), readiness ready/saturated/unavailable/draining/stopped and no raw request labels. Readiness checks configured accessible regular files via zero-byte read every second, or captured snapshot availability; capacity is acceptance saturation, not attribution to unaccepted TCP backlog. Default off, synchronous local stderr sink must remain drained; no public admin endpoint or delivery acknowledgment. Optional `--drain-file FILE --drain-ms 100..30000` trusted cwd basename, no-follow check every100ms, closes admission, cancels partial headers, completes active responses or forces deadline, retains marker; stale/invalid fail closed. Actual Mac 1MiB graceful/force100ms and readiness/log policy. No shared cache, large-file snapshot, dynamic compression, general static sites, no zero-copy or public throughput claim. Actual native Mac raw HTTP acceptance; Linux x64 ELF linked but not executed while unrelated CI occupies Kiri. Pure range arithmetic includes >1TiB; physical-small sparse preflight failed on this fixture filesystem, so actual file test used 1MiB+7 bytes.

中文：仅固定回环地址和操作员指定的不可变文件，支持单范围/后缀/HEAD/206/416；每响应最多1MiB，4连接槽，不会按请求路径访问任意文件。Mac 实测通过；Linux 仅完成链接，未执行。大文件完整 GET、跨窗口版本快照、支持显式预压缩 gzip 变体（独立解压精确验证）及 ≤1MiB 不可变快照强 SHA256 ETag/304/If-Range；可选本地结构化脱敏请求结果与 readiness、标记文件排空；通用静态站点、动态压缩及公网验收未完成。


### Transactional captured asset reload / 静态快照事务热重载

With `--snapshot --reload-file active.manifest`, initial configured capture generation is version 0. Operator writes immutable candidate files in the same trusted cwd, then atomically renames a complete ASCII descriptor (≤1024 bytes, final LF required) over the chosen basename. Example:

```text
STATIC/1
version=1
identity=AssetV1.bin
gzip=AssetV1.bin.gz
```

Use `gzip=-` for no variant. Positive increasing int64 version, exact keys/order, basename paths only. Descriptor checked via no-follow regular-file and bounded raw read every500ms; both candidate representations ≤1MiB are fully captured/hashed before a single event-loop generation swap, exact descriptor digest rechecked before commit. Selected active response already owns its output; it stays old while later request selection uses new ETag/data. Invalid/missing/oversize/symlink/stale/superseded candidate preserves current capture and emits fixed reason, no raw path or body. The same rejected descriptor bytes are not repeatedly retried; publish complete assets then a new descriptor version (a higher version may point back to previous immutable assets). No public control interface or change to listener/routing/other gateway modes. Operator atomic rename is the publication contract, not a claim that concurrent mutable file writes are linearizable. Actual native Mac independent old active1MiB/new identity+gzip/ETag and rejection/recovery passed, Linux x64 linked only.


## Opt-in plain HTTP/1.1 transactional route reload / 路由事务热重载

The existing event gateway supports a separate opt-in `--reload-file routes.manifest` mode. Initial CLI route generation version0; operator writes an exact ASCII descriptor ≤8192 bytes with final LF, then atomically renames it in trusted cwd. Example (up to8 routes, max16 total origins):

```text
GATEWAY/1
version=1
route=localhost|/|127.0.0.1:9001|0|0
route=localhost|/game|127.0.0.1:9002@3,127.0.0.1:9003@1|10|20
```

Each row is HOST|PATH|fixed weighted IPv4 loopback origins|requests/s|burst; zero/zero disables rate. Existing fixed `--origin-pool` capacity applies per origin, total ≤32 idle entries. Validate all candidate fields, canonical self-origin/duplicates, rate pair and aggregate caps, recheck exact descriptor digest, single generation publication. At most two generations in flight: old idle upstream pools closed immediately, old idle/partial downstream closed, admitted old exchange uses pinned generation through finish then closes, new admissions under new routes/buckets; newer descriptor deferred until old active generation retires. Rate and weighted selection state reset per generation; optional metrics labeled by generation, no replay. Invalid/stale candidate retains previous valid config, unchanged rejected bytes not retried; publish a higher version to retry/rollback. Supports marker drain and optional existing startup-fixed passive threshold/cooldown and active HEAD probe path/interval: each new generation creates fresh independent per-origin health, active starts fail-closed until own 2xx; passive-only starts fresh available. Retired probes stop and old admitted exchanges use old tokens only. Health **settings themselves** are not reloadable. TLS and serial reload explicitly rejected (ordinary modes unchanged). No public admin endpoint, no general protocol configuration or production throughput claim. Actual Mac independent local old/new/no replay, exact pool retirement, weighted/rate, third-generation defer and rejection; Linux x64 linked only.

中文：普通 HTTP/1.1 事件模式可选事务热重载；最多保留新旧两代，旧空闲连接池关闭、已进入旧路由请求准确完成后关闭，新请求使用新版。有界版本文件、路由/权重/限流/连接池容量全校验，坏配置保留旧版，不重放。支持启动固定策略下的主动/被动健康代际隔离；暂不支持 TLS、健康参数本身或串行模式的热重载。


### Optional local HTTP1 request outcomes and readiness

Event mode `--observe 1` (default 0; serial rejected) emits bounded-structure JSON lines to local stderr. Exactly one outcome per observed HTTP attempt with generation, generated monotonic within-generation id, selected HTTP status (0 when none), fixed reason, elapsed_ms from first observed request bytes, completed boolean; local malformed/route/rate/health/upstream errors, partial timeout, late truncation, drain cancellation/force are distinguished. No raw URL/Host/headers/body/credentials/untrusted labels. `completed` means the gateway accepted the complete framed output into local socket/transport, not client delivery; status may be selected even when aborted. Empty idle sockets and pre-HTTP TLS handshake failures are not HTTP attempts. Readiness JSON current generation + active global slots/capacity/blocking routes, state ready/degraded/unavailable/saturated/draining/stopped, periodic at most once per second for unchanged state, no public endpoint. Saturation describes occupied configured slots, not unaccepted TCP backlog. Synchronous local stderr sink must remain drained; default disabled. Actual native Mac plain event + reload old/new generation exact IDs; TLS shared strict compile only for this feature, no actual TLS telemetry gate or sustained throughput claim.


## Operator / Agent dry-run configuration

Put `--check-config` **first**, then the same ordinary flags/positional arguments for the chosen HTTP1 event/serial, explicit secure event, or fixed static entrypoint. One bounded JSON stdout report, exit0 locally valid / exit2 invalid, fixed reasons and counts only; no configured hosts/paths/credential contents. No listener bind, origin connect, probe traffic or public admin. Plain validates exact routes/weights/rates/pool caps/self-route/startup controls and existing reload descriptor (absent allowed). Static validates operator file/gzip magic, optional actual bounded snapshot capture and candidate descriptor, and flags whether existing static drain marker would immediately drain. Explicit secure entrypoint checks single-route mode, lexical name, bounded regular CA/cert/key metadata and private-key permissions; **does not load TLS material or verify certificate/key/trust/ALPN**, reports `tls_material_verified:false`; plain binary refuses secure check. All reports state `network_verified:false`, `bind_verified:false` (occupied listener may still validate structurally). Normal startup remains the authoritative runtime gate. Actual native Mac plain/static and secure source VM preflight with occupied listener and zero independent origin TCP accepts.
