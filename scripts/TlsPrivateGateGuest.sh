#!/usr/bin/env bash
# Only inside disposable Linux guest, generated synthetic key and ACL helper.
set -euo pipefail
umask 077
test "$(id -u)" = 0
/bench/certgen --certgen /tmp/private-tls-certs
cd /tmp/private-tls-certs
cp untrusted.der wrong.der
printf "synthetic invalid key" > unsafe-key.der;chmod 644 unsafe-key.der
# These are copies of the disposable GUEST key, never a host/user key.
cp server-key.der acl-key.der;chmod 600 acl-key.der
/bench/set-acl acl-key.der
cp server-key.der foreign-key.der;chmod 600 foreign-key.der;chown 65534:65534 foreign-key.der
ln -s ca.der linked-ca.der
deny(){
 local out rc=0
 out=$(mktemp /tmp/tls-denial.XXXXXX)
 timeout -k 1s 3s "$@" >"$out" 2>&1 || rc=$?
 if [[ "$rc" != 2 ]] || grep -q '^ready ' "$out" || grep -Eq 'acl-key\.der|foreign-key\.der|linked-ca\.der' "$out"; then
   echo "credential denial failed status=$rc";rm -f "$out";exit 1
 fi
 rm -f "$out"
}
for entry in event wss;do
 for key in acl-key.der foreign-key.der;do
  deny "/bench/$entry/proxysss-wang" --upstream 127.0.0.1:9 --slots 1 --tls-cert server.der --tls-key "$key"
 done
done
deny /bench/serial/proxysss-wang --upstream 127.0.0.1:9 --tls-name localhost --tls-ca linked-ca.der
deny /bench/event/proxysss-wang --upstream 127.0.0.1:9 --tls-name localhost --tls-ca linked-ca.der
echo "Private TLS actual startup: ACL/foreign UID mode600 + linked CA six denials, no ready/path leak"
timeout -k 2s 10s /bench/http-gate /bench/serial/proxysss-wang
timeout -k 2s 40s /bench/http-gate /bench/event/proxysss-wang --dual
timeout -k 2s 22s /bench/wss-gate /bench/wss/proxysss-wang --dual
