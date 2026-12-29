#!/usr/bin/env bash
# Deliberately separate from clean published functional group and perf A/B.
# Runs exactly one coordinated bounded secure group against local draft source.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
umask 077
cd "$(dirname "$0")/.."
mode="${1:?usage: RunPendingSecureLinuxAcceptance.sh tls-route|tls-regression|tls-http1-regression-only|h2-policy|h3-policy}"
case "$mode" in tls-route|tls-regression|tls-http1-regression-only|h2-policy|h3-policy) ;; *) exit 2;; esac
: "${KIRI_FUNCTIONAL_APPROVED:?set 1 only after coordinating current Kiri functional headroom}"
[[ "$KIRI_FUNCTIONAL_APPROVED" == 1 ]]
: "${WANG_BIN:?set exact verified compiler path}"
: "${WANG_COMPILER_SHA256:?set exact verified compiler hash}"
: "${WANG_SOURCE:?set trusted local Wang checkout}"
: "${WANG_RUNTIME_COMMIT:?set exact verified source commit for protocol archives}"
export WANG_BIN="$(cd "$(dirname "$WANG_BIN")" && pwd)/$(basename "$WANG_BIN")"
export WANG_SOURCE="$(cd "$WANG_SOURCE" && pwd)"
[[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
[[ "$WANG_RUNTIME_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git -C "$WANG_SOURCE" rev-parse "$WANG_RUNTIME_COMMIT^{commit}")" == "$WANG_RUNTIME_COMMIT" ]]
archive_dirs=(crates/wang-tls-runtime)
case "$mode" in h2-policy) archive_dirs+=(crates/wang-h2-runtime crates/wang-h2-tls-runtime);; h3-policy) archive_dirs+=(crates/wang-h3-runtime);; esac
# Core checkout may be concurrently dirty elsewhere; protocol archive inputs
# must be exact committed source and no untracked file within selected crates.
git -C "$WANG_SOURCE" diff --quiet "$WANG_RUNTIME_COMMIT" -- "${archive_dirs[@]}"
[[ -z "$(git -C "$WANG_SOURCE" ls-files --others --exclude-standard -- "${archive_dirs[@]}")" ]]
echo "mode=$mode runtime_source=$WANG_RUNTIME_COMMIT compiler_sha256=$WANG_COMPILER_SHA256 proxy_base=$(git rev-parse HEAD) local_candidate=true"
case "$mode" in
 tls-route|tls-regression|tls-http1-regression-only)
   shasum -a 256 src/Gateway.wang src/OriginTransport.wang src/EventTls.wang src/MainTlsEvent.wang src/Frames.wang src/MainWss.wang bench/TlsRouteGate.go scripts/RunTlsRouteGate.sh
   export WANG_ROOT="$WANG_SOURCE"
   option=--route-only;if [[ "$mode" == tls-regression ]];then option=--regression;elif [[ "$mode" == tls-http1-regression-only ]];then option=--http1-regression-only;fi
   bash scripts/RunTlsRouteGate.sh "$option" ;;
 h2-policy)
   shasum -a 256 src/H2Gateway.wang src/MainH2.wang src/MainH2Tls.wang src/H2TlsTransport.wang src/MuxRequestPolicy.wang src/Frames.wang bench/H2LazyGate.go scripts/RunH2TlsGate.sh
   scratch=$(mktemp -d /tmp/proxy-h2-policy-archives.XXXXXX);trap 'rm -rf "$scratch"' EXIT HUP INT TERM
   tls="$WANG_SOURCE/crates/wang-tls-runtime"
   export CC_x86_64_unknown_linux_musl="$tls/cc-musl" AR_x86_64_unknown_linux_musl="$tls/ar-musl"
   export CARGO_TARGET_DIR="$scratch/target"
   cargo build --manifest-path "$WANG_SOURCE/crates/wang-h2-runtime/Cargo.toml" --locked --offline --release --target x86_64-unknown-linux-musl -j1
   cargo build --manifest-path "$WANG_SOURCE/crates/wang-h2-tls-runtime/Cargo.toml" --locked --offline --release --target x86_64-unknown-linux-musl -j1
   export WANG_H2_STATIC_ARCHIVE="$scratch/target/x86_64-unknown-linux-musl/release/libwang_h2_static_proof.a"
   export WANG_H2_TLS_STATIC_ARCHIVE="$scratch/target/x86_64-unknown-linux-musl/release/libwang_h2_tls_static.a"
   export WANG_H2_UNWIND_ARCHIVE="$(rustc --print target-libdir --target x86_64-unknown-linux-musl)/self-contained/libunwind.a"
   export WANG_H2_TLS_UNWIND_ARCHIVE="$WANG_H2_UNWIND_ARCHIVE"
   shasum -a 256 "$WANG_H2_STATIC_ARCHIVE" "$WANG_H2_TLS_STATIC_ARCHIVE"
   bash scripts/RunH2TlsGate.sh --lazy ;;
 h3-policy)
   shasum -a 256 src/H3Gateway.wang src/MainH3.wang src/MuxRequestPolicy.wang src/Frames.wang bench/H3PolicyProbe.wang bench/H3GatewayGate.sh scripts/RunH3GatewayGate.sh
   bash scripts/RunH3GatewayGate.sh policy ;;
esac
