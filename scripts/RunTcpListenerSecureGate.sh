#!/usr/bin/env bash
# Exact opt-in native adapter startup gate; no downloads, no operator keys.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
umask 077
cd "$(dirname "$0")/.."; repo="$PWD"
: "${KIRI_FUNCTIONAL_APPROVED:?coordinate exclusive current Kiri functional slot}"
[[ "$KIRI_FUNCTIONAL_APPROVED" == 1 ]]
: "${WANG_BIN:?absolute frozen compiler}"; : "${WANG_COMPILER_SHA256:?exact hash}"
: "${WANG_SOURCE:?local Wang repo}"; : "${WANG_CORE_COMMIT:?exact public core source pin}"
[[ "$WANG_BIN" == /* && -x "$WANG_BIN" && "$WANG_CORE_COMMIT" =~ ^[0-9a-f]{40}$ ]]
[[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
[[ "$(git -C "$WANG_SOURCE" rev-parse "$WANG_CORE_COMMIT^{commit}")" == "$WANG_CORE_COMMIT" ]]
image="${KIRI_PYTHON_IMAGE:-sha256:b4af746def5ed229bada1118e66b1699e631168e381d6fdb8efe572ab923f42c}"
[[ "$(docker --context kiri image inspect "$image" --format '{{.Os}}/{{.Architecture}}')" == linux/amd64 ]]
image_id="$(docker --context kiri image inspect "$image" --format '{{.Id}}')"
[[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]]
# Local offline archive preparation can proceed while a different bounded
# Kiri functional gate runs. Guest launch is separately double-idle checked.
scratch=$(mktemp -d /tmp/proxy-listen-secure.XXXXXX)
# Optional explicit failure-only artifact retention, no keys ever present on
# host. Retain only exact run binaries/fixtures (not Cargo target or source),
# then caller runs affected fixture and removes this owned directory.
if [[ -n "${RETRY_RUN_DIR:-}" ]];then
  [[ "$RETRY_RUN_DIR" == /tmp/* && ! -e "$RETRY_RUN_DIR" && -d "$(dirname "$RETRY_RUN_DIR")" && ! -L "$(dirname "$RETRY_RUN_DIR")" ]]
fi
cleanup(){
  local rc=$?;trap - EXIT HUP INT TERM
  if [[ "$rc" != 0 && -n "${RETRY_RUN_DIR:-}" && -d "$scratch/run" && ! -e "$RETRY_RUN_DIR" ]];then
    mv "$scratch/run" "$RETRY_RUN_DIR";echo "retained_failure_only_run=$RETRY_RUN_DIR" >&2
  fi
  rm -rf "$scratch";exit "$rc"
}
trap cleanup EXIT;trap 'exit 130' HUP INT TERM
mkdir "$scratch/core" "$scratch/source" "$scratch/run"
base=$(git rev-parse HEAD);echo "proxy_base=$base core=$WANG_CORE_COMMIT compiler=$WANG_COMPILER_SHA256 cached_image=$image_id"
# Exact public isolated core archives; proxy may have a scoped listener patch.
# Only explicitly listed listener source paths are overlaid; print provenance.
git -C "$WANG_SOURCE" archive "$WANG_CORE_COMMIT" crates/wang-tls-runtime crates/wang-h2-runtime crates/wang-h2-tls-runtime | tar -x -C "$scratch/core"
git archive "$base" src wang.toml scripts/ChunkSmoke.py bench/H2LazyGate.go | tar -x -C "$scratch/source"
for file in src/Gateway.wang src/H2Gateway.wang src/MainH2.wang src/MainH2Tls.wang src/MainStatic.wang src/MainTls.wang src/MainWebSocket.wang src/MainWss.wang src/TunnelLaunch.wang;do
  cp "$file" "$scratch/source/$file";shasum -a 256 "$scratch/source/$file"
done
cp scripts/TcpListenerStartupSmoke.py "$scratch/run/";cp "$scratch/source/scripts/ChunkSmoke.py" "$scratch/run/"
shasum -a 256 "$scratch/run/TcpListenerStartupSmoke.py" "$scratch/source/bench/H2LazyGate.go"
# Three archive outputs use one isolated Cargo target cache with common release
# profile, and exact trusted separate/combined selectors. CWANG=1 is explicit
# adapter intent; old compiler revisions may not enforce the new policy yet.
export CARGO_TARGET_DIR="$scratch/target"
export CC_x86_64_unknown_linux_musl="$scratch/core/crates/wang-tls-runtime/cc-musl"
export AR_x86_64_unknown_linux_musl="$scratch/core/crates/wang-tls-runtime/ar-musl"
host=$(rustc -vV | sed -n 's/^host: //p')
export CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER="$(rustc --print sysroot)/lib/rustlib/$host/bin/rust-lld"
export CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_RUSTFLAGS='-Clinker-flavor=ld.lld -Clink-self-contained=yes'
export CARGO_PROFILE_RELEASE_OPT_LEVEL=2 CARGO_PROFILE_RELEASE_PANIC=abort CARGO_PROFILE_RELEASE_DEBUG=false CARGO_PROFILE_RELEASE_INCREMENTAL=false CARGO_PROFILE_RELEASE_CODEGEN_UNITS=8
for crate in wang-h2-tls-runtime wang-tls-runtime wang-h2-runtime;do
  cargo build --manifest-path "$scratch/core/crates/$crate/Cargo.toml" --locked --offline --release --target x86_64-unknown-linux-musl --lib -j2
 done
release="$scratch/target/x86_64-unknown-linux-musl/release"
export WANG_TLS_STATIC_ARCHIVE="$release/libwang_tls_static_proof.a"
export WANG_H2_STATIC_ARCHIVE="$release/libwang_h2_static_proof.a"
export WANG_H2_TLS_STATIC_ARCHIVE="$release/libwang_h2_tls_static.a"
export WANG_TLS_UNWIND_ARCHIVE="$(rustc --print target-libdir --target x86_64-unknown-linux-musl)/self-contained/libunwind.a"
export WANG_H2_UNWIND_ARCHIVE="$WANG_TLS_UNWIND_ARCHIVE" WANG_H2_TLS_UNWIND_ARCHIVE="$WANG_TLS_UNWIND_ARCHIVE"
shasum -a 256 "$WANG_TLS_STATIC_ARCHIVE" "$WANG_H2_STATIC_ARCHIVE" "$WANG_H2_TLS_STATIC_ARCHIVE"
for mode in tls-serial tls-event wss h2 h2tls;do
  case "$mode" in tls-serial) entry=MainTls;;tls-event) entry=MainTlsEvent;;wss) entry=MainWss;;h2) entry=MainH2;;h2tls) entry=MainH2Tls;;esac
  [[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
  (cd "$scratch/source"; CWANG=1 "$WANG_BIN" build-bin "src/$entry.wang" --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/$mode")
  cp "$scratch/$mode/proxysss-wang" "$scratch/run/$mode";rm -rf "$scratch/$mode"
  shasum -a 256 "$scratch/run/$mode";file "$scratch/run/$mode"
done
(cd "$scratch/source"; GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -o "$scratch/run/certgen" bench/H2LazyGate.go)
shasum -a 256 "$scratch/run/certgen"
# No compiler, archives, host keys or live checkout mounted. Generate synthetic
# private keys in private guest temp paths, remove on exit; no external traffic.
if [[ -n "$(docker --context kiri ps -q)" ]];then echo 'gate=driver result=DEFERRED reason=kiri_busy_after_build';exit 3;fi
sleep 2
if [[ -n "$(docker --context kiri ps -q)" ]];then echo 'gate=driver result=DEFERRED reason=kiri_busy_after_build';exit 3;fi
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --cpus 1 --memory 256m --pids-limit 64 --read-only --tmpfs /tmp:rw,nosuid,nodev,size=32m --mount type=bind,src="$scratch/run",dst=/suite,readonly --entrypoint /bin/bash "$image_id" -c 'export PYTHONDONTWRITEBYTECODE=1;exec timeout -k 2s 40s python3 /suite/TcpListenerStartupSmoke.py --cert-generator /suite/certgen --mode tls-serial /suite/tls-serial --mode tls-event /suite/tls-event --mode wss /suite/wss --mode h2 /suite/h2 --mode h2tls /suite/h2tls'
