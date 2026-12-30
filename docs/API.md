# HTTP API / HTTP 接口

| API | English | 中文 |
|---|---|---|
| `Frames.New()` | Allocate one reusable data buffer, header output, fixed span table and rules per connection slot. | 每连接槽预分配可复用接收、首部输出、固定区间表与规则。 |
| `Frame.CopyInput(source, offset, count)` | Copy only a bounded transport window into frame-owned input; used by opt-in TLS comparison lane. | 有界复制传输窗口到连接槽自有输入缓冲；用于可选 TLS 比较通道。 |
| `Frame.Parse(end, request, headResponse)` | Validate ASCII metadata and framing in place. | 原地校验 ASCII 首部、边界与消息长度。 |
| `Frames.ValidPath(path)` | Validate canonical ASCII path for route configuration. | 校验路由配置中的规范 ASCII 路径。 |
| `--drain-file` / `--drain-ms` | Operator-only regular cwd marker; stop listener/new exchanges then complete active exchanges or cancel by absolute deadline. | 操作员工作目录普通文件触发；停止监听/新请求，已接纳请求截至绝对期限完成或取消。 |
| `--route` (host/path/upstream) | Up to 8 fixed routes including default, exact host + longest path segment prefix; plain event can group up to4 weighted fixed origins each, 16 total origins, separate pools/health; independent route rate/burst overrides. | 最多 8 条固定路由（含默认），精确 Host 与最长路径段匹配，独立有界上游连接池，各路由独立限流，可覆盖速率/突发容量。 |
| `Frame.Matches(host, prefix)` | Match exact case-insensitive host and path segment boundary. | 匹配不区分大小写的 Host 与路径段边界。 |
| `Frame.Encode(request, upstream, forwardedProto)` | Rewrite origin Host, strip hop and spoofable request identity headers, and retain end-to-end multiplicity. | 重写上游 Host，移除逐跳及不可信请求身份首部，保留端到端重复首部。 |
| `Frame.StartRead(request, headResponse)` / `ReadStep(conn)` | Reset input state; take at most one bounded nonblocking read. Request surplus is carried by the slot, never mixed with origin response. | 重置输入状态，每步执行至多一次有界非阻塞读取；请求多余字节由连接槽独立保留。 |
| `Frame.ResumeRequest(carry, count)` | Restore the exact bounded read-ahead bytes after the previous exchange. | 恢复上一请求之后的准确有界前读字节。 |
| `Frame.StartWrite(request, upstream, forwardedProto)` / `StartWriteMode(..., persistent)` / `WriteStep(conn)` | Encode then forward header/body windows with bounded nonblocking progress; persistent mode controls separately selected client response or origin request connection semantics; never forward raw incoming Connection header. | 编码并有界非阻塞发送首部和原始字节区间；持久下游响应按连接槽策略设置连接首部。 |
| `Frame.ReadChunk(conn, remaining)` / `StartChunk(count)` | Receive a bounded exact-length fragment only after the prior fragment has been written; stream the original bytes without body-sized allocation. | 前一片段完整写入后，读取有界固定长度片段，原始字节流式转发，无整包分配。 |
| `Frame.StartReply(response)` | Queue the precomputed error response for nonblocking progress. | 将预计算错误响应加入非阻塞发送状态。 |
| `Chunks.New()` | Allocate a fixed caller-owned chunk relay buffer. | 分配固定且独占的分块转发缓冲区。 |
| `Relay.Begin(source, offset, count, allowSurplus)` | Reset relay and copy the bounded header read-ahead prefix. | 重置转发状态并复制有界前读字节。 |
| `Relay.BeginWithTrailers(source, offset, count, allowSurplus, trailerMask)` | Reset with an explicitly validated declaration mask (Content-Digest=1, Repr-Digest=2). | 使用校验后尾部声明掩码重置（Content-Digest=1，Repr-Digest=2）。 |
| `Relay.Prepare()` | Validate the next raw chunk segment without overwriting pending bytes. | 校验下一原始分块片段，不覆盖待发送字节。 |
| `Relay.ReadStep(conn)` / `Relay.WriteStep(conn)` | Make at most one bounded receive or send; 2 means terminal fully forwarded. | 每步至多执行一次有界读写；2 表示终止块完整转发。 |
| `Relay.Surplus()` | Exact trailing byte count after the completed terminal; -1 before completion. | 终止块完整发送后返回精确多余字节数；未完成返回 -1。 |

Step results: `1` complete, `0` positive progress, `-1` would block, `-2` failure/EOF. The slot owns deadline and socket closure. / 每步结果：`1` 完成、`0` 有进展、`-1` 暂不可读写、`-2` 错误或 EOF。连接槽负责超时与关闭。

`Frame` is scoped, exclusive, mutable scratch; results become invalid next time the frame is reused. It is not safe to share across active connections. No semantic claim of complete RFC 9110/9112 support. Event mode supports strict chunked framing through `Chunks.Relay`: `Begin`, `Prepare`, `ReadStep`, `WriteStep`, `Surplus`; fixed window, exact size/data/delimiter and zero+entire bounded trailer validation. Bounded ASCII token/quoted-string chunk extensions are preserved verbatim; size lines are capped at 1024 bytes. The single Trailer declaration allowlists Content-Digest/Repr-Digest; unique declared fields only, ASCII opaque values, 4096-byte section, no digest verification. No terminal bytes forwarded before complete validation. Forbidden/undeclared/duplicate names or conflicting initial/nominated fields reject; TE on HEAD/204/205/304 responses, informational responses, upgrades, close-delimited responses and encoded path handling remain unsupported. Serial rejects TE. Event Content-Length streaming is bounded at 64 MiB declared size and 64 KiB windows; serial buffering is capped at 256 KiB.

## Traffic policy / 流量策略

| API | English | 中文 |
|---|---|---|
| `TrafficPolicy.NewRoutePolicy(rateMilliPerSecond, burst, startMs)` | Construct fixed-route token bucket and scalar counters. | 创建固定路由令牌桶和标量计数器。 |
| `RoutePolicy.Admit(nowMs)` / `LastDecision()` | Decide once using trusted monotonic milliseconds and expose the outcome. | 使用可信单调毫秒时钟作单次放行判断并返回结果。 |
| `RoutePolicy.RetryAfterMs()` | Exact positive wait for limited request; 0 after admission, -1 invalid. CLI integer rate yields exact Retry-After: 1. | 限流时返回准确的正数等待时间，放行返回 0，无效返回 -1；CLI 整数速率时 HTTP 429 输出精确 Retry-After: 1。 |
| `--failure-threshold` / `--failure-cooldown-ms` | Optional independent passive origin circuit; one generation-safe probe after cooldown, rejected requests never reach origin, no retries. | 可选独立路由被动熔断，冷却后单探测，拒绝不触达上游且不重试。 |
| `RoutePolicy.RecordAdmissionOutcome(decision)` | Aggregate an already decided route outcome without charging a shared bucket. | 汇总已决策路由结果，不消耗共享令牌。 |
| `RoutePolicy.RecordRequestBytes(amount)` | Count actual admitted decoded body bytes and reject negative amount. | 统计已放行实际解码请求体字节，拒绝负数。 |
| `RoutePolicy.Complete(statusCode, amount)` | Count an admitted fully sent response's status and body bytes. | 统计已放行且完整发送响应的状态及响应体字节。 |
| `RoutePolicy.RecordCompletionLatency(elapsedMs)` / `RecordAdmittedTimeout()` | Noncumulative latency buckets for fully sent admitted responses; timeouts count admitted deadline expiry separately. | 已放行且完整发送响应的非累积分桶延迟；另计已放行超时。 |
| `RoutePolicy.RecordFailure()` / `Reject()` | Count admitted incomplete response or explicit pre-admission rejection exactly once. | 分别记录已放行未完成响应或放行前明确拒绝，各一次。 |

`TrafficPolicy.NewRoutePolicy(rateMilliPerSecond, burst, startMs)` creates one fixed route policy. `Admit(nowMs)` uses trusted monotonic milliseconds and distinguishes `Allowed`, `RateLimited`, `InvalidTime`, `InvalidPolicy` through `LastDecision()`. 0/0 disables the limit; negative/mismatched/out-of-range configuration fails. `Reject()` records a pre-admission gateway rejection, `RecordRequestBytes()` counts actual admitted request body reads, `Complete(status, bytes)` records a fully sent admitted response, `RecordFailure()` records an admitted exchange that did not complete exactly once. Aggregate metrics include active/peak downstream slots and configured capacity. Metrics must not expose request paths, credentials, body content or unbounded labels.

单个固定路由使用可信单调时钟；0/0 禁用限流，错误配置失败。429 不访问上游，整数速率输出 Retry-After: 1；请求字节统计实际读取的已放行请求体，完成计数仅包含完整发送的已放行响应及其状态，失败单独计数。拒绝、限流各独立计数，无 IP 字典和请求内容输出。

Separate static Linux x64 `MainTls.wang` is the bounded serial comparison; `MainTlsEvent.wang` uses an opt-in per-slot nonblocking TLS provider through the shared gateway. Both verify TLS 1.3, explicit DER CA, DNS/IP and HTTP/1.1; no plaintext fallback or replay. Event mode optionally terminates loopback TLS with explicit DER cert/key; 1–16 slots or <=8 dual TLS, one fixed route and no origin pool. No public listener/mTLS/rotation. See README and bench receipt. / 独立可选静态 TLS 串行及非阻塞事件通道，单路由、最多 16 槽，可选回环 TLS 入站，双向 TLS 最多 8 槽，无上游连接池、公开入站和证书轮换；不宣称生产吞吐。

Fixed raw loopback TCP tunnel lives in `MainTunnel.wang` / `Tunnel.wang`. Independent 64 KiB windows, bounded slots/idle/lifetime and operator marker drain; no dynamic destination, no public bind. True native half-close propagates FIN after pending bytes flush, preserving reverse reads/writes. / 固定回环 TCP 双向隧道独立入口，每方向 64 KiB，支持真实 TCP 半关闭与独立反向传输。

Optional separate native Linux x64 / Apple arm64 MainTunnelReady.wang
uses checked persistent Net.TcpReady* owners (epoll/kqueue), compact ready
pair dispatch and exact registered logical socket/interest validation. Explicit
persistent --slots 1..127, default32; portable remains1..32. Config-only
reports readiness record count and exact preallocated payload window bytes,
not actual network verification. No hidden Win/VM/WBC fallback. Historical
Linux and Mac native lifecycle/pressure receipts remain scoped; no throughput
parity claim. See [ReadinessScale.md](ReadinessScale.md).
/ 可选 Linux x64 epoll / Apple arm64 kqueue 持久就绪入口；默认跨平台
TcpPoll 不变，不宣称吞吐或全平台并发调度。

`MainWebSocket.wang` verifies a bounded HTTP/1.1 WebSocket upgrade with canonical key/accept and offered subprotocol, then adopts fixed origin/client sockets into the same opaque duplex transport. Optional `--allow-origin` exact browser Origin allowlist (max 8), `--allow-no-origin true` explicit exception; unmatched/missing 403 and duplicate 400 before upstream. Authentication remains origin-owned. No negotiated extensions, frame validation, public bind or dynamic origin. / 固定 WebSocket 升级网关验收握手后据实透明转发，不协商扩展、不解析数据帧、不开放公网。


### Fixed UDP / 固定 UDP

`MainUdp.wang` flags: `--listen 127.0.0.1:0`, required `--upstream 127.0.0.1:PORT`, `--slots 1..32`, `--idle-ms 100..60000` (default30000), `--quarantine-ms 100..60000` (default3000), `--metrics-ms 0|1000..60000`, `--stop-file NAME` optional. Uses exact IPv4 peer records and nonblocking whole-datagram APIs, max4096 bytes, empty packets valid, independent upstream socket per admitted client, 32 active+retired maximum and finite quarantine; cumulative equal packet/byte credit must be available for exact configured-origin replies. No queue/replay, no arbitrary destination, no public bind or authentication. Stop marker closes sockets immediately and is not deleted. Actual Mac/Linux x64 gate only; no throughput or public deployment claim. / 固定上游，仅本机回环，逐客户端独立来源，有限包长/信用/空闲/隔离，保留空包，无转发队列或重试，停止标记不删除。


### Fixed WSS ingress / 固定 WSS 入口

`MainWss.wang`: explicit static TLS1.3 HTTP/1.1 ingress and fixed loopback WS origin (plaintext default; optional verified upstream TLS). WS flags and bounded marker/metrics plus required `--tls-cert PATH` DER certificate, `--tls-key PATH` PKCS#8 DER private key; 1..16 slots (default8) for plaintext origin; dual WSS requires both `--tls-upstream-ca PATH` and `--tls-upstream-name NAME` and max8 slots, verified TLS1.3/HTTP1.1 before upstream request, no insecure fallback. Explicit optional Origin exact allowlist. After established TLS, request forwarding scheme is HTTPS; client spoofable scheme stripped. Bounded cipher + application windows, nonblocking exact upgrade and opaque frames, authenticated close_notify before propagating source FIN, reverse queued data completes before server close_notify; truncation fails closed, no retry/queue beyond fixed windows. Linux x64 static independent Go gate only; dual WSS actual CA/name/plaintext negative and both authenticated close directions verified; no mTLS/rotation/public bind/throughput claim. / 独立 TLS1.3 WSS 入口、固定上游（可选双 TLS）、严格认证关闭及有限窗口，已验证 Linux x64，不宣称公网。


### Active HEAD route health / 主动探测

`Main.wang` plain event only: `--health-probe-path /health --health-probe-ms 1000` enables max one probe per immutable origin (1..16; up to8 routes), safe exact path/no query and interval1000..60000ms. Explicit fixed origin, HEAD/no body, canonical origin Host and configured forwarded host, 100ms async connect and 500ms absolute cap, strict 2xx complete bounded header. Initial unknown and failures exclude matching origin, all-unavailable route returns503 before origin without user slot consumption; recover on next successful scheduled probe. Independent passive policy remains conjunctive; unhealthy transition closes idle pool and invalidates older generation return, admitted requests may finish without pooling/replay. Aggregate `active_probes_started/succeeded/failed` and health rejects/blocking route metrics. Drain cancels outstanding probes; serial/TLS active probe rejected. Mac and independent Linux x64 grouped active gates proved. / 独立 HEAD、有界超时、严格2xx、失败只影响匹配路由，恢复及代际池隔离。


### Weighted fixed origins / 权重上游

`--upstream "127.0.0.1:9000@3,127.0.0.1:9001@1"` or same grouped UPSTREAM in `--route`; weight1..100, default1, max4 unique normalized fixed endpoints per route/16 total origin instances, global idle pool32, plain event only. `WeightedOrigins.Selection.Choose(mask)` smooth deterministic weighted round-robin with mask transition reset, one choice after route rate admission, no retry/replay. Independent origin active/passive health/pool generations; all unavailable503 before user-origin attempt. Host rewrite uses exact selected upstream. Serial/TLS grouping rejected; actual Mac and independent grouped Linux x64 gate, plus single-origin Linux TLS regression. / 固定权重、独立源健康及连接池、限流后一次选择，不重放。


WS/WSS optional first `--check-config` uses shared WebSocketConfig, bounded JSON
and no network/write/TLS parsing. Scalar duplicates rejected; only distinct
repeated Origin allows up to8. WSS metadata checks exact regular file/size1..16KiB,
private key group/world bits and complete CA/name, dual max8. No paths/labels
or key bytes printed; `tls_validated:false`. Marker startup exact absent,
runtime no-follow dangling/directory/inaccessible triggers fail-closed bounded
drain, retained marker. Actual Mac WS and Linux WSS config+drain and dual
adjacent protocols pass. No descriptor-private-mode or immutable content claim.


Shared `TlsFiles.Public/Private` used by serial/event HTTP1 TLS and WSS:
public material held regular descriptor exact bound≤16KiB/EOF/size before
and after; private key uses Wang `FsByteReaderValidatePrivate` and
`FsReadPrivateByteReader` same descriptor checked euid/mode/ACL, owned
direct read and caller wipe, always close. Errors generic full kinds, no
raw paths/bytes. No immutable content/all-memory claim or path-stat fallback;
H2TLS and H3 use the same loader; H2 client trust config/local name syntax
probe before private read, H3 key immediately wiped after H3Listen. Actual
H2 independent Go and H3 same-stack scoped, no independent H3 stack claim.
