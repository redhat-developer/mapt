# Networking modes

All IBM Cloud VPC targets (`openshift-snc`, `kind`, `ibm-z`, `ibm-gaudi`) support the same three networking modes, selected by the `--vpc-id`, `--subnet-id` and `--subnet-cidr` flags:

| | Default (no flags) | `--vpc-id` (+ optional `--subnet-cidr`) | `--subnet-id` |
|---|---|---|---|
| VPC | created | reused | discovered from the subnet |
| Zone | `IC_ZONE` | `IC_ZONE` | discovered from the subnet; `IC_ZONE` optional, must match when set |
| Subnet | created (`10.0.2.0/24` in `10.0.0.0/16`) | created, explicit CIDR (default `10.0.2.0/24`) | reused |
| Public gateway | created and attached | not created | not created, not attached |
| Security group + floating IP | created | created | created |
| Destroyed by mapt | everything | subnet, security group, floating IP | security group and floating IP only |

mapt never modifies or destroys externally managed network resources: a reused VPC or subnet is resolved through a Pulumi data-source lookup, which is never torn down.

## Flag validation

The flag combinations are validated before the deployment starts:

- `--subnet-cidr` requires `--vpc-id`
- `--subnet-cidr` cannot be combined with `--subnet-id`
- `--vpc-id` cannot be combined with `--subnet-id` (the VPC is discovered from the subnet)

Cloud-dependent checks — the subnet must exist, and a set `IC_ZONE` must match the subnet's zone — run when the stack starts.

## Connectivity requirements per mode

The floating IP bound to the instance's primary network interface carries the public connectivity (SSH, Kubernetes API) in every mode.

- **Default**: no requirements. mapt creates its own VPC with a public gateway and a floating IP.
- **`--vpc-id`**: the VPC must have free address space for the subnet — pass `--subnet-cidr` when `10.0.2.0/24` is already in use. No public gateway is created or attached: real VPCs typically have a public gateway in every zone already, and IBM Cloud allows only one per zone per VPC.
- **`--subnet-id`**: the subnet must exist and the VPC must allow floating IPs in its zones. For private connectivity (e.g. reaching corporate networks over a Transit Gateway), use a subnet in a VPC attached to the transit gateway — the instance inherits the subnet's routing.

## Examples

```bash
# Default: everything is created (IC_ZONE required)
mapt ibmcloud <target> create ... 

# Reuse a VPC, create a subnet with an explicit CIDR
mapt ibmcloud <target> create ... --vpc-id <vpc-id> --subnet-cidr 10.40.2.0/24

# Reuse a subnet (IC_ZONE optional)
mapt ibmcloud <target> create ... --subnet-id <subnet-id>
```
