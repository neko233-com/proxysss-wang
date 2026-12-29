# Official Linux x64 secure stock0 acceptance

Requires a compiler built from Wang core [72c7ea10](https://github.com/neko233-com/wang-mig/commit/72c7ea1010e7d8e70b3bb8e8e444e29f86716b66) or explicitly verified compatible later source. No user archive paths, C compiler, linker, Rust toolchain, SDK, network acquisition or `CWANG=1` on ordinary validation. The experimental secure static provider is compiler-owned, selected by exact typed TLS/H2/H3 dispatcher imports, not by archive environment variables. Current `x86_64-unknown-linux-musl` only; fixed ET_EXEC, no production PIE/ASLR claim. Apple/Windows secure support remains explicit unsupported.

## Exact current receipt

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
