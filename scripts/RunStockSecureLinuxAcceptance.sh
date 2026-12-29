#!/usr/bin/env bash
# Official native secure stock0 functional verification. No operator archives,
# Cargo/Go/C/SDK/tool installation or implicit fallback in this default runner.
# Existing independent Go peers are prebuilt separately; H3 peer is Wang stock0.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
mode="${1:?usage: RunStockSecureLinuxAcceptance.sh h1|h2|h3|all [--build-only]}"
case "$mode" in h1|h2|h3|all) ;; *) exit 2;; esac
build_only="${2:-}";[[ -z "$build_only" || "$build_only" == --build-only ]]
: "${WANG_BIN:?exact absolute stock Wang compiler}";: "${WANG_COMPILER_SHA256:?exact compiler digest}";: "${PROXY_COMMIT:?exact public proxy source commit}"
[[ "$WANG_BIN" == /* && -x "$WANG_BIN" && "$WANG_COMPILER_SHA256" =~ ^[0-9a-f]{64}$ ]]
[[ "$PROXY_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git rev-parse "$PROXY_COMMIT^{commit}")" == "$PROXY_COMMIT" ]]
[[ "$(shasum -a256 "$WANG_BIN"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
if [[ -z "$build_only" ]];then
 : "${KIRI_FUNCTIONAL_APPROVED:?set 1 only after coordinating current Kiri functional headroom}"
 [[ "$KIRI_FUNCTIONAL_APPROVED" == 1 ]]
 : "${STOCK_PEERS_DIR:?exact prebuilt peer directory; optional PrepareStockSecurePeers.sh is maintainers only}"
 [[ "$STOCK_PEERS_DIR" == /* && -d "$STOCK_PEERS_DIR" && ! -L "$STOCK_PEERS_DIR" ]]
 : "${STOCK_PEERS_MANIFEST_SHA256:?exact independently retained peer checksum manifest digest}"
 [[ -f "$STOCK_PEERS_DIR/SHA256SUMS" && ! -L "$STOCK_PEERS_DIR/SHA256SUMS" && "$STOCK_PEERS_MANIFEST_SHA256" =~ ^[0-9a-f]{64}$ && "$(shasum -a256 "$STOCK_PEERS_DIR/SHA256SUMS"|awk '{print $1}')" == "$STOCK_PEERS_MANIFEST_SHA256" ]]
 [[ "$(cat "$STOCK_PEERS_DIR/PROXY_COMMIT")" == "$PROXY_COMMIT" ]]
 # Fixed names only, no arbitrary path supplied by a checksum file.
 for n in gate h2gate certgen; do
  [[ -f "$STOCK_PEERS_DIR/$n" && ! -L "$STOCK_PEERS_DIR/$n" ]]
  want=$(awk -v n="$n" '$2==n{print $1}' "$STOCK_PEERS_DIR/SHA256SUMS");[[ "$want" =~ ^[0-9a-f]{64}$ && "$(shasum -a256 "$STOCK_PEERS_DIR/$n"|awk '{print $1}')" == "$want" ]]
 done
 image="${KIRI_STOCK_IMAGE:-sha256:6226d003cc97b3276d3822186efd8a17356b0c186e7210dd1fd8fc71d2ec1969}"
 [[ "$(docker --context kiri image inspect "$image" --format '{{.Os}}/{{.Architecture}}')" == linux/amd64 ]]
 image_id="$(docker --context kiri image inspect "$image" --format '{{.Id}}')"
 [[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]]
fi
scratch=$(mktemp -d /tmp/proxy-stock-secure.XXXXXX)
cleanup(){ rc=$?;trap - EXIT; if [[ -s "$scratch/cid" ]];then docker --context kiri rm -f "$(cat "$scratch/cid")" >/dev/null 2>&1||true;fi;rm -rf "$scratch";exit "$rc"; }
trap cleanup EXIT;trap 'exit 130' HUP INT TERM
mkdir "$scratch/source" "$scratch/run" "$scratch/home" "$scratch/wang-home" "$scratch/tmp"
git archive "$PROXY_COMMIT" src wang.toml bench/H3LifecycleProbe.wang bench/H3LifecycleGate.sh | tar -x -C "$scratch/source"
cp "$WANG_BIN" "$scratch/wang"
[[ "$(shasum -a256 "$scratch/wang"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
echo "proxy=$PROXY_COMMIT compiler=$WANG_COMPILER_SHA256 mode=$mode cwang=0"
stock_build(){ local entry="$1" name="$2"; (cd "$scratch/source"; env -i CWANG=0 PATH=/nonexistent HOME="$scratch/home" WANG_HOME="$scratch/wang-home" TMPDIR="$scratch/tmp" "$scratch/wang" build-bin "$entry" --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/build-$name");cp "$scratch/build-$name/proxysss-wang" "$scratch/run/$name";shasum -a256 "$scratch/run/$name"; }
if [[ "$mode" == h1 || "$mode" == all ]];then stock_build src/MainTls.wang gateway;fi
if [[ "$mode" == h2 || "$mode" == all ]];then stock_build src/MainH2Tls.wang h2;fi
if [[ "$mode" == h3 || "$mode" == all ]];then stock_build src/MainH3.wang h3;stock_build bench/H3LifecycleProbe.wang h3peer;fi
[[ "$(shasum -a256 "$scratch/wang"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
if [[ "$build_only" == --build-only ]];then echo 'stock0 native build only PASS; runtime not run';exit 0;fi
for n in gate h2gate certgen;do cp "$STOCK_PEERS_DIR/$n" "$scratch/run/$n";[[ "$(shasum -a256 "$scratch/run/$n"|awk '{print $1}')" == "$(awk -v n="$n" '$2==n{print $1}' "$STOCK_PEERS_DIR/SHA256SUMS")" ]];done
cp "$scratch/source/bench/H3LifecycleGate.sh" "$scratch/run/h3gate.sh"
[[ -z "$(docker --context kiri ps -q)" ]] || { echo 'Kiri busy; defer functional gate';exit 3; };sleep 2
[[ -z "$(docker --context kiri ps -q)" ]] || { echo 'Kiri busy; defer functional gate';exit 3; }
docker --context kiri run --rm --pull=never --cidfile "$scratch/cid" --platform linux/amd64 --network none --cpus 1 --memory 384m --pids-limit 80 --tmpfs /tmp:rw,nosuid,nodev,size=32m --mount type=bind,src="$scratch/run",dst=/suite,readonly --env MODE="$mode" --entrypoint /usr/bin/timeout "$image_id" -k 3s 100s /bin/bash -lc '
set -e;umask 077
if [[ "$MODE" == h1 || "$MODE" == all ]];then timeout -k 2s 20s /suite/gate;fi
if [[ "$MODE" == h2 || "$MODE" == all ]];then /suite/certgen --certgen /cert;timeout -k 2s 40s /usr/bin/env -i HOME=/tmp PATH=/nonexistent CWANG=0 /suite/h2gate /suite/h2;fi
if [[ "$MODE" == h3 || "$MODE" == all ]];then /suite/certgen --certgen /tmp/h3-test-certs;H3_GATE_PART=drain CWANG=0 timeout -k 2s 35s /bin/bash /suite/h3gate.sh /suite/h3 /suite/h3peer /tmp/h3-test-certs;fi
'
echo 'stock0 secure runtime gate PASS (H3 same mature stack, no throughput claim)'
