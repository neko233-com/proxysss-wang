# Official secure stock0 acceptance: Linux x64 and Apple arm64

Requires a compiler built from Wang core [72c7ea10](https://github.com/neko233-com/wang-mig/commit/72c7ea1010e7d8e70b3bb8e8e444e29f86716b66) or explicitly verified compatible later source. No user archive paths, C compiler, linker, Rust toolchain, SDK, network acquisition or `CWANG=1` on ordinary validation. The experimental secure static provider is compiler-owned, selected by exact typed TLS/H2/H3 dispatcher imports, not by archive environment variables. The initial Linux cohort is `x86_64-unknown-linux-musl`, fixed ET_EXEC, no production PIE/ASLR claim. At this historical receipt Apple/Windows were unsupported; the subsequent physical Apple arm64 receipt follows below. Windows remains unsupported for these official secure gateway modes.

## Exact initial Linux receipt

Final compiler SHA-256 `6fdfb5f27f0ba849518a9791eb18ed4c4bda66aaf3972310fc38e95a01b63d41`, Wang core release provenance in [CWANG docs](https://github.com/neko233-com/wang-mig/blob/72c7ea1010e7d8e70b3bb8e8e444e29f86716b66/docs/cwang.md). Exact public gateway source `82f0c8de62ad8b07ddbc0452246a47a1e17be1da`. Independent fresh HOME, denied external exec/network, poisoned CC/archives, no tool guard invocation or sampled child, 5 ELF artifacts and 3 rejection cases (arbitrary `Ptr.Resolve`, Apple/Win TLS) = 8/8. Ordinary gateway 808,896B no secure notice. H1/H2/H3 and H3 peer contain exact secure provider notices, no PT_INTERP/DT_NEEDED/W+X, NX stack. Final five artifacts byte-identical to prior exact runtime gate compiler `2d636f80` after adding canonical ABI signature guard. No repeated runtime of identical bytes.

| Mode | ELF SHA-256 | Runtime scope |
|---|---|---|
| Plain | `1620df61ed666f987d213e7a1daab17bc5a3ac7f047d7c072c829385de797615` | clean build only in this cohort |
| H1 TLS | `959044e9b91ad525c2ebdf5632d025ebfc6cfe450705f30ecd2b11f7442d7568` | independent Go TLS1.3, SNI/ALPN, wrong trust/name rejected, 32KiB duplex/recovery, two authenticated origin requests |
| H2 TLS | `092b72c765beb47bcfb015b882985ab9fb7541ed79c69db1bd9e8fc74dd6af4b` | independent Go, single TCP each side, held/fast streams, 256KiB duplex, bidirectional trailers, authority/reset isolation, wrong CA/name/ALPN/plaintext rejected without app bytes or replay |
| H3 | `4cc210ec8e66fb5a5576f206f65cad82b1e0daad8d406ba5765125c4d12ad068` | same mature stack QUIC active 32KiB/trailer complete with idle, no late admission, graceful/forced drain and stale/dangling marker |
| H3 peer | `9f937ee80ff7afbc7f692ff0567f159cf2aa7282650ce77bd4aec1e36cee84e2` | exact lifecycle peer |

Kiri Linux amd64 guest on ARM64-backed host, cached Ubuntu image, network-none, 1CPU/384MiB, bounded sequential each, guest-only synthetic private keys and exact own cleanup. No independent H3 implementation or physical x64 speed/production throughput claim. Other modes (WSS, route tables, H2 pressure, H3 policy/pressure) require scoped stock0 requalification; their existing hosted receipts are historical only.

## Normal runner

The default runner requires exact frozen compiler hash and exact public proxy commit. Prebuilt independent peers may be retained and reused; pin `STOCK_PEERS_MANIFEST_SHA256` separately from the peer directory. `PrepareStockSecurePeers.sh` is an **explicit optional maintainer test-peer** command with already-installed Go, `GOTOOLCHAIN=local`, no network/dependency acquisition and `CGO_ENABLED=0`. It never builds Wang or a native provider and is not a user requirement.

```bash
export WANG_BIN=/absolute/frozen/wang
export WANG_COMPILER_SHA256=EXACT_DIGEST
export PROXY_COMMIT=EXACT_PUBLIC_COMMIT
# No Kiri/peer tools for a build-only stock proof:
bash scripts/RunStockSecureLinuxAcceptance.sh h1 --build-only
# Only if independently approved and idle Kiri slot:
export STOCK_PEERS_DIR=/absolute/prebuilt/peer-directory
export STOCK_PEERS_MANIFEST_SHA256=EXACT_RETAINED_MANIFEST_DIGEST
export KIRI_FUNCTIONAL_APPROVED=1
bash scripts/RunStockSecureLinuxAcceptance.sh all
```

`h1`, `h2`, `h3` run only affected scope; `all` is the small combined cohort, not a complete production regression. The runner archives public source, builds with explicit CWANG=0 empty PATH/fresh HOME/WANG_HOME, checks pinned compiler and peer content, uses cached image/no pull and exits rather than falling back. Legacy archive diagnostics require explicit `WANG_EXTERNAL_PROVIDER_DIAGNOSTIC=1`; never use them as default verification.


## Physical Apple arm64 stock0 secure receipt and runner

Requires Wang core [495e8e7f](https://github.com/neko233-com/wang-mig/commit/495e8e7f76ecd032b55dab9fe83c44a9ecd8f020) or explicitly verified compatible later source.
Exact compiler SHA256 `13d2b4c4cded37d5eb0b22e5f315c7496b8c3f7ef8d158d824357cf8a46dfec4`,
release asset `940b81abdf9e11d2b45e7c97f9680eac8a9780168610affca52611b6fdec6ab1`,
exact gateway source `49303547edaef094683b4feb87c970457342b3be`.
The Apple provider is compiler-owned, exact nine typed dispatchers, bounded
scalable PIE Mach-O and internal ad-hoc signature, OS libSystem only, no
SDK/CC/linker/archive/user tool requirement. Ordinary/Metal/secure profiles
are separate; mixed GUI+secure currently explicitly refused. Independent
clean build sandbox denied network/external exec/user caches and poisoned
compiler/archive overrides: six Apple artifacts plus two negative profile
cases, zero tool guard invocations or sampled children. All exact Mach-O
CodeDirectory pages and W^X validated independently, `codesign --verify
--strict` was after build, not a link dependency. See [actual core receipt](https://github.com/neko233-com/wang-mig/blob/495e8e7f76ecd032b55dab9fe83c44a9ecd8f020/docs/cwang.md#official-apple-arm64-secure-stock-provider-verified-experimental).

| Exact Apple mode | Mach-O SHA-256 | Verified physical macOS arm64 runtime |
|---|---|---|
| H1 | `28a8c8585edba2ff2d2296901306fe3fd4eb2f127ac02354c03b868539809756` | Independent Go TLS1.3, SNI/ALPN/trust, wrong CA/name refused, 32KiB binary duplex/recovery, two authorized origin requests |
| H2 | `16291a7affce32873d3c0ef36a479ebfe72e6eefcef4fe220e803d6f7726bb0e` | Independent Go, one TCP each side, held/fast/256KiB duplex, request/response trailers, authority/reset isolation/no replay, wrong CA/name/ALPN/plaintext zero app bytes |
| H3 | `f7383fa8945f914ab7023a1152bc840accb7a4203d3c213cfef6d223160d1d1a` | Same mature stack, active32KiB/trailers + idle/no-new-stream/new admission denial, forced cancel, stale/dangling marker, exact final fixture exit0 |
| H3 peer | `9bd9b7d0bb5c11705026b23691695df1334d7c155d91cd4c070574b14147783c` | Exact same-stack lifecycle peer |

Physical macOS27.3 arm64, synthetic local loopback only (not Kiri). Actual H3
fixture needed relative cert/marker paths inside granted cwd and Bash3 empty
array trap handling; missing script/lexical `/tmp` and initial cleanup exit1
were not counted. Exact compiled artifact unchanged; corrected H3 exited0,
owned child processes gone and scratch removed. No independent H3 stack,
public service, throughput, macOS12 physical, clear-H2/WSS/event TLS/route
stock0 parity or full production claim.

The normal Apple runner cold-archives this exact dependency-free executable
project from local Git, fresh HOME/WANG_HOME and empty effective PATH for
Wang. It requires only a stock compiler pin for `--build-only`. It is a source
snapshot consumer, not a remote package installation or network acquisition.
Runtime consumes pinned prebuilt independent peers; optional explicit
maintainer peer preparation (existing offline Go + Python for test-path
adaptation) is not a user build dependency. `codesign` is independent
post-build checker; OS Perl bounds the own runtime fixture process group.
No user installed CC/SDK/archive, no implicit tools/download or fallback.

```bash
export WANG_BIN=/absolute/frozen/wang
export WANG_COMPILER_SHA256=EXACT_DIGEST
export PROXY_COMMIT=EXACT_PUBLIC_COMMIT
bash scripts/RunStockSecureAppleAcceptance.sh all --build-only
# Runtime fixture only with an explicitly selected verified prebuilt directory:
export STOCK_PEERS_DIR=/absolute/prebuilt/apple-peer-directory
export STOCK_PEERS_MANIFEST_SHA256=EXACT_RETAINED_MANIFEST_DIGEST
bash scripts/RunStockSecureAppleAcceptance.sh h1
# h2/h3/all select the bounded adjacent runtime fixture(s).
# Optional maintainer-only peer preparation:
# STOCK_PEERS_OUT=/absolute/new-peer-directory bash scripts/PrepareStockSecureApplePeers.sh
```

Actual reusable-driver build-only all four native output hashes above matched
byte-for-byte; H1 runtime smoke repeated through the runner and passed.
H2/H3 exact artifacts already ran the same fixture; no repeat merely to count
identical bytes. Explicit optional peer prep reproduced all exact prior
peer bytes, manifest SHA
`f746d8a3c3b9fad89a689ab50b4951a7ecb13bb6a4f39a7a92cc6174f5c178fc`,
`gate` `7db1680a0cc420b27aea5ee0003f6520c2920c6634916cb2ac47a863cf70e22a`,
`h2gate` `560f9c500e687faf9d2e8647affaf5ba35df37fbcfd6d8364cceaf04a897b573`,
`certgen` `980b4bee8a615b2e55d06202f2cf504bbd69cbe35de0640c5ace8d594c96e155`.
The runner's exact H3 adapted script SHA
`09fcd17fec31bfba7e02108da537d8a98a37917afa423234c9faca657fbc0d9e`
matched the previously actual final exit0 fixture. Linux runner unchanged.
