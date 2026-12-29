#!/usr/bin/env bash
# Mac + Kiri cached Linux x64 gate; no external network, no persistent keys.
set -euo pipefail
# Historical external-provider diagnostic only; not normal stock verification.
[[ "${WANG_EXTERNAL_PROVIDER_DIAGNOSTIC:-0}" == 1 ]] || { echo "Historical hosted diagnostic disabled. Use RunStockSecureLinuxAcceptance.sh; no fallback from stock0." >&2; exit 3; }
umask 077
cd "$(dirname "$0")/.."
wangroot="$(cd "${WANG_ROOT:-../wang}" && pwd)"
tlsdir="$wangroot/crates/wang-tls-runtime"
scratch=$(mktemp -d /tmp/proxy-tls-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
cp -c "$wangroot/target/debug/wang" "$scratch/wang"
shasum -a 256 "$scratch/wang"
CC_x86_64_unknown_linux_musl="$tlsdir/cc-musl" AR_x86_64_unknown_linux_musl="$tlsdir/ar-musl" \
 CARGO_TARGET_DIR="$scratch/target" cargo build --manifest-path "$tlsdir/Cargo.toml" --locked --offline --release --target x86_64-unknown-linux-musl -j2
export WANG_TLS_STATIC_ARCHIVE="$scratch/target/x86_64-unknown-linux-musl/release/libwang_tls_static_proof.a"
export WANG_TLS_UNWIND_ARCHIVE="$(rustc --print target-libdir --target x86_64-unknown-linux-musl)/self-contained/libunwind.a"
mkdir "$scratch/run"
entry=src/MainTls.wang
if [[ "${1:-}" == "--event" || "${1:-}" == "--dual" || "${1:-}" == "--listener" || "${1:-}" == "--drain" ]]; then entry=src/MainTlsEvent.wang; fi
if [[ "${1:-}" == "--wss" || "${1:-}" == "--wss-dual" ]]; then entry=src/MainWss.wang; fi
CWANG=1 "$scratch/wang" build-bin "$entry" --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/run/gateway"
file "$scratch/run/gateway/proxysss-wang"
shasum -a 256 "$scratch/run/gateway/proxysss-wang" "$WANG_TLS_STATIC_ARCHIVE"
gatefile=bench/TlsGate.go
if [[ "${1:-}" == "--wss" || "${1:-}" == "--wss-dual" ]]; then gatefile=bench/WssGate.go; fi
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local go build -o "$scratch/run/tls-gate" "$gatefile"
cd "$scratch/run"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -sha256 -subj '/CN=Ephemeral Proxy TLS Gate CA' \
 -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout ca.key -out ca.pem >/dev/null 2>&1
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj '/CN=localhost' -keyout server.key -out server.csr >/dev/null 2>&1
printf 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:localhost,IP:127.0.0.1\n' > server.ext
openssl x509 -req -in server.csr -CA ca.pem -CAkey ca.key -set_serial 1 -days 1 -sha256 -extfile server.ext -out server.pem >/dev/null 2>&1
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -sha256 -subj '/CN=Ephemeral Wrong CA' \
 -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout wrong.key -out wrong.pem >/dev/null 2>&1
if [[ "${1:-}" == "--dual" || "${1:-}" == "--listener" || "${1:-}" == "--drain" || "${1:-}" == "--wss" || "${1:-}" == "--wss-dual" ]]; then
 openssl x509 -in server.pem -outform DER -out server.der
 openssl pkcs8 -topk8 -nocrypt -in server.key -outform DER -out server-key.der
 chmod 600 server-key.der
 printf "invalid dummy key" > unsafe-key.der
 chmod 644 unsafe-key.der
fi
openssl x509 -in ca.pem -outform DER -out ca.der
openssl x509 -in wrong.pem -outform DER -out wrong.der
rm ca.key ca.pem wrong.key wrong.pem server.csr server.ext
mode="${1:-}"
set -- /bench/tls-gate /bench/gateway/proxysss-wang
if [[ "$mode" == "--wss-dual" ]]; then set -- "$@" "--dual"; fi
if [[ "$mode" == "--event" || "$mode" == "--dual" || "$mode" == "--listener" || "$mode" == "--drain" ]]; then set -- "$@" "$mode"; fi
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 384m --cpus 2 --pids-limit 128 \
 --mount type=bind,src="$scratch/run",dst=/bench,readonly --workdir /bench ubuntu:24.04 \
 timeout -k 5s 40s "$@"
shasum -a 256 "$scratch/wang"
du -sh "$scratch/target"
