#!/bin/bash
# Rewrites ingresses.config/cluster spec.domain in etcd before the API
# server boots, so the cluster comes up believing it lives under the
# externally reachable domain instead of apps-crc.testing. That field is
# rejected by the API server once the cluster is running, so etcd is the
# only place left where it can be changed.
#
# Usage: etcd-domain-surgery.sh <target-domain>
#   e.g. etcd-domain-surgery.sh apps.52.10.10.10.nip.io
#
# Must run before kubelet starts the API server; it refuses to run on a
# cluster that is already up. Best effort by design: every failure path
# logs and exits 0, leaving the boot exactly as it is today. The EXIT
# trap restores the parked manifests on every exit route, including
# signals or the script being killed, so no failure mode can leave the
# instance booting with a half-parked manifest set. errexit is
# deliberately not used: it would abort on unguarded commands instead
# of running the fallback.
#
# Mechanism: park every static pod manifest except etcd, start kubelet
# so only etcd comes up, patch the stored object through etcdctl, then
# restore the manifests. kubelet is already running at that point and
# brings up the remaining static pods on its own.

PREFIX="[etcd-domain-surgery]"
log() { echo "$PREFIX $*"; }

OLD_DOMAIN="apps-crc.testing"
TARGET_DOMAIN="${1:-}"
MANIFEST_DIR=/etc/kubernetes/manifests
PARKED_DIR=/var/tmp/etcd-surgery-manifests
DONE_MARKER=/var/tmp/etcd-domain-surgery.done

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

# Discover a working etcdctl credential set. The etcd image layout is
# not an interface, so try every (ca, client cert) pair until one
# answers.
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
[ -n "$ETCD_ARGS" ] || fail "no working etcdctl credentials"

KEY=$(crictl exec "$CTR" etcdctl $ETCD_ARGS get "" --prefix --keys-only 2>/dev/null \
    | grep 'config.openshift.io/ingresses' | head -1)
[ -n "$KEY" ] || fail "cannot find the ingresses.config object key"
log "object key: $KEY"

WORKDIR=$(mktemp -d /tmp/etcd-surgery.XXXXXX)
crictl exec "$CTR" etcdctl $ETCD_ARGS get "$KEY" -w json 2>/dev/null \
    | jq -r '.kvs[0].value' | base64 -d > "$WORKDIR/value.bin" 2>/dev/null
[ -s "$WORKDIR/value.bin" ] || fail "cannot read the stored object"

MAGIC=$(head -c 8 "$WORKDIR/value.bin")
if [ "${MAGIC%%$'\n'*}" = "k8s:enc:" ]; then
    fail "the object is encrypted at rest, not patchable offline"
fi

if [ "$(head -c 1 "$WORKDIR/value.bin")" = "{" ]; then
    log "stored value is JSON"
    jq -c --arg d "$TARGET_DOMAIN" '.spec.domain = $d' \
        < "$WORKDIR/value.bin" > "$WORKDIR/value.new" || fail "jq patch failed"
    crictl exec "$CTR" etcdctl $ETCD_ARGS put "$KEY" \
        "$(cat "$WORKDIR/value.new")" >/dev/null 2>&1 \
        || fail "etcdctl put failed"
else
    log "stored value is protobuf"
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
        "$WORKDIR/value.bin" | cut -d: -f1 | sort -rn)
    [ -n "$OFFSETS" ] || fail "old domain not found in the stored object"
    log "patching $(echo "$OFFSETS" | wc -l) occurrence(s)"
    cp "$WORKDIR/value.bin" "$WORKDIR/value.new"
    for OFF in $OFFSETS; do
        SIZE=$(stat -c%s "$WORKDIR/value.new")
        head -c "$OFF" "$WORKDIR/value.new" > "$WORKDIR/tmp"
        printf "\\$(printf '%03o' "$NEW_LEN")%s" "$TARGET_DOMAIN" >> "$WORKDIR/tmp"
        tail -c "$((SIZE - OFF - 1 - OLD_LEN))" "$WORKDIR/value.new" >> "$WORKDIR/tmp"
        mv "$WORKDIR/tmp" "$WORKDIR/value.new"
    done
    # Binary values carry NUL bytes and cannot go through argv: try
    # stdin first, then a base64 roundtrip through sh in the container.
    if ! crictl exec -i "$CTR" etcdctl $ETCD_ARGS put "$KEY" \
            < "$WORKDIR/value.new" >/dev/null 2>&1; then
        B64=$(base64 -w0 "$WORKDIR/value.new")
        crictl exec "$CTR" /bin/sh -c \
            "echo $B64 | base64 -d | etcdctl $ETCD_ARGS put '$KEY'" \
            >/dev/null 2>&1 || fail "cannot write the patched object back"
    fi
fi

# Verify before declaring success.
crictl exec "$CTR" etcdctl $ETCD_ARGS get "$KEY" -w json 2>/dev/null \
    | jq -r '.kvs[0].value' | base64 -d > "$WORKDIR/verify.bin" 2>/dev/null
if grep -aqF "$TARGET_DOMAIN" "$WORKDIR/verify.bin"; then
    log "verified: $TARGET_DOMAIN is stored in $KEY"
else
    fail "verification did not find the new domain"
fi

touch "$DONE_MARKER"
rm -rf "$WORKDIR"
log "done, kubelet will bring up the remaining static pods"
exit 0
