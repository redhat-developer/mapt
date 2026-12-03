package profile

import (
	"fmt"
	"time"

	"github.com/pulumi/pulumi-kubernetes/sdk/v4/go/kubernetes/apiextensions"
	metav1 "github.com/pulumi/pulumi-kubernetes/sdk/v4/go/kubernetes/meta/v1"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	cnvNamespace = "openshift-cnv"

	// autopilotDisabledResources tells the Virtualization platform autopilot to
	// create none of the resources below.
	//
	// The CNV operator installs the autopilot, and the autopilot keeps the platform
	// tuning in MachineConfigs. A MachineConfig change rolls the pool, a kernel
	// argument change reboots the node, and SNC runs a single node, so the API
	// server goes away with the reboot.
	//
	// The psi configs add the kernel argument psi=1 for the load aware descheduler.
	// This profile installs no Kube Descheduler Operator. The autopilot 4.22 release
	// gates both configs on the KubeDescheduler CRD, so a 4.22 cluster never gets
	// them. The 5.0 release removed the gate on purpose, to avoid a day-2 reboot
	// when an administrator installs the descheduler later. The 5.0 cluster then
	// takes the kernel argument, and the node reboots minutes after HyperConverged
	// reports Available. See https://github.com/redhat-developer/mapt/issues/1003
	//
	// The swap config needs a pre-provisioned swap device. SNC provides none.
	//
	// A consumer that needs swap or the load aware descheduler must remove the
	// matching entry before it installs CNV.
	autopilotDisabledResources = "platform.kubevirt.io/disabled-resources"

	autopilotDisabledResourcesValue = `- kind: MachineConfig
  name: 99-openshift-machineconfig-master-psi-karg
- kind: MachineConfig
  name: 99-openshift-machineconfig-worker-psi-karg
- kind: MachineConfig
  name: 90-worker-swap-online
`
)

var (
	hcoGVR = schema.GroupVersionResource{
		Group:    "hco.kubevirt.io",
		Version:  "v1beta1",
		Resource: "hyperconvergeds",
	}
)

func deployVirtualization(ctx *pulumi.Context, args *DeployArgs) (pulumi.Resource, error) {
	goCtx := ctx.Context()
	rn := func(suffix string) string {
		return fmt.Sprintf("%s-virt-%s", args.Prefix, suffix)
	}

	// Install the CNV operator
	csvReady, err := installOperator(ctx, args, operatorInstall{
		resourcePrefix: rn(""),
		namespace:      cnvNamespace,
		ogName:         "kubevirt-hyperconverged-group",
		ogTargetNS:     []string{cnvNamespace},
		subName:        "hco-operatorhub",
		packageName:    "kubevirt-hyperconverged",
		csvPrefix:      "kubevirt-hyperconverged-operator",
	})
	if err != nil {
		return nil, err
	}

	// Create HyperConverged CR — the Name depends on the CSV wait completing.
	hcoName := csvReady.ApplyT(func(_ string) string {
		return "kubevirt-hyperconverged"
	}).(pulumi.StringOutput)

	hco, err := apiextensions.NewCustomResource(ctx, rn("hco"),
		&apiextensions.CustomResourceArgs{
			ApiVersion: pulumi.String("hco.kubevirt.io/v1beta1"),
			Kind:       pulumi.String("HyperConverged"),
			Metadata: &metav1.ObjectMetaArgs{
				Name:      hcoName,
				Namespace: pulumi.String(cnvNamespace),
				Annotations: pulumi.StringMap{
					autopilotDisabledResources: pulumi.String(autopilotDisabledResourcesValue),
				},
			},
		},
		args.k8sOpts()...)
	if err != nil {
		return nil, err
	}

	// Wait for HyperConverged to be ready
	hcoReady := pulumi.All(hco.ID(), args.Kubeconfig).ApplyT(
		func(allArgs []interface{}) (string, error) {
			kc := allArgs[1].(string)
			if err := waitForCRCondition(goCtx, kc, hcoGVR,
				cnvNamespace, "kubevirt-hyperconverged",
				"", "Available", "True", 20*time.Minute, false); err != nil {
				return "", fmt.Errorf("waiting for HyperConverged: %w", err)
			}
			return "ready", nil
		}).(pulumi.StringOutput)

	ctx.Export("hcoReady", hcoReady)

	// The exclusion above removes the MachineConfigs that reboot the node today. This
	// wait protects against a MachineConfig that a later autopilot release adds, so
	// this profile never returns a cluster that is about to restart. It starts after
	// HyperConverged is Available: the autopilot creates the MachineConfigs only
	// after that condition.
	clusterSettled := pulumi.All(hco.ID(), args.Kubeconfig, hcoReady).ApplyT(
		func(allArgs []interface{}) (string, error) {
			kc := allArgs[1].(string)
			if err := waitForClusterSettled(goCtx, kc, 40*time.Minute, 2*time.Minute); err != nil {
				return "", fmt.Errorf("waiting for the cluster to settle: %w", err)
			}
			return "settled", nil
		}).(pulumi.StringOutput)

	ctx.Export("clusterSettled", clusterSettled)

	return hco, nil
}
