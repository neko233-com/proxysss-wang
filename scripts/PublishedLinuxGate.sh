#!/usr/bin/env bash
# Container-only exact fixture driver. No downloads, host access, credentials,
# performance load or large physical data. Prints per-gate machine-readable result.
set -uo pipefail
export PYTHONDONTWRITEBYTECODE=1
suite="${SUITE_ROOT:-/suite}"
group="${1:?group required}"
case "$group" in all|static|static-pressure|http1|udp|held) ;; *) exit 2;; esac
failed=0;unsupported=0;passed=0
if ! command -v timeout >/dev/null 2>&1;then echo 'gate=driver result=UNSUPPORTED reason=timeout_missing';exit 3;fi
run_gate(){
    local name="$1" seconds="$2";shift 2
    printf 'gate=%s result=START\n' "$name"
    timeout -k 2s "${seconds}s" "$@";local rc=$?
    if [[ "$rc" == 0 ]];then echo "gate=$name result=PASS";passed=$((passed+1));else echo "gate=$name result=FAIL status=$rc";failed=$((failed+1));fi
}
python_available=false;if command -v python3 >/dev/null 2>&1;then python_available=true;fi
run_python(){
    local name="$1" seconds="$2" script="$3";shift 3
    if ! $python_available;then echo "gate=$name result=UNSUPPORTED reason=cached_python_missing";unsupported=$((unsupported+1));return;fi
    run_gate "$name" "$seconds" python3 "$suite/source/scripts/$script" "$@"
}
plain="$suite/bin/plain";static="$suite/bin/static";udp="$suite/bin/udp";held="$suite/bin/held"
if [[ "$group" == all || "$group" == held ]];then
    root=$(mktemp -d /tmp/wang-held-linux.XXXXXX)
    trap 'rm -rf "$root"' EXIT
    mkdir "$root/child";printf inside > "$root/child/inside.bin";ln -s missing-target "$root/link.bin"
    run_gate held-reader 8 /bin/bash -c 'cd "$1";exec "$2" "$1"' _ "$root" "$held"
    rm -rf "$root";trap - EXIT
fi
if [[ "$group" == all || "$group" == static ]];then
    run_python static-merkle-tool 18 AssetMerkleToolSmoke.py "$suite/bin/merkle-tool" "$static"
    run_python static-merkle-publish 18 AssetMerklePublishSmoke.py "$suite/bin/merkle-tool" "$static"
    run_python static-integrity 18 StaticIntegritySmoke.py "$static"
    run_python static-manifest-reload 22 StaticManifestReloadSmoke.py "$static"
    run_python static-manifest 12 StaticManifestSmoke.py "$static"
    run_python static-held-stream 16 StaticStreamSmoke.py "$static"
    run_python static-range-gzip-snapshot 15 StaticRangeSmoke.py "$static"
    run_python static-snapshot-reload 15 StaticReloadSmoke.py "$static"
    run_python static-observer-drain 16 StaticLifecycleSmoke.py "$static"
fi
if [[ "$group" == static-pressure ]];then
    run_python static-held-stream 25 StaticStreamSmoke.py "$static"
    run_python static-observer-drain 25 StaticLifecycleSmoke.py "$static"
fi
if [[ "$group" == all || "$group" == http1 ]];then
    run_python http1-uri 10 UriRoutingSmoke.py "$plain"
    run_python http1-connection-nomination 15 ConnectionNominationSmoke.py "$plain"
    run_python http1-reload 15 GatewayReloadSmoke.py "$plain"
    run_python http1-health-reload 17 GatewayHealthReloadSmoke.py "$plain"
    run_python http1-outcomes 18 GatewayOutcomeSmoke.py "$plain"
    run_python native-config 12 ConfigCheckSmoke.py --native-only "$plain" "$static"
    echo 'gate=secure-vm-config result=NOT_RUN reason=separate_secure_gate_required'
fi
if [[ "$group" == all || "$group" == udp ]];then
    run_python udp-config 10 UdpConfigSmoke.py "$udp"
    run_python udp-datagram 12 UdpSmoke.py "$udp"
fi
printf 'summary passed=%d failed=%d unsupported=%d group=%s\n' "$passed" "$failed" "$unsupported" "$group"
if ((failed>0));then exit 1;fi
if ((unsupported>0));then exit 3;fi
