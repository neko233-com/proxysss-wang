#!/usr/bin/env bash
# Exact scoped H3 lifecycle/capacity gate, all peers are fixture-owned.
set -euo pipefail
proxy="${1:?Wang H3 gateway binary}"
peer="${2:?Wang H3 lifecycle probe binary}"
cert="${3:?ephemeral in-container DER directory}"
scratch=$(mktemp -d /tmp/h3-lifecycle.XXXXXX)
declare -a pids=()
cleanup(){ for pid in "${pids[@]}";do kill "$pid" 2>/dev/null||true;wait "$pid" 2>/dev/null||true;done;rm -rf "$scratch"; }
trap cleanup EXIT
trap 'rc=$?; echo "H3 lifecycle gate failed at line $LINENO ($rc)" >&2; for log in "$scratch"/*.log;do echo "--- $log" >&2;tail -30 "$log" >&2;done' ERR
forget(){ local pid="$1" i;for i in "${!pids[@]}";do if [[ "${pids[i]}" == "$pid" ]];then unset 'pids[i]';fi;done; }
launch(){ local log="$1";shift;"$@" >"$log" 2>&1 & last_pid=$!;pids+=("$last_pid"); }
finish(){ local pid="$1" log="$2";if ! wait "$pid";then cat "$log" >&2;return 1;fi;forget "$pid"; }
stop(){ local pid="$1";kill "$pid" 2>/dev/null||true;wait "$pid" 2>/dev/null||true;forget "$pid"; }
await_log(){
 local log="$1" needle="$2" pid="$3" i
 for i in $(seq 1 250);do if grep -Fq "$needle" "$log";then return 0;fi;if ! kill -0 "$pid" 2>/dev/null;then cat "$log" >&2;return 1;fi;sleep .02;done
 echo "missing $needle in $log" >&2;cat "$log" >&2;return 1
}
address(){ sed -n 's/^ready //p' "$1"|head -1; }
start_origin(){ local tag="$1" release="$2";olog="$scratch/$tag-origin.log";launch "$olog" "$peer" origin "$cert/server.der" "$cert/server-key.der" "$release";opid="$last_pid";await_log "$olog" 'ready 127.0.0.1:' "$opid";origin=$(address "$olog"); }
start_proxy(){
 local tag="$1" target="$2" marker="${3:-}" ms="${4:-3000}"
 plog="$scratch/$tag-proxy.log"
 local args=(127.0.0.1:0 "$target" server.der server-key.der ca.der localhost)
 if [[ -n "$marker" ]];then args+=(--drain-file "$marker" --drain-ms "$ms");fi
 launch "$plog" bash -c 'cd "$1";shift;exec "$@"' _ "$cert" "$proxy" "${args[@]}"
 ppid="$last_pid";await_log "$plog" 'ready 127.0.0.1:' "$ppid";bound=$(address "$plog")
}
part="${H3_GATE_PART:-all}"
case "$part" in all|drain|pressure) ;; *) exit 2;; esac
if [[ "$part" != pressure ]];then
# Graceful: admitted active response + idle connection; late and new stream blocked.
release="$scratch/release";idle_stop="$scratch/idle-stop"
start_origin graceful "$release";start_proxy graceful "$origin" graceful.marker 3000
launch "$scratch/idle.log" "$peer" idle "$bound" "$cert/ca.der" "$idle_stop";idle_pid="$last_pid"
launch "$scratch/active.log" "$peer" active "$bound" "$cert/ca.der" "";active_pid="$last_pid"
await_log "$scratch/idle.log" "idle ready" "$idle_pid";await_log "$olog" "active 1" "$opid"
: > "$cert/graceful.marker";await_log "$plog" "draining" "$ppid"
"$peer" late "$bound" "$cert/ca.der"
: > "$idle_stop";: > "$release"
finish "$idle_pid" "$scratch/idle.log";finish "$active_pid" "$scratch/active.log";cat "$scratch/idle.log" "$scratch/active.log"
finish "$ppid" "$plog";grep -Fq 'drain complete forced=0 aborted=0' "$plog";test -f "$cert/graceful.marker"
grep -Fq 'active complete' "$olog";stop "$opid";echo 'H3 marker active+idle graceful/no late admission PASS'
# Force timeout active held.
start_origin force "$scratch/never-release";start_proxy force "$origin" forced.marker 300
launch "$scratch/force.log" "$peer" force "$bound" "$cert/ca.der" "";fp="$last_pid";await_log "$olog" "active 1" "$opid"
: > "$cert/forced.marker";await_log "$plog" 'draining' "$ppid"
finish "$ppid" "$plog";finish "$fp" "$scratch/force.log";cat "$scratch/force.log";grep -Fq 'drain complete forced=1 aborted=0' "$plog";await_log "$olog" "active cancelled" "$opid";test -f "$cert/forced.marker";stop "$opid";echo 'H3 marker forced deadline PASS'
# Stale regular marker and dangling symlink fail closed; retain marker.
: > "$cert/stale.marker";ln -s missing-target "$cert/dangling.marker"
for marker in stale.marker dangling.marker;do
 start_proxy "$marker" 127.0.0.1:9 "$marker" 300
 finish "$ppid" "$plog";grep -Fq 'drain complete forced=0 aborted=0' "$plog"
 if [[ "$marker" == dangling.marker ]];then grep -Fq 'drain marker invalid' "$plog";test -L "$cert/$marker";else test -f "$cert/$marker";fi
 echo "H3 stale $marker PASS"
done
fi
if [[ "$part" != drain ]];then
# Capacity/pressure: two sessions x8 held, third active, fourth app rejected.
start_origin pressure "$scratch/never";start_proxy pressure "$origin"
sample(){ local pid="$1";printf '%s %s' "$(find "/proc/$pid/fd" -mindepth 1 -maxdepth 1 |wc -l|tr -d ' ')" "$(awk '/^VmRSS:/ {print $2}' "/proc/$pid/status")"; }
read -r basefd baserss <<<"$(sample "$ppid")"
launch "$scratch/held1.log" "$peer" held "$bound" "$cert/ca.der" "$scratch/held-stop";h1="$last_pid"
launch "$scratch/held2.log" "$peer" held "$bound" "$cert/ca.der" "$scratch/held-stop";h2="$last_pid"
await_log "$scratch/held1.log" "pressure ready 8 ninth blocked" "$h1";await_log "$scratch/held2.log" "pressure ready 8 ninth blocked" "$h2";await_log "$olog" "held 16" "$opid"
launch "$scratch/fast.log" "$peer" fast "$bound" "$cert/ca.der" "$scratch/fast-stop";fp="$last_pid";await_log "$scratch/fast.log" "fast ready" "$fp";await_log "$olog" "fast 8" "$opid"
"$peer" overcap "$bound" "$cert/ca.der";read -r peakfd peakrss <<<"$(sample "$ppid")";test "$peakrss" -lt 131072
: > "$scratch/held-stop";: > "$scratch/fast-stop"
finish "$h1" "$scratch/held1.log";finish "$h2" "$scratch/held2.log";finish "$fp" "$scratch/fast.log";cat "$scratch/held1.log" "$scratch/held2.log" "$scratch/fast.log";await_log "$olog" "cancelled 16" "$opid"
wait_fd(){
 local i
 for i in $(seq 1 125);do read -r afterfd afterrss <<<"$(sample "$ppid")";if [[ "$afterfd" -le "$basefd" ]];then return 0;fi;sleep .02;done
 echo "FD cleanup baseline=$basefd actual=$afterfd";ls -l "/proc/$ppid/fd";return 1
}
wait_fd
"$peer" recover "$bound" "$cert/ca.der" "";await_log "$olog" "recovered" "$opid";wait_fd
echo "H3 capacity pressure actual FD baseline/peak/after=$basefd/$peakfd/$afterfd RSS KiB=$baserss/$peakrss/$afterrss"
test "$afterrss" -lt 131072
stop "$ppid";stop "$opid"
fi
echo "H3 lifecycle actual part=$part PASS (same mature stack, no throughput extrapolation)"
