#!/usr/bin/env bash
# Official physical Apple arm64 native secure stock0 verification. No user
# archive, Cargo/Go/C/SDK/network acquisition or hosted fallback.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
[[ "$(uname -s)/$(uname -m)" == Darwin/arm64 ]]
mode="${1:?usage: RunStockSecureAppleAcceptance.sh h1|h2|h3|all [--build-only]}"
case "$mode" in h1|h2|h3|all) ;; *) exit 2;; esac
build_only="${2:-}";[[ -z "$build_only" || "$build_only" == --build-only ]]
: "${WANG_BIN:?exact absolute stock Wang compiler}";: "${WANG_COMPILER_SHA256:?exact compiler digest}";: "${PROXY_COMMIT:?exact public proxy source commit}"
[[ "$WANG_BIN" == /* && -x "$WANG_BIN" && "$WANG_COMPILER_SHA256" =~ ^[0-9a-f]{64}$ ]]
[[ "$PROXY_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git rev-parse "$PROXY_COMMIT^{commit}")" == "$PROXY_COMMIT" ]]
[[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
if [[ -z "$build_only" ]];then
 : "${STOCK_PEERS_DIR:?exact prebuilt Apple peer directory; optional PrepareStockSecureApplePeers.sh is maintainers only}"
 : "${STOCK_PEERS_MANIFEST_SHA256:?exact independent prebuilt peer manifest hash}"
 [[ "$STOCK_PEERS_DIR" == /* && -d "$STOCK_PEERS_DIR" && ! -L "$STOCK_PEERS_DIR" ]]
 [[ -f "$STOCK_PEERS_DIR/SHA256SUMS" && ! -L "$STOCK_PEERS_DIR/SHA256SUMS" && "$STOCK_PEERS_MANIFEST_SHA256" =~ ^[0-9a-f]{64}$ && "$(shasum -a 256 "$STOCK_PEERS_DIR/SHA256SUMS"|awk '{print $1}')" == "$STOCK_PEERS_MANIFEST_SHA256" ]]
 [[ -f "$STOCK_PEERS_DIR/PROXY_COMMIT" && ! -L "$STOCK_PEERS_DIR/PROXY_COMMIT" && "$(cat "$STOCK_PEERS_DIR/PROXY_COMMIT")" == "$PROXY_COMMIT" ]]
 [[ -f "$STOCK_PEERS_DIR/TARGET" && ! -L "$STOCK_PEERS_DIR/TARGET" && "$(cat "$STOCK_PEERS_DIR/TARGET")" == darwin/arm64 ]]
 for n in gate h2gate certgen;do
  [[ -f "$STOCK_PEERS_DIR/$n" && ! -L "$STOCK_PEERS_DIR/$n" ]]
  want=$(awk -v n="$n" '$2==n{print $1}' "$STOCK_PEERS_DIR/SHA256SUMS");[[ "$want" =~ ^[0-9a-f]{64}$ && "$(shasum -a 256 "$STOCK_PEERS_DIR/$n"|awk '{print $1}')" == "$want" ]]
 done
fi
scratch=$(mktemp -d /tmp/proxy-stock-secure-apple.XXXXXX);scratch=$(cd "$scratch" && pwd -P)
cleanup(){ rc=$?;trap - EXIT;rm -rf "$scratch";exit "$rc"; };trap cleanup EXIT;trap 'exit 130' HUP INT TERM
mkdir "$scratch/source" "$scratch/run" "$scratch/home" "$scratch/wang-home" "$scratch/tmp" "$scratch/peer"
git archive "$PROXY_COMMIT" src wang.toml bench/H3LifecycleProbe.wang bench/H3LifecycleGate.sh | tar -x -C "$scratch/source"
cp -c "$WANG_BIN" "$scratch/wang"
[[ "$(shasum -a 256 "$scratch/wang"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
echo "proxy=$PROXY_COMMIT compiler=$WANG_COMPILER_SHA256 mode=$mode target=aarch64-apple-darwin cwang=0"
stock_build(){ local entry="$1" name="$2"; (cd "$scratch/source";env -i CWANG=0 PATH=/nonexistent HOME="$scratch/home" WANG_HOME="$scratch/wang-home" TMPDIR="$scratch/tmp" "$scratch/wang" build-bin "$entry" --backend native --no-plugins --target aarch64-apple-darwin -o "$scratch/build-$name");cp "$scratch/build-$name/proxysss-wang" "$scratch/run/$name"; /usr/bin/codesign --verify --strict "$scratch/run/$name"; printf '%s ' "$name";shasum -a 256 "$scratch/run/$name"; }
if [[ "$mode" == h1 || "$mode" == all ]];then stock_build src/MainTls.wang gateway;fi
if [[ "$mode" == h2 || "$mode" == all ]];then stock_build src/MainH2Tls.wang h2;fi
if [[ "$mode" == h3 || "$mode" == all ]];then stock_build src/MainH3.wang h3;stock_build bench/H3LifecycleProbe.wang h3peer;fi
[[ "$(shasum -a 256 "$scratch/wang"|awk '{print $1}')" == "$WANG_COMPILER_SHA256" ]]
if [[ "$build_only" == --build-only ]];then echo 'stock0 Apple native build only PASS; runtime not run';exit 0;fi
for n in gate h2gate certgen;do cp "$STOCK_PEERS_DIR/$n" "$scratch/peer/$n";chmod 700 "$scratch/peer/$n";[[ "$(shasum -a 256 "$scratch/peer/$n"|awk '{print $1}')" == "$(awk -v n="$n" '$2==n{print $1}' "$STOCK_PEERS_DIR/SHA256SUMS")" ]];done
# Bounded test process group. Perl is an OS-supplied harness utility, not a
# Wang user build/runtime requirement. No kill by process name or system scan.
run_bounded(){ /usr/bin/perl -MPOSIX=setsid -e '
  use strict;use warnings;my $timeout=shift@ARGV;my $pid=fork();die "fork: $!" unless defined $pid;
  if(!$pid){setsid()>=0 or die "setsid: $!";exec @ARGV;die "exec: $!";}
  my $expired=0;my $stop=sub{$expired=1;kill "TERM",-$pid;};local $SIG{ALRM}=$stop;local $SIG{INT}=$stop;local $SIG{TERM}=$stop;local $SIG{HUP}=$stop;alarm($timeout);
  while(waitpid($pid,0)<0&&!$expired){next if $!{EINTR};die "waitpid: $!";}alarm(0);my $status=$?;
  if($expired){sleep 2;kill "KILL",-$pid;waitpid($pid,0);exit 124;}exit(($status&127)?128+($status&127):($status>>8));
 ' "$@"; }
if [[ "$mode" == h1 || "$mode" == all ]];then
 mkdir "$scratch/run/h1-fixture";run_bounded 20 "$scratch/peer/gate" "$scratch/run/gateway" "$scratch/run/h1-fixture"
fi
if [[ "$mode" == h2 || "$mode" == all ]];then
 mkdir "$scratch/run/h2-fixture";"$scratch/peer/certgen" --certgen "$scratch/run/h2-fixture/cert";(cd "$scratch/run/h2-fixture";run_bounded 40 /usr/bin/env -i HOME="$scratch/home" PATH=/nonexistent CWANG=0 "$scratch/peer/h2gate" "$scratch/run/h2")
fi
if [[ "$mode" == h3 || "$mode" == all ]];then
 mkdir "$scratch/run/h3-fixture";"$scratch/peer/certgen" --certgen "$scratch/run/h3-fixture/cert"
 src="$scratch/source/bench/H3LifecycleGate.sh";dst="$scratch/run/h3gate.sh"
 # Only fixture workspace/old macOS Bash3 empty-array cleanup adapt; Wang
 # binaries and test assertions remain byte exact. Relative paths stay in the
 # explicitly admitted working directory, no filesystem policy relaxation.
 [[ "$(grep -Fc 'scratch=$(mktemp -d /tmp/h3-lifecycle.XXXXXX)' "$src")" == 1 ]]
 [[ "$(grep -Fc 'for pid in "${pids[@]}";do kill "$pid"' "$src")" == 1 ]]
 /usr/bin/sed -e 's|scratch=$(mktemp -d /tmp/h3-lifecycle.XXXXXX)|scratch=$(mktemp -d ./h3-lifecycle.XXXXXX)|' -e 's|for pid in "${pids\[@\]}";do kill "$pid"|for pid in "${pids[@]:-}";do [[ -n "$pid" ]]\|\|continue;kill "$pid"|' "$src" > "$dst"
 grep -Fq 'scratch=$(mktemp -d ./h3-lifecycle.XXXXXX)' "$dst";grep -Fq 'for pid in "${pids[@]:-}";do [[ -n "$pid" ]]||continue;kill "$pid"' "$dst"
 (cd "$scratch/run/h3-fixture";run_bounded 35 /usr/bin/env -i HOME="$scratch/home" PATH=/usr/bin:/bin CWANG=0 H3_GATE_PART=drain /bin/bash "$dst" "$scratch/run/h3" "$scratch/run/h3peer" cert)
fi
echo 'stock0 Apple secure runtime gate PASS (H3 same mature stack, no throughput claim)'
