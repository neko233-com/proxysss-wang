# HTTP API / HTTP 接口

| API | English | 中文 |
|---|---|---|
| `Frames.New()` | Allocate one reusable data buffer, header output, fixed span table and rules per connection slot. | 每连接槽预分配可复用接收、首部输出、固定区间表与规则。 |
| `Frame.Parse(end, request, headResponse)` | Validate ASCII metadata and framing in place. | 原地校验 ASCII 首部、边界与消息长度。 |
| `Frames.ValidPath(path)` | Validate canonical ASCII path for route configuration. | 校验路由配置中的规范 ASCII 路径。 |
| `Frame.Matches(host, prefix)` | Match exact case-insensitive host and path segment boundary. | 匹配不区分大小写的 Host 与路径段边界。 |
| `Frame.Encode(request, upstream, forwardedProto)` | Rewrite origin Host, strip hop and spoofable request identity headers, and retain end-to-end multiplicity. | 重写上游 Host，移除逐跳及不可信请求身份首部，保留端到端重复首部。 |
| `Frame.StartRead(request, headResponse)` / `ReadStep(conn)` | Reset input state; take at most one bounded nonblocking read. Request surplus is carried by the slot, never mixed with origin response. | 重置输入状态，每步执行至多一次有界非阻塞读取；请求多余字节由连接槽独立保留。 |
| `Frame.ResumeRequest(carry, count)` | Restore the exact bounded read-ahead bytes after the previous exchange. | 恢复上一请求之后的准确有界前读字节。 |
| `Frame.StartWrite(request, upstream, forwardedProto)` / `StartWriteMode(..., persistent)` / `WriteStep(conn)` | Encode then forward header/body windows with bounded nonblocking progress; persistent mode controls separately selected client response or origin request connection semantics; never forward raw incoming Connection header. | 编码并有界非阻塞发送首部和原始字节区间；持久下游响应按连接槽策略设置连接首部。 |
| `Frame.ReadChunk(conn, remaining)` / `StartChunk(count)` | Receive a bounded exact-length fragment only after the prior fragment has been written; stream the original bytes without body-sized allocation. | 前一片段完整写入后，读取有界固定长度片段，原始字节流式转发，无整包分配。 |
| `Frame.StartReply(response)` | Queue the precomputed error response for nonblocking progress. | 将预计算错误响应加入非阻塞发送状态。 |

Step results: `1` complete, `0` positive progress, `-1` would block, `-2` failure/EOF. The slot owns deadline and socket closure. / 每步结果：`1` 完成、`0` 有进展、`-1` 暂不可读写、`-2` 错误或 EOF。连接槽负责超时与关闭。

`Frame` is scoped, exclusive, mutable scratch; results become invalid next time the frame is reused. It is not safe to share across active connections. No semantic claim of complete RFC 9110/9112 support. Event mode supports strict bare chunked framing through `Chunks.Relay`: `Begin`, `Prepare`, `ReadStep`, `WriteStep`, `Surplus`; fixed window, exact size/data/delimiter and zero+empty-trailer validation. Extensions, Trailer headers/nonempty trailers, TE on HEAD/204/205/304 responses, informational responses, upgrades, close-delimited responses and encoded path handling remain unsupported. Serial rejects TE. Event Content-Length streaming is bounded at 64 MiB declared size and 64 KiB windows; serial buffering is capped at 256 KiB.

## Traffic policy / 流量策略

`TrafficPolicy.NewRoutePolicy(rateMilliPerSecond, burst, startMs)` creates one fixed route policy. `Admit(nowMs)` uses trusted monotonic milliseconds and distinguishes `Allowed`, `RateLimited`, `InvalidTime`, `InvalidPolicy` through `LastDecision()`. 0/0 disables the limit; negative/mismatched/out-of-range configuration fails. `Reject()` records a pre-admission gateway rejection, `RecordRequestBytes()` counts actual admitted request body reads, `Complete(status, bytes)` records a fully sent admitted response, `RecordFailure()` records an admitted exchange that did not complete exactly once. Metrics must not expose request paths, credentials, body content or unbounded labels.

单个固定路由使用可信单调时钟；0/0 禁用限流，错误配置失败。429 不访问上游，本阶段不输出 Retry-After；请求字节统计实际读取的已放行请求体，完成计数仅包含完整发送的已放行响应及其状态，失败单独计数。拒绝、限流各独立计数，无 IP 字典和请求内容输出。
