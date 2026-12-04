#!/bin/bash
# Completes the certificate chain for the etcd domain surgery.
#
# The surgery rewrites ingresses.config spec.domain and strips the
# ingress controller's status before the API server boots, so the
# operator re-derives status.domain from the new config on its own.
# What remains for the live cluster is wiring the serving certificate:
#
# ocp-custom-domain.service creates crc-domain-secret (covering
# *.apps.<ip>.<suffix>) in openshift-config; the ingress controller can
# only reference secrets in openshift-ingress, so copy it over and wire
# it as spec.defaultCertificate. Without this, plain application routes
# keep serving the install-time *.apps-crc.testing certificate.
#
# Runs after kubelet: it needs the live API. It must NOT wait for the
# cluster to be ready, because this wiring is part of what allows
# readiness in the first place. Best effort: any failure logs and exits
# 0.

PREFIX="[etcd-domain-cert]"
log() { echo "$PREFIX $*"; }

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
# cluster stability: this wiring is part of what unblocks stabilization.
log "waiting for the API server and the ingress controller"
WAITED=0
until oc get ingresscontroller/default -n openshift-ingress-operator >/dev/null 2>&1; do
    sleep 10
    WAITED=$((WAITED + 10))
    [ "$WAITED" -ge 1800 ] && fail "API server or ingress controller did not come up within 30 minutes"
done
log "ingress controller is available after ${WAITED}s"

# ocp-custom-domain.service creates the serving certificate, ordered
# after the API server and its own wait units, which can lag the API
# being reachable by minutes. Wait for it with the same patience as for
# the API server itself.
log "waiting for ocp-custom-domain.service to create $SECRET"
WAITED_SECRET=0
until oc get secret "$SECRET" -n openshift-config >/dev/null 2>&1; do
    sleep 10
    WAITED_SECRET=$((WAITED_SECRET + 10))
    [ "$WAITED_SECRET" -ge 1800 ] && fail "$SECRET not found in openshift-config after 30 minutes, was ocp-custom-domain.service run?"
done
log "$SECRET is available after ${WAITED_SECRET}s"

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

log "done, the certificate chain can complete and the cluster stabilize"
exit 0
