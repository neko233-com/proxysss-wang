# HTTP wire line-ending guard / HTTP 线路换行边界

## Contract

A complete HTTP/1.1 header ends with the exact four bytes CR LF CR LF. The public `Frames.Frame.Parse(end, ...)` now rejects an out-of-buffer index or any nonmatching delimiter before interpreting the header. `ParseBytes` also rejects inputs larger than its actual frame buffer. `HeadEnd(data,start,count)` validates the supplied byte count against the actual span and uses the safe upper bound `count - 4` after validation; negative start is clamped as before and signed-extreme starts cannot overflow. No extra full header scan, no change to the exact header or body byte grammar or framing caps. Header/chunk wire CRLF is distinct from Git LF/CRLF source handling. Request body, response body and pipelined carry remain opaque bytes, including NUL, FF, CR, LF and tab.

## Actual selected regression

Official Wang 1.1.0 Mac ARM64 compiler SHA256 `c91f029a0c06ccb59a06b695a1cb67923c8db8f04a6536876f4df45727f9c72c`, CWANG=0, empty PATH, one worker, exact base `f288c64b50d99110a1eb9a3964e2d15abd12f0b1`, reviewed `src/Frames.wang` Git `49884b5e1b6b103639131f54591134336f9fcf70`, selected test Git `3b7e1cf60309594c9d76bd45be57a769eb77f8e3`, independent Python peer Git `099f61ddd7165c29025974bb0ab140678317f788`. Other 11 exact current Main source inputs unchanged.

Strict selected check 68 functions / 4 modules / zero diagnostics, exit 0. Source, WBC and Native each 3/3 (9 actual executions, zero failed/skipped/unsupported), empty stderr. The first fixture-only lexical failure at `List<bytes>=` executed zero tests, corrected to `List<bytes> =` before qualification; no compiler or product policy changed. The three tests cover four delimiter-byte mutations, extreme indices, public capacity refusal, every split in the header and small chunk frame, malformed mixed line endings, exact byte body/carry and surplus.

Native `src/Main.wang` build produced a real 13-module executable with plugins off, SHA256 `a0cc91f5ccb02d21e686672d94316fe0e5493e1cb8b2e89dffab3bf9c8e6cf44`. The independent Python loopback smoke executed exactly the fixture's five-byte binary POST, pipelined successor, four malformed downstream headers (400, no origin dispatch), and one malformed upstream response (502, one origin attempt/no replay). Exact success stdout: `HTTP wire line endings: binary/pipeline exact; 4 local refusals; 1 origin 502/no replay`. All subprocesses exited or were retired by the owned fixture; stderr empty, scratch cleaned. Both listeners literal 127.0.0.1 with ephemeral ports. No external service, throughput, TLS or other transport claim.

Reproduce only this group in an owned scratch using the reviewed official target compiler:

```sh
CWANG=0 wang check tests/WireLineEndings.test.wang --ownership --json
CWANG=0 wang test tests/WireLineEndings.test.wang --strict --jobs 1
CWANG=0 wang test tests/WireLineEndings.test.wang --strict --jobs 1 --wbc
CWANG=0 wang test tests/WireLineEndings.test.wang --strict --jobs 1 --native
CWANG=0 wang build-bin src/Main.wang --backend native --no-plugins -o build/wire
python3 -B scripts/WireLineEndingsSmoke.py build/wire/proxysss-wang
```

Current qualification is this exact Mac 1.1.0 source cohort; Linux x64/Kiri and other targets were not rerun. Existing declared repository toolchain 1.0.11, manifest version, historical tag and other gates stay unchanged; no declaration migration or installed release inferred.

中文：HTTP 线路头部只允许精确 CRLFCRLF；不按源码换行规则去改写数据。直接解析与扫描现在先检查实际缓冲区范围、分隔符四字节和整数边界，不额外重复扫描。实测为 Mac ARM64 官方 Wang 1.1.0，严格 68 函数/4 模块/0 诊断，Source/WBC/Native 各 3/3，共 9 次，实际原生入口独立回环验证 5 字节二进制请求、流水线后继、4 个本地 400（源站零请求）及 1 个上游 502（一次请求、无重放）。无公网、大样本、性能吞吐、TLS 或跨平台验收结论；当前 1.0.11 工具链声明未迁移。Linux/Kiri 待单独验证。
