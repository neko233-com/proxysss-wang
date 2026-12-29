# Local bounded gateway benchmark

This harness is a narrow synthetic HTTP/1.1 GET benchmark, not a production load test. It launches one static Go upstream, a Go standard-library reverse proxy reference, and the supplied Wang gateway executable, in one isolated Linux x64 container. All requests use the same loopback path, request Host, fixed 1 KiB body, Content-Length response and connection-close policy. Every response is checked byte-for-byte. No real endpoint or credentials are used.

- Concurrency: 1, 8, 32; 0.5 s warm-up then 2 s measurement per phase, sequential phase order.
- Timeout: per-request 2 s; gateway child 35 s; whole container 50 s (+5 s kill grace).
- Metrics: elapsed time, successful requests/second, errors, successful-request P50/P95/P99, and sampled child VmRSS (50 ms interval). The direct path shares the harness process and has no isolated RSS number (0).
- Failed requests receive a 1 ms backoff; failed runs return nonzero. If the child disappears, subsequent phases are skipped. A successful-request latency quantile does not account for failures and does not imply adequate availability.
- Resource cap: 2 virtual CPUs, 384 MiB, 128 processes; network disabled, no published ports, read-only scratch mount, no image pulls. On an ARM Mac this is x64 emulation; do not generalize to a physical x64 server.

From the project root with a current const-capable Wang compiler, Go and a local Kiri Docker context:

```sh
set -eu
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/bench" bench/Bench.go
wang build-bin src/Main.wang --backend native --no-plugins --target linux -o "$scratch/gateway"
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
  --memory 384m --cpus 2 --pids-limit 128 \
  --mount type=bind,src="$scratch",dst=/bench,readonly \
  ubuntu:24.04 timeout -k 5s 50s /bench/bench /bench/gateway/proxysss-wang
```

The `ubuntu:24.04` image must already be available for amd64. The static target is preferred. For an explicitly dynamic diagnostic only, replace `--target linux` with `--target x86_64-unknown-linux-gnu` (glibc compatibility required).

## Initial diagnostic, Dec 28 (not a release result)

The initial FFI candidate's static musl binary failed startup with `Dynamic loading not supported (symbol: socket)`. The dynamically linked GNU target ran on the cached Ubuntu 24.04 image (sha256:6226d003cc97b3276d3822186efd8a17356b0c186e7210dd1fd8fc71d2ec1969), but failed sustained concurrency. This is evidence of an implementation gap, not an accepted performance baseline.

| Candidate | C | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go reference | 1 | 6170 | 0 | .142 | .245 | .509 | 54316 |
| Go reference | 8 | 12756 | 0 | .502 | 1.218 | 3.233 | 54752 |
| Go reference | 32 | 13566 | 0 | 2.188 | 4.314 | 6.446 | 56408 |
| Wang dynamic | 1 | 4612 | 0 | .183 | .462 | .755 | 333432 |
| Wang dynamic | 8 | 956 | 3399 | 1.461 | 1.959 | 2.442 | 282744 |
| Wang dynamic | 32 | 0 | 258605 | n/a | n/a | n/a | n/a |

The original diagnostic harness did not back off after errors, causing the large C32 error count. The child had disappeared (no RSS sampling); the exact cause was not captured, and OOM is not proven. The current harness fixes error backoff and fails the gate, rather than allowing this run to look successful.

Wang compiler SHA256 `ccb875f819930bf32bad24259de6c5b5e55ff4db05fc4c68b175fff58ecbca46`, initial source SHAs: Main `80ce1e6cc0e1afd9a4a6a02f42d8e4b94cd775951fedd64a418572564342e5dd`, Http `23aace8f3ebf880a5a2c35b4dee356b5d7c6aff1fdc2ce7b58d54a45df143a22`, Tcp vendor `402b9dd94bde0ed583e2014b0366a6903b4f3b02aef9b743020c0b03564aff32`. GNU executable SHA256 `79fb5a75e99dc56698c952ae6c7d1a4afdcac68d26d1e9a44c6cf8ebbf94ca74`.

This is a minimal Go reference, not a full-featured comparator. Rust proxysss is not benchmarked here; no feature parity, throughput superiority, live traffic, TLS, HTTP/2, pooling, or long-duration stability conclusion follows.

## 中文

小样本、隔离回环、固定 1 KiB 内容、关闭双方 keep-alive、同一上游与同一容器条件。仅测 HTTP/1.1 GET，失败即不通过。Wang 初版静态构建不能动态加载 libc；动态 GNU 诊断已证实并发失败、内存占用偏高，不能宣传高性能或生产稳定。后续应以静态可恢复的 TCP 内建接口、连接资源清理与正确的并发实现为基础，再执行本脚本。

### Count-bounded memory diagnosis

Append `--rss-diagnose` after the gateway path to run only the Wang child with cumulative 100, 1000 and 5000 sequential requests instead of throughput phases. It measures RSS before requests, then RSS after a 0.5 s idle period after each stage, plus RSS sampled every 100 requests, cgroup v2 memory.current and memory.events (when available). It stops at the first incorrect response, 20 s diagnosis deadline, 250 MiB child RSS, or 300 MiB container-memory sample; it does not intentionally force OOM. The child cleanup line records pre-kill RSS and actual process wait status; SIGKILL while RSS is still present can be the harness's own cleanup, not evidence of OOM. Never increase the cap just to let a leaking candidate finish.

## Fixed-frame static serial candidate, Dec 28

Exact local gateway commit `ed377b43a93cbac2d47292a42b306d70189bde15`, const-capable compiler SHA256 `8b4999b26fc74c5ecb00d80c02502bb54e43715108a12dc5bc1ddeb4e265dc4a`, static x64 ELF SHA256 `978cdde03984ca72edc8864d60e34b854272f5d403ef61164ea589095f14febb`. The fixed-frame gateway uses recoverable Wang TCP intrinsics instead of dynamic FFI and reuses frame buffers. Kiri used the same cached Ubuntu24 image and 2 CPU/384 MiB limits.

Count-bounded diagnosis: all 5,000 sequential requests passed exact status and body. Child RSS was **5,672 KiB** at startup and at cumulative 100, 1,000 and 5,000 requests (including sampled peak). Container memory.current increased from 64,053,248 to 70,688,768 bytes. cgroup low/high/max/oom/oom_kill/oom_group_kill counters remained zero. Own cleanup explicitly killed the child after the check, with 5,672 KiB RSS still present.

The following single short sweep passed every request, with no errors in any phase and no cgroup memory events:

| Candidate | C | Success count | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 43033 | 21516 | 0 | .042 | .061 | .103 | n/a |
| Direct | 8 | 80511 | 40246 | 0 | .172 | .399 | .598 | n/a |
| Direct | 32 | 85914 | 42931 | 0 | .688 | 1.332 | 1.610 | n/a |
| Go reference | 1 | 12377 | 6188 | 0 | .147 | .215 | .455 | 54212 |
| Go reference | 8 | 27406 | 13695 | 0 | .490 | 1.123 | 1.964 | 54364 |
| Go reference | 32 | 27178 | 13581 | 0 | 2.181 | 4.253 | 6.889 | 56440 |
| Wang static serial | 1 | 14944 | 7472 | 0 | .131 | .159 | .205 | 5672 |
| Wang static serial | 8 | 22253 | 11123 | 0 | .688 | .929 | 1.229 | 5672 |
| Wang static serial | 32 | 22034 | 11003 | 0 | 2.780 | 3.455 | 7.004 | 5672 |

This serial candidate was 20.7% above the minimal Go reference at C1, but 18.8% and 19.0% below it at C8 and C32 by measured throughput. Child RSS was about 90% lower under this synthetic test. These short, fixed-size, connection-close, emulated-x64 measurements do not show sustained production performance, real-server performance, physical x64 performance, or equivalence to full Go or Rust gateway features. Further concurrent implementation is warranted.

中文：原生静态版 5,000 次顺序小请求全部成功，进程 RSS 始终约 5.54 MiB，未观察到增长或 OOM 事件。短时同条件下 Wang 单并发吞吐比 Go 参考高约 20.7%，8/32 并发则低约 19%。不是全功能、长期压力或者真实物理 x64 生产验收，也不能说明优于 Rust proxysss。

## Fixed-slot event candidate, Dec 28

Exact candidate `8499fa986132e9ba9a5be3745393402f2a11305a` (same compiler as static serial), binary SHA256 `90669daca53cf2579f8c7f67ed3c2654397a11475c0cd7dc107f20ab1f8519c5`. Explicit `--gateway-mode event --slots 32` passes those flags through to the gateway. The 32-slot cap permits every client at C32 to have an active connection; the default 16-slot event configuration is not measured here.

For the same isolated container command above, append `--gateway-mode event --slots 32 --rss-diagnose --slow-smoke` after the executable path to run the slow-peer and memory checks instead of performance. The Linux Go fixture (no Python available in cached images) held one incomplete HTTP header, completed a second valid request in 1.957 ms, read the held client's 400 timeout, and checked another successful request. With 32 allocated slots, all 5,000 sequential requests then succeeded; RSS was **15,332 KiB** before, after 100, 1,000 and 5,000 requests, including peak sample. Container memory.current 70,742,016 → 79,437,824 bytes; cgroup events remained zero. This is a focused Linux slow-client isolation receipt, not the full Mac protocol/cap smoke.

| Candidate | C | Success count | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 43929 | 21964 | 0 | .041 | .060 | .103 | n/a |
| Direct | 8 | 82981 | 41476 | 0 | .168 | .396 | .578 | n/a |
| Direct | 32 | 86470 | 43215 | 0 | .680 | 1.310 | 1.634 | n/a |
| Go reference | 1 | 12475 | 6237 | 0 | .150 | .219 | .414 | 54168 |
| Go reference | 8 | 27170 | 13582 | 0 | .498 | 1.128 | 2.047 | 54544 |
| Go reference | 32 | 27730 | 13855 | 0 | 2.178 | 3.975 | 5.933 | 56380 |
| Wang static event 32 | 1 | 696 | 348 | 0 | 3.122 | 3.672 | 4.419 | 15328 |
| Wang static event 32 | 8 | 4335 | 2166 | 0 | 3.745 | 5.239 | 6.092 | 15328 |
| Wang static event 32 | 32 | 30883 | 15420 | 0 | 1.686 | 3.950 | 5.436 | 15332 |

At C32 event mode achieved +11.3% throughput versus the same-run Go reference and improved against the earlier static serial receipt (11,003 QPS, separate run). However C1 and C8 regressed sharply versus both Go and the earlier static serial receipt: -94.4% and -84.1% versus Go, respectively. **This candidate does not pass a general-purpose high-performance gate.** All response checks and memory counters passed; throughput is the limiting issue.

The event loop polls for progress, then sleeps at least 1 ms after four consecutive active no-progress polls. The roughly 3 ms C1 latency is consistent with sleeps between network phases; this is a source-based hypothesis, not a CPU/scheduler trace. A readiness-driven wait across actual active sockets is preferable to repeated fixed sleeps. An adaptive bounded active spin experiment would also need CPU/idle-cost measurement and fairness preservation; no change to memory cap is justified.

中文：当前事件循环解决了慢连接阻塞问题；32 并发比同次 Go 参考快约 11.3%，但单并发/8 并发大幅变慢，判定未通过通用高性能验收。应优先修正网络阶段间固定 1ms 休眠，而非提高资源限制。5,000 顺序请求期间 RSS 保持约 14.97 MiB，未观察到 OOM 事件。

## Final readiness-driven candidate, Dec 28

Exact gateway source `5ca0d17e7addc3110875b3649dbbed3b8f8408b0`, Wang runtime source `8883c00fedb324165b72d5e99a14532ac1344843`, final compiler SHA256 `aaad051724189c61a20a7616f1b6b698f2d3014e2a0221e47723fec3805f1723`. Exact native statically linked Linux x86-64 executable SHA256 `e6f9f2d61dcb0be25c8c7aaf8acf8beecb91cc0a2889b572a160780d65808f88`. Same cached Ubuntu 24.04 amd64 image, 2 vCPU/384 MiB, explicit `--gateway-mode event --slots 32`, connection-close 1 KiB GET. The readiness path uses the bounded TCP poll intrinsic and no periodic millisecond phase sleep.

Final Linux slow-peer smoke passed: a complete peer request returned in 0.694 ms while another peer held an incomplete header, that held peer returned HTTP 400 timeout, and the subsequent valid request passed. All 5,000 sequential requests passed exact response status and body. Gateway RSS was **15,360 KiB** at startup and cumulative 100, 1,000, 5,000 requests including sampled peak; container memory.current 73,908,224 → 80,617,472 bytes; all cgroup memory-event counters remained zero. Child cleanup was intentional SIGKILL after the successful check. No crash or OOM was observed.

| Candidate | C | Success count | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 43164 | 21581 | 0 | .041 | .059 | .105 | n/a |
| Direct | 8 | 82831 | 41403 | 0 | .169 | .391 | .575 | n/a |
| Direct | 32 | 84962 | 42462 | 0 | .686 | 1.325 | 1.698 | n/a |
| Go reference | 1 | 12558 | 6279 | 0 | .144 | .214 | .451 | 56364 |
| Go reference | 8 | 26736 | 13361 | 0 | .502 | 1.163 | 2.345 | 56676 |
| Go reference | 32 | 27390 | 13684 | 0 | 2.164 | 4.242 | 6.275 | 56480 |
| Wang readiness event 32 | 1 | 13834 | 6917 | 0 | .138 | .180 | .273 | 15356 |
| Wang readiness event 32 | 8 | 30891 | 15443 | 0 | .469 | .830 | 1.087 | 15356 |
| Wang readiness event 32 | 32 | 33099 | 16540 | 0 | 1.769 | 3.100 | 4.643 | 15356 |

Against the same-run Go reference, Wang achieved **+10.2%, +15.6%, +20.9%** successful throughput at C1, C8, C32 respectively, lower P95 and P99 at all three levels, and about 73% lower sampled child RSS, with zero response errors and no cgroup memory-event increases. This clears the narrow, synthetic short-run performance gate that the fixed-sleep event candidate failed. The frozen earlier static serial receipt was 7,472 / 11,123 / 11,003 QPS (separate same-environment run), so the new readiness event retains higher multi-client throughput but not the earlier serial C1 maximum.

Do not infer sustained performance, physical native x64 throughput, wider protocol coverage, true async upstream connect, CPU efficiency, keepalive/pooling or superiority to the full Rust proxysss. Explicit 32-slot event mode was measured; default mode/16-slot behavior is not inferred. The Go reference is intentionally narrow, using connection-close and the same upstream body, not a full product-feature comparison.

中文：最终就绪驱动版本通过本次窄范围静态 Linux x64 高性能验收。Wang 同次对比 Go 的 1/8/32 并发吞吐分别提升约 10%/16%/21%；尾延迟更低，采样 RSS 约为 Go 的 27%，全部零错误。5,000 次请求期间进程 RSS 保持 15 MiB，慢连接隔离通过。不是物理 x64 长期压力测试，也不代表具备完整 Rust proxysss 的功能或优于它。

## Downstream keepalive correctness and close regression

Exact gateway candidate `cf7ff1abe15e87d5f289dcc20c607c2aec6ce48a`, Wang `a21cc04641009e881f164575363ba2290de44c34`, compiler SHA256 `a5f1900fe235261a7fd8c049331efd7097692cf36374dbe52e0325aec69cde46`, native static Linux x64 binary SHA256 `440ee25403d23e39e118ef962434f27400caaa7697c0a6ccbc3a5df0d33fb8a1`.

Build the feature fixture separately from the close benchmark (both Go source files are standalone entrypoints):

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/feature-gate" bench/FeatureGate.go
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
  --memory 384m --cpus 2 --pids-limit 128 \
  --mount type=bind,src="$scratch",dst=/bench,readonly \
  ubuntu:24.04 timeout -k 5s 35s /bench/feature-gate \
  -keepalive -pipeline -cap64 -slow-keepalive /bench/gateway/proxysss-wang
```

This feature gate passed on the existing cached Kiri Ubuntu24 image: three sequential responses on the same downstream socket, distinct origin sockets (no origin pooling at this stage); four FIFO pipelined responses (GET, six-byte binary POST echo, HEAD metadata/no body, GET explicit final close) with partial surplus carried across exchanges; exact 64-request lifetime, close and EOF, a pipelined 65th never reached origin. A partial header on a reused socket allowed an unrelated peer to complete in 1.350 ms, received 400 close on timeout, and recovery passed. 76 tiny origin connections total, sampled startup/final RSS 15,936/15,956 KiB, all cgroup memory event counters zero. The optional stream flags in the fixture are not enabled or verified here.

Existing fixed-close regression, same sample size and identical Go reference, explicit 32-slot event mode (not a keepalive throughput comparison):

| Candidate | C | Success count | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 42287 | 21142 | 0 | .042 | .064 | .117 | n/a |
| Direct | 8 | 81097 | 40532 | 0 | .170 | .403 | .621 | n/a |
| Direct | 32 | 85650 | 42804 | 0 | .683 | 1.327 | 1.633 | n/a |
| Go reference | 1 | 11866 | 5933 | 0 | .150 | .240 | .510 | 56152 |
| Go reference | 8 | 26726 | 13359 | 0 | .508 | 1.148 | 2.219 | 56464 |
| Go reference | 32 | 27157 | 13567 | 0 | 2.181 | 4.417 | 6.834 | 57412 |
| Wang keepalive candidate, close requests | 1 | 14436 | 7217 | 0 | .129 | .167 | .214 | 15952 |
| Wang keepalive candidate, close requests | 8 | 30626 | 15310 | 0 | .467 | .864 | 1.188 | 15952 |
| Wang keepalive candidate, close requests | 32 | 32976 | 16474 | 0 | 1.827 | 2.876 | 3.916 | 15956 |

Wang close-request throughput +21.7%, +14.6%, +21.4% against same-run Go; no errors, zero cgroup memory event increases, lower tails, no material short-run close throughput regression against prior readiness receipt (separate run). Real keepalive throughput, upstream pooling, stream and chunked framing are not proven by this result.

中文：本阶段已通过客户端长连接、混合流水线、精确 64 次请求连接上限及慢连接隔离的 Kiri 小样本验收。尚未支持/验证上游连接池和大体积流式转发。原连接关闭性能未见显著退化，本数据不能宣传长连接吞吐。

## True asynchronous upstream connect: targeted Kiri gate

Exact gateway candidate `03b290a247039d00b195e791514cbb822eb7719f` with Wang `a21cc04641009e881f164575363ba2290de44c34`, compiler SHA256 `a5f1900fe235261a7fd8c049331efd7097692cf36374dbe52e0325aec69cde46`, static Linux x64 ELF SHA256 `7efb10479c6e3c9a029573add4929e83fc682c9a4b79df079db0b2698713a583`.

The same bounded cached Kiri environment and feature binary now supports `-async-failures`. Use `-keepalive -slow-keepalive -async-failures` before the gateway path to run the targeted affected feature gate. No entire earlier regression or throughput sweep was repeated for this change.

- Three exact sequential keepalive responses; no upstream pooling. Reused partial header allowed a peer to complete in 1.137 ms, then returned 400 close and recovery passed.
- Actual synthetic origin RST returned 502; a subsequent valid request recovered. Stopping the owned origin caused genuine loopback refusal and returned 502.
- A separate owned Linux listener with backlog 1, **two** filler connections and an independent timed-out dial proved its queue was saturated. Four concurrent client requests through another candidate gateway all returned 502 after their pending connect deadlines, completing together in 106.685 ms (not four serialized 100 ms waits). A fifth client disconnected after submitting a request. After a short 150 ms idle period, gateway FD count returned to exactly 11, matching the initial idle count. This demonstrates deadline cleanup, not immediate cancellation on downstream disconnect or remote blackhole behavior.
- Main fixture RSS 15,920 → 15,940 KiB, saturated fixture RSS 15,940 KiB. All cgroup memory-event counters remained zero. Both child gateways intentionally killed/reaped after checks; no uncontrolled external endpoint or large listener queue was used.

中文：真实回环连接拒绝、RST 与连接 pending 超时均通过。独立小队列饱和后，四个并发失败请求总耗时 106.685ms，而不是串行约 400ms；释放后 FD 11→11。提前断开的客户端只证明截止时间内资源回收，不代表瞬时取消。本轮不重复全量性能回归。

## Bounded Content-Length streaming: targeted Kiri gate

Exact gateway source `c72959ee53411c92622271f519dbc7dcaac65055`, Wang runtime `571cfdb1cae73e757cec8c8e3631542111f64a0e`, compiler SHA256 `c5a27a7f525ce1d827765b3899d47cb7108d0a97b27e43f65a840a3fa56563d2`, static Linux x64 ELF SHA256 `4942a61f860d68a1ae5ad3f2545eaf1c7c6bf190114b0fcf4d51c73209bf1d0d`.

Using the same compiled feature binary and capped cached Linux x64 Kiri container, run `-stream-request -stream-response -stream-errors` before the gateway path. This uses a deterministic 300 KiB binary pattern in memory (above the 256 KiB small-message buffer threshold) and no large files:

- Exact 307,200-byte upload: origin received 4,096-byte prefix before client completed upload; independent peer completed in .298 ms, then the remaining body and pipelined GET tail were checked byte-for-byte and in order.
- Exact 307,200-byte download: client received 4,096-byte prefix before allowing origin to complete response; independent peer completed in .343 ms. Deliberately paused downstream-reader check allowed another peer, then exact remaining data and same-socket GET tail succeeded. This validates early transfer and slow-reader isolation, not a measured kernel high-watermark or arbitrary-size memory bound.
- Late truncated large response was 200 with declared 307,200 bytes and exactly 4,096 bytes received, followed by truncation/close (no extra HTTP status bytes). Small truncated response returned 502 before response body. An oversized declared body of 67,108,865 bytes was sent **as header only**, returned 400 and never reached origin. No large allocation or transfer was attempted.
- 12 synthetic origin connections total; RSS 15,928 → 15,960 KiB at start/end, FD 11 → 11 after idle, all cgroup memory-event counters zero. Final recovery succeeded and child process explicitly cleaned.

Existing 1 KiB GET, fixed-close regression (not streaming or keepalive throughput), same CPU/memory limits and explicit 32 slots:

| Candidate | C | Success count | Success req/s | Errors | P50 ms | P95 ms | P99 ms | Sampled RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 43477 | 21738 | 0 | .041 | .062 | .106 | n/a |
| Direct | 8 | 82503 | 41237 | 0 | .169 | .394 | .572 | n/a |
| Direct | 32 | 85255 | 42611 | 0 | .688 | 1.333 | 1.706 | n/a |
| Go reference | 1 | 12586 | 6292 | 0 | .144 | .215 | .425 | 54292 |
| Go reference | 8 | 24393 | 12192 | 0 | .545 | 1.387 | 2.517 | 56448 |
| Go reference | 32 | 25268 | 12627 | 0 | 2.358 | 4.572 | 6.414 | 57024 |
| Wang stream candidate, close requests | 1 | 13421 | 6710 | 0 | .142 | .181 | .287 | 15960 |
| Wang stream candidate, close requests | 8 | 30757 | 15373 | 0 | .463 | .858 | 1.158 | 15960 |
| Wang stream candidate, close requests | 32 | 33249 | 16613 | 0 | 1.808 | 2.885 | 3.956 | 15964 |

The candidate was +6.6%, +26.1%, +31.6% in successful throughput versus same-run Go, lower P95/P99 throughout, zero errors and no cgroup memory-event increases. Compared with the prior keepalive-stage close receipt (separate short run), C1 was approximately 7% lower and C8/C32 similar. This is a short emulated-x64 regression measurement, not proof of streaming throughput or sustained performance.

中文：双向各 300 KiB 二进制流式转发通过，4 KiB 前缀先到达后才允许发送剩余内容；独立连接响应约 0.3ms。截断、仅大声明拒绝、流水线/长连接尾部及资源回收通过。未真实分配或发送 64MiB 数据，不宣称已验证任意大文件或内核缓冲高水位。

## Optional bounded origin reuse: targeted Kiri pool gate

Exact gateway source `19935fbef962049f8128ef021c94a74fb88e8178`, Wang runtime `571cfdb1cae73e757cec8c8e3631542111f64a0e`, compiler SHA256 `c5a27a7f525ce1d827765b3899d47cb7108d0a97b27e43f65a840a3fa56563d2`, static Linux x64 ELF SHA256 `70f6fb86effca96270d697fbc1278d8615803dccc75a86e355c71f477830c79c`. Same cached Ubuntu24 amd64 Kiri container, 2 vCPU / 384 MiB and network disabled, four gateway slots. Separate standalone tiny raw loopback origin fixture:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/pool-gate" bench/PoolGate.go
# Omit -pool for default-off sanity. Include it to enable exactly 2 idle origin handles.
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 384m --cpus 2 --pids-limit 128 \
 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 5s 30s /bench/pool-gate -pool /bench/gateway/proxysss-wang
```

- Default off: two exact client responses produced two distinct origin accepts and no live idle origin. FD 11→11, RSS 6,708→6,728 KiB.
- Pool on: distinct downstream connections reused one origin ID, upstream Connection keep-alive. Explicit response close, stale EOF, duplicate Content-Length, surplus response bytes and origin reset evicted the affected connections; fresh subsequent requests recovered.
- Non-idempotent six-byte binary POST received by origin exactly once, then actual RST and gateway 502. Stopping the owned origin resulted in refused POST 502 and zero origin receptions. No replay observed.
- Exactly 64 successful exchanges same origin, 65th new ID; after 2.8s idle timeout, a new upstream ID. Three interlocked concurrent exchanges retained exactly two idle origins, matching configured cap.
- **83 origin requests and only 11 origin accepted connections** in this mixed scenario. FD 11→13 with two idle handles→11 after stopping origin. RSS 6,708→6,732 KiB (four configured slots); no cgroup memory event increases in either fixture. Both owned child gateways intentionally stopped and reaped.

No new bulk throughput comparison was performed; the targeted default-off sanity passed and earlier fixed-close receipts are historical. Pool enabled/disabled throughput requires a dedicated matched persistent-origin workload; do not extrapolate this four-slot correctness gate to production load or compare its RSS to earlier 32-slot measurements.

中文：Kiri 已验证可选上游连接池（默认关闭），独立客户端复用、异常淘汰、POST 不重放、64 次使用寿命、空闲过期及最多保留两个空闲连接。混合小用例 83 次上游请求仅建立 11 条上游连接。FD 11→13→11，未观察到 OOM。此为功能验收，不宣称连接池吞吐。

## Fixed-route rate admission and aggregate metrics: Kiri gate

Exact gateway source `4ddc3548ba6ce299c0e3c0c678efb2c621e508fb`, compiler SHA256 `9a29ea06c3687eaf88905c79f62195a5504a54e484c7c1507248a4c8641eb81f`, static Linux x64 ELF SHA256 `afbf17ebbcbb51886d1f89dc9291358bfc81fa76eb3cbfdc8b7689fc7719129a`. The compiler was frozen while Wang HEAD was `571cfdb1cae73e757cec8c8e3631542111f64a0e` with uncommitted deadline/runtime changes; SHA256 of `git diff -- crates/wang-aot crates/wang-core` at emission was `f59fd010355c5567e8a01262f8081a22445a64e0439f352b4b21bbeb6fcae0a2`. Source and compiler SHA values unchanged before/after artifact capture. This is not attributed to a later compiler build.

Standalone tiny loopback fixture, same cached Ubuntu24 amd64 Kiri image and limits; explicit two gateway slots:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/policy-gate" bench/PolicyGate.go
# Omit -rate for default-off sanity.
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 384m --cpus 2 --pids-limit 128 \
 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 5s 20s /bench/policy-gate -rate /bench/gateway/proxysss-wang
```

- Default off: two immediate valid responses, two origin requests, FD 11→11, RSS 6,072→6,092 KiB. Serial mode with rate enabled and incomplete rate configuration both rejected before origin with exit code 2.
- Explicit rate 1 request/s, burst 1, metrics 1s: wrong route 404, valid 200, immediate HEAD 429 with raw zero-body EOF, refill after 1.1s, admitted POST actual RST 502 once, refill after 1.1s, final POST 200. Wrong-route and limited requests never reached origin; exactly three admitted origin requests with expected methods and bodies. Reset POST was observed once and not replayed.
- The 429 response intentionally **does not include Retry-After** in this static response implementation. Header absence is observed, not an asserted retry interval.
- Exact aggregate snapshot: `requests=5 admitted=3 limited=1 rejected=1 completed=2 failures=1 request_body_bytes=5 completed_response_body_bytes=4 status_2xx=2 status_3xx=0 status_4xx=0 status_5xx=0`. Completed status counters record completed origin responses; the gateway-generated 502 is represented in failures instead of completed 5xx.
- FD 11→11, RSS 6,072→6,104 KiB, cgroup memory events all zero; both test children intentionally stopped and reaped.

This is deterministic focused admission/counter correctness, not a load/throughput measurement, distributed per-peer fairness test, or complete public-ingress policy. No old performance sweep repeated.

中文：固定路由令牌桶与聚合指标已通过 Kiri 小样本验收。5 次尝试仅 3 次到达上游，HEAD 429 无响应体，无 Retry-After（当前有意不提供），限流恢复和 POST 不重放正常。计数与字节数完全匹配，FD 及 RSS 稳定；不是生产流量测试。

## Strict HTTP/1.1 chunked relay: targeted Kiri gate

Exact gateway source `056c304fd375e8852f98e2586c4582a99a588b49`, Wang `c8ab41365dc622de86dd8581aeb306325f79c7df`, compiler SHA256 `dd31316fba78d8c990db11098b589ba6147e3691e6b8e23ffc1c981db18e0a22`, static Linux x64 ELF SHA256 `46a172ba8fa7971f005cdb2cbcfdb4312f65f2ac744aa6d416c6292a73b54a57`. Same cached Ubuntu24 amd64 Kiri container 2 vCPU/384 MiB/no network, explicit four slots.

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/chunk-gate" bench/ChunkGate.go
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 384m --cpus 2 --pids-limit 128 \
 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 5s 30s /bench/chunk-gate /bench/gateway/proxysss-wang
# For serial mode's explicit rejection and fixed-length recovery, add -serial.
```

- 307,200 decoded binary bytes exact each direction, chunked TE actually observed upstream/downstream (not converted to Content-Length). Split size lines, data, CRLF and terminal zero, 4,096-byte early producer/consumer interlock, independent peers .964/.240 ms, upload FIFO pipeline surplus and download same-socket tail exact. The gate validates decoded body and transfer encoding; it does not infer identical packet segmentation.
- Five invalid header combinations rejected 400 before any origin request: CL+TE, duplicate TE, Trailer header, connection-nominated TE, multiple codings.
- Five deliberately split malformed body cases returned 400. For each case the origin header was deliberately observed before submitting invalid bytes; origin never completed the request. Bad size, extension, bad delimiter, non-empty trailer and oversized size-only declaration yielded decoded partial origin bytes **0/0/1/1/0** respectively. The over-cap `4000001` (64 MiB+1) chunk size was sent only as text; no large data allocation or transfer.
- Conflicting origin response framing returned 502. Late truncated chunk delivered 200 plus exact 4,096 prefix, then closed incomplete; late forbidden trailer delivered 200 plus exact four-byte prefix, then closed without second response status/body. Independent fixed-length recovery succeeded.
- Event fixture origin accepts/headers 15/15, complete origin requests 10, FD 11→11, RSS 7,000→7,032 KiB. All cgroup memory-event counters zero. Serial mode independently rejected chunked 400 with no origin request, then fixed-length request recovered, RSS 5,680→5,704 KiB; no cgroup memory events. Both owned child processes intentionally stopped/reaped.

Mac native fixture separately checked compatible pool reuse and decoded aggregate metrics; those are not claimed as independently Kiri-tested by this chunk-only gate. No repeated old close throughput sweep, no production throughput or chunked parity beyond these strict supported semantics. Extensions/trailers intentionally unsupported.

中文：Kiri 双向各 300 KiB 分块二进制体、前缀先到达、分裂边界、流水线尾部及异常回收通过。5 个歧义首部未触达上游；5 个后续非法分块均返回 400，因流式转发上游可能已见首部及少量数据，但全部未完成请求。晚期截断/非法 Trailer 关闭而不输出第二状态。超限只发送声明文本，未真的生成 64 MiB 数据。FD 及 RSS 稳定，串行模式明确拒绝分块。

## Bounded chunk extensions and connection gauges: Kiri acceptance

Source `de35979d37c738154dd65a5cee3193c7589ac858`; frozen Wang compiler SHA256 `dd31316fba78d8c990db11098b589ba6147e3691e6b8e23ffc1c981db18e0a22` (unchanged before/after), static Linux x64 ELF SHA256 `8abfd7be3fa3c59668a63d551311d26e8e8c54dab4ed4ca74aa475c58a3d4cd2`. The two updated Go fixture programs ran sequentially with the same cached Ubuntu24 amd64 image, 2 CPU, 384 MiB, network none, 128 PID cap and automatic cleanup. Use the commands above with the updated Go fixture sources.

- ChunkGate: 307,200 decoded binary bytes each direction, valid quoted extension on split first chunk, early 4,096-byte prefixes, pipeline and keepalive; peer 1.050/.145 ms. Five invalid headers rejected before origin, five body cases rejected without complete origin (decoded partial 0/0/1/1/0). Late truncated/trailer responses closed without second status. FD 11→11, RSS 7,004→7,048 KiB, no cgroup OOM or memory events. Go parses decoded bytes, Mac socket smoke separately validates exact extension wire prefix.
- PolicyGate: HEAD 429 no body, exact Retry-After: 1; five requests, three admitted, one limited, one rejected, two completed, one failure; exact request/response body totals 5/4 bytes, completed 2xx=2, active=0, peak=1, capacity=2. FD 11→11, RSS 6,204→6,248 KiB, zero cgroup memory events. Mac socket smoke separately observed two simultaneous occupied slots, active=peak=2.
- No new throughput claim, no production ingress. Both gateway children stopped/reaped; owned scratch removed.

中文：静态 Linux x64 的分块扩展、429 等待秒数和连接数指标已通过两组隔离用例；无 OOM、FD 回收。未重复旧吞吐基准，未验证非空 Trailer。

## Declared digest trailers and admitted deadline metrics: Kiri acceptance

Gateway source `1bf683fb56ab59a6d786e3dd42c7bd54c2edfcc8`. Static Linux x64 ELF SHA256: chunk gate `be0411e7097161ef1746e52f35e27a4476402c381c59166fce9ea28731cf9791`; policy gate `14f388050ecb64af3163382655deab879ced534154469581435e5588081d7aa4`. Shared compiler hash before each emission `e352591f8db1dfe4f93ec059d84585f9fe27b625133b5abc6d0309e1d9071bd7`; after the second run it had changed to `6554a4fb59e480fcf8bc5beb65caef145d97f4c6e11c346ee0b97046d2803575` due to concurrent core development. This receipt is for the exact tested ELF artifacts, not a frozen compiler attribution. Same cached Ubuntu24 x64, 2 CPU / 384 MiB / 128 PIDs / network none; sequential isolated containers, owned scratch removed.

- ChunkGate: 307,200 decoded bytes each direction with quoted extension, Content-Digest upload and Repr-Digest download field values exactly matched by independent Go protocol reader; split terminal, early 4096-byte prefix, FIFO and keepalive; peers .667/.159 ms. Five rejected headers before origin, five malformed bodies did not complete at origin; decoded partial 0/0/1/1/0; late invalid response no second status. FD 11→11, RSS 7,020→7,068 KiB, zero memory events. Mac raw socket smoke separately proves exact terminal bytes, declared-name restrictions, no replay and late invalid terminal omission.
- PolicyGate: first attempt at the added stall fixture got 429 before its token refill (correct admission behavior). The fixture now explicitly waits 1.1 s before opening the stall. Re-run admitted it, returned 502 on actual deadline, counted 6 attempts / 4 admitted / 1 limited / 1 rejected / 2 completed / 2 failures / 1 admitted timeout. Completion latency buckets summed to 2 (1 in 0–1 ms and 1 in 2–10 ms), not 3; no partial response included. FD 11→11, RSS 6,220→6,284 KiB, zero memory events.
- No production throughput or general trailer support/digest verification claim; loopback only.

中文：Kiri 隔离 Linux x64 实测显式声明的摘要 Trailer 双向、流式边界及真实上游超时分桶计数均通过。只测试小样本，无 OOM、FD 回收，未重测旧性能基准。

## Opt-in verified TLS origin: native socket acceptance

Proxy source `26c730ab6af4aa9f22ac13fa927692084b8382fa`. Wang opt-in TLS API introduced at `ab80d74c1d5a927de72b31fea4d2f4af1062f222`; exact APFS-cloned compiler SHA256 `cf442985fd02607807c471a81faa0862139848b9ef452f10e694b3dd085e2116` unchanged before/after. Offline Rustls static archive SHA256 `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`; actual static Linux x64 ELF SHA256 `eddea17a293cf82806823395a85411ac43dacb77f652af983066e69e28db52b0`. Reproduce on Mac with cached dependencies/images via `scripts/RunTlsGate.sh`. This compiles the separate `src/MainTls.wang` entrypoint only. Same isolated Kiri cached Ubuntu24 amd64 image with 2 CPU / 384 MiB / pid cap128 / network none.

- Independent Go actual TCP/TLS peer: TLS 1.3, selected ALPN http/1.1, verified DNS localhost and IP 127.0.0.1 SAN, SNI localhost on DNS path and no DNS SNI for IP. TLS-origin rewritten Host checked.
- POST binary 32,768 bytes (including NUL and high bytes) roundtrip byte-identical, HEAD bodyless. Wrong hostname and untrusted DER root each yielded 502, **zero unauthenticated application requests at origin**. The two expected peer handshake EOF errors occurred.
- Authentic partial HTTP response (declared 8 bytes, sent 2 and abrupt TCP close without TLS close_notify) yielded 502 before any response prefix. Reset POST reached the origin exactly once then 502, subsequent request recovered. Independent ledger recorded six total authenticated origin requests (five DNS, one IP).
- Strict compiler checks for both entrypoints passed without diagnostics before the run. Archive built offline with two jobs (~96 MiB target); the cloned compiler, generated one-day CA/server keys, Go fixture and all build/container scratch were removed. No production certificate, private key or binary is committed.

No throughput, FD/RSS measurement, event-loop TLS, TLS listener/public ingress, general trust-store/rotation or cross-platform native TLS claim. The default event gateway remains plaintext and archive-free. The TLS comparison lane intentionally buffers at most 256 KiB and processes a single exchange at a time.

中文：独立 Go TLS 对端、实际 TCP 套接字验证成功；双向 32 KiB、域名/IP 验证、错误证书/主机名拒绝、截断 502、POST 不重放。只为静态 Linux x64 串行比较通道验收；未测试事件网关 TLS 并发或公网入站。

## Opt-in nonblocking event TLS upstream: actual socket acceptance

Exact source `a4e58743c9e0b1cdd93de54215bcdccc590d3514`, frozen APFS-cloned Wang compiler SHA256 `2d1003cb509a927dab1bf252b26e0fbc5859bf5bca8e5419c981dbda7cdd47a9` unchanged before/after. Rustls static archive SHA256 `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`, tested static Linux x64 ELF `80528196948db31bec9300c34791fe7c9ce2fdaa768895193095a8fccd767ce1`. Reproduce on Mac with `scripts/RunTlsGate.sh --event`, cached Ubuntu24 amd64 Kiri container, 2 CPU/384 MiB/network none/128 PID cap, explicit four downstream slots.

- Independent actual TLS peer verifies the same DNS/IP SAN, SNI, TLS 1.3/ALPN http/1.1, binary POST/HEAD, unknown CA/wrong name no origin application request, truncated response 502 and reset POST once/recovery as the serial TLS gate.
- Actual streamed Content-Length 307,200 decoded bytes each direction; chunked 32,768-byte body with extension and declared digest trailers; two FIFO downstream responses routed to separate TLS sessions. Intentionally hold the first origin TLS handshake: independent peer completes in 0.673 ms, held request resumes successfully. No throughput claim.
- 24 additional sequential requests beyond the earlier exchanges prove session reuse past the backend's 16-live-session bound. First expanded FD check observed startup 11→final 12; diagnostic confirmed both warm and final 12 and identified the added descriptor as the same listener socket inode during the readiness poll (no extra origin inode). RSS 8,808→9,296 KiB, cgroup memory events all zero. Not sustained memory-stability evidence. Child gateways stopped/reaped, private generated keys and owned scratch (~96 MiB Rustls target plus artifacts) removed.
- Archive-free plaintext shared Gateway strict check and real Mac native smoke, FIFO/streaming/backpressure, chunk relay, virtual-route smoke all passed. State-machine source shared but no old throughput sweep performed. No TLS ingress, TLS pool/reuse, multi-route TLS, system trust/rotation, physical Linux or production sign-off.

中文：独立非阻塞事件 TLS 上游通过真实 Kiri 套接字：双向 300 KiB、32 KiB 分块摘要 Trailer、FIFO、TLS 握手阻塞时独立快请求、额外 24 次连接会话回收。FD 暖态稳定、无 OOM；不是生产压力测试或 TLS 入站验收。

## Opt-in loopback TLS listener and dual TLS

Source `aaba1201b25b34568328235f813175bfa0d1c783`. Three separate static Linux x64 ELF receipts, each using a frozen cloned Wang compiler and the same pinned offline Rustls archive SHA256 `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`:
- Dual test compiler `f4aff31416fb619df0ddbdd51f9bf9b4cabf0117eb9e7590a1ec834d1c9bae73`, ELF `ca498e6923033e245143b878d78785ae8c7af97279816258f83e0017a9045899`.
- Listener-only test compiler `4f46bfde873576c3a1df20bfdbc5674b322d8ec53ea90cce7263ba8c7ab68954`, ELF `350cc928436c8bb825b4c8b5f628996a689f2e7854462d617785aa8b09970a11`.
- Upstream-only regression compiler `d102144d90932da759adf1f048d31d90d8efb3f02f986d4cdcedd83d5329505a`, ELF `6a9bbf4c22c7474b0ab7c0cea0406e8a597f1ec3cb2d0e46f15d98e57fa5b261`.

Same cached Kiri Ubuntu24 amd64, 2 CPU / 384 MiB / pid cap128 / network none, four slots per fixture. Reproduce with `scripts/RunTlsGate.sh --dual`, `--listener`, and `--event` separately. No keys or executables committed; ephemeral fixture certificate/key files and all owned scratch cleaned. Archive target 96–97 MiB.

- Listener-only real Go TLS client verifies DNS localhost and IP SAN, binary echo to fixed plaintext origin and explicit trusted HTTPS forwarded protocol. Unsafe public bind, dual slots >8, insecure key file mode (dummy bytes), missing key and missing TLS flags each exit 2 pre-listen.
- Dual real Go clients/origins: wrong trusted root or hostname rejected each direction, zero application requests from unauthenticated clients, raw plaintext did not receive HTTP, silent inbound handshake timed out while independent request completed and fixture proved the silent socket remained open (3.627 ms); authenticated downstream close_notify EOF after complete HTTP. Verified 300 KiB fixed-length both directions, 32 KiB chunked with digest trailers, FIFO two replies and 24 more sessions. Held upstream handshake peer 12.770 ms then released/recovered. Earlier checks exhibited emulated timing jitter (~1 s) and one missed 1 s held-handshake signal; final fixture uses explicit interlock and bounded deadlines, not a tight latency SLA.
- Dual FD 11 startup → 12 warm → 12 final, extra duplicate listener inode observed during readiness polling; RSS 9,240→9,604 KiB, zero cgroup memory events. Upstream-only regression exact gate also passed, peer .815 ms, FD 12→12→12, RSS 8,692→9,228 KiB, memory events zero. Plain archive-free Mac native multi-route admission and chunk smoke passed.
- No claims of public ingress, client-certificate authentication, multi-root trust, rotation, TLS pooling, physical Linux or sustained throughput. All test children stopped/reaped.

中文：回环 TLS 入站与双向 TLS 均通过独立 Go 实际套接字验收；拒绝不可信标识、明文回退和危险启动配置；真握手过期，已验证完整响应 close_notify。本阶段仍不是公网、安全正式生产、并发吞吐或证书轮换验收。

## Explicit graceful drain: plain and dual TLS

Exact source `a591c733c49ef31bf837ac02f7c594a38e5291f0`. Dual static Linux x64 ELF SHA256 `d35cfee56b5ee33de381276e01d3280abfc1a53752154424d5cfcac71b06fc5e`, cloned Wang compiler SHA256 `6dcdad453475ddb970214418250bce266f06e0b82530bfff87d66254c6eead70` unchanged before/after, Rustls archive SHA256 `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`. Same cached Kiri Ubuntu24 amd64, 2 CPU / 384 MiB / network none / pid cap128, four slots; run `scripts/RunTlsGate.sh --drain`.

- Actual dual TLS: observed `draining` after operator marker, listener refused new sockets, authenticated idle peer and completed active HTTP peer received TLS close_notify, silent unestablished client handshake cancelled; active response 200/Connection close and no pipelined tail origin admission. Second process with 200 ms absolute grace cap forced one blocked origin exchange, no partial client response. Both exit 0 with expected forced=0/1; exactly two origin requests across two processes, marker content preserved. Owned transient fixture keys/processes/containers and 96 MiB archive target removed.
- Actual macOS native `scripts/DrainSmoke.py` separately passed warmed idle pool close, partial/idle client cancellation, one completed active HTTP response with no queued next admission, 200 ms stuck origin cap, listener refusal, exact origin ledger and no retained origin connection, stale/unsafe/serial config rejection and retained marker.
- No public network control endpoint, no signal-based trigger, no hot config reload. The explicit regular cwd marker is checked on 100 ms cadence only when configured; invalid/inaccessible marker triggers fail-closed drain.

中文：真实双向 TLS + macOS 原生明文均验证有界停机；停止监听与新请求、活跃请求完成或强制取消、TLS 关闭通知（空闲/完整回复）及空闲池释放、退出码 0。不是 SIGTERM 或热重载验收。

## Combined-feature plain gateway: two short rounds + 15 s C32 sample

Gateway source `bf5448a5c974a9e734a9fc463987fe6cd1350d6c`, frozen cloned Wang compiler SHA256 `6dcdad453475ddb970214418250bce266f06e0b82530bfff87d66254c6eead70` unchanged before/after, static Linux x64 gateway ELF `62b2ccd4b473aff60c02f232a35263a731071f658c0b7fc28a2c3c24b109314f`. Exact Go harness source SHA256 `de5aaf561ed12150171d95f9a72ac417155f4284c4b5e09c0d5a2637a0bb576c` and Linux fixture ELF SHA256 `db5cfe93de978220e985f79599cdf9da7213f8c342831223090337a0fb9b0a76`. Same existing cached Ubuntu24 amd64 Kiri 2 CPU/384 MiB/128 PID/network-none container; no other Kiri containers at start. Fixed 1 KiB Content-Length GET, both reference and gateway force connection close; no TLS, pool, rate, drain or other options during measurement. Plain gateway explicit event mode and 32 slots. Direct control runs once then Go and Wang sequentially, each two 0.5 s warmups/2 s measurements at C1/8/32 (warmup per phase), plus 0.5 s warmup + 15 s C32 sample. Builds and test artifacts cleaned. Current harness permits repeat 1..2, sustained 15–30 s, and stops early if child RSS >250 MiB or container memory.current >300 MiB. Outer timeout 100s (+5 s kill grace).

Use the command at the top with `timeout -k 5s 100s` and append `--gateway-mode event --slots 32 --repeat 2 --sustained-ms 15000`.

| Lane | C | Verified count | Successful QPS | Errors | P50 ms | P95 ms | P99 ms | Peak RSS KiB |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Direct | 1 | 32,271 | 16,135 | 0 | .048 | .130 | .351 | n/a |
| Direct | 8 | 66,581 | 33,279 | 0 | .193 | .546 | .918 | n/a |
| Direct | 32 | 73,060 | 36,512 | 0 | .782 | 1.676 | 2.432 | n/a |
| Go R1 | 1 | 11,796 | 5,897 | 0 | .148 | .282 | .554 | 56,128 |
| Go R1 | 8 | 23,151 | 11,570 | 0 | .566 | 1.426 | 2.995 | 55,948 |
| Go R1 | 32 | 22,470 | 11,230 | 0 | 2.561 | 4.824 | 7.266 | 57,560 |
| Go R2 | 1 | 12,072 | 6,036 | 0 | .147 | .260 | .514 | 56,672 |
| Go R2 | 8 | 19,988 | 9,993 | 0 | .639 | 1.724 | 3.483 | 57,024 |
| Go R2 | 32 | 19,261 | 9,618 | 0 | 3.004 | 6.518 | 8.797 | 57,460 |
| Go 15 s | 32 | 159,550 | 10,634 | 0 | 2.684 | 5.957 | 8.678 | 58,916 |
| Wang R1 | 1 | 12,557 | 6,278 | 0 | .152 | .197 | .330 | 18,256 |
| Wang R1 | 8 | 28,110 | 14,053 | 0 | .500 | .960 | 1.549 | 18,260 |
| Wang R1 | 32 | 31,198 | 15,588 | 0 | 1.905 | 3.104 | 4.863 | 18,260 |
| Wang R2 | 1 | 11,470 | 5,735 | 0 | .153 | .281 | .547 | 18,260 |
| Wang R2 | 8 | 23,140 | 11,535 | 0 | .585 | 1.201 | 1.933 | 18,260 |
| Wang R2 | 32 | 26,764 | 13,373 | 0 | 2.188 | 4.065 | 5.620 | 18,260 |
| Wang 15 s | 32 | 220,927 | 14,726 | 0 | 2.011 | 3.491 | 5.059 | 18,260 |

Arithmetic mean of two short rounds Wang vs Go: C1 6,006/5,966 (+0.7%, individual rounds +6.5%/-5%; **roughly parity, not consistent C1 advantage**), C8 12,794/10,781 (+18.7%), C32 14,481/10,424 (+38.9%). At C32 15 s, Wang +38.5% throughput and P95 -41.4% vs this same-run minimal Go reference, sampled peak RSS 69.0% lower. All samples zero response errors, no safety stop or cgroup memory events. Wang RSS before C32 sustained and after 0.5 s idle remained 18,260 KiB; Go 57,052→57,228 KiB with 58,916 peak. Container memory.current 101,339,136 after Wang and 132,141,056 after Go; both child cleanups intentional and reaped.

Observed variation in sequential rounds and lower direct throughput than earlier session reflect nonidentical host conditions. This is limited short emulated-x64 loopback performance, **not** throughput or memory guarantees for production, physical x64, TLS, larger bodies, mixed keepalive or Rust/nginx. Earlier separate-run 15 MiB RSS is not the current 18 MiB measurement; no cause attributed by this sample.

中文：同轮同环境小样本，C1 基本相当，C8 平均 +18.7%，C32 两轮平均 +38.9%；15 秒 C32 14,726 vs 10,634 QPS（+38.5%），P95 3.491 vs 5.957ms，进程采样峰值 RSS 18,260 vs 58,916 KiB。全部零错误、零 OOM；仅为平面短连接合成测试，不宣称公网长期吞吐、TLS、真实 Rust/nginx 或物理 x64 性能。

## Persistent game TCP transport: functional pass, active-lane performance failure

Exact gateway source `61926e6ced0857bbaf49bf281a5eb62b04da6718`, true shutdown-write Wang core API introduced in `8ac63ffad89912077e2caae14701b188de36e8a7`. Frozen cloned compiler SHA256 `e385956c267614e03f9e585abbbe7addbbb7d74e1b4be2146b84221907b3050b` unchanged before/after. Static Linux x64 tunnel ELF `e14597545c0752c6e79ba602b9c6aef48cf3485fdeca7f359514a3a5542b96d7`, WebSocket ELF `820ebcbe0fca385b9a6e4bb09d54946fcae0e220bf536cb67c01c0bf7293c03b`. Exact Go harness source SHA256 `00610d9239e12f32eafe9c27939f6ad9100b5fefdc18d6daba09ce162e9993dd`, static fixture ELF `39f41899ff007567d854de397bb6258e49483813a880ebb0ef499bdc7d1d8bc4`.

Same isolated cached Ubuntu24 amd64 Kiri (emulated x64, 2 CPU/384 MiB/128 PID/network none), no external traffic. Build and run `bench/GameTunnelGate.go` with both static gateway entrypoints. Exact functional gates passed first: raw true half-close in both directions with 256 KiB reverse payload after client and origin FIN; WebSocket real Go peer verifies 101, RFC accept and subprotocol, masked 256 KiB binary roundtrip, coalesced early frame, close frame and FIN. No general frame parsing or WSS claim.

Benchmark is **raw persistent TCP**, not HTTP short-close throughput. Both fixed routes cap 32 live connections and two 64 KiB windows per connection. The minimal Go reference uses two goroutines and explicit 64 KiB copies (wrappers suppress TCP splice/ReaderFrom) and propagates write-half-close. Each candidate starts 25 idle sessions, 4 periodic 10 msg/s, 2 downstream-stalled sessions and one continuously active 64-byte roundtrip ping/pong lane. Two 8 s measures after 0.5 s warmup with alternating order Go→Wang, Wang→Go. Initial 2 MiB fixture fit kernel buffers and was rejected before accepting performance data; final bounded slow payload is 8 MiB per peer streamed from repeated 64 KiB pattern, no body-sized allocation/file, confirmed both origin sends do not complete during measurement and every byte checked after release. Child memory soft stop 250 MiB/whole-cgroup 300 MiB; hard container 384 MiB. All sessions closed/reclaimed after each phase. CPU from actual child process utime/stime ticks and getconf CLK_TCK, percent of one CPU core. Peak FD/RSS sampled every 50 ms; metrics include start/session/peak/after.

| Mode/round | Active exact messages | Active msgs/s | Active P99 ms | Low-rate exact msgs | Low-rate P99 ms | Errors | Child CPU s (% one CPU) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 265,606 | 33,199 | .122 | 320 | .273 | 0 | 3.56 (44.5%) |
| Wang R1 | 48,372 | 6,046 | .327 | 320 | .335 | 0 | 7.84 (98.0%) |
| Wang R2 | 48,287 | 6,036 | .297 | 320 | .365 | 0 | 7.67 (95.9%) |
| Go R2 | 340,011 | 42,499 | .097 | 320 | .341 | 0 | 3.69 (46.1%) |

| Mode/round | FD before / sessions / peak / after | RSS KiB before / sessions / peak / after |
|---|---|---|
| Go R1 | 13 / 77 / 77 / 13 | 44,180 / 51,692 / 51,708 / 51,720 |
| Wang R1 | 11 / 136 / 136 / 11 | 9,688 / 9,700 / 9,700 / 9,700 |
| Wang R2 | 10 / 75 / 136 / 11 | 9,684 / 9,700 / 9,700 / 9,700 |
| Go R2 | 13 / 77 / 77 / 13 | 46,224 / 51,584 / 51,588 / 51,596 |

All exact messages and slow payloads, zero errors, no safety stop/cgroup memory events. Mean active Wang **6,041 vs Go 37,849 msgs/s (-84.0%)**, using >2× child CPU; Wang low-rate peers remain timely in this sample and ~81% lower peak RSS but active-lane throughput is a clear **performance gate failure** for persistent game transport. Do not extrapolate the earlier favorable HTTP short-close results to this workload. Current native TcpPoll uses linked-list handle lookup plus F_DUPFD_CLOEXEC/close for each selected record every poll; the observed transient FD peak corroborates descriptor churn. This is a source-grounded performance hypothesis, not an exclusive causal syscall trace. Prioritize ownership-safe persistent readiness registration/epoll or kqueue, then rerun this exact matched gate; no unsafe no-dup optimization or broad busy polling. Host/physical production, long soak, TLS and other protocols remain separate.

Reproduce:
```sh
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
wang build-bin src/MainTunnel.wang --backend native --no-plugins --target linux -o "$scratch/tunnel"
wang build-bin src/MainWebSocket.wang --backend native --no-plugins --target linux -o "$scratch/websocket"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/game-gate" bench/GameTunnelGate.go
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 384m --cpus 2 --pids-limit 128 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 5s 90s /bench/game-gate /bench/tunnel/proxysss-wang /bench/websocket/proxysss-wang
```

中文：Linux 真半关闭与 WS 功能通过，但 32 个长期游戏连接混合负载中，活跃 64 字节消息 Wang 约 6,041/s、Go 37,849/s（-84%），CPU 明显偏高；低频消息及背压隔离正确且内存低、零错误/OOM。不能宣传游戏长期连接高吞吐，优先消除每轮 O(n) 句柄复制/轮询开销后复测。

## Persistent game TCP: lifetime-safe poll-pin candidate rerun

Same tunnel/WS source as `61926e6ced0857bbaf49bf281a5eb62b04da6718` (checkout `82baa69c80e4b15362da5cc3c481638bd5e2792a`; unrelated UDP pure policy and HTTP health work not linked). Native Wang core poll changes public at `75fd5ca6121ad297d0477d43083d52922e56e81a`. Frozen APFS-cloned compiler SHA256 `1b9f75eb352391e3b8230dcd87081bedda81febae795f1a0ce32062b06297b42` unchanged before/after, static Linux x64 tunnel ELF `4e2d81df6daa35d7e086a6af1449cf4f0dcdb6c7b9508104dec1719c764a2232`, WebSocket ELF `2f7efc80f5e92fca80004982c04076d63f3aa5ba64f60d3c0c11a3a712e80164`. **Identical Go harness source and ELF** `00610d9239e12f32eafe9c27939f6ad9100b5fefdc18d6daba09ce162e9993dd` / `39f41899ff007567d854de397bb6258e49483813a880ebb0ef499bdc7d1d8bc4`. Same cached Kiri x64 2 CPU/384 MiB/no network, same alternating order, 25 idle + 4 low-rate + 2 slow + 1 active, same 8s per phase/0.5s warmup, 8MiB per slow peer streamed from reusable pattern window. Linux actual half-close and WS gates passed again, no code change to proxies.

| Mode/round | Active exact messages | Active msgs/s | Active P99 ms | Low-rate exact msgs | Low-rate P99 ms | Errors | Child CPU s (% one CPU) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 218,949 | 27,367 | .143 | 320 | .466 | 0 | 3.27 (40.9%) |
| Wang R1 | 87,005 | 10,875 | .307 | 320 | 2.191 | 0 | 5.55 (69.4%) |
| Wang R2 | 85,557 | 10,692 | .418 | 320 | 1.277 | 0 | 5.60 (70.0%) |
| Go R2 | 223,971 | 27,992 | .194 | 320 | .702 | 0 | 3.19 (39.9%) |

| Mode/round | FD before / sessions / peak / after | RSS KiB before / sessions / peak / after |
|---|---|---|
| Go R1 | 13 / 77 / 77 / 13 | 44,248 / 51,588 / 51,588 / 51,596 |
| Wang R1 | 10 / 74 / 75 / 10 | 9,700 / 9,716 / 9,716 / 9,716 |
| Wang R2 | 10 / 74 / 75 / 10 | 9,704 / 9,720 / 9,720 / 9,720 |
| Go R2 | 13 / 77 / 77 / 13 | 46,296 / 51,604 / 51,604 / 51,616 |

Compared with the **previous separate run**, Wang active mean rose 6,041→10,784 msgs/s (+78.5%), one-core CPU 96.9%→69.7% (-28.1% relative), transient FD peak 136→75 (-61), reclaimed to 10. Go reference also shifted materially (37,849→27,680 mean) indicating different host conditions, so this is not a controlled before/after causal speedup measurement; reduced descriptor churn is directly observed. Same-run Wang still **61.0% below Go** active throughput and uses ~1.7× child CPU. Low-rate messages exact, but low-rate P99 worsened in this run. All exact messages and slow payloads passed with zero errors/OOM and no safety stop; child/owned scratch removed.

**Active-lane performance remains a failed gate.** Poll pins and O(1)-expected handle registry eliminate major descriptor churn; next inspect hot native send/recv per-call F_DUPFD/CLOEXEC, fcntl/close, and/or persistent reactor, preserving lifetime/concurrent close semantics. Same workload must be rerun; no production, TLS or long-duration inference.

中文：轮询固定句柄生命周期优化后，同一测试的 Wang 活跃消息约 10,784/s（旧独立轮次 6,041/s，+78.5%）、平均单核 CPU 69.7%、FD 峰值 75（旧 136），但同轮 Go 27,680/s，仍慢 61.0%，低频 P99 变差。零错误/OOM，仅功能通过，性能未达标；下一步消除收发热路径重复句柄开销并实测。

## Persistent game TCP: I/O pins and corrected pressure baseline

Native lifetime-safe I/O pins and cached mode landed in Wang `d666c803cba8803b88c4eccec25976c33a546127`. First attempt (compiler `f357d6bdbc2a4a239dd5f9a2a29427c78f11f39cef2708dd34ddd5ea8b55b787`, tunnel ELF `409001c5162e6d8d2bf4165d1a00bd7a0145a0d73fc06186ad56ddcd59ea8f65`, WS ELF `398933dc6e7ada03e1200ca600cffa6080b86387f027a28fe8c84dfe4a4edb15`, original harness) passed both Linux functional gates but was **invalidated** when a slow producer finished before measurement ended. No QPS sample accepted. Socket buffering can absorb the smaller original 8 MiB transfer; merely having a client not reading does not prove upstream pressure. Revised harness sends 32 MiB/slow peer from a fixed 64 KiB repeated pattern (not body-sized allocation), rejects a completed producer before or during measurement, then drains and checks every byte. Two slow peers, 25 idle, four 10 Hz and one active; unchanged 2×8s with warmup, alternating Go→Wang then Wang→Go; same Kiri Linux x64 2CPU/384MiB/no network, 300MiB safety stop. Source and independently built Go fixture SHA256 `f9520fbd55079b2bc0ce1aedbf1515086cca470c4350172a8d961709d4d65af8` / `59ffd06e125dc0f9bc3fc920eb6b6cccd55812c9438c8f1ef453b15f029e4bcb`. Proxy checkout `0f36ccffefc925d0ff370e8b7a39f572c91296ca` (new optional WS Origin policy, raw tunnel unchanged), frozen Wang compiler `2f49b095d9f22f33926c3fd56b46dfb2e5528105f13a586db1c8db1e2528f180`, unchanged before/after; compiler includes I/O semantics and subsequent stdlib changes, source checkout observed at `387881dbf15322390ac0aea72633241239616ef6` with unrelated concurrent uncommitted edits, not an attestation of compiler exact source commit. Static ELF tunnel `1a600e97eb3dff07f5a46ff48a9e7ef6705bc56492d09d5e794b5a31c745f395`, WS `19cf5a23bdc12c892df2fcf45be79073a6ed5cdd430e93aad785eb2e133b31cf`. Functional Linux TCP reverse 256KiB after each FIN and independent WS masked 256KiB/101/accept/early frame/close passed.

| Mode/round | Active exact messages | Active msgs/s | Active P99 ms | Low exact messages | Low P99 ms | Errors | Child CPU s (% one core) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 312,186 | 39,022 | .078 | 320 | .548 | 0 | 3.64 (45.5%) |
| Wang R1 | 136,678 | 17,084 | .208 | 320 | .447 | 0 | 6.66 (83.2%) |
| Wang R2 | 112,184 | 14,021 | .244 | 320 | .315 | 0 | 6.00 (75.0%) |
| Go R2 | 227,478 | 28,432 | .146 | 320 | .367 | 0 | 3.41 (42.6%) |

| Mode/round | FD before / sessions / peak / after | RSS KiB before / sessions / peak / after |
|---|---|---|
| Go R1 | 13 / 77 / 77 / 13 | 46,312 / 51,608 / 51,608 / 51,616 |
| Wang R1 | 10 / 74 / 74 / 10 | 9,704 / 9,724 / 9,724 / 9,720 |
| Wang R2 | 10 / 74 / 74 / 10 | 9,708 / 9,724 / 9,724 / 9,720 |
| Go R2 | 13 / 77 / 77 / 13 | 46,292 / 51,688 / 51,688 / 51,692 |

All rounds fully drained 32MiB/slow peer after measurement and reclaimed sessions with zero errors/zero cgroup memory events. Scratch and children removed. **New baseline**, not causal comparison to prior poll-only fixture; original compilers were cleaned and host/load also changed. Wang mean active 15,552 vs Go 33,727 msgs/s (53.9% below), CPU79.1% vs44.1%, FD 74→10 (no transient duplicate observation), low latency comparable in this sample, peak RSS 9,724 vs 51,688KiB. Persistent active throughput remains a failed gate; no production, TLS or long-duration extrapolation. Use revised exact fixture for any subsequent reactor/slot-scan optimisation.

中文：原 8MiB 慢端负载被缓冲提前吸收，拒绝该轮数据。改用 32MiB 逐块复用 64KiB 内存、保持全部压力检测和精确释放验证；本次 Wang 15,552/s vs Go 33,727/s（慢53.9%）、CPU79.1% vs44.1%、零错误/OOM。新基线不能与旧负载作因果对比；长期游戏连接性能仍未达标。

## Persistent game TCP: readiness-first slot dispatch, matched A/B

Baseline proxy `809e6ab18722bead4e72f53e5c291b542714bce3` versus candidate only changes in `MainTunnel.wang`: maintain active count, conservative minimum-deadline lower bound, sweep only when due, read readiness before object lookup, update interest only after state change, one poll timestamp and unchanged rotating order. Candidate Mac functional TunnelSmoke passed 256 KiB duplex, 2 MiB stalled exact, independent peer .593ms, idle/reuse, marker forced drain, both true half-close directions. Separate native diagnostic (metrics enabled, not in timed A/B) with 32 live peers and 1,000 active 64-byte pings: poll calls4,047, ready steps4,032, deadline sweeps1, accepted/connected32, 64,000 bytes each way, no failures/timeouts. Approximately four polls per ping remains; next consider bounded immediate opportunistic send after successful read and compare.

Exact same frozen compiler `8bbba14a6e1e2ed504756dae44ea550ba337b57bc365a3e28360531df67b84ce` before/after (local compiler snapshot, no exact compiler source-commit attestation); Linux x64 raw baseline ELF `048286f053dbbdc95f04c9a4788dd3e81f4916c346694edd73c317154a0819cc`, candidate `b94d879ed8862957be8bbfaad92e3ead7dad986f03afd172880d1c5340a53f3c`, unchanged WS ELF `ce68016a7564cbfd7fb1b93496bfafe1d9d5c2171acb056b72bc1d9757ddf9da`. Go harness unchanged measured workload, optional third baseline binary argument to mirror Go→baseline→candidate→candidate→baseline→Go. Harness source SHA `b2465f7b3fcba808981241de185ab98f2ca57ec66b7aab419e5eeda733738caa`, Go ELF `1940c704c4e1ce40e29bbca4a7dffe4c8d9379d79a1cf05f955c0d89d48ecc5b`. Same 32MiB streaming pressure guard, 25 idle+2 stalled+4 low+1 active, 0.5s warmup, 8s measure; Kiri static x64 Linux 2 CPU/384 MiB, isolated network, same cgroup safety. Both raw ELF half-close gates 256 KiB reverse exact and WS gate 256KiB exact pass.

| Mode/round | Active exact messages | Active msgs/s | Active P99 ms | Low exact msgs | Low P99 ms | Errors | CPU s (% one core) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 282,059 | 35,253 | .102 | 320 | 3.972 | 0 | 3.50 (43.7%) |
| Baseline R1 | 118,308 | 14,788 | .210 | 320 | 1.775 | 0 | 6.58 (82.2%) |
| Candidate R1 | 125,594 | 15,697 | .176 | 320 | 1.564 | 0 | 5.18 (64.7%) |
| Candidate R2 | 125,360 | 15,669 | .234 | 320 | .927 | 0 | 4.94 (61.7%) |
| Baseline R2 | 100,503 | 12,562 | .279 | 320 | .535 | 0 | 5.82 (72.7%) |
| Go R2 | 304,441 | 38,041 | .151 | 320 | .948 | 0 | 3.48 (43.5%) |

| Mode/round | FD before / sessions / peak / after | RSS KiB before / sessions / peak / after |
|---|---|---|
| Go R1 | 13 / 77 / 77 / 13 | 46,364 / 51,548 / 51,552 / 51,572 |
| Baseline R1 | 10 / 74 / 74 / 10 | 9,704 / 9,724 / 9,724 / 9,720 |
| Candidate R1 | 10 / 74 / 74 / 10 | 9,688 / 9,724 / 9,724 / 9,720 |
| Candidate R2 | 10 / 74 / 74 / 10 | 9,684 / 9,720 / 9,720 / 9,716 |
| Baseline R2 | 10 / 74 / 74 / 10 | 9,704 / 9,724 / 9,724 / 9,720 |
| Go R2 | 13 / 77 / 77 / 13 | 46,296 / 51,708 / 51,708 / 51,732 |

Same-run baseline mean13,675 vs candidate15,683 (+14.7%), CPU77.5→63.2% (-18.4% relative), active P99 better both rounds. Mixed low-rate P99 (round1 improved, round2 worse), exact 320 messages each; all stalled 32MiB exact after release, zero errors/OOM, no safety stop, children/scratch removed. Candidate remains 57.2% below same-run Go mean36,647. Retain lower CPU/readiness correctness; performance gate still FAILED, no production or TLS throughput claim.

## Persistent game TCP: bounded eager-send, matched A/B

Baseline `6a480d2d729fcf31cf5f4a802e25267ef4fb3c47` versus `Tunnel.wang` candidate: after one successful nonblocking read, try one direct nonblocking send if that direction has not already attempted a write this step. Partial/AGAIN retains exact window for writable poll; no repeat send, bounded fairness, unchanged FIN after queued bytes, shared raw/WS duplex. Separate Mac native diagnostics with 32 live peers/1,000 exact 64-byte echo messages, metrics enabled only here: 2,059 polls, 2,031 ready steps, 1 deadline sweep, 64,000 bytes each direction, failures/timeouts0. Previous dispatch diagnostic was 4,047/4,032/1; expected two rather than four wakeups per ping observed. Mac real TCP 256KiB duplex, 2MiB pressure/FIN/idle/drain, independent peer .448ms; WS Origin allowlist, masked 128KiB/control/FIN, held handshake peer .293ms passed.

Exact frozen compiler `470b497495508dcc820865a1717cbe7252c10cb27f90faa959711c1bb4c73370` unchanged before/after, local snapshot not source commit attestation. Baseline Linux x64 raw ELF `29410aab4ea275bf63ceab67f2d66cd3d9826605bfdb8f0ff904df03ccd1e97e`, candidate `98db68ad78c8532ddbbea20c774344634cbbfb73ff379781c72a285fb42cb4ba`, candidate WS `552ee159696e1aa92d5bcc7d698eb9b54c7ba69f139859f8298c21e12b8c644e`, baseline WS `d62cd5aa8638c2f6db6b5943c794bc3f0fccd63d15e3bc3d1cbb352e338bc4ef` built but not executed in this run. Identical mirrored Go→baseline→candidate→candidate→baseline→Go harness SHA `b2465f7b3fcba808981241de185ab98f2ca57ec66b7aab419e5eeda733738caa`, Go ELF `1940c704c4e1ce40e29bbca4a7dffe4c8d9379d79a1cf05f955c0d89d48ecc5b`. Two 8s rounds and 32MiB-per-slow-peer fixed-window exact pressure, 25 idle/2 stalled/4 low/1 active; Kiri x64 2CPU/384MiB/no network, unchanged safety. Both raw Linux half-close gates 256KiB reverse bytes and candidate WS 256KiB masked/close-FIN actual pass.

| Mode/round | Active exact messages | Active msgs/s | Active P99 ms | Low exact msgs | Low P99 ms | Errors | CPU s (% one core) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 313,018 | 39,125 | .124 | 320 | .402 | 0 | 3.52 (44.0%) |
| Baseline R1 | 147,998 | 18,499 | .229 | 320 | 6.326 | 0 | 4.93 (61.6%) |
| Candidate R1 | 223,187 | 27,898 | .109 | 320 | .976 | 0 | 4.83 (60.4%) |
| Candidate R2 | 223,628 | 27,951 | .090 | 320 | .306 | 0 | 4.90 (61.2%) |
| Baseline R2 | 193,161 | 24,144 | .115 | 320 | .337 | 0 | 5.46 (68.2%) |
| Go R2 | 340,489 | 42,556 | .067 | 320 | .281 | 0 | 3.60 (45.0%) |

| Mode/round | FD before / sessions / peak / after | RSS KiB before / sessions / peak / after |
|---|---|---|
| Go R1 | 13 / 77 / 77 / 13 | 46,220 / 51,544 / 51,548 / 51,572 |
| Baseline R1 | 10 / 74 / 74 / 10 | 9,684 / 9,720 / 9,720 / 9,716 |
| Candidate R1 | 10 / 74 / 74 / 10 | 9,676 / 9,716 / 9,716 / 9,716 |
| Candidate R2 | 10 / 74 / 74 / 10 | 9,676 / 9,716 / 9,716 / 9,716 |
| Baseline R2 | 10 / 74 / 74 / 10 | 9,684 / 9,720 / 9,720 / 9,716 |
| Go R2 | 13 / 77 / 77 / 13 | 46,296 / 51,596 / 51,596 / 51,604 |

Exact same-run baseline mean21,322→candidate27,924 active msgs/s (+31.0%), CPU64.9→60.8%, active and low-rate P99 improved both rounds, zero errors/OOM, all pressure exact, all child FDs reclaimed. Same-run Go mean40,840, candidate remains 31.6% slower and ~1.37× child CPU; active performance gate remains FAILED despite meaningful improvement, no production/long-duration/TLS extrapolation. Owned scratch/process/container removed.

## Fixed UDP actual Mac and Linux x64 correctness

Wang public core `38a40195b2ddb277d152f3b6b04ed106d54f023d`; frozen compiler SHA256 `c3e76169163577aac536b6d98ed5866ab416774282fdf1ddf85927a28afb1c8f` unchanged before/after. Native static Linux x64 relay ELF `3a9cf650cd9ef1cb02ce3d6d0cfc936c98477bbacb2903e4da3ec2711c4154e9`; independent Go source/ELF `8ff98614ea7522379f61fc6dc02c06d8e2c7957d5ae29e73ecde3e1c0c721e4a` / `02058ec40f7c93de8c649b99c847ada4ff7ff35916dc435a63394dd7b6376286`; independent Mac Python source `b051b0fa497631ba905798fcbf4cd3b47c01733da11a1a592ca7ade949f00886`. Strict policy VM/native3/3 each. Both independent actual socket fixtures passed max4096/empty datagrams, exact disjoint association source endpoints and packets, wrong source, oversized client/origin, excess/missing reply credit, origin-as-client and capacity denied, finite quarantine holds old upstream ports while late replies cannot forward, new admission after reclaim, explicit operator marker terminates and gateway/upstream ports rebind, marker preserved. Each metrics: forwarded7 replied7 oversized2 denied4 capacity_drops2 send_drops0. Linux Kiri cached Ubuntu x64, 1CPU/128MiB, network-none with loopback, 25s hard cap, owned scratch/child/container removed. This is a bounded functional gate, not sustained UDP throughput, protocol authentication, service push or public/QUIC/DTLS readiness.

## Persistent game TCP: early-ready-record scan candidate rejected

Exact retained prior-compiler matched artifacts (not current central toolchain or current full proxy source): frozen compiler from earlier readiness scan stage 5d4e2654b1fda3f98000ae75c226d3db8092ffc348e247af926615ffed91a780; baseline MainTunnel source SHA256 a19bf658b8eb49354152e56be30b1da8c15d234ebe9997c6e12a928634ca35e9; candidate source 9385ed9476a4db190091a18f63015ff5ea548c569c09afb4f3420b71f4c4fc64; fixture source 1243f1ac21df9381de84a5019f884a013a7ae450ec7a8a98e05303230145ffbd (optional profile dispatch not exercised). Baseline ELF d02470c0f6306136a01b412caae40512ee4b00c6de5dd230abe9f0d984a67753, candidate eded6cce842e1b89fb64cac011c5807aafdc083cfed657ba8dadd24e9f4e55a4, old WS bed10532b2c3de732303a7f11d30f752b83a5b0c5b792295f9a444cce45b2c70, Go fixture binary 0ca689e3d9ffb1be3198e94a172d10187f6e13f8e27502abc38c38cad8d57f41. Candidate stops rotating slot scan once exact returned nonzero readiness records are consumed (listener separately accounted); no changes to I/O/lifetime/deadline policy. Both native half-close directions native 256KiB and old exact WS 101+256KiB close/FIN functional gates passed. The prior artifacts were retained specifically for matched comparison; not production performance or a current WebSocket acceptance.

Kiri cached Ubuntu24.04 amd64 image sha256:6226d003cc97b3276d3822186efd8a17356b0c186e7210dd1fd8fc71d2ec1969, 2CPU/384MiB, network-none, isolated idle observed twice and mid-run only own container 85.05MiB. Identical 32-peer mixture and pressure guard: 25 idle, four low-rate, two deliberately stalled 32MiB streamed from per-peer reusable 64KiB pattern, one active64B roundtrip. Every8s sample requires both stalled producers incomplete during timing and exact resumed data. Order Go/baseline/candidate/candidate/baseline/Go. No instrumentation in measured modes. All 6 rounds errors0, 320 low-rate messages each, FD baselines recovered, all cgroup low/high/max/oom/oom_kill/oom_group_kill counters0.

| Mode | Round | Active msgs/s | Active P99 ms | Low P99 ms | Child CPU one-core % | FD start/peak/end | RSS start/peak/end KiB |
|---|---:|---:|---:|---:|---:|---|---|
| Go | 1 | 29721.69 | .074375 | .724500 | 42.25 | 13/77/13 | 46496/51736/51744 |
| Wang baseline | 1 | 34254.63 | .071709 | .272875 | 60.37 | 10/74/10 | 9712/9732/9728 |
| Wang candidate | 1 | 32726.67 | .100083 | .441791 | 63.12 | 10/74/10 | 9704/9728/9724 |
| Wang candidate | 2 | 30836.96 | .104584 | .324667 | 61.62 | 10/74/10 | 9704/9728/9724 |
| Wang baseline | 2 | 34831.86 | .105792 | .419042 | 62.74 | 10/74/10 | 9712/9732/9728 |
| Go | 2 | 38779.94 | .096750 | 2.204209 | 44.62 | 13/77/13 | 46300/51512/51520 |

Same-run arithmetic means baseline34,543.24, candidate31,781.81, Go34,250.82 msgs/s. Candidate **-7.99% vs baseline** and higher mean CPU62.37% vs61.56%, therefore rejected/reverted; do not ship ready-record early-exit candidate or experimental profile branch. Baseline mean +0.85% vs Go, but Go rounds varied significantly (29.7k/38.8k); cannot establish general performance superiority/parity or causal improvement vs earlier runs. Baseline uses ~1.42× Go child CPU (43.43% mean), scoped RSS peak9,732 vs51,624 KiB (~81% lower), low-rate latency observed only in this workload, not sustained/physical hardware/public-production evidence. Next meaningful phase: actual current source builds and profiling of syscall/copies/CPU, not more speculative scan micro-optimizations.

## Current stable raw TCP diagnostic (Mac arm64, own process only)

Actual current published tunnel source65f34bc70c9411eb1def39d509f14e72f3128550, retained verified compiler b0f1664c7dc80e63d75d9bc056843f7ec85a7c25c75868f59c0381fcb2a8baed (earlier core stage), Mach-O bd2ef846a97f3ac73b17ee87974e103a5dc4eeee957672d01e8295e8d82fb147. Diagnostic source55e6fe200e5c442264303fa655ba691ebfe026c74e3a8ca9798b2c1951305090, Mac Go fixture92a691cabb4759991f90350fbfa3c2363604155acad3f019e74ccbb8f2fe4fe4. Use **explicit own newly generated path**:
```sh
go build -o "$scratch/game-profile" bench/GameTunnelGate.go
"$scratch/game-profile" profile-mac "$scratch/tunnel/proxysss-wang" "$scratch/owned-gateway.sample.txt"
```
Mac system sample attaches to only the child PID launched by the fixture (not a process name, not arbitrary processes), 3 seconds / 1ms while the same bounded 32-peer mixture runs (25 idle, 4×10/s, 2 stalled using 32MiB each from reusable64KiB pattern, 1 active64B). 74,759 active messages +200 low-rate in 5s diagnostic load, errors0; slow producers incomplete throughout, resumed exact bytes and all origins reclaimed. These counts merely prove meaningful activity during instrumentation, not performance throughput. Sample text hash8e53b65fffa82fb50c8bc9c39530838c6f783adc1ee2e703e1b2ef426e67b2be; raw path/addresses/process-specific data are not published. 2,021 wall-clock stack samples on one main thread; includes blocked syscall wait, not CPU cycle profiling:

| Top frame | Samples | Share of wall-clock stacks |
|---|---:|---:|
| poll | 1540 | 76.20% |
| recvfrom | 259 | 12.82% |
| sendto | 132 | 6.53% |
| native receive/poll wrapper | 23 | 1.14% |
| object getter | 8 | 0.40% |
| readiness getter | 6 | 0.30% |
| bytes op | 5 | 0.25% |

Excluding poll wait samples, send/receive account for391 of481 remaining samples (~81.3%), but these still include scheduling/kernel time. Evidence does **not** identify Wang object scanning/copied buffers as a dominant hot path, nor prove that waiting poll time is reducible CPU. An earlier early-ready scan change regressed. Next investigate persistent bounded readiness registrations (epoll Linux, kqueue Mac with safe logical owner/handle lifetime and generation checks) and direct on-CPU/event/syscall accounting on actual platforms; avoid speculative hot-loop or generic batching changes. Native Wang ordinary receive/send already use owned window without body-sized copies. No Linux QPS/CPU parity/public throughput claim.

Independent Mac kernel-only baseline after current tunnel diagnostic: 32 real loopback TCP pairs + listener, one unread byte, exact ready identity, persistent kqueue vs reusable poll array, 30,000 zero-timeout calls per mirrored round. At1 watched fd poll402.13/399.60ns vs kqueue185.60/182.37ns process CPU; at65 poll8540.53/8666.33ns vs kqueue183.17/180.70ns (~47× lower kernel-only CPU in isolated ready sample). Same byte retained, no data-sized allocation or external traffic. See docs/READINESS-OWNER-DESIGN.md and bench/ReadinessKernelMac.c for exact source/binary and proposed lifecycle. Excludes per-owner control update cost, wrapper/runtime/blocked waits and network application throughput. No implementation shipping or Linux epoll result.

## Fixed UDP mixed persistent peers: matched Go reference

Exact current proxy UDP implementation from `0c24d0a7a361b66a9d470ca201969fbe8ebec274` (checkout `649dd805f926b73995d8798306294dc70e800cd2`, skills-only difference). Frozen local Wang compiler `6a3957627dcaf65178162684a50709b2ba6069e72b6841bc3506f72cfb24b905` unchanged before/after, static x64 relay ELF `01050cd838e03793d12d465dd25b5a4d8373d546053aa4534f6fa5a044f10576`; Go source/ELF `cd8310f988c9eae9f56cafb92751beb3ea166a6f20717220da9272160db4f045` /`225f3ce71dd6e86d6fbb4db406469ab8d1d9f0fd9be7966a65842fc1edc9551e`. Local compiler artifact hash, not exact source commit attestation, incorporates UDP core. Kiri cached Ubuntu Linux x64 emulated, network-none loopback, 2 CPU/384 MiB, 300 MiB safety stop, hard timeout75s, 0.5s warmup then 8s measured each, mirrored Go→Wang then Wang→Go.

32 exact established peers, 27 idle + 4 low 10 Hz + 1 active synchronous 64-byte datagram echo. Each message contains exact client ID and sequence, source gateway must match; no retry, dropping responses invalidates sample. Independent Go origin tracks exact per-client upstream endpoints and rejects changes throughout lane including all 27 post-measure idle probes. Minimal Go relay reference fixed loopback IPv4 upstream, 32 dedicated per-peer sockets, max4096 packets/truncation rejection, exact response source plus capped packet/byte credit, goroutine per upstream; does not implement expiry/quarantine outside the measured <30s association lifetime. This is matching measured semantics, not equivalent whole production functionality. Separate correctness fixtures above exercise finite quarantine, negative source, malformed packets, capacity and marker cleanup.

| Mode/round | Active exact msgs | Active msgs/s | Active P99 ms | Low exact msgs | Low P99 ms | Errors | CPU s (% one core) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 298,783 | 37,347 | .129 | 320 | .535 | 0 | 3.35 (41.9%) |
| Wang R1 | 186,921 | 23,364 | .102 | 320 | .225 | 0 | 6.55 (81.9%) |
| Wang R2 | 208,830 | 26,102 | .083 | 320 | .287 | 0 | 6.36 (79.5%) |
| Go R2 | 335,883 | 41,982 | .084 | 320 | .395 | 0 | 3.58 (44.7%) |

| Mode/round | FD before / peak / after measurement (live) | RSS KiB before / peak / after measurement |
|---|---|---|
| Go R1 | 13 / 45 / 45 | 10,160 / 10,272 / 10,272 |
| Wang R1 | 10 / 42 / 42 | 5,328 / 5,344 / 5,344 |
| Wang R2 | 10 / 42 / 42 | 5,328 / 5,344 / 5,344 |
| Go R2 | 13 / 45 / 45 | 10,092 / 12,264 / 12,264 |

All post-idle source probes exact; zero errors/OOM or other cgroup memory events, no safety stop. Live FDs retained by design until process exit; all child processes/container/scratch cleaned. Wang mean24,733 active msgs/s vs Go39,664 (-37.6%), CPU80.7% vs43.3%, active/low P99 no worse this sample, lower RSS. UDP active throughput gate remains FAILED; no extrapolation to TCP/HTTP/TLS/physical hosts or public massive concurrency. Next eliminate repeated readiness record serialization and unchanged-clock table scans, retaining monotonic expiry and exact source/credit.

## Fixed UDP cached readiness and same-timestamp expiry, matched A/B

Baseline proxy `1539794ff3f94bcae796abdc07ff6be9b6377c80`, candidate caches per-slot registered handle, serializes readiness only on change, updates Open/Retire immediately, sweeps expiry/reclaim at most once per elapsed millisecond, skips no-ready slot objects. Policy `Advance` returns without re-scan only after the same timestamp has been processed; positive idle/quarantine bounds prohibit creating an already-expired entry. New same-timestamp credit/expiry/reclaim test, strict VM/native4/4. Independent actual Mac and static Linux x64 UDP gate both unchanged counts7 forwarded/7 replied/2 oversized/4 denied/2 capacity/0 send drops, source/packet/zero/expiry/quarantine/late drop/marker rebind exact.

Same frozen current compiler `6a3957627dcaf65178162684a50709b2ba6069e72b6841bc3506f72cfb24b905` unchanged before/after, baseline ELF `77f0873dbeead846b844212c1d06490a32b2015a511a8707643c453a8ce63bd6`, candidate ELF `218556432a0dd588ff148d89478064d8419296412c4fb289d9df50ae5ab5a66f`. Optional baseline argument mirrors Go→baseline→candidate→candidate→baseline→Go; same measured source-aware 27 idle+4 low+1 active exact 64-byte packet workload, 32 associations, 0.5s warmup/8s phases. Harness source/ELF `e21f5618737cd02e204041ba33611067b6ff6dab7906e06e723c47164aee6cd9` / `a409f90e6ccac4ac1a7ab823972af5c0d16377ed030b77595bbf060f3c65da64`, same independent correctness Go ELF `02058ec40f7c93de8c649b99c847ada4ff7ff35916dc435a63394dd7b6376286`. Kiri x64 2CPU/384MiB network-none, combined hard timeout115s and 300MiB safety stop. Reference matches measured exact peer/credit semantics, not expiry/quarantine outside <30s workload.

| Mode/round | Active exact msgs | Active msgs/s | Active P99 ms | Low exact msgs | Low P99 ms | Errors | CPU s (% one core) |
|---|---:|---:|---:|---:|---:|---:|---:|
| Go R1 | 248,045 | 31,001 | .179 | 320 | .907 | 0 | 3.20 (40.0%) |
| Baseline R1 | 62,146 | 7,767 | 1.129 | 320 | 2.822 | 0 | 3.89 (48.6%) |
| Candidate R1 | 116,889 | 14,607 | .794 | 320 | 2.149 | 0 | 3.42 (42.7%) |
| Candidate R2 | 115,505 | 14,437 | .718 | 320 | 3.047 | 0 | 3.54 (44.2%) |
| Baseline R2 | 93,259 | 11,657 | .761 | 320 | 9.196 | 0 | 4.68 (58.5%) |
| Go R2 | 118,147 | 14,759 | .902 | 320 | 1.318 | 0 | 2.35 (29.4%) |

| Mode/round | FD before / peak / after measurement (live) | RSS KiB before / peak / after measurement |
|---|---|---|
| Go R1 | 15 / 47 / 47 | 12,156 / 12,272 / 12,272 |
| Baseline R1 | 12 / 44 / 44 | 5,336 / 5,348 / 5,348 |
| Candidate R1 | 12 / 44 / 44 | 5,324 / 5,344 / 5,344 |
| Candidate R2 | 12 / 44 / 44 | 5,300 / 5,348 / 5,348 |
| Baseline R2 | 12 / 44 / 44 | 5,328 / 5,344 / 5,344 |
| Go R2 | 15 / 47 / 47 | 10,104 / 10,224 / 10,224 |

Candidate mean14,522 vs baseline9,712 msgs/s (+49.5%), CPU53.6→43.5% (-18.8% relative), active/low P99 improved both rounds, post-idle exact source probes passed all rounds, zero errors/OOM, children/container/scratch cleaned. Live FDs remain until child exit; combined shell adds descriptors equally. Go reference varies substantially between rounds (31,001→14,759); host/load was materially different from earlier separate run, **only this mirrored same-run comparison**, no claimed cross-run improvement. Candidate remains 36.5% below same-run Go mean22,880; UDP performance gate FAILED, no public or sustained-production extrapolation. Retain correctness and reduced redundant work.

## Fixed WSS ingress, independent Go native TLS+WebSocket correctness

Separate static Linux x64 `MainWss.wang`, fixed plaintext upstream, explicit DER cert/key, TLS1.3/HTTP1.1 and exact WS upgrade/Origin, X-Forwarded-Proto https after established TLS only. New bounded cipher pump, fixed app windows, no fallback or replay, authenticated close_notify vs raw FIN. Wang core TLS API source originally public `ab80d74c1d5a927de72b31fea4d2f4af1062f222` (later core changes incorporated by current frozen compiler; exact compiler source commit not attested). Wang check/ownership and shared WebSocket strict VM/native4/4, real plain WS regression 128KiB, Origin deny/allow, held peer .484ms all pass. Linux opt-in native static offline archive proof via `bash scripts/RunTlsGate.sh --wss`, cached Kiri x64 2CPU/384MiB network none, 40s cap, 96MiB temporary archive build/owned scratch/disposable P-256 certs removed.

First actual gate frozen CLI `754dd8267bb243dbca1b5deb7fca5bfb740acf815f5866cffeecc25721256db8`, ELF `f3b5f598494fb12b1f78f10b1c8df0d13e8e800cd0e9aeb93b86e324e607baf1` passed TLS1.3/HTTP1.1 trust/name, plaintext and Origin denial before origin, bad 101 encrypted502, exact masked256KiB/early/close frame/close_notify/FIN twice, abrupt raw truncation no replay, silent handshake peer54.4ms. Final guarded candidate adds authenticated client-first half-close and fail-closed impossible no-progress case: exact frozen CLI `6b424c8c7972a76ae64badde1f35649cc6bd96f4940a7ebc6eefcf09cccb9580` before/after, ELF `2984a6f537a0810c18b492cee5a6f8b1f5773ca0eb56f374dfca3263330b0a1e`, same offline archive SHA256 `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`, Go fixture source `8280597d3c46f390a5b2f4a7bf286b198a749622ddf15c664f003e80be6b434c`, script `0fdab8925c8b9c051210c275d1668b311981e978b3b5a11edf0e9081b596d823`. Final gate passed all earlier checks plus authenticated client-first close_notify→origin raw FIN→reverse256KiB→server close_notify, independent peer101.3ms during silent handshake. Exact 5 admitted origin connections across two successful origin-first, one client-first, one invalid origin101, one truncation path; denied TLS trust/name/plaintext/Origin never reached origin, no replay. No WSS throughput/soak, WSS upstream TLS, certificate rotation, marker drain acceptance, public deployment or other-platform claim. No keys or native artifacts committed.

## Fixed dual WSS ingress and verified TLS origin

Same separate WSS native entry; plaintext origin default preserved, dual mode explicit CA+name, maximum eight slots/16 total TLS sessions, no insecure fallback or replay. Both independent TLS pipes preserve bounded plaintext/cipher windows, validated upstream before HTTP request and each authenticated close_notify before corresponding TCP FIN; reverse flow remains open. Wang compile and strict ownership check pass. Frozen compiler SHA256 `8127c1b4dd42e6ddf46c3a66d0e6edd1f852a616edb261be900a2b6974ebe62b` unchanged before/after; static Linux x64 ELF `bca9ea0e0dc8bc0d5896398908beae8d35a43add52ed5bb7d6d3cccaceef6f1c`, offline TLS archive `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`; independent Go source `4c2cdfccbdf6574f1c8d92196556279cd6bdc5d7544dbbca54fe8a255fae3c03`, runner `7d2bdf477d5f3611fa685db3a5a98c56965d016a54505a8ba20fdf21cd93199b`. Local compiler artifact pin, not exact source commit attestation. Actual `bash scripts/RunTlsGate.sh --wss-dual`: one cached Ubuntu Kiri x64 network-none 2CPU/384MiB 40s hard cap, one offline archive build (96MiB temporary) and disposable certs, all scratch removed.

Same artifact executed both ingress-only (silent-handshake independent peer 96.96ms) and dual (106.84ms) modes. Each: Go verified client trust/name and TLS1.3/HTTP1.1; secure origin also asserts negotiated TLS1.3/HTTP1.1; wrong client CA/name/plaintext/Origin denied before origin; encrypted bad101 502; exact masked256KiB, early frame and close frames; two origin-first authenticated close orders and client-first authenticated close then reverse256KiB; raw client truncation no replay. Each exactly5 admitted upstream requests including deliberate invalid101 and truncation; no request for pre-origin denials. Additional negative wrong upstream CA, wrong expected name, and plaintext origin each exactly one physical attempt with zero upstream HTTP requests and encrypted502; plaintext origin saw TLS ClientHello, not HTTP fallback. Dual capacity9 rejected exit2. No mTLS, rotation, public deployment, WSS marker/soak or throughput claim; no cert/key/binaries committed.

## Weighted fixed-origin topology — targeted shared TLS HTTP regression

Mac actual `scripts/WeightedOriginSmoke.py`: smooth3:1 deterministic A,A,B,A ×5 (15/5), distinct per-origin reused socket, rate denial leaves rotation unchanged, selected reset POST seen one time by A/zero by B and no retry, independent passive and active origin recovery, all-down503 before origin, config caps/duplicate/unsupported modes. Strict weighted3/3 and passive health3/3 in VM and native; actual existing RouteSmoke, PoolSmoke, MultiRateSmoke (10 attempts/6 admitted/3 limited/1 rejected), HealthSmoke, ActiveHealthSmoke retained. Active gate re-run 14 probes/10 success/4 failure, 72 user attempts29 completed43 health rejected0 admitted failures/timeouts, generation stale response not pooled. These Mac functional receipts do not establish Linux grouped runtime or weighted throughput.

Affected shared single-origin `bash scripts/RunTlsGate.sh --dual` actual Linux static regression, not a grouped TLS claim: frozen CLI SHA256 `d5ca68c47cc50e34fec9d0bbedb09a56c1f2404c1952b1ecf304dbfa725f4d55` unchanged before/after, static gateway ELF `ca46504c16c8f011f38f3b57d201a2fb784c2b82039e0db51900709569f73b29`, offline TLS archive `d9a4841d8ef75e07b3368eba7b807633062fc2f7db82dc6148249639a4379aba`. TLS listener wrong client CA/name, no HTTP fallback, silent handshake expiry/independent peer 1005.690ms, authenticated close_notify; upstream trust/name/TLS1.3 HTTP1.1, 32KiB exact binary/HEAD, 307200 bytes each streamed, chunked32768 with digest trailers, held upstream handshake peer10.514ms, 24 sequential plus 2 FIFO, reset POST exactly once/recovery. FD11→11→11, RSS9432→9808KiB, zero cgroup memory events. Emulated host variable latency, no throughput inference. Owned archive96MiB/key/scratch/container removed. Linux actual grouped weighted and active probe still pending.

## Combined weighted/active HEAD actual Linux x64 closure

Public weighted source `5d0000af9659cdd7d538538750391b7360489f69`, independently compiled frozen CLI `546060c2127f7725bba93022a9638747a0abf554a5c5e5949152d618c4f40189` SHA256 unchanged before/after, Linux static gateway ELF `d8ecf2edc6dba2353c5121b8bb1a1a4ea516ee7df19a3c2f766872e9a2bd0e38`, independent Go fixture source/ELF `1206f1b22233d1d2ff481fb7b7896973b9ec1118d428897c83ac481e1c3a23a5` / `161b77877d7bc5f56068ae0d6e1b2404c7784b1f1a33c2fa28b2b17a66dc844d`. Kiri cached Ubuntu Linux x64 network-none loopback, 1CPU/128MiB, pids64, 40s cap. Actual exact twenty requests smooth3:1 (15/5), per-origin pooled peers, rate denial no rotation, selected reset POST one attempt/no replay, passive recovery, one user slot independent held HEAD and weighted recovery, malformed/non2xx all-down503 before origin, surviving B recovery; child/owned scratch/container removed. This closes actual Linux grouped and active functional scope (Mac separate stale-generation pool/drain fixture remains its own evidence). No throughput, public ingress, TLS weighted or full production claim.

## Native Linux x64 fixed H2C gateway

Wang core pin `ff66de5f9b1f7dcd7bd6b830ed8d424c097bccb7`, explicit archive only (see upstream docs/native-h2.md). Strict/ownership check and real static Linux x64 Kiri independent Go H2C origin + client, isolated network none 1CPU/256MiB/pids64, 20s cap. Same one client TCP and one origin TCP through all tests: held request stream while independent fast completes, exact 256KiB in both directions, request/response trailers, invalid authority or method or spoofed forwarding field 400 before origin dispatch, cancel/reset isolated and subsequent stream survives. Exactly four admitted origin requests, no retries. First attempt tried changing mode on pending origin handle and trapped (corrected). Protocol-reset policy made Go reopen a connection on invalid authority, rejected candidate; final local 400 stays same connection. No general H2/ALPN/H3/public or sustained throughput claim; caps exercised are bounded protocol lane, not maximum saturation.

- Compiler SHA256 `4f940aed20630df90c8b32c869541f9eb2814d22dbcdb0903e45e769111fb2fd`
- Archive `e293b6c3b2c1247092297d0211c91d93ab8c8a02beca87031846139c44f12655`
- Native gateway static ELF `bea3d6b132fb17d39129a9e2f4e9b1161a564ad85aefe39b4307af767fa474b0`
- Independent Go gate ELF `697975cba3b8226b3a63c1ad14f43c3cf7696dcd7f8a63bb99e2d0c72e28fb30`
- Gateway source `68913977069d10283d5610a5de30f1285a8995447fb6e2a5484a2317cc667505`, Main `19c591b261577ba34c83663b4fb72fbf49b97b4146a940823b07dd2b724a2d06`, Go source `64ca042d3b93fca29c7f25565d9b81bc5107103a5cba44a40bfdc9b3176915b6`.

Reproduce: `WANG_BIN=... WANG_H2_STATIC_ARCHIVE=... WANG_H2_UNWIND_ARCHIVE=... bash scripts/RunH2Gate.sh`. Exact trusted archive build upstream. Only local disposable scratch, no external traffic or GitHub Actions.

## Native Linux x64 dual TLS1.3 ALPN H2 fixed gateway

Wang core `31984c20c04fe48f46f439c0bc2e06eec90727bc`, exact frozen compiler built with disjoint in-progress aligned-value source, single opt-in combined archive. Strict ownership+native builds, same bounded Kiri Linux x64 independent Go client and origin, one CPU/256MiB/pids64/network none 45s cap. Both legs TLS1.3 exact h2 ALPN, upstream CA/name validation. Same one TCP connection per leg through held upload and independent fast stream, exact 256KiB duplex, both trailers, invalid authority/method/spoofed forwarded fields 400 before origin, cancellation/reset and surviving same connection stream, exactly four origin requests. Five independent wrong upstream CA/name/HTTP1 ALPN/no ALPN/plaintext cases: each one TCP attempt, no actual application bytes and no fallback/replay. Refactored clear H2C independently built using standalone H2 archive with invalid combined env and its full affected Go gate passed unchanged. Gateway TLS close_notify bounded best effort; no sustained/maximum pressure, public security or broad graceful shutdown acceptance.

SHA256:
- compiler `b99b08467f5a218ff687887d5ecd2bfb376b0afa0a06cdc77b0a411d9b6a3602`
- combined archive `edce8dee2c5b1af953b8dff7007121524adce5d3c1c25dbf765e8e4d3bd0d81c`
- secure gateway ELF `edd99bd03835ec14cbc16c4b447fbe7dba00cc64a0e87d76f8cdac45dfac003a`, Go gate `cec51cf557d452a19781b9c35ca0c24ed2a03fbe7b607b3373e37ae26ed79752`
- clear affected ELF `753673553ac1838ba1181feaa675aeb544318ae473d9d99b97695fd7a1ff65fc`, Go gate `697975cba3b8226b3a63c1ad14f43c3cf7696dcd7f8a63bb99e2d0c72e28fb30`
- stream map `fce65c7e29ad60aa23373089a770d206bd0ae5e0f11e6660855e05ea9c223b87`, TLS pipe `065ddf9a5e16b618c9633a7a9ff08ab7432d654c4ea8e541dd65ac5de3be45c2`, main `dd689b0d7934cc52c2fb5447099eaebb444c62fd12a2338d7e3a35d4123ad3c2`, Go fixture `d3fa8c6bcc6b671fa16466955a7153af0d14142f5b1bbdcd8050bdcaa7f013e8`.

Reproduce `WANG_BIN=... WANG_H2_TLS_STATIC_ARCHIVE=... WANG_H2_TLS_UNWIND_ARCHIVE=... bash scripts/RunH2TlsGate.sh`. Clear regression `scripts/RunH2Gate.sh` uses separate H2 archive. No Actions or external traffic; disposable keys/scratch only.

## H2 operator marker drain (clear and dual TLS)

Frozen compiler `96e3358fa29920f019aaaff3343ecb9e2e7d5ec50588d2c9b08b713bf62b8949` (current shared CLI binary; exact archive contract core 31984c20), strict and native build both entrypoints, independent Linux x64 Kiri Go gate 1CPU/256MiB/pids64 network none. 8/8 cases both modes: idle connection plus active held origin, operator marker then listener/new stream denied, active exact32KiB/trailer completes and forced0 aborted0; stuck active origin force300ms cancels with forced1 aborted0; pre-existing regular marker and dangling symlink (invalid fail closed) stop before admission and remain. TLS local close_notify flushed under drain deadline; reciprocal authenticated close unverified. First secure fixture attempted absolute DER paths outside its working-directory filesystem root, correctly failed startup; corrected fixture to copy disposable scoped DER files into its own root. Exact affected clear/secure 256KiB held/fast, trailers/reset and five negative origins gates also passed after bounded cipher read gating when H2 input remains partial.

SHA256:
- Combined archive `edce8dee2c5b1af953b8dff7007121524adce5d3c1c25dbf765e8e4d3bd0d81c`; standalone `2302e68f96258184f5188e88ba0585affea04a433972165a3bc2f647ddd59671`
- Clear ELF `900551fda0cac0784e3c8691e9e55a3aea6fab97dc49feb66dd634a53c6cff40`; secure ELF `91ed36007b764e18c517365e63c7de1aeddf29f7dc72e111155b3fe061093e18`; independent Go drain gate `19ff04f9e9615ae2b699412f76a7aa25d56de97e9abfcb77fb14e6efae80af50`
- Gateway `53757435da8ae510a5b8f4d3bddec5d36465289ee1c0737cc8b7e00e4d3063f4`; TLS pipe `c2b837cae9cbae04e0ac3277f071c3af5dd9d0e8320aa7b6e84ef662d6ae295f`; clear Main `8f74d94ef5e557938addea80c639e281e9f1a2bc476808c0827bbaf6afc68828`; secure Main `bfd5ffaa7131beeefc9aa8a106eb27b5c7a98d0511790620c212b0668e42bb76`; Go source `2a4872d44b898135e0c2c42eb0d32b282fd404a4f5a8101bd13afb2d7285107d`.

Reproduce `scripts/RunH2TlsGate.sh --drain` with exact compiler and both explicit archives/unwind. No Actions, public traffic, credential reuse or throughput/production signoff.

## Semantic header-end regression and bounded H2 capacity/pressure

Core `f24c427060baaaf1a2e7e99f08770c394766cd9a` new opt-in semantic REQUEST/RESPONSE header code bit0; legacy event code remains0. First 24-held candidate returned early NO_ERROR reset on clear active stream #3 because forwarded initial header-only request had a late empty DATA FIN. Fix terminal initial forwarding directly end=true, duplicate END suppressed; Rust exact unit and native Wang flag semantics passed. Targeted independent Go 40/40 immediate GET/HEAD/204 responses each clear/secure, one origin TCP. Same first unchanged pressure test then passed active/cap/cancel but FD baseline gate failed 15 vs12: Go CloseIdleConnections did not guarantee the fixture-owned raw peers closed. Diagnostic exact same workload with explicit closing of owned sockets only after cancellation, counted FD types, kept same exact baseline threshold; observed before explicit peer close 9 gateway socket descriptors vs baseline1, after closing four fixture raw sockets no residual gateway socket/FD. This is verified fixture lifecycle, not sweeping a gateway leak under the rug.

Linux x64 emulated Kiri 2CPU/384MiB/pids96 network-none <=35s, 3 connection x8 held POST producers: generated 4MiB max/stream, actual max each 65,536 bytes, no huge body allocations; 4th connection active8/8 small replies, ninth cooperative client stream waits/rejects, fifth connection no application dispatch while occupied, all24 cancel and recovery. Total origin TCP connections final6 (closed backlog connection may later be accepted but causes zero app; lazy upstream open remains open). Max observed latency not percentile or throughput.

| Lane | FD baseline / peak / after | RSS KiB baseline / peak / after | Max active latency |
|---|---|---|---|
| H2C | 10 / 18 / 10 | 5576 / 8364 / 8320 | 51.077917ms |
| Dual TLS H2 | 11 / 19 / 11 | 7516 / 12756 / 12564 | 60.257583ms |

Actual affected clear/secure multiplex256KiB, request/response trailers/reset, five TLS origin negatives and operator marker8/8 regressions also passed. No physical performance, sustained benchmark, public deployment or production signoff. Reproduce `scripts/RunH2TlsGate.sh --pressure` with exact updated standalone + combined archives. Scope is bounded resource and isolation evidence.

SHA256:
- compiler `92faf8a68973c2c1338402b30b0ddc1ccd9add0aa677f4eb79cd293243945b74` (concurrent disjoint nested source in compiler snapshot)
- clear archive `d9a2a3e9a8e3fe8d392370c5a27748c38bc99940cedb91de7e975269712562bd`; combined `97ab6995d623d961d49fe413bc311bafcd17dc52c605c487aa92078c1aed3d17`
- clear ELF `d8252e0b2685987d9c66352ea3325ad0a377f8a99ad887b38bab3f759d5c8bb6`, secure ELF `96b0d78a0f1250eddb2d38eb846bb732b926726c709da30c9fdb4d813fc6b6f8`, header gate `2431ca5ed65117f77f81e88e38c7b58fecbb68b7e2680930911b1a6eee24e005`, pressure gate `6fb24682061d1b6fb1cfecbe476667f1f55426239be5c9313594bbb56d9c35d7`
- Gateway `82765343b590338612bc9a6bb30eee59114c4e9ee8af5a97b1960ac2b9fd915b`, header source `136ae4f6926ffbe18d305a84bed25d6b8d8e57204bda59dfb94d7443bc293903`, pressure source `fd880e4f31f95a1402bc956ac5fe37ae03ca8083a90a031836a932beae5d27ae`.

## Native fixed HTTPS H3 gateway / QUIC

Wang native core `84c897ea90c602c40019a8618dd4dcd348b3f2c9` exact standalone H3 archive. Strict ownership and static Linux x64 builds, separate Rust mature H3 peers and applied Wang gateway in cached Kiri emulated x64 1CPU/256MiB/pids64 network none, 50s cap. Both legs actual TLS1.3 exact h3, verified CA/name, 256KiB duplex, held slow and independent fast, both trailers, reset/after, four accepted origin request paths same QUIC conn. Three invalid authority/method/spoofed-forwarded requests local400, separate Wang UDP observer received zero datagrams (lazy origin only after valid request). Four negative origins wrong CA/name/ALPN/missing ALPN zero app bidi streams and non-timeout rejection; no replay/fallback. Same mature QUIC/H3 implementation both sides, **not independent implementation interoperability**. Separate process proof and applied policy logic, no public, broad request policy, H3 graceful shutdown/capacity pressure or throughput claim.

Keys generated inside isolated network-none container using cached dev-only rcgen; only executables and script mounts, no private key mounted/copied. Exact scoped process and scratch cleanup. Reproduce `WANG_BIN=... WANG_SOURCE=... bash scripts/RunH3GatewayGate.sh`, pinned Wang source checkout.

SHA256:
- compiler `0f590264dd981e5ed89134564013dd07202814c3530a22d99e8da4943820d84b` (disjoint typed collection working source in same build), isolated archive `2426e78c0358208472e6cc22c31a039f88c7669b9c32ac0280a2f6d8564c4ac8`
- gateway static ELF `b5db62ff016f0bfd90974a7d44a1e98fe176309e71d6d547560af6014f2298f4`, policy probe ELF `39ba7731bc40235fcf872d6afd721b950699841e6841023357730b4773d5579b`
- mature Rust peer `6f8d05a03a029b0a9a0fa78400339fd907f51cff34dd865e0bec1b9833fe9535`, ephemeral generator `a5a14f400d59bb3cc48b4fd4db93033b3373e805732de92ada2dd272b8852a91`
- Wang gateway source `f456c4cb76b6b6072bc255f8f41043bcc30bafd6380d264ca433858801906bee`, Main `d67b69d9dfac84e1f9702e84c125b2cfba3dd079ea2c0ad6b57ee308462a56f8`, policy `b8fee140d70c723abd393f47bed3edf504c388407d35355c0ab32edeffc2978e`, shell gate `b7cadf030160f0c5e1799e966551f43fdac621a83bee99909809d81f1d990b03`.

### Applied H3 marker drain and bounded capacity

Wang core `bf9b53b595eee752fa599275b2e35e16be7b3b4b` optional H3BeginDrain. Actual Kiri Linux x64 same mature stack separate processes, network-none 2CPU/384MiB/pids96 50s cap; no private keys mounted. Existing admitted active32KiB + trailer complete under marker, idle peer observes refusal of new stream, late connection refused, cooperative close forced0 aborted0; separate force300ms cancels admitted stuck response forced1, origin cancellation observed. Existing stale regular/dangling symlink markers retained; invalid metadata fails closed. No assertion of reciprocal delivery acknowledgment beyond fixture-observed payload.

Capacity: 2×8 distinct held POST streams; each ninth and fourth app session refused; third app session eight exact fast responses, maximum 90.272ms. Each held producer exact bounded max49,152 of 4,194,304 bytes from reused 8KiB pattern; origin intentionally does not consume. All 16 canceled, origin observes 16 cancellations, explicit fixture-owned peer closure, recovery exact. Gateway FD baseline/peak/after 18/30/18, RSS KiB 8008/12960/12236. Observed bounded scenario, **not** queue-overflow exhaustive test, production pressure or sustained throughput. The initial fixture had a double-increment idle expected-byte index; corrected and final grouped gate passed. Affected existing separate mature Rust peer regression 256KiB held/fast/reset/trailers/same connection, local 400/zero UDP and four upstream trust/ALPN negatives all passed once on unchanged final gateway.

Reproduce `WANG_BIN=... WANG_SOURCE=... bash scripts/RunH3GatewayGate.sh --lifecycle`; default existing H3 policy and trust gate remains. Exact SHA256:
- frozen compiler `03887cea65437659de5353711e527cf0f9e20fe32ae8a10c558485a8681774da`, H3 archive `49eded67075782e86be3a41e135522760b5b04d90b94415823d3a780c93aab73`
- gateway ELF `aa6e411a4cfb9c924ccba8644ced5eb5928b6155d011046a35f9e17358b65ca4`, lifecycle ELF `f244d4a00f1063d3bd65c94cc7710d9c284b7963c8e4150b759b6194d0f62d07`, policy ELF `e1f6fd1ac28acfc93e1cf17fc3a32006e9812cba39bde9d4c3b0170aef945bb7`
- Rust peer `6f8d05a03a029b0a9a0fa78400339fd907f51cff34dd865e0bec1b9833fe9535`, disposable cert generator `a5a14f400d59bb3cc48b4fd4db93033b3373e805732de92ada2dd272b8852a91`
- gateway source `a78a5a82ce1ec85767fc11d73fc946fed4b77e6a91ac987e7b86c6f83ab96e47`, Main `421fea1939bb954dd22256f6e73f36f1d90625c7df51574ed5abf878d05935e3`, lifecycle source `c963ea2f29574a16790ab1db1bcfc90ceb15dc29fc7fa20ae37a040cbb5e5857`, lifecycle shell `ba20dd67107225883fbfce076b3ea9e60b686ed622d743777a8018c881bd486f`, reproducible launcher `c45920f62f6a7dcc74928c7cd69fa32cb09832e1ac9450a8a6900cfd586421e4`

### H2C/secure H2 lazy fixed-origin admission

Actual independent Go peers on bounded cached Linux x64 Kiri network-none, 1CPU/256MiB/pids64 outer45s (unrelated Kiri CI/buildx containers were present; no throughput interpretation). Idle raw TCP client (secure variant completes trusted TLS1.3 ALPN h2) and three invalid authority/method/spoofed-forwarded requests local400 produce **zero raw upstream TCP accepts**; subsequent two valid requests use exactly one origin connection and no replay. Downstream serviced during asynchronous first origin connect; no origin handshake or native endpoint allocation on invalid/idle-only admission. Existing affected regression once: clear/secure 40/40 header-only GET/HEAD/204 each, independent held/fast 256KiB duplex, trailers, reset and subsequent stream same connection, five negative upstream TLS modes one TCP/zero app, marker active/force/stale regular/dangling symlink both modes (8/8). No additional full pressure rerun or throughput claim.

Reproduce `scripts/RunH2TlsGate.sh --lazy` with explicit frozen compiler and trusted H2/combined TLS archives + unwind paths. The Go fixture now generates only disposable synthetic keys inside the isolated container; all runner modes mount executables only, not private keys. Current H2 semantic core f24c4270 and combined TLS archive includes later raw-TLS source 96b4a7a7 (opt-in raw lane unused). The frozen compiler includes disjoint core changes; exact binary hash below, not a clean-rebuild claim.

SHA256:
- frozen Wang `abd2cf4a27d82b7b302a1d3ef65206443a989156a9d6f833920939f9d02309a3`, H2 archive `0e304f3ec681619423e6412e9edcc77cbc35fd4df05c1cd033d456afa6b924ed`, combined archive `4a0fde36834bdfbba3306cc21c79bba2b98acf6fd8a601100b7caa52578f9ca0`
- clear static `876eb01c82fe664d007765981151a82cc9b7c384058ecfdd59977a53acd9c294`, secure static `45c84f8936559012ae90a9d02ba827168271d0194743c1afbcb1fa5408e84e56`, lazy Go fixture/certgen `a59f9fee47e76624ea8365583cb6cc2dc99c6781c4c01a8a74286c1ba00b5d53`
- affected Go clear `697975cba3b8226b3a63c1ad14f43c3cf7696dcd7f8a63bb99e2d0c72e28fb30`, secure `cec51cf557d452a19781b9c35ca0c24ed2a03fbe7b607b3373e37ae26ed79752`, drain `19ff04f9e9615ae2b699412f76a7aa25d56de97e9abfcb77fb14e6efae80af50`, header `2431ca5ed65117f77f81e88e38c7b58fecbb68b7e2680930911b1a6eee24e005`
- shared gateway source `a49d91460be872dab52e75b5bd3a28e88ef7862658193629a4703f99372b9910`, lazy Go source `e017a5e6a9f5c8d2c93dab881c20b0e3adf11b48127a0dd1ec5d897b5e634289`, launcher `a460132d940f34cc58713803e4ddbf68f31e950f7362e525761caaf11c9972bc`.

## Fixed immutable static asset Range

Native Mac arm64 static-range actual local HTTP raw independent socket fixture: full/HEAD (HEAD ignores Range), inclusive/open/suffix and clipped 206, exact 416, malformed/overflow/multiple/duplicate ranges and unsupported If-Range/non-identity encoding, host/path/method rejection, one partial slow client isolated from fast, missing file after startup and symlink startup refusal. File body ≤1MiB, four slots and 2.5s header/output deadlines. Static file declared immutable by operator; raw range held descriptor per response only, pre/post size and mtime detects some changes, no snapshot guarantee. Pure VM/native3/3 including >1TiB and signed int64 maximum arithmetic. Physical sparse preflight was not small on current fixture filesystem; skipped logical >32bit actual test and used 1,048,583 logical /1,052,672 physical bytes with exact offset1MiB/suffix and 413 over cap. Own temp files/processes removed. Linux x64 ELF linked only; no actual Kiri gate while unrelated CI active. No full file streaming above cap, static sites, compression, sustained/public throughput claim.

Reproduce `wang build-bin src/MainStatic.wang --backend native --no-plugins -o build/static` and `python3 scripts/StaticRangeSmoke.py build/static/proxysss-wang`. Exact frozen compiler SHA256 `5d4e2654b1fda3f98000ae75c226d3db8092ffc348e247af926615ffed91a780`, Mac binary `2ec79214c19d583e7f1f6fa6d2602968b86b6aef63994f7071be4d54062437cf`, linked Linux binary `4f4c78b52d9b5d6a57483657674acf57bee0c31e1584d77a259a49dc7fce9280`. Entry source `3ed8d52d930ed3792e670a48bb852f1d6383b48b3b4111efebcb28ec022675fe`, range policy `75d76be6418428cf7a868f3e72ad9fdfb93834deddca78d1c7cd74f5d5f4ae77`, unit fixture `76d7c63470e388d9f7b1cf2e90cbd304f09147918d669fe07967102c1d547745`, socket fixture `daa749726f9071c44878f699c26984cda1e30f1c3d042337998cfddaeba97c21`.

### Optional immutable precompressed gzip variant

Actual native Mac independent Python gzip fixture: optional explicitly matching immutable variant basename, gzip exact transmitted bytes and independent decompression equals identity bytes; HEAD metadata compressed length/Content-Encoding, Vary Accept-Encoding and Accept-Ranges none; strict bounded q priority/unknown codings/wildcard/identity exclusion, identity fallback without variant, identity-only Range (406 if identity disallowed), malformed/duplicate encoding400, missing variant503 while identity remains available, wrong gzip magic startup rejected. VM/native4/4 negotiation tests, existing static range raw Mac regression passed. No runtime compression, no claim arbitrary operator-provided gzip is verified to match identity (only magic checked at startup and actual fixture validated independently), no compressed range or mutable snapshot. Linux x64 linked only due unrelated Kiri CI. Reuse `scripts/StaticRangeSmoke.py` (now tests both modes).

Exact SHA256 Mac ELF `c2ca94d24241e28665e79ec995b1d2a30d8e6cee0a963811e552884d60c7e466`, linked Linux ELF `8310588c83bafd5d75e6a8eedbcc080306e306ccf14e541f37aba7aa268a2274`, observed shared compiler after build `79251bf5f36cb1ff54f16182f518d38103c456a23763c7a124bf640db4c7e2b2` (not frozen during unrelated core builds), entry source `1c41bc05fce519b5692531195fa224ed0aefed7efbc02b9f97aabb1bfe968d36`, negotiation source `c4ce62da89d7989d6f66a195649ed09a18884fb2cfcf248d913ace82bd110c5f`, unit `2cb22923518c7e1dd836b7ec27a882c5a461eb7a2e273abd7a4348f0b61752ee`, socket fixture `a14bac5f6c86b159a95ee47d196f200bfb04ad07fff027af863c8fe348fc7070`.

### Captured immutable representation cache validators

Opt-in `--snapshot`: at startup read each configured identity/gzip representation once with the existing bounded held raw read (each ≤1MiB), retain those exact bytes, compute SHA256 via binary hex encoding and strong quoted variant-specific ETag. Actual Mac Python independent hashlib confirms tags and byte payload; weak/list/wildcard If-None-Match304, HEAD304, exact no body/no Content-Length on304, malformed/duplicate400, identity vs gzip selection distinct, strong identity If-Range206, stale/weak/date fallback full, If-None-Match304 precedes Range. Replacing identity and removing gzip source after capture leaves exact response bytes and hash unchanged; no per-request reread. Oversized snapshot rejected startup (small fixture only). Strict VM/native3/3, existing static/gzip actual regression passed; Linux x64 static link only. Snapshot capture hash authenticates actual retained bytes, not an external file identity or concurrent on-disk writer; no large-file snapshot or shared cache claim. Non-snapshot remains no-store, rejects conditionals.

SHA256 frozen compiler `79251bf5f36cb1ff54f16182f518d38103c456a23763c7a124bf640db4c7e2b2`, Mac ELF `db26047413da2ca20e3d4cff989371ed8056fa4001678474fbcb42dca398b3ce`, linked Linux ELF `a826098802a7ad372b26c4091c0b4f78fcb14bf3ba535e13a5e83f5738580869`, entry source `9dd2e3541c82cba83d026696eeb8aac35c2595a14efddc6dd92a56ba05b2263a`, validator `a98a18e3f8cdec0afdfd5bf9737c2cf00c306d389dfb3511176fd81199090059`, unit `c46b068c22b74f70e1549723f1f775072de8252ae00f46788f64f316d49352d1`, independent socket fixture `a146c0de4f696c355349442ddd6cbd81353196691fa0f2cf14eb1064e479355b`.

### Static local observation and operator marker lifecycle

Actual native Mac independent local fixture: default-off `--observe` JSON stderr one outcome per accepted socket (monotonic generated ID, selected status or 0, elapsed_ms, body bytes accepted by socket, fixed reason). No raw host/path/header/body/credentials; fixture untrusted labels absent from output. Readiness ready/saturated (four partial clients), client_close, three 2.5s header timeouts, inaccessible configured file unavailable and local503 then restored ready; snapshot availability based on captured bytes, optional zero-byte raw access check for live config every second. Listener saturation does not count unaccepted backlog; synchronous local stderr sink must be drained, no public health/admin endpoint, no delivery acknowledgment.

Operator cwd basename no-follow marker check: active 1MiB response exact after marker, incomplete request drain_cancel, new connection refused, forced0; independent 100ms forced case with actual stalled writer, forced1 and outcome forced_drain, partial canceled too. Regular stale and dangling symlink markers retained, invalid fail closed. Observation disabled by default fixture confirms no JSON. Initial fixture readiness wait matched identical earlier JSON lines; corrected to search after unavailable, final complete gate passed. Existing affected range/gzip/snapshot actual Mac gate passed once; Linux x64 linked only while unrelated Kiri CI active. No sustained/public throughput claim. Reproduce `python3 scripts/StaticLifecycleSmoke.py <static binary>`.

SHA256 frozen compiler `f9ea0fc28a1f58e8e5eb2f7cd89ec2563f19428b0724673b7f190b3a569d0504`, Mac ELF `a30283e4807813e5480ac8d2539f32d8bcdeb4b267540693d797afaf8bc0a37f`, linked Linux ELF `b5d592dbf814a499a9b51534b0d29a91249246eae1aebace5fdee62fc4535d23`, source `d31bebc37c1047c8aa0a76dfe8a94b1620235e84266e06186879938f83c2e524`, fixture `1cddf93c3b9f4cc9a7e891cdbd61f78c6697a2ab46f3fb280cb6ec3c8fa60129`.

### Transactional static captured representation reload

Strict descriptor VM/native2/2: exact ≤1KiB ASCII `STATIC/1`, positive increasing signed int64 version, identity/gzip trusted basenames or gzip=-, exact keys/order/final LF, no traversal/duplicate/path alias. Operator publish immutable files first and atomically rename descriptor last; poll500ms no-follow regular and bounded read, exact raw digest dedup, capture all candidate representations ≤1MiB and strong ETags, re-read descriptor exact bytes before single event-loop swap. Invalid candidate retains old capture; unchanged failed descriptor not retried until new descriptor bytes. Version rollback only through a higher version pointing to older immutable files. Descriptor recheck is not a filesystem-wide linearizable snapshot.

Actual native Mac independent local fixture: active old1MiB exact body while newly selected requests already served new identity+gzip and independent SHA256 ETag, old tag now200/new304, malformed descriptor/oversize/dangling symlink/missing gzip/symlink or oversized identity/stale version all reject while both old variants intact. Higher version5 removes gzip, captured final bytes unaffected by disk mutation and no repeat commit. Missing --snapshot rejected. Final affected static range/gzip/snapshot and local observe/marker lifecycle all passed once. Linux x64 cross-linked only, unrelated Kiri CI still occupied. No public config/admin, general gateway route reload or throughput claim.

SHA256 frozen compiler `f9ea0fc28a1f58e8e5eb2f7cd89ec2563f19428b0724673b7f190b3a569d0504`, Mac ELF `9816b50da5211d00a7093ef5c321a14cab2037d7ee1ec0a4a0099db75d5bac7c`, linked Linux ELF `2c18689f28d8f16a4e1b223a49862c7f3def0ea3b4c54d2efbf90d4f924b4f58`, entry source `a87af8ad2ae879dd6d09ac368291d6067c84228ead84e742658cc2436eb14062`, descriptor source `58ccd2a82ac9d2a6b2050230f4a4bdd1d58bc465526983a737c65fc6c5fe164c`, unit `466d89f8b096cb303e9541c461935de7091b7030c9acc8196d22f99dcabff9af`, fixture `4412536f3f0cdbf8548da73357f35180f5aeab4c9750858423a6eae5d417fc75`.

### Plain HTTP1 transactional fixed route/rate/pool reload

Opt-in separate plain event runner (ordinary event/TLS paths unchanged except common slot construction/version field), exact ≤8KiB ASCII GATEWAY/1 increasing version and route rows, up to8 routes/16 origins, numeric loopback/self/duplicate/weighted/rate bounds, fixed per-origin pool total≤32. Validate complete candidate, re-read descriptor digest, publish one generation. At most two generations: retire old idle upstream pools and idle/partial downstream; admitted prior exchange remains pinned and closes after response; if old active persists, third descriptor is deferred. No replay, optional metrics/rate/weighted state generation-scoped. Active/passive health, TLS and serial reload explicitly unsupported; ordinary modes unaffected. Operator atomic rename trusted cwd descriptor, unchanged rejected bytes not retried; higher version to retry or rollback to previous routes.

Actual native Mac independent local origins: old A held request admitted exactly once, old A idle pool socket closed at commit, partial downstream closed; v1 B primary, C rate one admitted then429 with no second origin request, B/C weighted exact3:1; v2 descriptor deferred while old A still active and v1 served, released A response exact then Connection close, retired generation0 metrics, v2 C served. Malformed/nonloopback/self/duplicate/16-origin cap and independent pool budget (>32 with only9 origins)/stale/oversized/dangling symlink rejected preserving v2, marker forced0. Discrete RSS KiB initial/overlap/new 5536/5696/5792 (not peak/soak). Parser strict VM/native2/2; Main and MainTlsEvent strict. Existing affected default weighted (including passive+active health), pool and drain actual Mac passed once. Linux x64 linked only, unrelated Kiri CI still active. No public config admin, broad TLS/health reload or throughput claim.

SHA256 frozen compiler `f9ea0fc28a1f58e8e5eb2f7cd89ec2563f19428b0724673b7f190b3a569d0504`, Mac ELF `b471094e8328774a19be374bf607a7c22bcb863483cb88a4962b4ef83abd4a0b`, linked Linux ELF `5957d0b913163ed339830e6bca82555444d67fd6dda012b54ad036babb88d8dd`, gateway source `7a00431859e952dbc79bb24ef3ded68aa50c112ff0eded9a8a251c026fd61f7b`, parser `2a969b855dfdb4bbe2f6a06834152cd7836f8edd97e7371437e8d2143c7fc870`, unit `35235ad51c1dab681808c4873ddd63b9097581289aa573eaf0f1c83e363e354d`, independent socket fixture `ab661873a2d7f8902e0122ecde634dfb23565e9189cf55b2178c0a3ec177beff`.

### Health-aware plain event route generation reload

Extends preceding scoped reload to existing startup-fixed passive threshold/cooldown and active HEAD probe path/interval. Descriptor does not change these settings. Each newly validated generation constructs fresh independent per-origin health and probes, active starts fail-closed until its own strict2xx; passive-only begins fresh available. Retired probes stopped/idle pools closed, old admitted exchange uses old generation token/state; no reuse into new generation or retry. Current probe records reserved max16 and rewritten/cleared each poll so stale old handles cannot dispatch.

Actual native Mac independent origins: A initially healthy, old admitted A held reset; v1 B active probe non2xx gives local503 with zero B business, new own HEAD2xx recovers, no additional A probes after retirement, old A reset yields502 exactly once/no replay while B remains healthy. Independent passive-only same endpoint old breaker open5000ms, old request denied without origin, new version admits fresh without inheriting mutable old breaker state. Adjacent plain route reload gate and ordinary active HEAD gate both passed; Main and MainTlsEvent strict; Linux x64 linked only while unrelated CI active. No live health settings reload or TLS/serial/public config claim.

SHA256 frozen compiler `f9ea0fc28a1f58e8e5eb2f7cd89ec2563f19428b0724673b7f190b3a569d0504`, Mac ELF `040fc5ad0c703025eb9b248f8251fd4515500bddc04a01a57b170cea86a7b228`, linked Linux ELF `81445972c39486d19d86ff9f09d4fc62bb0a118e2537198351819b27eaaea0b9`, gateway source `e8da5373262f31b46542e3ac834a92fb281d21bd9ea078ff65cd1ed1c688371a`, health reload fixture `bddf70d3871de014a00ff7284dd5cb5da11f3e986d37f6754ad72dd40e80b077`, updated adjacent plain fixture `2c00d0c856f9b97b1ae4b1dbb7d89fc45a7107debcd624df6897b069777f23bf`.

### General HTTP1 bounded local request outcomes/readiness

Optional event `--observe 1` (default off), generation+generated monotonic within-generation ID, selected status or0, fixed reason, elapsed ms from first observed request bytes, completed boolean. Per-exchange no raw path/Host/headers/body/credentials/untrusted labels; empty idle/pre-HTTP handshake excluded. Completed indicates full local socket/transport framing accepted, not peer delivery; status selected may be aborted. Current generation readiness state with global active slot count/capacity/current blocking routes and at most1s unchanged report, no public admin/backlog attribution. Synchronous local stderr sink must be drained; no performance interpretation.

Actual native Mac exact15 outcomes: success completed200×3 (two keepalive), route404, bad400, rate429, upstream502, health503 each completed; selected200 late truncated body aborted, four partial header timeout400 completed, drain_cancel and forced_drain status0 aborted. Generation0 IDs exactly1..15 unique; private fixture path/header labels absent. Readiness ready/degraded/saturated/draining/stopped. Independent reload old admitted generation0 id1 and new generation1 id1 each complete; default disabled verified. Existing affected health reload, plain route reload and drain actual once. TLS shared strict compile, Linux x64 linked only due independent CI occupied; no actual TLS telemetry or benchmark claim.

SHA256 frozen compiler `2aa7241d357f2ec864f8c900bb209034dd761345bdf282c3cfbff1259511ee73`, Mac ELF `419cad402b92ff824938df98f1ae62f8af947c13e8f2d60a58ad3a83dac63509`, linked Linux ELF `97f3409d08e2f8ee2105fdd1eeea796b9b776e2e7d1bdf6381348c32f37daf92`, shared source `dbda1ce9f5fd454aae9e8e1873b88320e776a23aeb2fe2004f3a51fb22f05ff0`, independent socket fixture `a5bb40709b0c12ee491a5015cf5d19e71cf45b80e7f990ebb0a5c68e5e14623d`.

### Operator/Agent --check-config dry-run

First flag `--check-config` for plain event/serial, explicit secure event, fixed static. Exactly one bounded structured JSON stdout exit0/2, fixed reason/counts/boolean scope, no configured host/path/credential contents, no listener bind, origin connect or HEAD probes. Plain validates route/weighted/rate/health/pool/self/marker and existing candidate descriptor; static validates operator file/gzip magic, actual bounded initial/candidate snapshot, stale marker would_drain_immediately. Explicit secure source VM checks single-route mode and lexical name, regular bounded CA/cert/key metadata and private permission, never reads TLS material; metadata-valid synthetic invalid DER fixture knowingly reports tls_material_verified=false. Plain binary rejects secure config. Every result reports network_verified=false/bind_verified=false, not full startup acceptance.

Actual Mac native plain/static and explicit secure source VM valid/invalid checks, independently occupied listener unchanged and upstream socket zero accepts. No secret labels/path/content in stdout/stderr. Existing affected plain reload/drain and static range/gzip/snapshot/reload actual once. Plain/static Linux x64 cross-linked only; no independent Kiri run while other CI active. SHA256 frozen compiler `d7db03dec328b256bb1a60fd5bfcbe4c1893bf5a8288b46ef862dfa3f72b2fcf`, Mac plain `71abcdbfeba2618e5f16490479b51159c277e4881a051d2996bea08222de3f6c`, Mac static `5cc3c6dce018e43e1fea83c16a991a56f2e9ca2d95ee22446b2fa1e09bc98c31`, linked Linux plain `c5eb5aac08392406a08da98bcc2f72b51dfd90c11e81102a4b041d2b1f8fcb41`, Linux static `70120605ccbf7e8437eca72e0e8bd1f5b994e23bb92b1938adf679c83ff5ddfd`. Report source `7b5543dc8f0443063d01558f925868c105acfcdca0996a49a217515728266b1d`, Gateway `47f4d340a17a73b0dbb4805cb159cb21c638395a694f7041e1e25080cf209f63`, static `e5f58576cedf9c2336cbd91ef0a22843588e4fcc841a26b88b0bcea47ce05e74`, fixture `2324297251e9cc238b881daa7803db4463f127194e75144231ae8fa222e4cb2a`.

### Static checked held-reader streaming gate (local Mac; no throughput extrapolation)

Wang source API pin `74698fc1ebc1a50230f3593f0623be1dfdd4c076`; compiler c9920faadccf02bb16526f75d3e7483bac4bf053b89dbb042debaea0174c9652 (grouped incremental build, held runtime and unrelated resolver changes; final core changes are test/docs only), native static Mach-O bb64a48fa45b38b7e50586687958d9400f642e11e23316291e6bfd390e6947a6. Linux x64 statically linked ELF ea903bac025a26087a71cabbb0a5834f77b02333599879d83a4389daacf441cc, **link only**, unrelated Kiri CI saturated. Exact independent `scripts/StaticStreamSmoke.py` native: 1,048,583-byte binary body and full/range, HEAD, gzip independent decompression; one slow old file response while newly accepted path returns new contents; same held inode truncate after headers causes incomplete body, only first status; 70 tiny one-byte range transfers without exhausting held-reader registry; idle100ms, absolute1000ms and forced-drain100ms cleanup, no-network check-config. Sparse preflight not physical-small; guarded fixture used logical1,048,583 / physical1,052,672 bytes instead of multi-GiB file. `StaticStreamRange.test.wang` VM/native2/2 covers >TiB and signed64 maximum without allocation. Adjacent actual static Range, gzip, captured validators, marker lifecycle and reload passed; pure adjacent VM 8/8. No large immutable snapshot, public traffic, disk throughput or memory pressure/long soak claim.

### Strict query percent grammar (local Mac actual / source checks)

Frozen compiler `c9920faadccf02bb16526f75d3e7483bac4bf053b89dbb042debaea0174c9652`, exact previous clean public gateway source `a242df79ebffe693d0e2908fa7a717d971dac6b6` plus only `Frames.wang` patch, native binary SHA `b0c57c13c61bca691028df2e39dd67d6603af6bff819ced482c8a1e8a9e45ac7`. `QueryPercentGrammar` VM/native1/1 each (all256 single escaped byte values, incomplete/nonhex, strict path separation, wire preservation), independent `UriRoutingSmoke.py` native: four valid exact upstream paths/queries, fourteen malformed/control/ambiguous targets reject400 and zero upstream, invalid first pipelined frame rejected with one status/no successor, recovery; existing exact native multi-route/pool/pipeline/failure gate green. Strict source checks on clean base+Frames for TLS/WSS/WS/H2/H2TLS/H3/static all pass; no actual secure/H2/H3/other platform or throughput claim. No Linux relink/execute for this stage due unrelated Kiri CI.

### Bounded startup static asset manifest (local Mac actual)

Frozen compiler `3a23673d6138eb98cf87c212a2d95817269baf6fc5c260c7fdeb3a625034b732` (current grouped CLI including held-reader API), native gateway `295a914e02ebd41aa0f3d3e42ecb6157644312a3418ed3acf791d546b02250fc`, latest Linux x64 static ELF `6dab787f497b2360594d8314bff70e949f22c86e17ebb218fd272ed14ca29292` linked only; no Linux load/execution claim. Strict checked 11 modules, 131 functions, 15 structs. VM/native `StaticManifest.test.wang` 2/2 grammar incl 16/17 rows, signed64 limits, path traversal/device/casefold control collisions, exact route selection. Independent `StaticManifestSmoke.py`: occupied listener dry-run3 rows/shared alias with 1 stream/1 gzip; 5 incompatible modes,10 invalid rows (including final and ancestor symlink) and oversize descriptor refused. GUID route body1,048,583 bytes; shared alias cap4096 full413, HEAD exact size, range4096 exact vs4097 refused; independent gzip decode, identity Range/406, query/host/segment/path refusal. Changing manifest file after startup leaves mapping unchanged, missing shared file causes degraded and other asset remains available; recovery,70 tiny ranges and drain. Actual grouped existing `StaticRangeSmoke`, `StaticLifecycleSmoke`, `StaticReloadSmoke`, `StaticStreamSmoke` all passed. Sparse preflight in prior adjacent gate did not qualify, actual tiny1MiB+7 only. No immutable byte-version, public, throughput or multi-TB disk claim.

### Versioned static manifest mapping reload + trusted MIME (merged Wang1.0.10)

Pinned CLI `35f2e625b11b2976bb646ea1b2ea1d656bec898b7ce970b9dbd0c335d49573df` version1.0.10; strict11 modules/136 functions/16 structs, native Mac `d05a2677baa2f3b9f0c4e5e17c5ec224df314930573b971f3e7443ce9c747ae9`, Linux x64 ELF `63f791911f836ad2cfccb820a97791336e164e71ac7ebcc7584fab24e8476fc9` link only while independent Kiri CI occupied. VM/native manifest4/4. Actual `StaticManifestReloadSmoke.py`: slow held1,048,583-byte version1/default type retained after old path removal and new mapping2; preaccepted partial completes under2 with `text/plain`; removed route/alias cap/Range; stale/duplicates/prefix/missing/symlink/control/absent retain old, higher8 recovers/drain. Actual `StaticManifestSmoke.py` occupied-bind preflight, exact JSON MIME GET/HEAD/Range/gzip/nosniff and forbidden type/injection refusal, original immutable /1 mapping/shared alias/degraded/recovery/70 tiny responses. Grouped adjacent actual StaticRange/Lifecycle/Reload/Stream all passed. Exact merged CLI held core strict/VM/WBC/native probe + 5 negatives passed, WBC `28fd2ab874d34fbdeee14f643d90cf24d7cc10033ef42fd4c09d85685ea6e288`, native `a518acb1791bb1f3a216acccdac28fc32fda38b488648dd66ee1ba15f0d050dd`. Sparse preflight physically unsuitable, tiny1MiB+7 only. No immutable content, active-content safety, public deployment or throughput claim.

### UDP no-network preflight and ownership parity (Wang1.0.10)

Exact compiled Wang1.0.10 SHA `35f2e625b11b2976bb646ea1b2ea1d656bec898b7ce970b9dbd0c335d49573df`; native Mac UDP binary `1527997df8649a449e785b1bdece7ec5a52815dd6b5d1c220cc936b0173567a0`, static Linux x64 ELF `d00e090ba5dd8073ee5ae8c06fe7509dff59932b6ee460d7712225e9caace9bc`, link only. Strict 5 modules/87 functions/8 structs after preexisting E_BORROW_WRITE cached List mutation repaired as owned PollHandles. Independent `UdpConfigSmoke.py` actual occupied local binder config-only valid cap/credit/deadline fields/no labels/no traffic, 13 invalid flags/values plus stale/dangling refusal, actual occupied startup fails closed exit1 E_TRAP_IO_UNAVAILABLE from current Net.UdpBind (no recoverable API), runtime dangling stop marker retained/closed. Existing `UdpSmoke.py` exact 4096/zero/split/wrong peer/truncation/credits/cap/expiry/quarantine/late drop/stop: forwarded7 replied7 oversized2 denied4 capacity_drops2 send_drops0. No Kiri execution while user CI busy, no performance or graceful bind recovery claim.

## Persistent Linux epoll opt-in gateway — current matched gate

Wang core public `65e6d65f778cdf8aa5486ff6b3dc23f7a8e5d3ea` now has a checked persistent Linux x64 epoll owner. Separate `MainTunnelReady.wang` ships as explicit opt-in, not the portable default. Shared pure Slot interest state and config parsing avoid duplicated transport behavior; registration only on state transitions, bounded compact ready pair dispatch. Native compiler SHA256 `9c37a0ce1e2886d7769869aae94ce58ac96599669b7429c9028bdc2b37442483` immutable copy (grouped build included disjoint Task draft; not stock release provenance). Original prior proxy **same compiler** portable source at public `1c8803879355db432651f71c31135e1fe0182f88` MainTunnel `7ef58ca780faeaf752f04460b0e1d1b088a9c46f8931648db526ae7cb5154d92` and Tunnel `10908796f982ca24e29265741d5dac4747912866a951fd785bc67bc5d1d31421`. Current portable MainTunnel `20b2848f8070aeabd529c18c17fcbcd27f40ffa357bd592cff65e1a35ad6b929`; epoll MainTunnelReady `7aeef8de569b690315683080635ab78bd3a877eb3310fa4e5f6dedd0344a902e`; shared TunnelLaunch `82ce75ac6c566cd384512dac10a154bd487fa53744dca05823e669b89fb80a10`, Tunnel `071ea8fedc0fb31db27b2c8c785ca3ffd5b29a359dc6aa403fadbbd718831d91`.
- Same frozen compiler static Linux x64 ELF: original `43b2111a246554d41996cd6ff9e75051c857642201fcf764d5f12905880ca0ac`, current portable `a7e9f4de7d1992bb4b932abf3b917f75938affa2598d9f578b90f7be81d0d05f`, epoll `58f1e3d7d2defcd5b02aab45b8f948b6267b2969b467441399651a3ad4cfd97f`, adjacent WS `d4f8907608bec58ca13f158e662d0404edeb2408a214e5f973f48ea898fe5f9f`.
- Independent Go fixture `90f2c36d75d7c7730e1610ad49cbab168659424c383b5c40c7e0635b68b1a8b9` / ELF `78158afb37802a868969ab973951a6c5c8e4947dafd7483990e490e12e34ea58` (new ready-gate/ready-ab modes, exact original measure workload retained).
- Before timing: actual current portable Mac native config-only 14 negatives and no-follow marker/occupied legacy trap, duplex256KiB each /2MiB pressure / independent0.631ms / both FIN/idle/reuse/drain passed. Independent Linux Kiri1CPU/256MiB network-none ready-gate: epoll 256KiB both FIN, no-bind/no-origin config-only and duplicate refuse, one-slot no extra origin, idle timeout/reuse, exact2 accepts and graceful forced0, separate invalid no-follow symlink forced1 retained, exact1 origin/no replay/cleanup. Adjacent portable FIN and WebSocket upgrade/256KiB binary/close all passed.
- Then exclusive Kiri x64 2CPU/384MiB network none, pids128, timeout90s, peak memory safety stop300MiB. Same 32-peer mixture (25 idle, 4 low-rate×10/s, 2 deliberately stalled 32MiB each from reusable64KiB, 1 active64B), 0.5s warmup then 8s measured each. Mirrored order Go/original/current portable/epoll then epoll/current/original/Go. Pressure held throughout, resumed exact bytes, no errors; independent 320 low-rate per phase; no physical machine/production extrapolation.

| Mode | Active msgs/s R1/R2 | Active P99 ms R1/R2 | Low P99 ms R1/R2 | Child CPU% one core R1/R2 | Peak RSS KiB R1/R2 |
|---|---:|---:|---:|---:|---:|
| Go | 45,776 / 45,206 | .060 / .061 | .405 / .474 | 45.37 / 46.12 | 51776 / 51800 |
| Original portable | 22,515 / 22,109 | .103 / .099 | .479 / .219 | 58.37 / 58.99 | 9740 / 9740 |
| Current portable | 23,388 / 23,730 | .097 / .087 | 1.056 / .456 | 58.37 / 59.25 | 9744 / 9744 |
| Epoll opt-in | 20,297 / 33,421 | .108 / .062 | .600 / .224 | 32.62 / 37.50 | 9764 / 9764 |

All 8 rounds exact no errors, low-rate320 each, stalled payloads released only after measured phase, cgroup low/high/max/oom/oom_kill/oom_group_kill all0. FD before/sessions/peak/after each round: Go13/77/77/13; original and current portable10/74/74/10; epoll12/76/76/12 (epoll/eventfd). CPU mean **epoll35.06% opposite portable58.81% (-40.4% relative)**, original58.68%, Go45.75%. Same-run mean active26,858.87 epoll vs current23,559.21 (+14.0%) but R1 -13.2%, R2 +40.8%; noisy throughput, not a reliable win. Original22,311.90 and Go45,491.17; epoll still -41.0% versus Go. Current portable mean +5.6% vs original, CPU essentially unchanged, no default performance regression established. Keep epoll explicit opt-in and portable poll default. No production performance/long soak or broad protocol claim.

Reproduce ready-gate and ready-ab with exact compiler/targets in owned scratch:
```sh
# Build exact original portable artifact BEFORE shared source changes (public pinned previous main),
# then current portable, epoll and adjacent WS with the identical immutable compiler.
# Use their distinct paths inside the same cached Linux x64 container.
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/game-ready" bench/GameTunnelGate.go
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 2s 15s /bench/game-ready ready-gate /bench/tunnel-ready/proxysss-wang /bench/tunnel-default-current/proxysss-wang /bench/ws-current/proxysss-wang
# Only after functional success and exclusive idle Kiri:
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none \
 --memory 384m --cpus 2 --pids-limit 128 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 5s 90s /bench/game-ready ready-ab /bench/tunnel-ready/proxysss-wang /bench/tunnel-default-current/proxysss-wang /bench/tunnel-baseline/proxysss-wang
```

中文：实测 CPU 两轮均明显降低（平均约40.4%），吞吐两轮差异较大且同机仍低于 Go 41.0%，保留可选入口不切换默认。全部8轮数据、背压、低频、FD和内存限制通过，不能替代生产压力验收。

## Own-child GNU libc counters — scoped diagnostic, not a benchmark

After Linux epoll opt-in shipped at `cf0a12e49c007f80ed702e6c25ed419664ebcc84`,
used the same frozen Wang compiler9c37a0ce… and built current GNU dynamic x64
portable ELF `0ba58ecb6375776228055a69a3233574b21a69353512308d8436429e8d18b005`,
epoll ELF `37669d9b8ca2d28671bb3f8a4c5f01290018bbdf625b58e9b729b2e585006137`.
Tiny own-child-only libc interposer `bench/TcpReadyLibcCounters.c` SHA256
`0f7e721d3fbb0a3153e09edf6c8cd136b66445ad519f568ac482b8d9c167d216`,
GNU shared ELF `7ea1de9a6bd2b11002b76c54ea3bc0cb8118cf47daf7329edd15fd393ce63fc9`;
harness `1856ad934e2dc196924d84ea5ec036cc5e10e04086637c7e195db42f3cb19e02`,
ELF `0ea76ee09f10a2d26268a951179994dd3dd865eb39f0b441bc4e8bd512fe76c6`.
The fixture attaches no tracer to existing processes: it sets LD_PRELOAD
only in the exact owned Wang GNU child, private exclusive4096B mapped
counter page, counts only call totals, bytes, errors and readiness records,
never payload/addresses. Snapshot boundaries approximate; no privileges,
host/system preload or kernel syscall trace. Go uses direct runtime syscalls
and is **not interposed or counted**.

Kiri x64 network-none 2CPU/384MiB pids128, max45s, same exact 32-peer
mixture and warmup/8s phase each; three actual diagnostic phases, all
320 low-rate messages each, both stalled32MiB producers still blocked
throughout and exact resumed bytes, error0, no OOM, origin/FD baseline.
Timings are influenced by interposition, GNU instead of previous musl, host
variation and order: these are not comparative throughput or CPU benchmarks.

| Counter in measured phase | Portable | Epoll |
|---|---:|---:|
| Active + low-rate exact messages | 232,618 + 320 | 246,224 + 320 |
| poll calls / record inspections / returned ready | 465,375 / 28,853,250 / 465,876 | 0 / 0 / 0 |
| epoll waits / returned events | 0 / 0 | 492,688 / 493,088 |
| epoll ADD/MOD/DEL calls | 0/0/0 | 0/0/0 |
| recv calls / bytes / EOF / AGAIN / error | 465,876 / 29,816,064 / 0 / 0 / 0 | 493,088 / 31,557,632 / 0 / 0 / 0 |
| send calls / bytes / AGAIN / error | 465,876 / 29,816,064 / 0 / 0 | 493,088 / 31,557,632 / 0 / 0 |
| libc clock_gettime calls | 1,861,500 | 2,463,440 |
| Child FD before/sessions/peak/after | 10/74/74/10 | 12/76/76/12 |

Go uninstrumented logical workload 261,943 active +320 low-rate exact,
no Go libc syscall count. Portable passes 62 kernel poll descriptors per
wait in this established phase, epoll no registration changes. Both Wang
paths use exactly two positive receive calls and two positive send calls
per logical message, no retries/EOF/error, ~two readiness waits per message.
The epoll path performs ~10 intercepted clock calls per message vs ~8
portable, but these counts do not attribute CPU cost; clock_gettime may
be vDSO. No observed unnecessary socket syscall retry/registration churn
justifies speculative send batching or unsafe deadline micro-tuning. This
supports preserving the current bounded event architecture. Further on-CPU
or app profile and platform backends remain separate.

Reproduce only in a disposable owned fixture, cached Zig and explicit GNU
native artifacts, no system-wide preload:
```sh
zig cc -target x86_64-linux-gnu -shared -O2 -Wall -Wextra -Werror bench/TcpReadyLibcCounters.c -o "$scratch/trace.so" -ldl
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/game-trace" bench/GameTunnelGate.go
# Build current two entrypoints --target x86_64-unknown-linux-gnu into
# distinct tunnel-ready-gnu and tunnel-portable-gnu paths with same compiler.
docker --context kiri run --rm --pull never --platform linux/amd64 --network none \
 --cpus 2 --memory 384m --pids-limit 128 --mount type=bind,src="$scratch",dst=/bench,readonly \
 ubuntu:24.04 timeout -k 3s 45s /bench/game-trace ready-trace /bench/tunnel-ready-gnu/proxysss-wang /bench/tunnel-portable-gnu/proxysss-wang /bench/trace.so
```

中文：当前真实活跃连接每个64B往返恰好2次成功recv、2次成功send，两种模式均零重试；
epoll 已消除每轮62条描述符扫描，稳定阶段无需修改注册。时钟调用计数不能代表 CPU
归因，不因小计数盲目重构。此处为自有进程插桩诊断，并非吞吐跑分。

## Shared WS/WSS config and no-follow marker gate

Actual Mac native check/config and real WS after shared parser:
`scripts/WebSocketConfigSmoke.py` SHA256
`7b526551c0bca5baf16ef368554f6f411dc67970b5e044b5e0f0bcb7e3dd937a`;
Mac executable `55a4ebea188a61ca029c5b3fc49917d8674c5ef26ba52dcf536142f173d53a05`.
First flag config-only checked occupied loopback binder, no origin/file write,
17 malformed/duplicate option sets, repeated unique Origin, startup
stale/dangling/dir refused, runtime invalid symlink/dir stopped and retained.
Adjacent real WS actual RFC upgrade, early origin bytes, masked fragmented
text/control/131072B binary, FIN, strict Origin and held peer0.361ms. WSS source
strict and VM metadata-only check accepted synthetic non-DER bytes as
metadata only, explicitly TLS unverified; dual cap, scalar duplicate,
half trust/private perms/oversize/symlink/stale markers rejected, no paths
or payloads printed.

Same immutable compiler9c37a0ce…; static TLS archive exact committed Wang
`c49f99fc71504df15643067e2b3d3926abf8d3e7`,
archive SHA256 `2184a7f9b96a29ab914d7a39036cf7969cb621b3f7076df0544d76d526b27506`;
WSS native Linux x64 ELF `75aef47a25a3390d274a28fa602c08de5bbb1d870ce99978bf4382f7b935d02e`;
WS main `eb042c548b36281543f2ca635d8cb30da72e6db8396c5a5f8396ec72bc873234`,
WSS main `bafd910589d83cbcbc4d084cf0e20a49bc523bb0909f3ecb77b1cdd818d0f88d`,
shared config `0edcc41aea076469557f120a74f721306023739e6e118c03437e0c746a3b5a4e`.
Go WssGate source `40f63a15c0805a129bc04297ed6bcf2eac5f03dcc078ab0f702e340f33bfd282`,
ELF `a6cd87c38aa81ad4272f3105b27e4848f7e42b4b43b24694a7bb778e4dbfba2c`;
existing guest-only certgen ELF `6d3af501c0896167d25db8bf9ec224b81812cb7813ddceb417cda410f44a46d8`.
Kiri 1CPU/256MiB network-none pids128 max40s: initial fixture incorrectly
changed guest cwd to another root and supplied absolute certificate paths
outside authorized FS root; native config rejected exit2. Corrected fixture
keeps guest-generated cert cwd, relative trusted paths and unique own marker
basenames. No access policy weakening or mounted/copied keys. Exact same
WSS binary subsequent group both PASS:
- actual metadata-only native config/no bind/no origin, dual configuration,
  scalar duplicate/half trust/stale marker rejects, runtime dangling/dir
  idle drain and retained marker, no origin traffic;
- adjacent existing actual WSS ingress and dual TLS1.3/HTTP1.1, trust/name
  and Origin denials before origin, encrypted502, masked256KiB and early
  frame/close_notify/reverse FIN twice, client-first authenticated reverse
  256KiB, truncation no replay; silent handshake isolation111.153/118.888ms.
  Wrong upstream CA/name/plaintext fallback one attempt/zero HTTP each,
  dual max8. No WSS throughput, public ingress, cryptographic config-only,
  held key mode or immutable content claim.

Guest only: build exact WssGate and H2LazyGate certgen; in disposable cached
Ubuntu Linux x64 run `certgen --certgen /tmp/wss-certs`, cd there, copy guest
public untrusted DER to wrong.der, create dummy unsafe-key.der mode644,
`wss-gate <native-binary> --config-drain` then `--dual`. Native executable
and fixtures only mounted read-only, no host private key. All guest files
removed with container.

## Held TLS material loader HTTP1/WSS — actual secure startup and transport

Wang private-reader production core `634877887c0d4bf41452b15f3e6e2b1c928d88a1`
(typed forged WBC test follow-up `b3d0b1388512785b5233074fe7af73369074f976`).
Frozen compiler SHA256
`895a2d1d756af2bba35c6ec1a589e2892118e27ef78c41a3d250e9a0096516e1`
(grouped compiler also disjoint source; no stock release identity).
Shared TlsFiles `988ddf30b07b517a5a770ee44ae6af94480a2949f56b9474f0adab56c9d10922`,
EventTls `dcb881caf3b3d5abc3eccf4af30019c9ec5964ead635b3067294b593211dcdbb`,
MainTls `0051f11d1b68355e253baecb0e68030fae0618a54f32891a538e49e1552145db`.
Public CA/cert exact same held descriptor size1..16KiB + EOF/size before and
after, private key same descriptor native checked euid/mode/ACL pre/post and
single owned full read, local key wiped directly after TLS config regardless
recoverable outcome. Always close handle; no path-stat/reopen whole-read
fallback, no assertion of immutable same-size external contents or all-memory
zeroization.

Actual strict source for serial/event/WSS; independent Mac synthetic loader
VM/WBC/native 1/1 each, public mode644 accepted, key ACL (mode600)/unsafe/
link/empty/oversize/missing refused, exact binary and caller wipe, 72 public/
private/denied repetitions over held handle cap64 passed. Fixture
`9114ff9e82c54df9307fdb4dd3bdb854171e49a1ad912e0c60b819aacaeb233a` /
`scripts/TlsFilesSmoke.py`
`2a023cea12fffb2345312d783da2eb4fa56489a68400ccf42e35f794117e6ca1`.
Initial attempted shared var wipe rejected strict exclusive ownership of a
Result payload; corrected direct local overwrite without cloning, actual passes.

Exact same retained offline Rustls archive
`2184a7f9b96a29ab914d7a39036cf7969cb621b3f7076df0544d76d526b27506`
from Wang `c49f99fc71504df15643067e2b3d3926abf8d3e7`.
Linux x64 musl serial ELF
`15e212bcd37b59c71259b8775dbdde194868fb4cbc62e2e1e3ae5535c56ed558`,
event `961478d4cc2dc04782ee1b1ddcd9f59cca00b75a144cbd5975889f78bf715d92`,
WSS `cec3a1883fb63575b954a24fb676900669b7f8b9daab0cd3ef940a9b5c421fc8`;
Go HTTP gate `e2d0ee0b71d998c8bf2b33ba2bd13fb94c6cddbdb0a256b41d63d2b4748158dc`,
WSS gate `a6cd87c38aa81ad4272f3105b27e4848f7e42b4b43b24694a7bb778e4dbfba2c`,
guest certgen `6d3af501c0896167d25db8bf9ec224b81812cb7813ddceb417cda410f44a46d8`,
synthetic ACL helper `6ce00ee20557aa992fa4e672ea41f0a24a7ae903ccf64ed458004a11a6bd87f0`.
One Kiri network-none1CPU/256MiB, pids128, outer80s individual10/40/22s group
`scripts/TlsPrivateGateGuest.sh`
`c75ca2612496648556ff85e68b44ca2f1b6597607292f547bc022f8d37daedd5` all actual PASS:
- Guest-only synthetic key copies with actual access ACL xattr or foreign UID
 65534 while mode600 denied for event HTTP1 and WSS; linked CA denied
  serial/event. Six exit2/no ready/no configured path labels; no user key
  mounted or copied from host, no fallback.
- Serial TLS1.3/HTTP1.1 DNS/IP SAN/SNI, 32768 binary both directions,
  HEAD bodyless, wrong CA/name zero origin application, partial502, reset
  POST once/recovery.
- Dual event HTTP1 actual 307200 bytes each, chunk32768/digest trailers,
  FIFO/24 additional requests, authenticated listener close, held peer
  isolation1011.139ms within existing fixture deadline, FD15→15→15,
  RSS9388→9756KiB, all cgroup memory events0.
- WSS real ingress+dual TLS1.3/HTTP1.1, masked256KiB, early/close frames,
  authenticated close_notify/reverse FIN both, truncation/no replay, wrong
  cert/name/plaintext origin one attempt and zero HTTP, cap8, held peer
  101.051ms/104.647ms.

Exact public H2/H3 credential loaders not yet migrated in this stage; no
production security/throughput or broad platform claim.

## H2 TLS and H3 held credential loader — separate actual secure gates

Same Wang private-reader production `634877887c0d4bf41452b15f3e6e2b1c928d88a1`,
frozen895a2d compiler. H2TLS public CA/cert exact held bounds, native client
trust config and local SNI syntax probe before private key load, native
server configuration then direct local wipe regardless recoverable result,
failed client config closed. H3 public CA/cert then private key, direct wipe
immediately after H3Listen before long-serving Run (no original key bytes
retained by Wang driver). Native H3 origin trust still verified on connection,
not a preflight network validation. No path-stat/whole-read fallback,
immutable same-size snapshot or all-memory zeroization claim. Existing
stale marker immediate fail-closed drain semantics unchanged in H2/H3.

Exact source:
- H2TlsTransport `105957b835314df933d5fd8cfcfbcd9c28936e66b56612ee8d16f1acd4200632`,
  MainH2Tls `f9c097f39308fe37690460ab74b9b0c334556085f53c5a4e2a776956b3f2ce82`.
- H3Gateway `ab4393b085e9ee2e85a5c03ee699192d9e54e74162ed811f095a58808db9c0f9`,
  MainH3 `02f5a02646442bbb0437e324bda8af5faaa83eee2b02d7c0ee22818a61f24888`.
- Existing exact TlsFiles988ddf30…, strict source both.
- Offline combined H2TLS archive source `31984c20c04fe48f46f439c0bc2e06eec90727bc`,
  H2 component `f24c427060baaaf1a2e7e99f08770c394766cd9a`,
  TLS component `c49f99fc71504df15643067e2b3d3926abf8d3e7`;
  archive `8ac9d0aea43def147cc4e26eeb5477dd8de749e88fa0acfb68de1c944022d8e4`,
  native H2TLS ELF `8fe299b0e529499d5bf091b8d6b3941d6ae512051f527f1d22ea5eecec470dd8`,
  independent Go ELF `cec51cf557d452a19781b9c35ca0c24ed2a03fbe7b607b3373e37ae26ed79752`.
- H3 runtime source `bf9b53b595eee752fa599275b2e35e16be7b3b4b`,
  archive `28f5178666ab075a752254c57550207a141abfa0131c0ff5da6a3c66526f9bb5`,
  native H3 ELF `c7e2d27c590026524cc2e4c2b2d7c03e10b11f609a41196a66e26e1081c8ee43`,
  policy peer `20e1161baaf7dab618b70daa442de9130bcc12d0a862284b4064a90e3842f7b0`,
  Rust separate mature peer `6f8d05a03a029b0a9a0fa78400339fd907f51cff34dd865e0bec1b9833fe9535`,
  guest H3 certgen `a5a14f400d59bb3cc48b4fd4db93033b3373e805732de92ada2dd272b8852a91`.
- Guest-only credential script `a23bd5377794ae03350e8b940dcc10ec6d1f0333811740af9e3529aec544bd55`,
  synthetic ACL helper6ce00ee2…, Go H2 guest certgen6d3af501….

Actual distinct Kiri x64 Linux network-none containers each1CPU/256MiB,
pids64, outer52s H2 and57s H3 caps. No concurrent workloads, guest-only
synthetic key copies mode600 with ACL xattr or foreign UID and linked CA,
each startup rejected exit2, no ready/path labels. H2 extra invalid
SNI syntax local preflight rejected. No host/user keys mounted.

H2 actual independent Go TLS1.3/ALPN H2 one client and origin TCP
throughout, held upload/fast independent, exact 256KiB duplex, valid
request/response trailers, invalid authority/method/forwarded headers,
reset and surviving same connection/no replay. Wrong CA/name, HTTP1 ALPN,
no ALPN and plaintext origin each exactly one origin TCP attempt,
zero application bytes/no replay.

H3 actual separate process **same mature implementation**, not independent
stack: 256KiB held/fast both directions, trailers/reset/same connection;
four exact requests; 20 invalid local400 and zero upstream UDP datagrams;
late request/response prefix before forbidden trailer reset, exact valid
digest and recovery/no replay; wrong CA/name/ALPN/missing ALPN each zero
application bidi streams. No H1/WSS repeats, no throughput, independent
H3 implementation/commercial or public deployment claims.

Reproduce with exact frozen compiler, offline archives and only the
gateway/peer/test ELFs mounted into guest. `scripts/H23PrivateGateGuest.sh h2`
and then separate `h3` invocation, same cached Ubuntu Linux x64 bounded
containers. Required explicit paths under /bench as the script documents;
guest generates synthetic DER there, removes all with --rm. Do not use
host private keys or mount a live project. Owned archive build target,
fixtures and processes cleaned after verified receipt.
