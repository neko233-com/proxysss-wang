#!/usr/bin/env bash
# Actual fixed Wang H3 gateway with separate local mature Rust peer.
# Container supplies disposable in-container-generated DER fixtures.
set -euo pipefail
rust="${1:?Rust H3 peer}"
proxy="${2:?Wang H3 gateway}"
policy="${3:?Wang policy probe}"
cert="${4:?ephemeral certificate directory}"
scratch=$(mktemp -d /tmp/h3-gateway-gate.XXXXXX)
origin_pid="";proxy_pid=""
cleanup(){ for pid in "$proxy_pid" "$origin_pid";do if [[ -n "$pid" ]];then kill "$pid" 2>/dev/null||true;wait "$pid" 2>/dev/null||true;fi;done;rm -rf "$scratch"; }
trap cleanup EXIT
ready(){
    local pid="$1" log="$2" addr=""
    for i in $(seq 1 150);do
        addr=$(sed -n 's/^ready //p' "$log"|head -1)
        if [[ -n "$addr" ]];then break;fi
        if ! kill -0 "$pid" 2>/dev/null;then cat "$log" >&2;return 1;fi
        sleep 0.02
    done
    [[ "$addr" == 127.0.0.1:* ]]||return 1
    printf '%s' "$addr"
}
start_origin(){ "$@" >"$scratch/origin.log" 2>&1 & origin_pid=$!;origin_addr=$(ready "$origin_pid" "$scratch/origin.log"); }
start_proxy(){
    local ca="$1" name="$2"
    "$proxy" 127.0.0.1:0 "$origin_addr" "$cert/server.der" "$cert/server-key.der" "$ca" "$name" >"$scratch/proxy.log" 2>&1 & proxy_pid=$!
    proxy_addr=$(ready "$proxy_pid" "$scratch/proxy.log")
}
finish_origin(){ if ! wait "$origin_pid";then cat "$scratch/origin.log";cat "$scratch/proxy.log";return 1;fi;origin_pid="";cat "$scratch/origin.log"; }
stop_proxy(){ kill "$proxy_pid" 2>/dev/null||true;wait "$proxy_pid" 2>/dev/null||true;proxy_pid=""; }
start_origin "$rust" server "$cert/server.der" "$cert/server-key.der"
start_proxy "$cert/ca.der" localhost
if ! "$rust" client "$proxy_addr" "$cert/ca.der" localhost;then cat "$scratch/origin.log";cat "$scratch/proxy.log";exit 1;fi
finish_origin;grep -q 'four requests' "$scratch/origin.log";stop_proxy
echo "H3 gateway actual two-leg multiplex/256KiB/trailers/reset/same conn PASS"
# Lazy connect: expanded authority/method/spoof/path policy violations must produce 400 and zero upstream UDP datagrams.
start_origin "$policy" observe
start_proxy "$cert/ca.der" localhost
"$policy" client "$proxy_addr" "$cert/ca.der"
finish_origin;grep -q 'zero upstream UDP datagrams' "$scratch/origin.log";stop_proxy
# Late trailer: real prefix crossed both directions before forbidden trailer;
# valid digest and surviving stream on same mature H3 connection.
mkdir "$scratch/trailer-markers"
start_origin "$policy" trailers-origin "$cert/server.der" "$cert/server-key.der" "$scratch/trailer-markers"
start_proxy "$cert/ca.der" localhost
"$policy" trailers-client "$proxy_addr" "$cert/ca.der" "$scratch/trailer-markers"
finish_origin;grep -q 'no replay PASS' "$scratch/origin.log";stop_proxy
for case in ca name alpn missing;do
    mode=h3;ca="$cert/ca.der";name=localhost
    case "$case" in ca)ca="$cert/untrusted.der";; name)name=wrong.invalid;; alpn)mode=wrong;; missing)mode=missing;; esac
    start_origin "$rust" reject-server "$cert/server.der" "$cert/server-key.der" "$mode"
    start_proxy "$ca" "$name"
    if timeout -k 1s 6s "$rust" client "$proxy_addr" "$cert/ca.der" localhost >"$scratch/client.log" 2>&1;then cat "$scratch/client.log";echo "unexpected success $case";exit 1;else rc=$?;if [[ "$rc" == 124 || "$rc" == 137 ]];then cat "$scratch/client.log";echo "timeout is not negative success";exit 1;fi;fi
    finish_origin;grep -q 'zero app bidi streams' "$scratch/origin.log";stop_proxy
    echo "H3 gateway upstream negative $case PASS (zero app streams)"
done
echo 'H3 fixed Wang gateway gate PASS (same mature implementation, no independent-stack/commercial/throughput claim)'
