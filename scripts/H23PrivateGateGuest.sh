#!/usr/bin/env bash
# One independently selected affected secure lane, generated guest-only key.
set -euo pipefail
umask 077
test "$(id -u)" = 0
mode="${1:?h2 or h3}"
case "$mode" in
 h2) cert=/cert;/bench/h2-certgen --certgen "$cert";binary=/bench/h2/proxysss-wang;;
 h3) cert=/tmp/h3-private-certs;mkdir "$cert";/bench/h3-certgen "$cert";binary=/bench/h3/proxysss-wang;;
 *) exit 2;;
esac
# Guest synthetic key copies only; never mount or read host keys.
cp "$cert/server-key.der" "$cert/acl-key.der";chmod 600 "$cert/acl-key.der"
/bench/set-acl "$cert/acl-key.der"
cp "$cert/server-key.der" "$cert/foreign-key.der";chmod 600 "$cert/foreign-key.der";chown 65534:65534 "$cert/foreign-key.der"
ln -s ca.der "$cert/linked-ca.der"
deny(){
 local out rc=0
 out=$(mktemp /tmp/h23-denial.XXXXXX)
 timeout -k 1s 3s "$binary" 127.0.0.1:0 127.0.0.1:9 "$cert/server.der" "$1" "$2" "$3" > "$out" 2>&1 || rc=$?
 if [[ "$rc" != 2 ]] || grep -q '^ready ' "$out" || grep -Eq 'acl-key\.der|foreign-key\.der|linked-ca\.der' "$out";then
  echo "$mode credential denial failed status=$rc";rm -f "$out";exit 1
 fi
 rm -f "$out"
}
deny "$cert/acl-key.der" "$cert/ca.der" localhost
deny "$cert/foreign-key.der" "$cert/ca.der" localhost
deny "$cert/server-key.der" "$cert/linked-ca.der" localhost
if [[ "$mode" == h2 ]];then deny "$cert/server-key.der" "$cert/ca.der" 'bad:name';fi
echo "$mode real credential startup ACL/foreign UID mode600, linked CA denied before ready; no paths printed"
if [[ "$mode" == h2 ]];then
 timeout -k 2s 45s /bench/h2-gate "$binary"
else
 timeout -k 2s 50s bash /bench/h3-gate.sh /bench/h3-peer "$binary" /bench/h3-policy/proxysss-wang "$cert"
fi
