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
	// The script is templating-free: it takes the domain as an argument so
	// it stays a plain shell file, shellcheck-able and copyable to an
	// instance by hand.
	if !strings.Contains(script, `TARGET_DOMAIN="${1:-}"`) {
		t.Errorf("surgery script does not take the target domain as an argument:\n%s", script)
	}
	if !strings.Contains(script, "trap restore_manifests EXIT") {
		t.Error("surgery script does not restore the parked manifests on every exit route")
	}
	if !strings.Contains(script, "cluster is already running") {
		t.Error("surgery script does not refuse to run on a booted cluster")
	}
	// The surgery must strip the ingress controller status rather than
	// patch it: the operator assigns status.domain only when empty, so
	// stripping makes it derive the domain from the rewritten config.
	if !strings.Contains(script, "del(.status)") {
		t.Error("surgery script does not strip the ingress controller status")
	}
	if !strings.Contains(script, "revert_all") {
		t.Error("surgery script does not revert its edits on failure")
	}
	// The script must fall back to a normal boot on every failure path.
	if got := strings.Count(script, "fail \""); got < 10 {
		t.Errorf("surgery script has only %d fail() guards, best-effort contract broken", got)
	}

	// The invocation must carry the rendered public IP, and must run
	// before kubelet starts, or the API server is up and the immutability
	// is enforced again.
	want := `bash /usr/local/bin/etcd-domain-surgery.sh "apps.192.0.2.10.nip.io" || true`
	surgeryAt, kubeletAt := -1, -1
	for i, cmd := range runcmd {
		if cmd == want && surgeryAt == -1 {
			surgeryAt = i
		}
		if strings.Contains(cmd, "systemctl enable --now kubelet") {
			kubeletAt = i
		}
	}
	if surgeryAt == -1 {
		t.Errorf("runcmd does not invoke the surgery script with the rendered IP, want %q, got %v", want, runcmd)
	}
	if kubeletAt == -1 || surgeryAt > kubeletAt {
		t.Errorf("surgery (runcmd[%d]) must run before kubelet (runcmd[%d])", surgeryAt, kubeletAt)
	}
}

func TestCloudConfigContainsEtcdCert(t *testing.T) {
	runcmd, files := renderCloudConfig(t)

	script, ok := files["/usr/local/bin/etcd-domain-cert.sh"]
	if !ok {
		t.Fatal("etcd-domain-cert.sh is not written by the cloud config")
	}
	// The patches are what allow the cluster to stabilize, so the script
	// must only wait for the API server, never for readiness markers.
	if strings.Contains(script, ".crc-cluster-ready") {
		t.Error("cert script waits for the cluster readiness marker, which its own patches produce")
	}
	if !strings.Contains(script, "defaultCertificate") {
		t.Error("cert script does not wire the router default certificate")
	}
	// Status alignment lives in the surgery now (stripped pre-boot); the
	// cert script must not write another controller's status.
	if strings.Contains(script, "subresource=status") {
		t.Error("cert script writes the ingress controller status, which the surgery strips instead")
	}

	// The cert step needs the live API, so it must run after kubelet.
	want := `bash /usr/local/bin/etcd-domain-cert.sh || true`
	certAt, kubeletAt := -1, -1
	for i, cmd := range runcmd {
		if cmd == want && certAt == -1 {
			certAt = i
		}
		if strings.Contains(cmd, "systemctl enable --now kubelet") {
			kubeletAt = i
		}
	}
	if certAt == -1 {
		t.Errorf("runcmd does not invoke the cert script with the rendered IP, want %q, got %v", want, runcmd)
	}
	if kubeletAt == -1 || certAt < kubeletAt {
		t.Errorf("cert wiring (runcmd[%d]) must run after kubelet (runcmd[%d])", certAt, kubeletAt)
	}
}
