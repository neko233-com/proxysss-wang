#!/usr/bin/env bash
# Published-source-only functional proof; never run performance or pending
# TLS/H2/H3 candidates. Explicit idle authorization from coordinating owner.
# Uses cached images only. Verify pinned binary/source hashes before execution.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
repo="$PWD"
group="${1:?usage: RunPublishedLinuxAcceptance.sh static|static-pressure|http1|udp|held|all}"
case "$group" in all|static|static-pressure|http1|udp|held) ;; *) exit 2;; esac
: "${KIRI_FUNCTIONAL_APPROVED:?set 1 only after owner confirms current functional headroom}"
[[ "$KIRI_FUNCTIONAL_APPROVED" == 1 ]]
: "${WANG_BIN:?set exact verified current Mac compiler path}"
: "${WANG_COMPILER_SHA256:?set exact verified compiler digest}"
[[ "$WANG_BIN" == /* && -x "$WANG_BIN" ]] || { echo "WANG_BIN must be an absolute executable path";exit 2; }
: "${PROXY_COMMIT:?set exact verified public source commit}"
[[ "$PROXY_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git rev-parse "$PROXY_COMMIT^{commit}")" == "$PROXY_COMMIT" ]]
actual=$(shasum -a 256 "$WANG_BIN"|awk '{print $1}');[[ "$actual" == "$WANG_COMPILER_SHA256" ]]
echo "proxy_source=$PROXY_COMMIT compiler_sha256=$actual group=$group cwang=0"
# Pinned known cached Python-capable image candidate. No install/pull fallback;
# report UNSUPPORTED inside container if interpreter absent. Caller may specify
# a different existing cached image (verified ID and architecture in receipt).
image="${KIRI_PYTHON_IMAGE:-ghcr.io/github-linguist/grammar-compiler:latest}"
if [[ "$group" == held ]];then image="${KIRI_PYTHON_IMAGE:-ubuntu:24.04}";fi
if ! docker --context kiri image inspect "$image" --format 'cached_image={{.Id}} arch={{.Os}}/{{.Architecture}}'; then echo 'gate=driver result=UNSUPPORTED reason=cached_image_missing';exit 3;fi
[[ "$(docker --context kiri image inspect "$image" --format '{{.Os}}/{{.Architecture}}')" == linux/amd64 ]] || { echo 'gate=driver result=UNSUPPORTED reason=cached_image_arch';exit 3; }
image_id="$(docker --context kiri image inspect "$image" --format '{{.Id}}')"
[[ "$image_id" =~ ^sha256:[0-9a-f]{64}$ ]]
# Verify the cached interpreter before compiling any fixtures. This tiny
# disposable read-only check does not install/pull or inspect user jobs.
if [[ -n "$(docker --context kiri ps -q)" ]];then echo 'gate=driver result=DEFERRED reason=kiri_busy';exit 3;fi
if ! docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --cpus 1 --memory 64m --pids-limit 16 --read-only --entrypoint /bin/sh "$image_id" -c '
    command -v /bin/bash >/dev/null && command -v timeout >/dev/null || exit 3
    if [ "$1" != held ];then command -v python3 >/dev/null || exit 3;fi
    echo cached-fixture-runtime=available
' _ "$group";then echo 'gate=driver result=UNSUPPORTED reason=cached_fixture_runtime_missing';exit 3;fi
scratch=$(mktemp -d /tmp/proxy-published-linux.XXXXXX)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
mkdir "$scratch/source" "$scratch/bin"
# No worktree and no mutable draft source. Test-only native config mode and
# driver are explicit local fixture overlays; print exact hashes.
git archive "$PROXY_COMMIT" src scripts wang.toml | tar -x -C "$scratch/source"
cp scripts/ConfigCheckSmoke.py "$scratch/source/scripts/ConfigCheckSmoke.py"
cp scripts/PublishedLinuxGate.sh "$scratch/driver.sh"
if [[ "$group" == static-pressure ]];then
  cp scripts/StaticStreamSmoke.py scripts/StaticLifecycleSmoke.py "$scratch/source/scripts/"
  shasum -a 256 "$scratch/source/scripts/StaticStreamSmoke.py" "$scratch/source/scripts/StaticLifecycleSmoke.py"
fi
shasum -a 256 "$scratch/driver.sh" "$scratch/source/scripts/ConfigCheckSmoke.py"
# Optional exact reuse of already-cross-linked public binaries. Require all
# provenance fields if requested; refuse stale source vs explicit module set.
reuse(){
 local name="$1" entry="$2" artifact="$3" digest="$4" ref="$5" compiler="$6";shift 6
 if [[ -n "$artifact" ]]; then
   [[ -n "$digest" && "$ref" =~ ^[0-9a-f]{40}$ && "$compiler" =~ ^[0-9a-f]{64}$ ]]
   if [[ "$compiler" != "$actual" ]];then
     [[ "${REUSE_VERIFIED_HISTORICAL:-0}" == 1 ]] || { echo "artifact=$name historical compiler reuse not authorized";exit 2; }
     echo "artifact=$name historical_compiler=true verified_stage_only=true current_compiler=$actual artifact_compiler=$compiler"
   fi
   [[ "$(shasum -a 256 "$artifact"|awk '{print $1}')" == "$digest" ]]
   git cat-file -e "$ref^{commit}";git diff --quiet "$ref" "$PROXY_COMMIT" -- wang.toml "$entry" "$@"
   cp "$artifact" "$scratch/bin/$name";chmod u+x "$scratch/bin/$name";echo "artifact=$name reuse_source=$ref compiler=$compiler"
 else
   [[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$actual" ]]
   (cd "$scratch/source"; CWANG=0 "$WANG_BIN" build-bin "$entry" --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/$name-build")
   [[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$actual" ]]
   cp "$scratch/$name-build/proxysss-wang" "$scratch/bin/$name";rm -rf "$scratch/$name-build"
 fi
 shasum -a 256 "$scratch/bin/$name";file "$scratch/bin/$name"
}
if [[ "$group" == all || "$group" == static || "$group" == static-pressure || "$group" == http1 ]];then
 reuse static src/MainStatic.wang "${STATIC_ELF:-}" "${STATIC_ELF_SHA:-}" "${STATIC_SOURCE:-}" "${STATIC_COMPILER_SHA:-}" src/Frames.wang src/Trailers.wang src/StaticRange.wang src/ContentEncoding.wang src/StaticValidators.wang src/StaticReload.wang src/ConfigReport.wang src/StaticStream.wang src/StaticManifest.wang src/AssetMerklePolicy.wang
fi
if [[ "$group" == all || "$group" == static ]];then
 reuse merkle-tool src/MainAssetMerkle.wang "" "" "" "" src/AssetMerkleTool.wang src/AssetMerklePolicy.wang src/StaticManifest.wang src/StaticStream.wang
fi
if [[ "$group" == all || "$group" == http1 ]];then
 reuse plain src/Main.wang "" "" "" "" src
fi
if [[ "$group" == all || "$group" == udp ]];then
 reuse udp src/MainUdp.wang "${UDP_ELF:-}" "${UDP_ELF_SHA:-}" "${UDP_SOURCE:-}" "${UDP_COMPILER_SHA:-}" src/UdpAssociations.wang src/Tunnel.wang src/ConfigReport.wang
fi
if [[ "$group" == all || "$group" == held ]];then
 : "${WANG_SOURCE:?set exact local Wang source checkout path}"
 : "${WANG_CORE_COMMIT:?set verified commit containing held fixture}"
 [[ "$WANG_CORE_COMMIT" =~ ^[0-9a-f]{40}$ && "$(git -C "$WANG_SOURCE" rev-parse "$WANG_CORE_COMMIT^{commit}")" == "$WANG_CORE_COMMIT" ]]
 git -C "$WANG_SOURCE" show "$WANG_CORE_COMMIT:tests/fixtures/HeldByteReaderProbe.wang" > "$scratch/HeldByteReaderProbe.wang"
 echo "held_fixture_source=$WANG_CORE_COMMIT";shasum -a 256 "$scratch/HeldByteReaderProbe.wang"
 [[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$actual" ]]
 (cd "$scratch"; CWANG=0 "$WANG_BIN" build-bin HeldByteReaderProbe.wang --backend native --no-plugins --target x86_64-unknown-linux-musl -o "$scratch/held-build")
 [[ "$(shasum -a 256 "$WANG_BIN"|awk '{print $1}')" == "$actual" ]]
 cp "$scratch/held-build/HeldByteReaderProbe" "$scratch/bin/held";rm -rf "$scratch/held-build"
 shasum -a 256 "$scratch/bin/held";file "$scratch/bin/held"
fi
# No credentials/key material, no live checkout or compiler cache mounted.
# Only the public source snapshot + fixture overlays + exact static binaries.
# TMPFS cap bounds tests even if a sparse preflight does not qualify.
whole=90;if [[ "$group" == all ]];then whole=150;fi
if [[ "$group" == held ]];then whole=12;elif [[ "$group" == static-pressure ]];then whole=50;fi
if [[ -n "$(docker --context kiri ps -q)" ]];then echo 'gate=driver result=DEFERRED reason=kiri_busy_after_build';exit 3;fi
set +e
docker --context kiri run --rm --pull=never --platform linux/amd64 --network none --memory 256m --cpus 1 --pids-limit 128 --read-only --tmpfs /tmp:rw,nosuid,nodev,size=64m --mount type=bind,src="$scratch",dst=/suite,readonly --entrypoint /bin/bash "$image_id" -c 'if ! command -v timeout >/dev/null;then echo "gate=driver result=UNSUPPORTED reason=timeout_missing";exit 3;fi;exec timeout -k 3s "$1" /bin/bash /suite/driver.sh "$2"' _ "${whole}s" "$group"
rc=$?
set -e
if [[ "$rc" != 0 ]];then echo "group=$group status=$rc (1 failed,3 unsupported,124 timeout,other infrastructure failure)";fi
exit "$rc"
