# Bounded lazy event-frame buffers / 事件帧缓冲区按需扩容

## Ownership and capacity

HTTP/1.1 event slots allocate one 65536-byte payload window initially rather than the full 278532-byte frame data buffer. The existing header, output, chunk relay and pipelined carry capacities are unchanged. Legacy serial `Frames.New()` and active HEAD probe `NewHeaderOnly()` capacities remain unchanged.

A syntactically validated, fully parsed header with a buffered fixed-length body (<=262144 bytes) may grow the owned event data buffer once to its exact checked header-plus-body extent, never above the existing 278532-byte cap. Every already-read byte is preserved before replacing the owner buffer. This occurs at framing validation, **not** authentication/route admission: the existing policy of fully buffering small bodies before upstream dispatch is retained. Large fixed-length and chunked bodies still hand off to the existing bounded streaming path at the same boundary; no partial-body policy change. The receive allowance is capped by both remaining logical frame length and actual writable capacity; the existing TLS provider uses the same checked copy path and its own fixed plaintext window. Persistent connections retain their high-water frame data until full slot retirement, not repeated grow/shrink per request. Only after the slot owner retires origin/client sockets and clears carry is extra data capacity released back to a single window. No external allocator, global queue, concurrent shared frame or slot-limit change.

Current `--slots` default and maximum are 32. The theoretical idle **data-buffer capacity** reduction is 212996 bytes per slot (~208 KiB), or 6815872 bytes (~6.50 MiB) at the current 32-slot limit. This is arithmetic, not a measured RSS reduction or throughput result. Active high-water memory can still reach the old bounded cap; output/relay/carry/object allocation and transient grow-copy bytes are not included.

## Actual scoped regression

Official Wang 1.1.0 macOS ARM64 SHA256 `c91f029a0c06ccb59a06b695a1cb67923c8db8f04a6536876f4df45727f9c72c`, CWANG=0, empty PATH, one owner, exact base `1baaba34510b559f8ab4bf20685600aac79cb139`. Frames Git `41a443c2d8ef2c1c80dc36edea066b02fd6900e6`, Gateway Git `0efe4d4c2e34a120c6ee7d8ddd1fd27a278914e9`, test Git `d952210222e9084b40ed746871a57bf1d026b663`, real peer Git `79f3277229d4a561b86d6236785ae43ed3f50d8e`. Exact Main and TLS source closure staged, 18 pinned inputs, disposable scratch.

Selected strict 54 functions / 3 modules / 0 diagnostics, Source/WBC/Native each 3/3 (9 actual executions, zero failed/skipped/unsupported). Tests prove bounded growth only after parsed header, exact prefix/remaining/cap checks, persistent reuse then retirement shrink, unchanged serial/probe sizes, invalid/HEAD/large/chunk/pipeline cases and checked copy path. Separate TLS entrypoint strict 268 functions / 15 modules / 0 diagnostics; **source check only**, no TLS session, certificate, crypto or transport execution. Native plain Main build succeeded with 13 modules/plugins off, SHA256 `2938bc0f08a57a89da27c344f6b40456802b14d18b6d6978c9811afa692c2cd1`.

Independent real plain HTTP loopback smoke (ephemeral literal 127.0.0.1 only): 65537-byte fixed body with bounded precompletion observation of no upstream accept, pipelined successor; 262145-byte large fixed-body streaming with origin receiving a byte before remainder was provided; exact 65537-byte response. Four exact origin request records, byte digest match and no replay. Success stdout: `HTTP event buffers: buffered65537/pipeline; streamed262145; response65537; exact digest/no replay`. All seven commands exited 0, all stderr empty, owned scratch removed. No repeated prior wire gate, externally exposed traffic, large physical dataset, performance benchmark, measured RSS, real TLS or other target execution. Existing 1.0.11 repository sidecar/version/tag unchanged; this is scoped current 1.1.0 source evidence, not a declaration/installed release migration.

```sh
CWANG=0 wang check tests/EventBuffers.test.wang --ownership --json
CWANG=0 wang test tests/EventBuffers.test.wang --strict --jobs 1
CWANG=0 wang test tests/EventBuffers.test.wang --strict --jobs 1 --wbc
CWANG=0 wang test tests/EventBuffers.test.wang --strict --jobs 1 --native
CWANG=0 wang check src/MainTlsEvent.wang --ownership --json
CWANG=0 wang build-bin src/Main.wang --backend native --no-plugins -o build/lazy
python3 -B scripts/EventBufferSmoke.py build/lazy/proxysss-wang
```

中文：仅 HTTP/1.1 event 槽位初始以 64KiB 数据窗口运行，合法已解析小型定长正文按精确需求扩容，超过旧缓冲边界或 chunked 保持已有流式路径；小正文仍需完整后发源站。持久连接保留本连接最高容量，仅在关闭并彻底退役后归还额外容量。当前默认和最大 32 槽；理论仅数据缓冲容量减少每槽 212996B、总约 6.50MiB，非实测 RSS 或吞吐结论。Mac ARM64 官方 Wang 1.1.0 严格 54/3/0、Source/WBC/Native 各3/3；TLS 仅严格源码 268/15/0。实际普通 HTTP 回环：65537B 缓冲与流水线、262145B 流式、65537B 返回，四个源站请求精确摘要无重放。无真实 TLS、Linux/Kiri、全平台、生产规模或性能验收；现有工具链声明 1.0.11 未迁移。
