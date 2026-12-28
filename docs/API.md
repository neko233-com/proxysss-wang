# HTTP API / HTTP 接口

| API | English | 中文 |
|---|---|---|
| `Frames.New()` | Allocate one reusable data buffer, header output, fixed span table and rules per connection slot. | 每连接槽预分配可复用接收、首部输出、固定区间表与规则。 |
| `Frame.Parse(end, request, headResponse)` | Validate ASCII metadata and framing in place. | 原地校验 ASCII 首部、边界与消息长度。 |
| `Frames.ValidPath(path)` | Validate canonical ASCII path for route configuration. | 校验路由配置中的规范 ASCII 路径。 |
| `Frame.Matches(host, prefix)` | Match exact case-insensitive host and path segment boundary. | 匹配不区分大小写的 Host 与路径段边界。 |
| `Frame.Encode(request, upstream, forwardedProto)` | Rewrite origin Host, strip hop and spoofable request identity headers, and retain end-to-end multiplicity. | 重写上游 Host，移除逐跳及不可信请求身份首部，保留端到端重复首部。 |
| `Frame.Read(conn, request, headResponse, deadline)` | Read fixed-length frame into reused bytes under absolute monotonic deadline. | 在绝对单调时钟截止时间内读取有界消息至复用字节缓冲。 |
| `Frame.Write(conn, request, upstream, forwardedProto, deadline)` | Send header and original body byte windows with bounded nonblocking progress. | 有界非阻塞发送首部和原始字节区间。 |
| `Frames.Reply(conn, response, deadline)` | Send the precomputed failure response. | 发送预计算失败响应。 |

`Frame` is scoped, exclusive, mutable scratch; results become invalid next time the frame is reused. It is not safe to share across active connections. No semantic claim of complete RFC 9110/9112 support. Chunking, informational responses, upgrades, close-delimited responses, large streaming bodies and encoded path handling are explicitly unsupported in this slice.
