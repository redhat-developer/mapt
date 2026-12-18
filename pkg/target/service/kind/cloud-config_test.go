package kind

import (
	"encoding/base64"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseExtraPortMappings(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []PortMapping
		wantErr  bool
	}{
		{
			name:     "empty string",
			input:    "",
			expected: []PortMapping{},
			wantErr:  false,
		},
		{
			name:  "single port mapping",
			input: `[{"containerPort": 8080, "hostPort": 8080, "protocol": "TCP"}]`,
			expected: []PortMapping{
				{ContainerPort: 8080, HostPort: 8080, Protocol: "TCP"},
			},
			wantErr: false,
		},
		{
			name:  "multiple port mappings",
			input: `[{"containerPort": 8080, "hostPort": 8080, "protocol": "TCP"}, {"containerPort": 9090, "hostPort": 9090, "protocol": "UDP"}]`,
			expected: []PortMapping{
				{ContainerPort: 8080, HostPort: 8080, Protocol: "TCP"},
				{ContainerPort: 9090, HostPort: 9090, Protocol: "UDP"},
			},
			wantErr: false,
		},
		{
			name:     "invalid JSON",
			input:    `[{"containerPort": 8080, "hostPort": 8080, "protocol": "TCP"`,
			expected: nil,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseExtraPortMappings(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseExtraPortMappings() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && len(got) != len(tt.expected) {
				t.Errorf("ParseExtraPortMappings() got %d port mappings, expected %d", len(got), len(tt.expected))
				return
			}
			for i, mapping := range got {
				if i < len(tt.expected) {
					if mapping.ContainerPort != tt.expected[i].ContainerPort ||
						mapping.HostPort != tt.expected[i].HostPort ||
						mapping.Protocol != tt.expected[i].Protocol {
						t.Errorf("ParseExtraPortMappings() got %+v, expected %+v", mapping, tt.expected[i])
					}
				}
			}
		})
	}
}

// TestCloudConfigUsesAbsoluteKubeconfigPath guards against a regression where
// the cloud config writes or reads the kubeconfig with a relative path.
// cloud-init can run the runcmd commands from any working directory, so a
// relative path leaves kubectl without a cluster and the provisioning fails.
func TestCloudConfigUsesAbsoluteKubeconfigPath(t *testing.T) {
	ccB64, err := (&CloudConfigArgs{
		Arch:        X86_64,
		KindVersion: "v0.33.0",
		KindImage:   "kindest/node:v1.37.0",
		PublicIP:    "192.0.2.10",
		Username:    "fedora",
	}).CloudConfig()
	if err != nil {
		t.Fatalf("CloudConfig() error = %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(*ccB64)
	if err != nil {
		t.Fatalf("the cloud config is not valid base64: %v", err)
	}
	cc := string(raw)

	for _, relative := range []string{"> kubeconfig", "--kubeconfig kubeconfig", "eval $cmdKubeconfig"} {
		if strings.Contains(cc, relative) {
			t.Errorf("the cloud config uses the relative kubeconfig path %q", relative)
		}
	}
	for _, required := range []string{"KUBECONFIG_FILE=/kubeconfig", "MAX_WAIT", "podman logs"} {
		if !strings.Contains(cc, required) {
			t.Errorf("the cloud config does not contain %q", required)
		}
	}
	// cloud-init can run the runcmd commands with /bin/sh (dash). The variable
	// SECONDS is a bash extension. With dash the value is empty and a timer
	// based on it never expires.
	if strings.Contains(cc, "SECONDS") {
		t.Error("the cloud config uses SECONDS: the timeout does not work with /bin/sh (dash)")
	}
	// Every kubectl call needs a request timeout. The default value is 0, so a
	// call to an API server that does not answer blocks the loop. The loop
	// then never reaches its elapsed-time check.
	lines := strings.Split(cc, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "kubectl ") || strings.Contains(line, "--request-timeout") {
			continue
		}
		timed := false
		for j := i + 1; j < len(lines) && j <= i+2; j++ {
			if strings.Contains(lines[j], "--request-timeout") {
				timed = true
				break
			}
		}
		if !timed {
			t.Errorf("the kubectl call on line %d has no --request-timeout", i+1)
		}
	}
	if err := yaml.Unmarshal(raw, &map[string]any{}); err != nil {
		t.Errorf("the cloud config is not valid YAML: %v", err)
	}
}

func TestKubectlVersion(t *testing.T) {
	tests := []struct {
		image   string
		want    string
		wantErr bool
	}{
		{image: "kindest/node:v1.32.11@sha256:5fc52d52a7b9574015299724bd68f183702956aa4a2116ae75a63cb574b35af8", want: "v1.32.11"},
		{image: "kindest/node:v1.37.0", want: "v1.37.0"},
		{image: "registry.example.com:5000/kindest/node:v1.30.13", want: "v1.30.13"},
		{image: "kindest/node", wantErr: true},
		{image: "registry.example.com:5000/kindest/node", wantErr: true},
		{image: "kindest/node:latest", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.image, func(t *testing.T) {
			got, err := (&CloudConfigArgs{KindImage: tt.image}).KubectlVersion()
			if (err != nil) != tt.wantErr {
				t.Fatalf("KubectlVersion() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("KubectlVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCloudConfigInstallsKubectlOfTheNodeImage checks that the kubectl client
// follows the Kubernetes version of the cluster (--version), not the latest
// kubectl packaged by Fedora.
func TestCloudConfigInstallsKubectlOfTheNodeImage(t *testing.T) {
	for _, k8s := range []string{"v1.32", "v1.37"} {
		images := KindK8sVersions[k8s]
		ccB64, err := (&CloudConfigArgs{
			Arch:        Arm64,
			KindVersion: images.KindVersion,
			KindImage:   images.KindImage,
			PublicIP:    "192.0.2.10",
			Username:    "fedora",
		}).CloudConfig()
		if err != nil {
			t.Fatalf("CloudConfig() error = %v", err)
		}
		raw, err := base64.StdEncoding.DecodeString(*ccB64)
		if err != nil {
			t.Fatalf("the cloud config is not valid base64: %v", err)
		}
		cc := string(raw)
		version, _ := (&CloudConfigArgs{KindImage: images.KindImage}).KubectlVersion()
		want := "https://dl.k8s.io/release/" + version + "/bin/linux/arm64/kubectl"
		if !strings.Contains(cc, want) {
			t.Errorf("%s: the cloud config does not download %s", k8s, want)
		}
		for _, unpinned := range []string{"dnf install -y podman kubectl", "stable.txt"} {
			if strings.Contains(cc, unpinned) {
				t.Errorf("%s: the cloud config installs an unpinned kubectl (%q)", k8s, unpinned)
			}
		}
	}
}

func TestCloudConfigFailsWithoutKubectlVersion(t *testing.T) {
	if _, err := (&CloudConfigArgs{KindImage: "kindest/node"}).CloudConfig(); err == nil {
		t.Error("CloudConfig() did not fail for a kind image without a version tag")
	}
}
