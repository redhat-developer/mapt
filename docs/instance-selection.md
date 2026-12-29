# Instance Selection based on hardware specification

## Overview

With `mapt` users can select the type of instance to create on the cloud provider by providing its specification, i.e CPUs count, CPU architecture, Memory size
and support for nested virtualization.

There are flags `--cpus`, `--memory`, `--arch` and `--nested-virt` for most of the `mapt <provider> <profile | os> create` except `mac` and `windows` OS for AWS
and `aks` profile for Azure.

The flags also have sensible default values, if an instance type satisfying the requested hardware specs is not offered by the provider, it'll use the default
values to create a machine.

## Nested virtualization on IBM Cloud

An IBM Cloud VPC virtual server instance cannot supply the KVM device to the guest. For the `ibmcloud openshift-snc` target, `--nested-virt` selects a bare metal profile. See the [IBM Cloud SNC docs](ibmcloud/openshift-snc.md#bare-metal-servers-and-nested-virtualization).

## Spot capacity on Azure

With `--spot`, the RHEL, RHEL AI, Fedora, Ubuntu, Windows and Kind targets on Azure rank the matching sizes across locations by price, within the eviction tolerance. If Azure has no capacity for the best option, or its spot price went over the max price, `mapt` destroys what was created and tries the next option, up to 5 in total. Each skipped option is logged as a warning.

This only happens on a new stack. If the stack already exists, only the best option is tried and nothing is destroyed. AKS also tries a single option.

## Creating a fedora VM on AWS with user provided specs

As an example we can use the `--cpus`, `--arch` and `--memory` flags with the `mapt aws fedora create` command to create an arm machine with 8 cpus and 64GB of RAM:
```
$ mapt aws fedora create --spot \
    --arch arm64 \
    --cpus 8 --memory 64 \
    --project-name aws-mapt-fedora-test \
    --backed-url file:///home/mapt/workspace \
    --conn-details-output /tmp/fedora
```
