#!/usr/bin/env bash
# Optional maintainer/test-peer preparation only. No native gateway toolchain or download.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
: "${PROXY_COMMIT:?exact public proxy source commit}"
: "${STOCK_PEERS_OUT:?new absolute output directory}"
[[ "$PROXY_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git rev-parse "$PROXY_COMMIT^{commit}")" == "$PROXY_COMMIT" ]]
[[ "$STOCK_PEERS_OUT" == /* && ! -e "$STOCK_PEERS_OUT" && -d "$(dirname "$STOCK_PEERS_OUT")" ]]
command -v go >/dev/null || { echo 'Missing optional maintainer Go peer compiler; use exact prebuilt peers instead.' >&2;exit 3; }
scratch=$(mktemp -d /tmp/proxy-stock-peers.XXXXXX)
cleanup(){ rm -rf "$scratch"; };trap cleanup EXIT
mkdir "$scratch/peer"
for entry in 'StockTlsGate.go:gate' 'H2TlsGate.go:h2gate' 'H2LazyGate.go:certgen';do
 source=${entry%:*};output=${entry#*:}
 git show "$PROXY_COMMIT:bench/$source" > "$scratch/$source"
 GOOS=linux GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -trimpath -o "$scratch/peer/$output" "$scratch/$source"
 shasum -a256 "$scratch/$source"
done
(cd "$scratch/peer";shasum -a256 gate h2gate certgen > SHA256SUMS;printf '%s\n' "$PROXY_COMMIT" > PROXY_COMMIT)
# New destination only; never replace user artifacts.
mkdir "$STOCK_PEERS_OUT";cp "$scratch/peer/"* "$STOCK_PEERS_OUT/"
cat "$STOCK_PEERS_OUT/SHA256SUMS"
echo "STOCK_PEERS_MANIFEST_SHA256=$(shasum -a256 "$STOCK_PEERS_OUT/SHA256SUMS"|awk '{print $1}')"
