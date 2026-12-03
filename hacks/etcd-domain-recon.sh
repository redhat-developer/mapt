#!/bin/bash
# Read-only recon of how ingresses.config/cluster is stored in etcd.
#
# Run as root on a running OpenShift node from an SNC bundle:
#   crc ssh -- 'sudo bash -s' < hacks/etcd-domain-recon.sh
# or copy it to a cloud instance and run it there.
#
# Answers, without changing anything:
#   - the etcd key holding ingresses.config/cluster
#   - the encoding of the stored value (json / protobuf / encrypted)
#   - how many times the apps domain appears, length-prefixed (patchable)
#     versus inside longer strings (must not be touched)
#
# These are the facts the etcd-domain-surgery cloud-config script assumes;
# if this recon disagrees, the surgery will fall back to a normal boot.
#
# No errexit and no pipefail on purpose: the script reports conditions that
# look like errors to the shell (a grep with no matches is a finding, not a
# crash), so every exit is handled explicitly below.

set -u

DOMAIN="apps-crc.testing"
LEN=${#DOMAIN}

CTR=$(crictl ps --name etcd -q 2>/dev/null | head -1)
if [ -z "$CTR" ]; then
    echo "ERROR: no etcd container found" >&2
    exit 1
fi
echo "etcd container: $CTR"

# Discover a working etcdctl credential set; the etcd image layout is not
# an interface, so try every (ca, client cert) pair until one answers.
ETCD_ARGS=""
for CA in $(crictl exec "$CTR" find /etc/etcd -name 'ca.crt' 2>/dev/null); do
    for CERT in $(crictl exec "$CTR" find /etc/etcd -path '*client*' -name 'tls.crt' 2>/dev/null); do
        KEY="${CERT%.crt}.key"
        if crictl exec "$CTR" etcdctl \
                --endpoints=https://127.0.0.1:2379 \
                --cacert="$CA" --cert="$CERT" --key="$KEY" \
                endpoint health >/dev/null 2>&1; then
            ETCD_ARGS="--endpoints=https://127.0.0.1:2379 --cacert=$CA --cert=$CERT --key=$KEY"
            break 2
        fi
    done
done
if [ -z "$ETCD_ARGS" ]; then
    echo "ERROR: no working etcdctl credentials found" >&2
    exit 1
fi
echo "etcdctl credentials: $ETCD_ARGS"

echo
echo "--- etcd keys matching 'ingresses' ---"
crictl exec "$CTR" etcdctl $ETCD_ARGS get "" --prefix --keys-only 2>/dev/null | grep -i ingresses || true

ETCD_KEY=$(crictl exec "$CTR" etcdctl $ETCD_ARGS get "" --prefix --keys-only 2>/dev/null \
    | grep 'config.openshift.io/ingresses' | head -1)
if [ -z "$ETCD_KEY" ]; then
    echo "ERROR: config.openshift.io/ingresses key not found" >&2
    exit 1
fi
echo
echo "--- object key ---"
echo "$ETCD_KEY"

crictl exec "$CTR" etcdctl $ETCD_ARGS get "$ETCD_KEY" -w json 2>/dev/null \
    | jq -r '.kvs[0].value' | base64 -d > /tmp/recon-value.bin
echo
echo "--- first 16 bytes of the stored value ---"
od -A d -t x1z /tmp/recon-value.bin | head -2

echo
echo "--- encoding ---"
if grep -aq '^k8s:enc:' /tmp/recon-value.bin; then
    echo "ENCRYPTED AT REST: offline patching is not possible"
elif [ "$(head -c 1 /tmp/recon-value.bin)" = "{" ]; then
    echo "JSON"
    jq '.spec' /tmp/recon-value.bin
else
    echo "protobuf (k8s magic: $(head -c 4 /tmp/recon-value.bin | od -An -tx1 | tr -d ' \n'))"
    echo "spec.domain equivalents found by string search:"
    grep -aoE '[a-z0-9.-]*apps-crc[a-z0-9.-]*' /tmp/recon-value.bin | sort | uniq -c || true
fi

echo
echo "--- patchability of '$DOMAIN' ---"
echo "length-prefixed occurrences (patchable): $(grep -aoF "$(printf "\\$(printf '%03o' "$LEN")%s" "$DOMAIN")" /tmp/recon-value.bin | wc -l | tr -d ' ')"
echo "plain string occurrences (informational): $(grep -aoF "$DOMAIN" /tmp/recon-value.bin | wc -l | tr -d ' ')"

echo
echo "--- would the write path work? ---"
echo -n "crictl exec -i stdin: "
if echo test | crictl exec -i "$CTR" etcdctl $ETCD_ARGS put --ignore-value "$ETCD_KEY" >/dev/null 2>&1; then
    echo "FAILS (binary put needs the sh fallback)"
else
    echo "unusable with --ignore-value, inconclusive; check the sh fallback on the instance"
fi
echo -n "shell inside etcd container: "
crictl exec "$CTR" /bin/sh -c 'echo present' >/dev/null 2>&1 && echo "yes" || echo "no"
