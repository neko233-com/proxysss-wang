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
