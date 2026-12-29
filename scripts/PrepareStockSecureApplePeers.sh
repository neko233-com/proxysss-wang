#!/usr/bin/env bash
# Optional maintainer-only native Go test-peer preparation. User Wang builds
# do not use Go, Python, C/SDK or a provider archive. No network acquisition.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
[[ "$(uname -s)/$(uname -m)" == Darwin/arm64 ]]
: "${PROXY_COMMIT:?exact public proxy source commit}"
: "${STOCK_PEERS_OUT:?new absolute output directory}"
[[ "$PROXY_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git rev-parse "$PROXY_COMMIT^{commit}")" == "$PROXY_COMMIT" ]]
[[ "$STOCK_PEERS_OUT" == /* && ! -e "$STOCK_PEERS_OUT" && -d "$(dirname "$STOCK_PEERS_OUT")" ]]
command -v go >/dev/null;command -v python3 >/dev/null
scratch=$(mktemp -d /tmp/proxy-stock-apple-peers.XXXXXX)
cleanup(){ rm -rf "$scratch"; };trap cleanup EXIT
mkdir "$scratch/peer"
for source in StockTlsGate H2TlsGate H2LazyGate;do git show "$PROXY_COMMIT:bench/$source.go" > "$scratch/$source.go";done
# Preserve the exact protocol test; only guest-specific absolute paths are
# adapted to explicitly owned Mac scratch. Changes must match exact anchors.
python3 - "$scratch" <<'PY'
from pathlib import Path
import sys
p=Path(sys.argv[1]);s=(p/'StockTlsGate.go').read_text()
for a,b in {'must(os.Chdir("/tmp"))':'req(len(os.Args)==3,"gateway + scratch dir");must(os.Chdir(os.Args[2]))','exec.Command("/suite/gateway",':'exec.Command(os.Args[1],','"HOME=/tmp"':'"HOME="+os.Args[2]'}.items():
    assert s.count(a)==1,a;s=s.replace(a,b)
(p/'MacStockTlsGate.go').write_text(s)
s=(p/'H2TlsGate.go').read_text();assert s.count('"/cert/')==15;s=s.replace('"/cert/','"cert/');(p/'MacH2TlsGate.go').write_text(s)
(p/'MacCertgen.go').write_bytes((p/'H2LazyGate.go').read_bytes())
PY
for entry in 'MacStockTlsGate:gate' 'MacH2TlsGate:h2gate' 'MacCertgen:certgen';do
 source=${entry%:*};output=${entry#*:}
 GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -p 1 -trimpath -o "$scratch/peer/$output" "$scratch/$source.go"
 shasum -a 256 "$scratch/$source.go"
done
(cd "$scratch/peer";shasum -a 256 gate h2gate certgen > SHA256SUMS;printf '%s\n' "$PROXY_COMMIT" > PROXY_COMMIT;printf 'darwin/arm64\n' > TARGET)
mkdir "$STOCK_PEERS_OUT";cp "$scratch/peer/"* "$STOCK_PEERS_OUT/"
cat "$STOCK_PEERS_OUT/SHA256SUMS"
echo "STOCK_PEERS_MANIFEST_SHA256=$(shasum -a 256 "$STOCK_PEERS_OUT/SHA256SUMS"|awk '{print $1}')"
