#!/usr/bin/env bash
# Linux x64 local-only independent Go TLS route gate. No public traffic,
# no external keys: the Go fixture creates disposable private keys in memory.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
umask 077
cd "$(dirname "$0")/.."
mode="${1:---route-only}"
case "$mode" in --route-only|--regression|--http1-regression-only) ;; *) exit 2;; esac
wangroot="$(cd "${WANG_ROOT:-../wang}" && pwd)"
tlsdir="$wangroot/crates/wang-tls-runtime"
scratch=$(mktemp -d /tmp/proxy-secure-route-proof.XXXXXX)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
cp -c "${WANG_BIN:-$wangroot/target/debug/wang}" "$scratch/wang"
shasum -a 256 "$scratch/wang"
if [[ -n "${WANG_COMPILER_SHA256:-}" && "$(shasum -a 256 "$scratch/wang"|awk '{print $1}')" != "$WANG_COMPILER_SHA256" ]];then echo "gate=driver result=DEFERRED reason=compiler_changed_before_freeze" >&2;exit 3;fi
CC_x86_64_unknown_linux_musl="$tlsdir/cc-musl" AR_x86_64_unknown_linux_musl="$tlsdir/ar-musl" CARGO_TARGET_DIR="$scratch/target" \
 cargo build --manifest-path "$tlsdir/Cargo.toml" --locked --offline --release --target x86_64-unknown-linux-musl -j1
export WANG_TLS_STATIC_ARCHIVE="$scratch/target/x86_64-unknown-linux-musl/release/libwang_tls_static_proof.a"
export WANG_TLS_UNWIND_ARCHIVE="$(rustc --print target-libdir --target x86_64-unknown-linux-musl)/self-contained/libunwind.a"
mkdir "$scratch/run"
CWANG=1 "$scratch/wang" build-bin src/MainTlsEvent.wang --no-plugins --target linux -o "$scratch/run/gateway"
if [[ "$mode" != --http1-regression-only ]];then
 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/run/tls-route-gate" bench/TlsRouteGate.go
 shasum -a 256 "$scratch/run/tls-route-gate"
fi
shasum -a 256 "$scratch/run/gateway/proxysss-wang" "$WANG_TLS_STATIC_ARCHIVE"
# Build affected previous exact TLS/WSS fixtures from the SAME archive only
# for grouped regression; disposable keys generated inside guest, no mounts.
if [[ "$mode" == --regression || "$mode" == --http1-regression-only ]];then
 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/run/http1-tls" bench/TlsGate.go
 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/run/certgen" bench/H2LazyGate.go
 shasum -a 256 "$scratch/run/http1-tls" "$scratch/run/certgen"
fi
if [[ "$mode" == --regression ]];then
 CWANG=1 "$scratch/wang" build-bin src/MainWss.wang --no-plugins --target linux -o "$scratch/run/wss"
 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/run/ws-tls" bench/WssGate.go
 shasum -a 256 "$scratch/run/wss/proxysss-wang" "$scratch/run/ws-tls"
fi
# Only explicit binaries enter the no-network container. No credential files,
# live project or runtime build cache mounted. Recheck idle after compilation.
if [[ -n "$(docker --context kiri ps -q)" ]];then echo "gate=driver result=DEFERRED reason=kiri_busy";exit 3;fi
if [[ "$mode" == --http1-regression-only ]];then
 docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 128 \
 --mount type=bind,src="$scratch/run",dst=/bench,readonly ubuntu:24.04 timeout -k 3s 48s bash -euc '
    umask 077
    /bench/certgen --certgen /tmp/route-certs
    cd /tmp/route-certs
    cp untrusted.der wrong.der
    printf "invalid dummy key" > unsafe-key.der; chmod 644 unsafe-key.der
    timeout -k 2s 40s /bench/http1-tls /bench/gateway/proxysss-wang --dual
    echo "gate=existing-dual-http1 result=PASS"'
elif [[ "$mode" == --regression ]];then
 docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 128 \
  --mount type=bind,src="$scratch/run",dst=/bench,readonly ubuntu:24.04 timeout -k 3s 92s bash -c '
  set -uo pipefail; umask 077;failures=0;unsupported=0
  run(){ local name="$1" max="$2";shift 2;if timeout -k 2s "$max" "$@";then echo "gate=$name result=PASS";else rc=$?;echo "gate=$name result=FAIL status=$rc";failures=$((failures+1));fi; }
  run tls-route 20s /bench/tls-route-gate /bench/gateway/proxysss-wang
  if /bench/certgen --certgen /tmp/route-certs && cd /tmp/route-certs && cp untrusted.der wrong.der;then
    printf "invalid dummy key" > unsafe-key.der; chmod 644 unsafe-key.der
    run existing-dual-http1 40s /bench/http1-tls /bench/gateway/proxysss-wang --dual
    run existing-wss-dual 22s /bench/ws-tls /bench/wss/proxysss-wang --dual
  else echo "gate=existing-dual-http1 result=UNSUPPORTED reason=fixture_certgen";echo "gate=existing-wss-dual result=UNSUPPORTED reason=fixture_certgen";unsupported=1;fi
  if ((failures>0));then exit 1;fi;if ((unsupported>0));then exit 3;fi'
else
 docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 128 \
 --mount type=bind,src="$scratch/run",dst=/bench,readonly --workdir /bench ubuntu:24.04 \
 timeout -k 3s 30s /bench/tls-route-gate /bench/gateway/proxysss-wang
fi
