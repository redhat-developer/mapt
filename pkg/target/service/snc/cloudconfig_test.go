package snc

import (
	"encoding/base64"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func renderCloudConfig(t *testing.T) (runcmd []string, files map[string]string) {
	t.Helper()
	ccB64, err := CloudConfig(DataValues{
		Username:                 "core",
		PubKey:                   "ssh-rsa AAAATEST",
		PublicIP:                 "192.0.2.10",
		SSMPullSecretName:        "ps",
		SSMKubeAdminPasswordName: "ka",
		SSMDeveloperPasswordName: "dv",
	})
	if err != nil {
		t.Fatalf("render cloud config: %v", err)
	}
	rendered, err := base64.StdEncoding.DecodeString(*ccB64)
	if err != nil {
		t.Fatalf("decode rendered cloud config: %v", err)
	}
	if strings.Contains(string(rendered), "{{") {
		t.Errorf("rendered cloud config still contains template markers:\n%s", rendered)
	}
	var config struct {
		RunCmd     []string `yaml:"runcmd"`
		WriteFiles []struct {
			Path    string `yaml:"path"`
			Content string `yaml:"content"`
		} `yaml:"write_files"`
	}
	if err := yaml.Unmarshal(rendered, &config); err != nil {
		t.Fatalf("parse rendered cloud config: %v", err)
	}
	files = make(map[string]string)
	for _, f := range config.WriteFiles {
		files[f.Path] = f.Content
	}
	return config.RunCmd, files
}

func TestCloudConfigContainsEtcdSurgery(t *testing.T) {
	runcmd, files := renderCloudConfig(t)

	script, ok := files["/usr/local/bin/etcd-domain-surgery.sh"]
	if !ok {
		t.Fatal("etcd-domain-surgery.sh is not written by the cloud config")
	}
	if !strings.Contains(script, `TARGET_DOMAIN="apps.192.0.2.10.nip.io"`) {
		t.Errorf("surgery script does not target the rendered public IP:\n%s", script)
	}
	// The script must fall back to a normal boot on every failure path.
	if got := strings.Count(script, "fail \""); got < 10 {
		t.Errorf("surgery script has only %d fail() guards, best-effort contract broken", got)
	}
	if !strings.Contains(script, "restore_manifests") {
		t.Error("surgery script does not restore the parked manifests")
	}

	// The surgery must run before kubelet starts, or the API server is up
	// and the immutability is enforced again.
	surgeryAt, kubeletAt := -1, -1
	for i, cmd := range runcmd {
		if strings.Contains(cmd, "etcd-domain-surgery.sh") && surgeryAt == -1 {
			surgeryAt = i
		}
		if strings.Contains(cmd, "systemctl enable --now kubelet") {
			kubeletAt = i
		}
	}
	if surgeryAt == -1 || kubeletAt == -1 || surgeryAt > kubeletAt {
		t.Errorf("surgery (runcmd[%d]) must run before kubelet (runcmd[%d])", surgeryAt, kubeletAt)
	}
}
