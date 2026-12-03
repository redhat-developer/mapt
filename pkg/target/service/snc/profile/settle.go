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
		settled, pending, err := poolsSettled(ctx, dc)
		switch {
		case err != nil:
			logging.Debugf("waiting for MachineConfigPools: %v", err)
		case settled:
			return nil
		default:
			logging.Debugf("waiting for MachineConfigPools: %v", pending)
		}
		time.Sleep(settlePollInterval)
	}
}

// waitForStableBootID waits until every node is Ready, every MachineConfigPool is
// settled, and every node keeps the same bootID for stableWindow.
//
// The pool check runs again on every pass: a rollout can start after the pools
// settle once, and the node bootID does not move until that rollout reboots it. A
// pool that is not settled restarts the window.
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
		settled, pending, err := poolsSettled(ctx, dc)
		if err != nil {
			logging.Debugf("waiting for MachineConfigPools: %v", err)
			since = map[string]time.Time{}
		} else if !settled {
			logging.Debugf("a machine config rollout started again: %v", pending)
			since = map[string]time.Time{}
		} else if ids, ready := listBootIDs(ctx, dc); ready {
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

// poolsSettled reports whether the cluster has a MachineConfigPool and every pool
// reports Updated=True and Updating=False. The second value names the pools that
// are not settled.
func poolsSettled(ctx context.Context, dc dynamic.Interface) (bool, []string, error) {
	pools, err := dc.Resource(machineConfigPoolGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return false, nil, err
	}
	if len(pools.Items) == 0 {
		return false, nil, nil
	}
	pending := pendingPools(pools.Items)
	return len(pending) == 0, pending, nil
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

// listBootIDs returns the bootID of every node. It returns false when a node is not
// Ready or reports no bootID, or when the call fails.
func listBootIDs(ctx context.Context, dc dynamic.Interface) ([]string, bool) {
	nodes, err := dc.Resource(nodeGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		logging.Debugf("waiting for nodes: %v", err)
		return nil, false
	}
	return bootIDs(nodes.Items)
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
