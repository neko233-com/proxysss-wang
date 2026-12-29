#!/usr/bin/env bash
# Explicit trusted combined archive, disposable keys and bounded loopback.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
umask 077
cd "$(dirname "$0")/.."
case "${1:---secure}" in --secure|--drain|--pressure|--lazy) mode="${1:---secure}";; *) echo "usage: RunH2TlsGate.sh --secure|--drain|--pressure|--lazy" >&2;exit 2;; esac
: "${WANG_BIN:?set exact compiler path}"
: "${WANG_H2_TLS_STATIC_ARCHIVE:?set trusted combined x64 musl archive}"
: "${WANG_H2_TLS_UNWIND_ARCHIVE:?set Rust target unwind archive}"
scratch=$(mktemp -d /tmp/proxy-h2tls-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
cp -c "$WANG_BIN" "$scratch/wang"
if [[ -n "${WANG_COMPILER_SHA256:-}" && "$(shasum -a 256 "$scratch/wang"|awk '{print $1}')" != "$WANG_COMPILER_SHA256" ]];then echo "gate=driver result=DEFERRED reason=compiler_changed_before_freeze" >&2;exit 3;fi
"$scratch/wang" check src/MainH2Tls.wang
CWANG=1 "$scratch/wang" build-bin src/MainH2Tls.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/gateway"
if [[ "$mode" != --secure ]]; then
    : "${WANG_H2_STATIC_ARCHIVE:?set trusted standalone H2 x64 archive}"
    : "${WANG_H2_UNWIND_ARCHIVE:?set Rust standalone unwind archive}"
    "$scratch/wang" check src/MainH2.wang
    CWANG=1 "$scratch/wang" build-bin src/MainH2.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/clear"
    if [[ "$mode" == --lazy ]]; then
        GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/gate" bench/H2LazyGate.go
        shasum -a 256 bench/H2LazyGate.go
    elif [[ "$mode" == --pressure ]]; then
        GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/gate" bench/H2PressureGate.go
        GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/header" bench/H2HeaderGate.go
        shasum -a 256 "$scratch/header" bench/H2PressureGate.go bench/H2HeaderGate.go
    else
        GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/gate" bench/H2DrainGate.go
        shasum -a 256 bench/H2DrainGate.go
    fi
    shasum -a 256 "$scratch/clear/proxysss-wang" "$WANG_H2_STATIC_ARCHIVE" src/MainH2.wang
else
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/gate" bench/H2TlsGate.go
    shasum -a 256 bench/H2TlsGate.go
fi
shasum -a 256 "$scratch/wang" "$WANG_H2_TLS_STATIC_ARCHIVE" "$scratch/gateway/proxysss-wang" "$scratch/gate" src/H2Gateway.wang src/H2TlsTransport.wang src/MainH2Tls.wang
# Synthetic DER/PEM keys are generated only inside the isolated test container.
if [[ "$mode" == --lazy ]];then cp "$scratch/gate" "$scratch/certgen";else GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/certgen" bench/H2LazyGate.go;fi
shasum -a 256 "$scratch/certgen"
if [[ "${KIRI_FUNCTIONAL_APPROVED:-0}" == 1 && -n "$(docker --context kiri ps -q)" ]];then echo "gate=driver result=DEFERRED reason=kiri_busy";exit 3;fi
if [[ "$mode" == --pressure ]]; then
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 384m --cpus 2 --pids-limit 96 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/header",dst=/header,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/secure,readonly --mount type=bind,src="$scratch/clear/proxysss-wang",dst=/clear,readonly --mount type=bind,src="$scratch/certgen",dst=/certgen,readonly ubuntu:24.04 timeout -k 3s 40s sh -c 'umask 077;/certgen --certgen /cert && /header /clear /secure && /gate /clear /secure'
elif [[ "$mode" == --drain || "$mode" == --lazy ]]; then
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/secure,readonly --mount type=bind,src="$scratch/clear/proxysss-wang",dst=/clear,readonly --mount type=bind,src="$scratch/certgen",dst=/certgen,readonly ubuntu:24.04 timeout -k 3s 45s sh -c 'umask 077;/certgen --certgen /cert && /gate /clear /secure'
else
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/proxy,readonly --mount type=bind,src="$scratch/certgen",dst=/certgen,readonly ubuntu:24.04 timeout -k 3s 45s sh -c 'umask 077;/certgen --certgen /cert && /gate /proxy'
fi
