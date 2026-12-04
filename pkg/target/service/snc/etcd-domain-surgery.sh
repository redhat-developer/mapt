#!/bin/bash
# Rewrites the cluster's ingress domain in etcd before the API server
# boots, so the cluster comes up believing it lives under the externally
# reachable domain instead of apps-crc.testing. ingresses.config/cluster
# spec.domain is rejected by the API server once the cluster is running,
# so etcd is the only place left where it can be changed.
#
# Usage: etcd-domain-surgery.sh <target-domain>
#   e.g. etcd-domain-surgery.sh apps.52.10.10.10.nip.io
#
# Must run before kubelet starts the API server; it refuses to run on a
# cluster that is already up. Best effort by design: every failure path
# logs, restores the parked manifests and exits 0, leaving the boot
# exactly as it is today. The two edits are all or nothing: if anything
# fails after the first write, the objects already written are restored
# to their original values first. errexit is deliberately not used: it
# would abort on unguarded commands instead of running the fallback.
#
# Two objects are edited:
#
#  1. ingresses.config/cluster: spec.domain is set to the target domain.
#
#  2. ingresscontroller/default in openshift-ingress-operator: the whole
#     status section is stripped. The ingress operator assigns
#     status.domain only when the field is empty (write-once semantics,
#     which is why it is never re-derived on a running cluster), so an
#     empty status makes it derive the domain from the rewritten config
#     on its first reconcile. Without this, the operator's certificate
#     publisher refuses to publish for the new domain, the oauth pods
#     never start and the cluster never stabilizes. Stripping rather
#     than patching also means the operator derives its own status
#     instead of trusting one forged from outside; the rest of the
#     status is stale from the bundle build anyway and is rebuilt on
#     reconcile.
#
# Mechanism: park every static pod manifest except etcd, start kubelet
# so only etcd comes up, edit the stored objects through etcdctl, then
# restore the manifests. kubelet is already running at that point and
# brings up the remaining static pods on its own.
#
# etcd access: the etcd image in the payload does not ship etcdctl, so
# it runs from the public coreos/etcd image with host networking. The
# client certificates are copied out of static-pod-resources because
# SELinux and the image user block direct mounts of that directory.
# This needs outbound network access for the image pull.

PREFIX="[etcd-domain-surgery]"
log() { echo "$PREFIX $*"; }

OLD_DOMAIN="apps-crc.testing"
TARGET_DOMAIN="${1:-}"
MANIFEST_DIR=/etc/kubernetes/manifests
PARKED_DIR=/var/tmp/etcd-surgery-manifests
DONE_MARKER=/var/tmp/etcd-domain-surgery.done
CERT_SRC=/etc/kubernetes/static-pod-resources/etcd-member/etcd-all-certs
ETCD_IMAGE=quay.io/coreos/etcd:v3.5.16

restore_manifests() {
    if [ -d "$PARKED_DIR" ]; then
        mv "$PARKED_DIR"/* "$MANIFEST_DIR"/ 2>/dev/null || true
        rmdir "$PARKED_DIR" 2>/dev/null || true
    fi
}
trap restore_manifests EXIT

fail() {
    log "ERROR: $1, falling back to the normal boot"
    exit 0
}

[ -n "$TARGET_DOMAIN" ] || { echo "usage: $0 <target-domain>" >&2; exit 1; }
case "$TARGET_DOMAIN" in
    *[[:space:]]*|.*|*.|*..*) { echo "invalid domain: $TARGET_DOMAIN" >&2; exit 1; } ;;
esac

[ -f "$DONE_MARKER" ] && { log "already ran, skipping"; exit 0; }
[ -f "$MANIFEST_DIR/etcd-pod.yaml" ] || fail "no etcd static pod manifest"
# Running on an already-booted cluster would park the manifests of live
# control plane pods; that is not this script's context.
[ -z "$(crictl ps --name kube-apiserver -q 2>/dev/null)" ] || fail "cluster is already running, refusing"
log "target domain: $TARGET_DOMAIN"

mkdir -p "$PARKED_DIR"
for m in "$MANIFEST_DIR"/*.yaml; do
    [ "$(basename "$m")" = "etcd-pod.yaml" ] || mv "$m" "$PARKED_DIR"/
done
log "parked manifests: $(ls "$PARKED_DIR" | tr '\n' ' ')"

for _ in $(seq 1 30); do
    systemctl is-active crio >/dev/null 2>&1 && break
    sleep 2
done
systemctl start kubelet || fail "cannot start kubelet"

CTR=""
for _ in $(seq 1 60); do
    CTR=$(crictl ps --name etcd -q 2>/dev/null | head -1)
    [ -n "$CTR" ] && break
    sleep 5
done
[ -n "$CTR" ] || fail "etcd container did not come up"
log "etcd container: $CTR"

# etcdctl through podman, with the etcd client certificates copied out
# of static-pod-resources (verified against a live 5.0 bundle: the
# payload etcd image has no etcdctl, and direct mounts fail on SELinux
# and the image user).
for f in etcd-signer.crt etcd-client.crt etcd-client.key; do
    [ -f "$CERT_SRC/$f" ] || fail "missing $CERT_SRC/$f"
done
ETCD_CERT_DIR=$(mktemp -d /var/tmp/etcd-surgery-certs.XXXXXX)
cp "$CERT_SRC/etcd-signer.crt" "$CERT_SRC/etcd-client.crt" "$CERT_SRC/etcd-client.key" \
    "$ETCD_CERT_DIR/" || fail "cannot copy the etcd certificates"

etcd_cmd() {
    podman run --rm --network host --security-opt label=disable -u 0:0 \
        -v "$ETCD_CERT_DIR":/certs:ro "$ETCD_IMAGE" etcdctl \
        --endpoints=https://127.0.0.1:2379 \
        --cacert=/certs/etcd-signer.crt \
        --cert=/certs/etcd-client.crt --key=/certs/etcd-client.key "$@"
}

# Wait for etcd to answer; the first call also pulls the image.
ETCD_READY=""
for _ in $(seq 1 60); do
    if etcd_cmd endpoint health >/dev/null 2>&1; then
        ETCD_READY=1
        break
    fi
    sleep 5
done
[ -n "$ETCD_READY" ] || fail "etcd did not become healthy"
log "etcd is healthy"

KEY_CONFIG=$(etcd_cmd get "" --from-key --keys-only 2>/dev/null \
    | grep 'config.openshift.io/ingresses/' | head -1)
[ -n "$KEY_CONFIG" ] || fail "cannot find the ingresses.config object key"
KEY_IC=$(etcd_cmd get "" --from-key --keys-only 2>/dev/null \
    | grep 'operator.openshift.io/ingresscontrollers/openshift-ingress-operator/' | head -1)
[ -n "$KEY_IC" ] || fail "cannot find the ingresscontroller object key"
log "ingresses.config key: $KEY_CONFIG"
log "ingresscontroller key: $KEY_IC"

WORKDIR=$(mktemp -d /tmp/etcd-surgery.XXXXXX)

read_object() {
    etcd_cmd get "$1" -w json 2>/dev/null \
        | jq -r '.kvs[0].value' | base64 -d > "$2" 2>/dev/null
}

# Read both originals before touching anything, so that a missing or
# unreadable object aborts with zero changes.
read_object "$KEY_CONFIG" "$WORKDIR/config-original.bin"
[ -s "$WORKDIR/config-original.bin" ] || fail "cannot read the ingresses.config object"
read_object "$KEY_IC" "$WORKDIR/ic-original.bin"
[ -s "$WORKDIR/ic-original.bin" ] || fail "cannot read the ingresscontroller object"

for f in config-original.bin ic-original.bin; do
    MAGIC=$(head -c 8 "$WORKDIR/$f")
    if [ "${MAGIC%%$'\n'*}" = "k8s:enc:" ]; then
        fail "$f is encrypted at rest, not patchable offline"
    fi
done

# Prepare the edited values, still before any write.
CONFIG_IS_JSON=0
if [ "$(head -c 1 "$WORKDIR/config-original.bin")" = "{" ]; then
    log "ingresses.config value is JSON"
    CONFIG_IS_JSON=1
    jq -c --arg d "$TARGET_DOMAIN" '.spec.domain = $d' \
        < "$WORKDIR/config-original.bin" > "$WORKDIR/config-new.bin" || fail "jq patch failed"
else
    log "ingresses.config value is protobuf"
    # The domain sits in a length delimited string field. Patch every
    # [len][OLD_DOMAIN] occurrence with [len][TARGET_DOMAIN]. Both
    # lengths stay under 128 so the varint is a single byte, and the
    # leading length byte doubles as an exact match anchor: the
    # pattern cannot match inside a longer hostname because that
    # hostname would carry a different length prefix.
    OLD_LEN=${#OLD_DOMAIN}
    NEW_LEN=${#TARGET_DOMAIN}
    [ "$NEW_LEN" -lt 128 ] || fail "target domain too long"
    OFFSETS=$(grep -aboF "$(printf "\\$(printf '%03o' "$OLD_LEN")%s" "$OLD_DOMAIN")" \
        "$WORKDIR/config-original.bin" | cut -d: -f1 | sort -rn)
    [ -n "$OFFSETS" ] || fail "old domain not found in the stored object"
    log "patching $(echo "$OFFSETS" | wc -l) occurrence(s)"
    cp "$WORKDIR/config-original.bin" "$WORKDIR/config-new.bin"
    for OFF in $OFFSETS; do
        SIZE=$(stat -c%s "$WORKDIR/config-new.bin")
        head -c "$OFF" "$WORKDIR/config-new.bin" > "$WORKDIR/tmp"
        printf "\\$(printf '%03o' "$NEW_LEN")%s" "$TARGET_DOMAIN" >> "$WORKDIR/tmp"
        tail -c "$((SIZE - OFF - 1 - OLD_LEN))" "$WORKDIR/config-new.bin" >> "$WORKDIR/tmp"
        mv "$WORKDIR/tmp" "$WORKDIR/config-new.bin"
    done
fi

# The ingress controller status strip is JSON only: deleting a whole
# message from protobuf wire format is not a byte-level edit. Failing
# here aborts before any write, so the boot is unchanged.
if [ "$(head -c 1 "$WORKDIR/ic-original.bin")" != "{" ]; then
    fail "ingresscontroller value is not JSON, cannot strip its status"
fi
jq -c 'del(.status)' < "$WORKDIR/ic-original.bin" > "$WORKDIR/ic-new.bin" \
    || fail "cannot strip the ingresscontroller status"
jq -e 'has("metadata") and has("spec") and (has("status") | not)' "$WORKDIR/ic-new.bin" >/dev/null 2>&1 \
    || fail "stripped ingresscontroller object failed its sanity check"
log "ingresscontroller status stripped"

put_config() {
    if [ "$CONFIG_IS_JSON" = 1 ]; then
        etcd_cmd put "$KEY_CONFIG" "$(cat "$WORKDIR/config-new.bin")" >/dev/null 2>&1
    else
        etcd_cmd put "$KEY_CONFIG" < "$WORKDIR/config-new.bin" >/dev/null 2>&1
    fi
}
revert_all() {
    log "reverting the objects to their original values"
    etcd_cmd put "$KEY_CONFIG" < "$WORKDIR/config-original.bin" >/dev/null 2>&1 \
        || log "ERROR: cannot revert $KEY_CONFIG"
    etcd_cmd put "$KEY_IC" < "$WORKDIR/ic-original.bin" >/dev/null 2>&1 \
        || log "ERROR: cannot revert $KEY_IC"
}

put_config || fail "cannot write the patched ingresses.config object"
if ! etcd_cmd put "$KEY_IC" "$(cat "$WORKDIR/ic-new.bin")" >/dev/null 2>&1; then
    etcd_cmd put "$KEY_CONFIG" < "$WORKDIR/config-original.bin" >/dev/null 2>&1 \
        || log "ERROR: cannot revert $KEY_CONFIG"
    fail "cannot write the stripped ingresscontroller object"
fi

# Verify before declaring success.
read_object "$KEY_CONFIG" "$WORKDIR/config-verify.bin"
if ! grep -aqF "$TARGET_DOMAIN" "$WORKDIR/config-verify.bin"; then
    revert_all
    fail "verification did not find the new domain"
fi
read_object "$KEY_IC" "$WORKDIR/ic-verify.bin"
if ! jq -e 'has("status") | not' "$WORKDIR/ic-verify.bin" >/dev/null 2>&1; then
    revert_all
    fail "verification found a status section on the ingresscontroller"
fi
log "verified: $TARGET_DOMAIN stored, ingresscontroller status empty"

touch "$DONE_MARKER"
rm -rf "$WORKDIR" "$ETCD_CERT_DIR"
log "done, kubelet will bring up the remaining static pods"
exit 0
