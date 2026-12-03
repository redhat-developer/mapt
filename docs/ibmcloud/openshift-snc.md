# Overview

This action provisions a single-node OpenShift cluster on IBM Cloud VPC, using bundles from the [SNC](https://github.com/crc-org/snc) project. The compute resource is created from a catalog image and assigned a floating IP for direct SSH and Kubernetes API access.

The catalog image is automatically discovered by querying the IBM Cloud Catalog Management API. When `--version` is omitted, the latest available version is selected by semver.

## Networking

By default a new VPC, subnet, and public gateway are created. When `--vpc-id` is provided, mapt reuses the existing VPC and only provisions a new subnet inside it — useful when the account is near the VPC quota limit.

## Prerequisite

A catalog image must be generated from the [SNC](https://github.com/crc-org/snc) bundle and published to an IBM Cloud private catalog. This can be done with [`cloud-importer`](https://github.com/devtools-qe-incubator/cloud-importer):

```bash
cloud-importer openshift-local ibmcloud \
    --arch x86_64 \
    --bundle-url https://developers.redhat.com/content-gateway/file/pub/openshift-v4/clients/crc/bundles/openshift/4.22.14/crc_libvirt_4.22.14_amd64.crcbundle \
    --shasum-url https://developers.redhat.com/content-gateway/file/pub/openshift-v4/clients/crc/bundles/openshift/4.22.14/sha256sum.txt \
    --backed-url file:///Users/tester/workspace \
    --output /tmp/snc
```

The resulting catalog image must be named following the pattern `openshift-local-<version>-<arch>` (e.g. `openshift-local-4-22-14-x86-64`) for auto-discovery to work.

## Environment variables

| Variable | Required | Description |
|---|---|---|
| `IBMCLOUD_API_KEY` | yes | IBM Cloud API key |
| `IC_REGION` | yes | IBM Cloud region (e.g. `us-south`, `eu-de`) |
| `IC_ZONE` | yes | Availability zone (e.g. `eu-de-2`) |
| `IBMCLOUD_COS_ACCESS_KEY_ID` | only with S3 `--backed-url` | HMAC access key for IBM Cloud Object Storage |
| `IBMCLOUD_COS_SECRET_ACCESS_KEY` | only with S3 `--backed-url` | HMAC secret key for IBM Cloud Object Storage |
| `IBMCLOUD_COS_ENDPOINT` | no | COS S3 endpoint (defaults to `s3.<region>.cloud-object-storage.appdomain.cloud`) |

## Create

```bash
mapt ibmcloud openshift-snc create \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --version 4.22.14 \
    --pull-secret-file /path/to/pull-secret
```

Reusing an existing VPC:

```bash
mapt ibmcloud openshift-snc create \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --version 4.22.14 \
    --pull-secret-file /path/to/pull-secret \
    --vpc-id <vpc-id>
```

With spot instances:

```bash
mapt ibmcloud openshift-snc create \
    --spot \
    --version 4.22.14 \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --pull-secret-file /path/to/pull-secret
```

With a custom DNS suffix (instead of the `nip.io` default):

```bash
mapt ibmcloud openshift-snc create \
    --version 4.22.14 \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --pull-secret-file /path/to/pull-secret \
    --dns-suffix sslip.io
```

The suffix is written to `/opt/crc/dns-suffix` on the instance and picked up by
the `ocp-custom-domain` service, which patches the console, OAuth, API server
and image registry endpoints accordingly. The generated `kubeconfig` and the
reported console URL follow the same suffix. The suffix must resolve
`api.<IP>.<suffix>` and `*.apps.<IP>.<suffix>` — where `<IP>` is the instance
floating IP — and it requires OpenShift >= 4.22 or 5.x: the bundle must
include [crc-org/snc#1266](https://github.com/crc-org/snc/pull/1266)
(backported to the 4.22 and 5.0 bundle branches). Older bundles ignore the
setting and keep using `nip.io`, so `mapt` rejects the flag for them.

### Outputs

Files written to the path defined by `--conn-details-output`:

| File | Description |
|---|---|
| `host` | Floating IP of the instance |
| `username` | SSH username (`core`) |
| `id_rsa` | Private key for the instance |
| `kubeconfig` | Kubeconfig for the cluster (API server points to the floating IP via the configured DNS suffix, `nip.io` by default) |

### Pulumi passphrase handling

The IBM Cloud workflow uses `printf %q` to embed the passphrase safely in a shell command. For example, the passphrase `foo&bar` appears in that command as `foo\&bar`; after shell parsing, Pulumi receives the original `foo&bar`.

JSON may show the same value as `foo\u0026bar`. This is not a different passphrase: `\u0026` is JSON's escape sequence for one `&`. If you copy a passphrase from JSON output, decode it first and use the decoded value, such as `foo&bar`. Do not copy `\u0026` as part of the passphrase. Pulumi uses the exact UTF-8 bytes of the passphrase and does not normalize Unicode, so `foo&bar` and `foo\u0026bar` are different passphrases and produce different encryption keys.

### Container

```bash
podman run -d --name ibmcloud-snc \
        -v ${PWD}:/workspace:z \
        -e IBMCLOUD_API_KEY=XXX \
        -e IC_REGION=eu-de \
        -e IC_ZONE=eu-de-2 \
        quay.io/redhat-developer/mapt:v1.0.0-dev mapt ibmcloud openshift-snc create \
            --project-name ibmcloud-snc \
            --backed-url file:///workspace \
            --conn-details-output /workspace \
            --version 4.22.14 \
            --pull-secret-file /workspace/pull-secret
```

### SSH access

```bash
OUTPUT=/path/to/conn-details-output

ssh -i ${OUTPUT}/id_rsa \
    -o StrictHostKeyChecking=no \
    core@$(cat ${OUTPUT}/host)
```

### Kubernetes access

```bash
OUTPUT=/path/to/conn-details-output

export KUBECONFIG=${OUTPUT}/kubeconfig
oc get nodes
```

## Profiles

Profiles are optional addons installed on the cluster after it is ready. They work identically to the [AWS SNC profiles](../aws/openshift-snc.md#profiles):

```bash
mapt ibmcloud openshift-snc create \
    --version 4.22.14 \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --pull-secret-file /path/to/pull-secret \
    --profile virtualization
```

See the [AWS SNC docs](../aws/openshift-snc.md#profiles) for the full list of available profiles and operator override flags (`--operator-channel`, `--catalog-source`).

## Bare metal servers and nested virtualization

IBM Cloud VPC does not supply the KVM device to a virtual server instance. It supplies the KVM device on bare metal servers only. The `virtualization` profile needs that device, because OpenShift Virtualization starts its virtual machines on it.

Use one of these two options to request a bare metal server:

- Add `--profile virtualization`. The profile requests nested virtualization.
- Add `--nested-virt`.

When the request needs nested virtualization, mapt selects a bare metal profile. The selector reads the profiles from `ListBareMetalServerProfiles` and applies these filters:

| Field | Filter |
|---|---|
| `--cpus` | Minimum core count |
| `--memory` | Minimum memory size |
| `--compute-families` | Prefix of the profile name (for example `cx2`) or of the family name (for example `compute`) |

The selector returns the smallest profile that satisfies the request.

```bash
mapt ibmcloud openshift-snc create \
    --version 4.22.14 \
    --project-name my-snc \
    --backed-url file:///workspace \
    --conn-details-output /tmp/snc \
    --pull-secret-file /path/to/pull-secret \
    --profile virtualization \
    --cpus 96 \
    --memory 384
```

To use a named metal profile, set `--compute-sizes`. A named profile wins over the selection:

```bash
mapt ibmcloud openshift-snc create \
    ... \
    --profile virtualization \
    --compute-sizes cx2-metal-96x192
```

The bare metal server uses the same VPC, subnet, security group and floating IP as a virtual server instance.

### Behaviour of the bare metal path

| Item | Behaviour |
|---|---|
| Capacity | mapt calls `ListBareMetalServerCapacities` before the create. No free capacity gives a clear error. |
| Boot volume | The server boots from its local disks. mapt ignores `--disk-size` and prints a warning. |
| Spot | A bare metal server takes no spot capacity. mapt stops when you set `--spot`. |
| GPUs | A bare metal profile has no GPU field. A request with `--gpus` matches no profile. |

### Cost

A bare metal server costs more than a virtual server instance. Check the [IBM Cloud VPC pricing page](https://www.ibm.com/products/virtual-servers/pricing) before you run the create. Delete the cluster when you no longer need it.

### Verify the KVM device

After the cluster is ready, confirm that a node reports the KVM device:

```bash
kubectl get nodes -o go-template='{{range .items}}{{.metadata.name}} {{index .status.allocatable "devices.kubevirt.io/kvm"}}{{"\n"}}{{end}}'
```

The command prints a value for each node. An empty value means the compute resource is not a bare metal server.

## Destroy

```bash
podman run -d --name ibmcloud-snc \
        -v ${PWD}:/workspace:z \
        -e IBMCLOUD_API_KEY=XXX \
        -e IC_REGION=eu-de \
        quay.io/redhat-developer/mapt:v1.0.0-dev mapt ibmcloud openshift-snc destroy \
            --project-name ibmcloud-snc \
            --backed-url file:///workspace
```
