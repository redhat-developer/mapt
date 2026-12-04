package snc

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	apiSNC "github.com/redhat-developer/mapt/pkg/target/service/snc"
	"github.com/redhat-developer/mapt/pkg/util/file"
)

func TestCloudConfigQuotesPasswordValues(t *testing.T) {
	data := dataValues{
		Username:          "core",
		PubKey:            "ssh-rsa AAAATEST",
		PublicIP:          "192.0.2.1",
		PullSecretB64:     "cHJ1bGxlcnNlY3JldA==",
		KubeAdminPassword: "!admin-password",
		DeveloperPassword: "!developer-password",
	}

	rendered, err := file.Template(data, string(cloudConfigTemplate))
	if err != nil {
		t.Fatalf("render cloud config: %v", err)
	}

	var config struct {
		WriteFiles []struct {
			Path    string `yaml:"path"`
			Content string `yaml:"content"`
		} `yaml:"write_files"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &config); err != nil {
		t.Fatalf("parse rendered cloud config: %v", err)
	}

	contents := make(map[string]string)
	for _, writeFile := range config.WriteFiles {
		contents[writeFile.Path] = writeFile.Content
	}
	if contents["/opt/crc/pass_kubeadmin"] != data.KubeAdminPassword {
		t.Errorf("kubeadmin password was not preserved: %q", contents["/opt/crc/pass_kubeadmin"])
	}
	if contents["/opt/crc/pass_developer"] != data.DeveloperPassword {
		t.Errorf("developer password was not preserved: %q", contents["/opt/crc/pass_developer"])
	}
}

func TestCloudConfigContainsEtcdSurgery(t *testing.T) {
	data := dataValues{
		Username:          "core",
		PubKey:            "ssh-rsa AAAATEST",
		PublicIP:          "192.0.2.1",
		PullSecretB64:     "cHJ1bGxlcnNlY3JldA==",
		KubeAdminPassword: "!admin-password",
		DeveloperPassword: "!developer-password",
		EtcdSurgeryScript: apiSNC.EtcdSurgeryScript(),
	}

	rendered, err := file.Template(data, string(cloudConfigTemplate))
	if err != nil {
		t.Fatalf("render cloud config: %v", err)
	}

	var config struct {
		RunCmd     []string `yaml:"runcmd"`
		WriteFiles []struct {
			Path    string `yaml:"path"`
			Content string `yaml:"content"`
		} `yaml:"write_files"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &config); err != nil {
		t.Fatalf("parse rendered cloud config: %v", err)
	}
	contents := make(map[string]string)
	for _, writeFile := range config.WriteFiles {
		contents[writeFile.Path] = writeFile.Content
	}
	if script, ok := contents["/usr/local/bin/etcd-domain-surgery.sh"]; !ok {
		t.Fatal("etcd-domain-surgery.sh is not written by the cloud config")
	} else if !strings.Contains(script, `TARGET_DOMAIN="${1:-}"`) {
		t.Errorf("surgery script does not take the target domain as an argument:\n%s", script)
	}

	// The invocation must carry the floating IP and run before kubelet.
	want := `bash /usr/local/bin/etcd-domain-surgery.sh "apps.192.0.2.1.nip.io" || true`
	surgeryAt, kubeletAt := -1, -1
	for i, cmd := range config.RunCmd {
		if cmd == want && surgeryAt == -1 {
			surgeryAt = i
		}
		if strings.Contains(cmd, "systemctl enable --now kubelet") {
			kubeletAt = i
		}
	}
	if surgeryAt == -1 {
		t.Errorf("runcmd does not invoke the surgery script with the floating IP, want %q, got %v", want, config.RunCmd)
	}
	if kubeletAt == -1 || surgeryAt > kubeletAt {
		t.Errorf("surgery (runcmd[%d]) must run before kubelet (runcmd[%d])", surgeryAt, kubeletAt)
	}
}

func TestCloudConfigContainsEtcdCert(t *testing.T) {
	data := dataValues{
		Username:          "core",
		PubKey:            "ssh-rsa AAAATEST",
		PublicIP:          "192.0.2.1",
		PullSecretB64:     "cHJ1bGxlcnNlY3JldA==",
		KubeAdminPassword: "!admin-password",
		DeveloperPassword: "!developer-password",
		EtcdSurgeryScript: apiSNC.EtcdSurgeryScript(),
		EtcdCertScript:    apiSNC.EtcdCertScript(),
	}

	rendered, err := file.Template(data, string(cloudConfigTemplate))
	if err != nil {
		t.Fatalf("render cloud config: %v", err)
	}

	var config struct {
		RunCmd     []string `yaml:"runcmd"`
		WriteFiles []struct {
			Path    string `yaml:"path"`
			Content string `yaml:"content"`
		} `yaml:"write_files"`
	}
	if err := yaml.Unmarshal([]byte(rendered), &config); err != nil {
		t.Fatalf("parse rendered cloud config: %v", err)
	}
	contents := make(map[string]string)
	for _, writeFile := range config.WriteFiles {
		contents[writeFile.Path] = writeFile.Content
	}
	if _, ok := contents["/usr/local/bin/etcd-domain-cert.sh"]; !ok {
		t.Fatal("etcd-domain-cert.sh is not written by the cloud config")
	}

	certAt, kubeletAt := -1, -1
	want := `bash /usr/local/bin/etcd-domain-cert.sh "apps.192.0.2.1.nip.io" || true`
	for i, cmd := range config.RunCmd {
		if cmd == want && certAt == -1 {
			certAt = i
		}
		if strings.Contains(cmd, "systemctl enable --now kubelet") {
			kubeletAt = i
		}
	}
	if certAt == -1 {
		t.Errorf("runcmd does not invoke the cert script with the floating IP, want %q, got %v", want, config.RunCmd)
	}
	if kubeletAt == -1 || certAt < kubeletAt {
		t.Errorf("cert wiring (runcmd[%d]) must run after kubelet (runcmd[%d])", certAt, kubeletAt)
	}
}
