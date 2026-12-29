#!/usr/bin/env bash
# Exact frozen compiler and already built opt-in archive; no Actions or network.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
cd "$(dirname "$0")/.."
: "${WANG_BIN:?set exact Wang compiler path}"
: "${WANG_H2_STATIC_ARCHIVE:?set exact trusted Linux x64 musl H2 archive}"
: "${WANG_H2_UNWIND_ARCHIVE:?set Rust self-contained Linux musl unwind archive}"
scratch=$(mktemp -d /tmp/proxy-h2-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
cp "$WANG_BIN" "$scratch/wang"
"$scratch/wang" check src/MainH2.wang
CWANG=1 "$scratch/wang" build-bin src/MainH2.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/gateway"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/gate" bench/H2Gate.go
shasum -a 256 "$scratch/wang" "$WANG_H2_STATIC_ARCHIVE" "$scratch/gateway/proxysss-wang" "$scratch/gate" src/H2Gateway.wang src/MainH2.wang bench/H2Gate.go
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/proxy,readonly ubuntu:24.04 timeout -k 3s 20s /gate /proxy
