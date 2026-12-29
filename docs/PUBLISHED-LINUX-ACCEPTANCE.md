# Published Linux x64 functional cohort (2026-12-29)

**Scope:** exact public gateway source `fab923e84fb1e64f3ce6acf264b34900d0e9a2a0`, Wang 1.0.10 source `a9bc9476719ea5a2ee35ecdc4666c557769afc47` and frozen Mac compiler SHA256 `dcee34b3f4430bebaf7f98d6fcbb113dc14ac52384b86045896c75bf55cc0934`. Only fixture driver/test overlays changed, no application source change. This is a functional acceptance cohort, not a full language/platform or performance signoff.

Native `--backend native --no-plugins --target x86_64-unknown-linux-musl` builds from an isolated `git archive` of exact public sources; static gateway built once for the original `all` group. Actual Linux x64 Kiri cached image `sha256:b4af746def5ed229bada1118e66b1699e631168e381d6fdb8efe572ab923f42c` with Python3.11.2, bash/timeout. Two idle observations, network-none, read-only, 1CPU/256MiB, pids128, tmpfs `/tmp` 64MiB, no pulls/install/host keys, per-test timeout and original combined cap150s. Exact own fixtures/containers removed. Other cached BlackEngine Linux/Windows images lacked the required interpreter. No Actions.

| Named gate | Actual result | Evidence |
| --- | --- | --- |
| held-reader | PASS | binary, rename held old inode, truncate non-snapshot, stale/forged/cap, legacy separation, current grants and root invalidation |
| static-merkle-tool | PASS | five independent sizes/encodings, deterministic read-only builder/verifier, tamper and path/root/length rejects, actual served generated manifests |
| static-merkle-publish | PASS | two competing no-replace publishers exactly one winner, existing/dangling/alias/path unchanged, no leftovers, winner served |
| static-integrity | PASS | independent binary/gzip/empty/partial proof, tamper no slice/late verified prefix only, 70 repeat cleanup |
| static-manifest-reload | PASS | old held 1MiB+7 vs new exact map, removed route/alias cap/Range, invalid/stale/symlink candidate old intact and higher version recovery |
| static-manifest | PASS | 3 routes/shared file+gzip, exact GUID URI, full/range/HEAD/gzip/MIME/nosniff, query policy, degraded/recovery/70 tiny ranges |
| static-held-stream | Original FAIL, corrected PASS | actual full/range/HEAD/gzip, held old path, same-inode late truncate and 70 cleanup; corrected sparse pressure proves idle/lifetime/forced close and exact 4GiB+7 logical offset (4KiB physical) |
| static-range-gzip-snapshot | PASS | exact gzip/decompress/HEAD/Vary/q/406, SHA256 ETag/revalidation, disk replacement snapshot, sparse4GiB+7 logical 4KiB physical exact range/suffix |
| static-snapshot-reload | PASS | old active snapshot, exact new identity+compressed validators, invalid/stale candidate retains prior and recovers |
| static-observer-drain | Original FAIL, corrected PASS | local bounded outcomes/no raw labels/readiness; exact graceful partial/new admission, corrected forced close and retained stale/dangling marker |
| http1-uri | PASS | 4 valid preserved/routed, 14 malformed reject, invalid pipeline no origin and recovery |
| http1-connection-nomination | PASS | request/response policy reject, normal auth/cookie/CSP unchanged, no replay, malformed HEAD probe fail-closed and recovery |
| http1-reload | PASS | active old/no replay, idle pool retirement, new route/rate/weighted, third deferred, invalid/stale candidate retains prior |
| http1-health-reload | PASS | new active probe fail-closed/recovery, old probes and failure isolation, passive fresh generation |
| http1-outcomes | PASS | exact 15 outcomes including late body/deadline/drain; old/new generation IDs and observe disabled |
| native-config | PASS | route/pool/health/reload/static capture; dry-run occupied bind no origin/data/write/secret labels |
| udp-config | PASS | no bind/data dry-run, invalid/stale/dangling refusal, runtime occupied recoverable AddressInUse exit2, stop marker retained |
| udp-datagram | PASS | 4096/zero/split exact boundaries/source, wrong peer/truncation/credit/capacity/expiry/quarantine/late-drop and clean stop |

Original actual result 16 PASS, 2 FAIL, zero unsupported. The two failed tests used a 1MiB body and a small client receive window, but on Linux the sender completed the full queue into the kernel in about 40–43ms without the client reading. That is not proof of a stalled body and not a gateway deadline defect. The corrected test-only fixture uses a sparse 8MiB logical file (physical allocation asserted ≤128KiB), bounded receiver buffer and explicitly asserts `0 < body_bytes_sent < Content-Length` with the exact write-timeout/lifetime/forced-drain reason. Only the two affected tests reran, on separately linked exact same public gateway source/compiler, with a 50s outer cap. Both passed. Thus 16 original + 2 corrected named gates accepted, not a claim the original suite was 18/18. The application binaries are not byte-identical across scratch builds (debug path differences); exact receipt below. Secure VM config explicitly NOT_RUN in this native-only cohort, no TLS/H2/H3 or performance rerun.

## Artifact receipts

Original frozen public source archive native ELF SHA256:

- static `9bb4e82ed13ddaca3b037f4a6be5aefda9f67bc3f3cb9078bbdbdd838bf2ad6e`
- Merkle tool `8b9855366f7a39702d77a5ba0330d0995b4a00e504943a7ec92044042d175a22`
- plain `e630d9f44324f7ad5ea34e2340dfe17173af1d7edc9f836b627cf1211d607711`
- UDP `36cf22c91ee28511b64be585b6c9d142a71ba8a2341a40aebc047d86cda2c01e`
- held `cf1f501e35e1bee9e040e9b7980cf0c43918d34601a420a4d908eeb14f9da918`; source fixture SHA `6723dd2806dfcb6a1f552edfc2e0829bbbe68d276a260d5b5c2e9c35bbc3e1f7`.
- original driver `223ed991d1acc102ba7391541c14260cae861d5f4c702e98bd4d54cc78462552`, `ConfigCheckSmoke.py` native-only overlay `4cdc57781aae3322db4bd6b0c631344d90ec863ca92d7860ecd365d909ae5fdf`.
- corrected static separate link `0d4379f014865d95fbb0591185b5af9deb3639ac2a79363afdeea88d52ae9a30`, stream fixture `350460636f9fac2faa8a85cbca5bbf37f041ce16e65116a9859e28f3ad85c830`, lifecycle fixture `b9d00a5a6800b2674b2280be82b619be0a65ae80ef526b58be25f9e1432f64f6`, selective driver `c1ccdb7d22d32de1eea2991b4dc8c446c0c5b0b0fc5ded7215a97a8217f71e24`.

Reproduce with `scripts/RunPublishedLinuxAcceptance.sh all` (or `static-pressure` for affected pressure-only rerun; `static`, `http1`, `udp`, `held` separate). Supply explicit `KIRI_FUNCTIONAL_APPROVED=1` only after exclusive idle coordination, absolute `WANG_BIN`, `WANG_COMPILER_SHA256`, exact public `PROXY_COMMIT`, `WANG_SOURCE` and `WANG_CORE_COMMIT` for held; `KIRI_PYTHON_IMAGE` exact existing cached image ID. Driver checks source, hash, cached platform/interpreter and idle state before builds/launch, never downloads or installs a dependency, no user live checkout mounted. Do not run on a busy user's Kiri or substitute a benchmark workload.

中文：本次 Linux x64 原生功能验收 16 个原始通过、2 个原测试因发送队列没有真正施压失败；只修正两个测试的稀疏小体积压力样本并复测通过。未修改应用代码；不等于全语言跨平台生产验收或吞吐达标，TLS/H2/H3 分开验证。
