#!/usr/bin/env bash
# Build pinned H3 runtime offline and run local gateway proof. No key mounts.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
cd "$(dirname "$0")/.."
root="$PWD"
mode="${1:-policy}"
case "$mode" in policy|--lifecycle) ;; *) echo "usage: $0 [--lifecycle]" >&2; exit 2;; esac
: "${WANG_BIN:?set exact updated Wang binary}"
: "${WANG_SOURCE:?set exact trusted Wang source checkout (native H3 core)}"
source_root="$(cd "$WANG_SOURCE" && pwd)"
scratch=$(mktemp -d /tmp/proxy-h3-gateway.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
cp -c "$WANG_BIN" "$scratch/wang"
if [[ -n "${WANG_COMPILER_SHA256:-}" && "$(shasum -a 256 "$scratch/wang"|awk '{print $1}')" != "$WANG_COMPILER_SHA256" ]];then echo "gate=driver result=DEFERRED reason=compiler_changed_before_freeze" >&2;exit 3;fi
host=$(rustc -vV | sed -n 's/^host: //p')
export CARGO_TARGET_DIR="$scratch/target"
export CC_x86_64_unknown_linux_musl="$source_root/crates/wang-tls-runtime/cc-musl"
export AR_x86_64_unknown_linux_musl="$source_root/crates/wang-tls-runtime/ar-musl"
export CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER="$(rustc --print sysroot)/lib/rustlib/$host/bin/rust-lld"
export CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_RUSTFLAGS="-Clinker-flavor=ld.lld -Clink-self-contained=yes"
cargo build --locked --offline --release --target x86_64-unknown-linux-musl --manifest-path "$source_root/crates/wang-h3-runtime/Cargo.toml" --lib --bin wang_h3_proof --example ephemeral_cert -j1
export WANG_H3_STATIC_ARCHIVE="$scratch/target/x86_64-unknown-linux-musl/release/libwang_h3_proof.a"
export WANG_H3_UNWIND_ARCHIVE="$(rustc --print target-libdir --target x86_64-unknown-linux-musl)/self-contained/libunwind.a"
"$scratch/wang" check src/MainH3.wang
if [[ "$mode" == --lifecycle ]];then probe=bench/H3LifecycleProbe.wang;gate=bench/H3LifecycleGate.sh;else probe=bench/H3PolicyProbe.wang;gate=bench/H3GatewayGate.sh;fi
"$scratch/wang" check "$probe"
CWANG=1 "$scratch/wang" build-bin src/MainH3.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/proxy"
CWANG=1 "$scratch/wang" build-bin "$probe" --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/policy"
rust_peer="$scratch/target/x86_64-unknown-linux-musl/release/wang_h3_proof"
certgen="$scratch/target/x86_64-unknown-linux-musl/release/examples/ephemeral_cert"
shasum -a 256 src/MuxRequestPolicy.wang src/Frames.wang
shasum -a 256 "$scratch/wang" "$WANG_H3_STATIC_ARCHIVE" "$scratch/proxy/proxysss-wang" "$scratch/policy/proxysss-wang" "$rust_peer" "$certgen" src/H3Gateway.wang src/MainH3.wang "$probe" "$gate"
if [[ "${KIRI_FUNCTIONAL_APPROVED:-0}" == 1 && -n "$(docker --context kiri ps -q)" ]];then echo "gate=driver result=DEFERRED reason=kiri_busy";exit 3;fi
if [[ "$mode" == --lifecycle ]];then
  docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 384m --cpus 2 --pids-limit 96 --mount type=bind,src="$root/$gate",dst=/gate.sh,readonly --mount type=bind,src="$scratch/proxy/proxysss-wang",dst=/proxy,readonly --mount type=bind,src="$scratch/policy/proxysss-wang",dst=/peer,readonly --mount type=bind,src="$certgen",dst=/fixture-certgen,readonly ubuntu:24.04 timeout -k 3s 50s sh -c 'umask 077;mkdir /tmp/h3-test-certs;/fixture-certgen /tmp/h3-test-certs;bash /gate.sh /proxy /peer /tmp/h3-test-certs'
else
  docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$root/bench/H3GatewayGate.sh",dst=/gate.sh,readonly --mount type=bind,src="$rust_peer",dst=/rust,readonly --mount type=bind,src="$scratch/proxy/proxysss-wang",dst=/proxy,readonly --mount type=bind,src="$scratch/policy/proxysss-wang",dst=/policy,readonly --mount type=bind,src="$certgen",dst=/fixture-certgen,readonly ubuntu:24.04 timeout -k 3s 50s sh -c 'umask 077;mkdir /tmp/h3-test-certs;/fixture-certgen /tmp/h3-test-certs;bash /gate.sh /rust /proxy /policy /tmp/h3-test-certs'
fi
