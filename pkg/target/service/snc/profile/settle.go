package profile

import (
	"context"
	"fmt"
	"time"

	logging "github.com/redhat-developer/mapt/pkg/util/logging"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

// settlePollInterval is the time between two reads of the cluster state.
const settlePollInterval = 15 * time.Second

var (
	machineConfigPoolGVR = schema.GroupVersionResource{
		Group:    "machineconfiguration.openshift.io",
		Version:  "v1",
		Resource: "machineconfigpools",
	}
	nodeGVR = schema.GroupVersionResource{
		Version:  "v1",
		Resource: "nodes",
	}
)

// waitForClusterSettled blocks until the cluster has no machine config rollout in
// flight and every node has kept the same bootID for stableWindow.
//
// An operator that a profile installs can create MachineConfigs after it reports
// ready. A new kernel argument in a MachineConfig reboots the node, and the API
// server goes away with it. A consumer that connects right after the profile
// install then loses the cluster. See
// https://github.com/redhat-developer/mapt/issues/1003
func waitForClusterSettled(ctx context.Context, kubeconfig string,
	timeout, stableWindow time.Duration) error {
	cfg, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeconfig))
	if err != nil {
		return fmt.Errorf("building REST config: %w", err)
	}
	dc, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return fmt.Errorf("creating dynamic client: %w", err)
	}
	deadline := time.Now().Add(timeout)
	if err := waitForMachineConfigPoolsSettled(ctx, dc, deadline); err != nil {
		return err
	}
	return waitForStableBootID(ctx, dc, stableWindow, deadline)
}

// waitForMachineConfigPoolsSettled waits until every MachineConfigPool reports
// Updated=True and Updating=False.
func waitForMachineConfigPoolsSettled(ctx context.Context, dc dynamic.Interface,
	deadline time.Time) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf(
				"timed out waiting for the MachineConfigPools to report Updated=True and Updating=False")
		}
		pools, err := dc.Resource(machineConfigPoolGVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			logging.Debugf("waiting for MachineConfigPools: %v", err)
		} else if len(pools.Items) > 0 {
			pending := pendingPools(pools.Items)
			if len(pending) == 0 {
				return nil
			}
			logging.Debugf("waiting for MachineConfigPools: %v", pending)
		}
		time.Sleep(settlePollInterval)
	}
}

// pendingPools returns the names of the pools that are not settled yet.
func pendingPools(items []unstructured.Unstructured) []string {
	pending := make([]string, 0, len(items))
	for i := range items {
		pool := &items[i]
		if matchesCondition(pool, "", "Updated", "True") &&
			matchesCondition(pool, "", "Updating", "False") {
			continue
		}
		pending = append(pending, pool.GetName())
	}
	return pending
}

// waitForStableBootID waits until every node is Ready and keeps the same bootID
// for stableWindow. A rollout that starts after the pools report settled moves the
// bootID, so the wait starts again for that node.
func waitForStableBootID(ctx context.Context, dc dynamic.Interface,
	stableWindow time.Duration, deadline time.Time) error {
	since := map[string]time.Time{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now := time.Now()
		if now.After(deadline) {
			return fmt.Errorf("timed out waiting for a stable node bootID")
		}
		nodes, err := dc.Resource(nodeGVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			logging.Debugf("waiting for nodes: %v", err)
		} else if ids, ready := bootIDs(nodes.Items); ready {
			seen := make(map[string]time.Time, len(ids))
			for _, id := range ids {
				first, ok := since[id]
				if !ok {
					first = now
				}
				seen[id] = first
			}
			since = seen
			if stableFor(seen, stableWindow, now) {
				return nil
			}
		}
		time.Sleep(settlePollInterval)
	}
}

// bootIDs returns the bootID of every node. It returns false when a node is not
// Ready or reports no bootID.
func bootIDs(items []unstructured.Unstructured) ([]string, bool) {
	if len(items) == 0 {
		return nil, false
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		node := &items[i]
		if !matchesCondition(node, "", "Ready", "True") {
			return nil, false
		}
		id, found, err := unstructured.NestedString(node.Object, "status", "nodeInfo", "bootID")
		if err != nil || !found || id == "" {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

// stableFor reports whether every bootID was seen at or before now-window.
func stableFor(seen map[string]time.Time, window time.Duration, now time.Time) bool {
	if len(seen) == 0 {
		return false
	}
	for _, first := range seen {
		if now.Sub(first) < window {
			return false
		}
	}
	return true
}
