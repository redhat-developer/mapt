#!/bin/bash
# Wires the domain serving certificate to the router, completing what
# etcd-domain-surgery.sh started. The surgery rewrites spec.domain before
# the API server boots, but the router's default certificate is issued at
# install time for *.apps-crc.testing and nothing reissues it, so every
# plain application route would keep presenting the wrong certificate.
#
# ocp-custom-domain.service already creates crc-domain-secret, covering
# *.apps.<ip>.<suffix>, and wires it into the console, oauth and API
# server. This script additionally copies it to openshift-ingress and
# sets it as ingresscontroller/default spec.defaultCertificate, which is
# the one place the bundle never patches.
#
# Unlike the surgery this needs the live API, so it waits for the
# readiness marker crc-cluster-status.service leaves in /tmp. Best
# effort: any failure logs and exits 0.

PREFIX="[etcd-domain-cert]"
log() { echo "$PREFIX $*"; }

KUBECONFIG=/opt/kubeconfig
export KUBECONFIG
SECRET=crc-domain-secret

log "waiting for the cluster readiness marker"
WAITED=0
until [ -f /tmp/.crc-cluster-ready ]; do
    sleep 10
    WAITED=$((WAITED + 10))
    if [ "$WAITED" -ge 1800 ]; then
        log "ERROR: cluster did not become ready within 30 minutes, skipping"
        exit 0
    fi
done
log "cluster is ready after ${WAITED}s"

# oc calls can still race operators settling in right after the marker.
retry() {
    for _ in 1 2 3 4 5; do
        if "$@" >/dev/null 2>&1; then
            return 0
        fi
        sleep 10
    done
    return 1
}

if ! retry oc get secret "$SECRET" -n openshift-config; then
    log "ERROR: $SECRET not found in openshift-config, was ocp-custom-domain.service run?"
    exit 0
fi

# The ingresscontroller references a secret in openshift-ingress, while
# ocp-custom-domain creates it in openshift-config, so copy it over.
if ! oc get secret "$SECRET" -n openshift-config -o json \
        | jq 'del(.metadata.uid, .metadata.resourceVersion, .metadata.creationTimestamp, .metadata.namespace)' \
        | oc apply -n openshift-ingress -f - >/dev/null 2>&1; then
    log "ERROR: cannot copy $SECRET to openshift-ingress"
    exit 0
fi
log "copied $SECRET to openshift-ingress"

if ! retry oc -n openshift-ingress-operator patch ingresscontroller/default \
        --type=merge \
        -p "{\"spec\":{\"defaultCertificate\":{\"name\":\"$SECRET\"}}}"; then
    log "ERROR: cannot set the router default certificate"
    exit 0
fi

log "done, the router will roll and serve *.apps.<ip>.<suffix> for plain routes"
exit 0
