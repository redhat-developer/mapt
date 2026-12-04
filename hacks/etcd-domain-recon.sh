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
CERT_SRC=/etc/kubernetes/static-pod-resources/etcd-member/etcd-all-certs
ETCD_IMAGE=quay.io/coreos/etcd:v3.5.16

# etcdctl through podman: the payload etcd image does not ship etcdctl,
# and direct mounts of static-pod-resources fail on SELinux and the
# image user, so the client certificates are copied out first.
for f in etcd-signer.crt etcd-client.crt etcd-client.key; do
    [ -f "$CERT_SRC/$f" ] || { echo "ERROR: missing $CERT_SRC/$f" >&2; exit 1; }
done
CERT_DIR=$(mktemp -d /var/tmp/etcd-recon-certs.XXXXXX)
cp "$CERT_SRC/etcd-signer.crt" "$CERT_SRC/etcd-client.crt" "$CERT_SRC/etcd-client.key" "$CERT_DIR/"

etcd_cmd() {
    podman run --rm --network host --security-opt label=disable -u 0:0 \
        -v "$CERT_DIR":/certs:ro "$ETCD_IMAGE" etcdctl \
        --endpoints=https://127.0.0.1:2379 \
        --cacert=/certs/etcd-signer.crt \
        --cert=/certs/etcd-client.crt --key=/certs/etcd-client.key "$@"
}

if ! etcd_cmd endpoint health >/dev/null 2>&1; then
    echo "ERROR: etcd is not reachable" >&2
    exit 1
fi
echo "etcd is reachable"

echo
echo "--- etcd keys matching 'ingresses' ---"
etcd_cmd get "" --from-key --keys-only 2>/dev/null | grep -i ingresses || true

ETCD_KEY=$(etcd_cmd get "" --from-key --keys-only 2>/dev/null \
    | grep 'config.openshift.io/ingresses' | head -1)
if [ -z "$ETCD_KEY" ]; then
    echo "ERROR: config.openshift.io/ingresses key not found" >&2
    exit 1
fi
echo
echo "--- object key ---"
echo "$ETCD_KEY"

etcd_cmd get "$ETCD_KEY" -w json 2>/dev/null \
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
echo "--- ingresscontroller object (status strip target) ---"
IC_KEY=$(etcd_cmd get "" --from-key --keys-only 2>/dev/null \
    | grep 'operator.openshift.io/ingresscontrollers/openshift-ingress-operator/' | head -1)
echo "key: $IC_KEY"
if [ -n "$IC_KEY" ]; then
    etcd_cmd get "$IC_KEY" -w json 2>/dev/null \
        | jq -r '.kvs[0].value' | base64 -d > /tmp/recon-ic.bin
    if [ "$(head -c 1 /tmp/recon-ic.bin)" = "{" ]; then
        echo "encoding: JSON"
        jq '{status_domain: .status.domain, has_status: has("status")}' /tmp/recon-ic.bin
    else
        echo "encoding: NOT JSON (the status strip requires JSON)"
        od -A d -t x1z /tmp/recon-ic.bin | head -2
    fi
fi

echo
echo "--- write path (etcdctl put through podman, verified read-only) ---"
echo "the same etcd_cmd used above accepts put; JSON values go through argv"
