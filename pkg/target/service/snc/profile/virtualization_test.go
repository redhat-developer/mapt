package profile

import (
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAutopilotDisabledResourcesValue checks the annotation value that the
// virtualization profile sets on the HyperConverged resource. The platform
// autopilot matches the rendered resource with an exact kind and a glob name, so
// the test applies the same rule.
func TestAutopilotDisabledResourcesValue(t *testing.T) {
	type rule struct {
		Kind      string `yaml:"kind"`
		Namespace string `yaml:"namespace"`
		Name      string `yaml:"name"`
	}
	var rules []rule
	if err := yaml.Unmarshal([]byte(autopilotDisabledResourcesValue), &rules); err != nil {
		t.Fatalf("the annotation value is not valid YAML: %v", err)
	}
	if len(rules) != 3 {
		t.Fatalf("got %d rules, want 3", len(rules))
	}

	excluded := func(kind, name string) bool {
		for _, r := range rules {
			if r.Kind != kind {
				continue
			}
			if matched, _ := filepath.Match(r.Name, name); matched {
				return true
			}
		}
		return false
	}

	for _, want := range []string{
		"99-openshift-machineconfig-master-psi-karg",
		"99-openshift-machineconfig-worker-psi-karg",
		"90-worker-swap-online",
	} {
		if !excluded("MachineConfig", want) {
			t.Errorf("%s is not excluded", want)
		}
	}

	// A MachineConfig from the image or from the machine config operator must stay.
	for _, keep := range []string{
		"99-openshift-machineconfig-master-console",
		"99-master-ssh",
		"90-worker-kubelet-perf",
	} {
		if excluded("MachineConfig", keep) {
			t.Errorf("%s is excluded, but the cluster needs it", keep)
		}
	}

	// The same name in another kind must stay, because the kind match is exact.
	if excluded("KubeletConfig", "90-worker-swap-online") {
		t.Error("the rule matches another kind with the same name")
	}
}
