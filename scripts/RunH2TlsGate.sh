#!/usr/bin/env bash
# Explicit trusted combined archive, disposable keys and bounded loopback.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
case "${1:---secure}" in --secure|--drain|--pressure) mode="${1:---secure}";; *) echo "usage: RunH2TlsGate.sh --secure|--drain|--pressure" >&2;exit 2;; esac
: "${WANG_BIN:?set exact compiler path}"
: "${WANG_H2_TLS_STATIC_ARCHIVE:?set trusted combined x64 musl archive}"
: "${WANG_H2_TLS_UNWIND_ARCHIVE:?set Rust target unwind archive}"
scratch=$(mktemp -d /tmp/proxy-h2tls-gate.XXXXXX)
trap 'rm -rf "$scratch"' EXIT
cp "$WANG_BIN" "$scratch/wang"
"$scratch/wang" check src/MainH2Tls.wang
"$scratch/wang" build-bin src/MainH2Tls.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/gateway"
if [[ "$mode" != --secure ]]; then
    : "${WANG_H2_STATIC_ARCHIVE:?set trusted standalone H2 x64 archive}"
    : "${WANG_H2_UNWIND_ARCHIVE:?set Rust standalone unwind archive}"
    "$scratch/wang" check src/MainH2.wang
    "$scratch/wang" build-bin src/MainH2.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/clear"
    if [[ "$mode" == --pressure ]]; then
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
mkdir -p "$scratch/cert"
cd "$scratch/cert"
cat > server.ext <<'CERT_EXT'
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=serverAuth
subjectAltName=DNS:localhost,IP:127.0.0.1
CERT_EXT
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -sha256 -subj '/CN=Ephemeral Proxy H2 TLS CA' -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout ca.key -out ca.pem >/dev/null 2>&1
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj '/CN=localhost' -keyout server.key -out server.csr >/dev/null 2>&1
openssl x509 -req -in server.csr -CA ca.pem -CAkey ca.key -set_serial 1 -days 1 -sha256 -extfile server.ext -out server.pem >/dev/null 2>&1
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -sha256 -subj '/CN=Untrusted Ephemeral CA' -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout untrusted.key -out untrusted.pem >/dev/null 2>&1
openssl verify -CAfile ca.pem -verify_hostname localhost server.pem
openssl x509 -in ca.pem -outform DER -out ca.der
openssl x509 -in untrusted.pem -outform DER -out untrusted.der
openssl x509 -in server.pem -outform DER -out server.der
openssl pkcs8 -topk8 -nocrypt -in server.key -outform DER -out server-key.der
if [[ "$mode" == --pressure ]]; then
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 384m --cpus 2 --pids-limit 96 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/header",dst=/header,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/secure,readonly --mount type=bind,src="$scratch/clear/proxysss-wang",dst=/clear,readonly --mount type=bind,src="$scratch/cert",dst=/cert,readonly ubuntu:24.04 timeout -k 3s 40s sh -c '/header /clear /secure && /gate /clear /secure'
elif [[ "$mode" == --drain ]]; then
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/secure,readonly --mount type=bind,src="$scratch/clear/proxysss-wang",dst=/clear,readonly --mount type=bind,src="$scratch/cert",dst=/cert,readonly ubuntu:24.04 timeout -k 3s 45s /gate /clear /secure
else
    docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 64 --mount type=bind,src="$scratch/gate",dst=/gate,readonly --mount type=bind,src="$scratch/gateway/proxysss-wang",dst=/proxy,readonly --mount type=bind,src="$scratch/cert",dst=/cert,readonly ubuntu:24.04 timeout -k 3s 45s /gate /proxy
fi
