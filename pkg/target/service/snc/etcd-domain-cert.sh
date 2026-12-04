#!/bin/bash
# Completes the certificate chain for the etcd domain surgery: the
# surgery rewrites ingresses.config spec.domain before the API server
# boots, but three follow-ups need the live API, and without them the
# cluster never stabilizes.
#
# Usage: etcd-domain-cert.sh <target-domain>
#   e.g. etcd-domain-cert.sh apps.52.10.10.10.nip.io
#
#  1. ocp-custom-domain.service creates crc-domain-secret (covering
#     *.apps.<ip>.<suffix>) in openshift-config; the ingress controller
#     can only reference secrets in openshift-ingress, so copy it over
#     and wire it as spec.defaultCertificate. Without this, plain
#     application routes keep serving the install-time
#     *.apps-crc.testing certificate.
#
#  2. The ingress operator's certificate publisher only publishes the
#     router certificate for an ingress controller whose status.domain
#     matches ingresses.config spec.domain. status.domain is set at
#     install time and never re-derived, so after the surgery rewrote
#     spec.domain it must be aligned by hand. Without this, the managed
#     router-certs secret is never written, the authentication operator
#     cannot build its serving certificate, the oauth pods never start
#     and the cluster never becomes stable (verified on a live cluster:
#     this exact deadlock held for 16 hours until the status patch).
#
# Runs after kubelet: it needs the live API. It must NOT wait for the
# cluster to be ready, because these patches are what allow readiness in
# the first place. Best effort: any failure logs and exits 0.

PREFIX="[etcd-domain-cert]"
log() { echo "$PREFIX $*"; }

TARGET_DOMAIN="${1:-}"
[ -n "$TARGET_DOMAIN" ] || { echo "usage: $0 <target-domain>" >&2; exit 1; }
KUBECONFIG=/opt/kubeconfig
export KUBECONFIG
SECRET=crc-domain-secret

fail() {
    log "ERROR: $1, continuing without the certificate fix"
    exit 0
}

retry() {
    for _ in 1 2 3 4 5; do
        if "$@" >/dev/null 2>&1; then
            return 0
        fi
        sleep 10
    done
    return 1
}

# Wait for the API server and the ingress controller object, but not for
# cluster stability: the patches below are what unblock stabilization.
log "waiting for the API server and the ingress controller"
WAITED=0
until oc get ingresscontroller/default -n openshift-ingress-operator >/dev/null 2>&1; do
    sleep 10
    WAITED=$((WAITED + 10))
    [ "$WAITED" -ge 1800 ] && fail "API server or ingress controller did not come up within 30 minutes"
done
log "ingress controller is available after ${WAITED}s"

# ocp-custom-domain.service creates the serving certificate; it runs in
# parallel with this script, so wait for its output.
if ! retry oc get secret "$SECRET" -n openshift-config; then
    fail "$SECRET not found in openshift-config, was ocp-custom-domain.service run?"
fi

# The ingress controller references a secret in openshift-ingress, while
# ocp-custom-domain creates it in openshift-config, so copy it over.
oc get secret "$SECRET" -n openshift-config -o json \
    | jq 'del(.metadata.uid, .metadata.resourceVersion, .metadata.creationTimestamp, .metadata.namespace)' \
    | oc apply -n openshift-ingress -f - >/dev/null 2>&1 \
    || fail "cannot copy $SECRET to openshift-ingress"
log "copied $SECRET to openshift-ingress"

retry oc -n openshift-ingress-operator patch ingresscontroller/default \
    --type=merge \
    -p "{\"spec\":{\"defaultCertificate\":{\"name\":\"$SECRET\"}}}" \
    || fail "cannot set the router default certificate"
log "set the router default certificate"

retry oc -n openshift-ingress-operator patch ingresscontroller/default \
    --subresource=status --type=merge \
    -p "{\"status\":{\"domain\":\"$TARGET_DOMAIN\"}}" \
    || fail "cannot align the ingress controller status domain"
log "aligned the ingress controller status domain"

log "done, the certificate chain can complete and the cluster stabilize"
exit 0
