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

## Opt-in measured frame data capacity and two-slot fairness

The ordinary `metrics ...` line is unchanged. With existing `--metrics-ms` enabled (1000–60000ms), the event owner also emits a separate fixed `frame_capacity scope=global slot_capacity=... active_slots=... idle_slots=... active_frame_data_bytes=... idle_frame_data_bytes=... total_frame_data_bytes=...` line at the same periodic cadence and terminal drain. This is the actual sum of each owned `frame.data.Len()`, including the stored header portion of a grown buffer. It is **not** a count of body bytes, RSS, allocator capacity, transient grow-copy memory, or relay/carry/output buffers. Default metrics disabled: no additional scan. Reload uses one global shared slot array, so this line is global, not attributed to an old configuration generation. The existing request/admission/response metrics line and rotating scheduler are unchanged.

Actual official Wang 1.1.0 macOS ARM64, compiler SHA256 `c91f029a0c06ccb59a06b695a1cb67923c8db8f04a6536876f4df45727f9c72c`, CWANG=0, empty PATH, one owner, exact base `3349d9d7ab05a6903d07620a9162e76f077cc488`. Gateway Git `da626682cb397221c8b462f5dbb656003058738e`, independent native-peer script Git `1bf16e603862c1ba09fc71afc7fa33cc89ba9aec`. Strict plain 239 functions/13 modules/0 diagnostics; strict TLS source only 269/15/0; native plain Main built 13 modules, plugins off, SHA256 `e3f16d019a1bc7d09e1c8b34efd340a683252b5471276567408c1ba56e186050`.

Actual two-slot plain loopback fixture (ephemeral literal 127.0.0.1): one held 65537-byte incomplete small-body request, one fast origin request occupied the second slot, a third request stayed queued with no origin dispatch while both were active. The real capacity gauge measured **131155 bytes active** (65537-byte held body + exact 82-byte header + second 65536-byte frame) and **131072 bytes idle** after both slots retired. Releasing the fast origin allowed the queued request before completing the held request. Legacy metrics matched requests/admitted/completed=3, failures/rejected/limited=0, exact request-body 65537 bytes, completed response-body 6 bytes, status2xx=3, peak/capacity=2, active=0. Three actual origin request records in fast/queued/held order and exact SHA256 body, no replay. Exact stdout: `frame capacity active=131155 idle=131072; 2-slot cap; fast/queued/held exact; admitted=completed=3`. All four commands exit 0, empty stderr, owned scratch cleaned. No historical tests repeated. This is measured data-buffer length/functional fairness only, not measured RSS, scheduling throughput or production connection scale. TLS check source only; no TLS/reload runtime, Linux/Kiri, external traffic, or installed release claim. Existing toolchain declaration 1.0.11 and historical release unchanged.

```sh
CWANG=0 wang check src/Main.wang --ownership --json
CWANG=0 wang check src/MainTlsEvent.wang --ownership --json
CWANG=0 wang build-bin src/Main.wang --backend native --no-plugins -o build/capacity
python3 -B scripts/FrameCapacitySmoke.py build/capacity/proxysss-wang
```

中文：开启已有 `--metrics-ms` 后才增加独立全局 `frame_capacity` 指标，原 metrics 文本、调度和默认开销不变。实际双槽回环测得两个活动帧的数据容量 131155B（包含已扩容帧 82B 头部），退役后两个空闲帧 131072B。慢请求未完成时快速请求及其后的排队请求先完成，第三请求未超槽位限制；原指标请求/准入/完成均为 3，失败为 0，源站顺序及字节摘要准确，无重放。仅 Mac 官方 Wang 1.1.0 普通 HTTP 实测；TLS 仅源码检查，不是 RSS、生产吞吐或跨平台测量。

## Actual failure retirement and timeout capacity

A separate one-slot native plain HTTP fixture covers the failure paths of the already published lazy allocation and opt-in metric. No product source, scheduler, timeout policy or capacity semantics changed. The same exact current gateway source was rebuilt using official Wang 1.1.0 Mac ARM64 SHA256 `c91f029a0c06ccb59a06b695a1cb67923c8db8f04a6536876f4df45727f9c72c`, CWANG=0, empty PATH, exact base `c014de99d4d50fedf926e857cd0516793dc53ad0`, exact 14 pinned inputs. Native 13-module/plugins-off artifact SHA256 `e3f16d019a1bc7d09e1c8b34efd340a683252b5471276567408c1ba56e186050` is byte-identical to the immediately previous capacity fixture artifact. New independent smoke Git `d2f1c7fe8486b7b0c12e2f52d53bc7ef874e0e44`.

Actual first request declared 65537 bytes, supplied one byte, and grew the frame to the exact header-plus-body capacity. Client then aborted before the full small buffered body; the independent loopback origin observed no TCP accept or request, legacy metrics one rejected and no admitted exchange/timeout/failure, and the retired slot's measured idle data capacity returned to 65536 bytes.

Actual second request supplied the full 65537-byte buffered body. The origin accepted one exact request record and deliberately withheld any response. The existing bounded phase deadline produced one 502, one admitted timeout/failure and no replay; the retired slot again measured idle 65536 bytes. Legacy aggregate requests2, admitted1, rejected1, completed0, limited0, failures1, admitted_timeouts1, observed request body65537 and completed response body0, peak/capacity1, actual active0. The single origin record's path, byte count and SHA256 were exact (no assertion of an exact raw upstream TCP accept count for the second case). Success stdout: `failure retirement idle=65536 twice; abort origin=0; stalled origin=1 exact; 502/timeout/failure=1; no replay`. Native build and new fixture exit 0, empty stderr, owned scratch removed; no old test/strict rerun needed for byte-identical unchanged source. No external traffic, real TLS, reload, Linux/Kiri, RSS, throughput, production scale or installed release claim. Existing toolchain declaration 1.0.11 and release/tag unchanged.

```sh
CWANG=0 wang build-bin src/Main.wang --backend native --no-plugins -o build/failure
python3 -B scripts/FrameFailureRetirementSmoke.py build/failure/proxysss-wang
```

中文：单槽失败退役增量实测，原产品源码/超时/调度不变，原生构建与上一容量验收产物 SHA256 完全一致。第一条声明65537B只发送1B后主动中断，已扩容但源站未接受 TCP 或请求，空闲容量恢复65536B；第二条完整65537B请求源站故意不回，已有超时机制产生一次502、一次 admitted timeout/failure，精确单源站请求、无重放，再次恢复空闲65536B。无实测 RSS、吞吐、TLS 或跨端结论。
