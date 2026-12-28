# HTTP API / HTTP 接口

| API | English | 中文 |
|---|---|---|
| `Parse(head, request, headResponse)` | Validate ASCII HTTP/1.1 metadata, strict framing, and bounded headers. | 校验 HTTP/1.1 首部字符、消息边界与长度。 |
| `SafeTarget(target)` | Accept origin form with canonical ASCII path segments; preserve query string. | 仅接受规范 ASCII 原始路径，查询参数原样转发。 |
| `RoutePath(target)` | Extract the path before the first query delimiter. | 提取查询分隔符前的路径。 |
| `EncodeHead(message, request, upstream)` | Rewrite request origin Host, sanitize connection and untrusted forwarding headers; retain end-to-end multiplicity. | 重写上游 Host，去除逐跳首部和不可信转发标识，保留端到端重复首部。 |
| `Read(conn, request, headResponse, deadline)` | Read bounded frame with absolute monotonic deadline. | 使用绝对单调时钟截止时间读取有界消息。 |
| `Write(conn, message, request, upstream, deadline)` | Relay validated metadata and byte payload. | 转发已校验首部及字节负载。 |

No semantic claim of complete RFC 9110/9112 support. Chunking, informational responses, upgrades, close-delimited responses, large streaming bodies and encoded path handling are explicitly unsupported in this slice.
