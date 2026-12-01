package snc

import (
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/redhat-developer/mapt/pkg/util/file"
)

func renderCloudConfig(t *testing.T, data DataValues) map[string]string {
	t.Helper()
	rendered, err := file.Template(data, string(CloudConfigFile))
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
	return contents
}

func TestCloudConfigWithoutDNSSuffix(t *testing.T) {
	contents := renderCloudConfig(t, DataValues{
		Username: "core",
		PubKey:   "ssh-rsa AAAATEST",
		PublicIP: "192.0.2.1",
	})
	if _, ok := contents["/opt/crc/dns-suffix"]; ok {
		t.Error("dns-suffix file should not be written when no suffix is set")
	}
}

func TestCloudConfigWithDNSSuffix(t *testing.T) {
	contents := renderCloudConfig(t, DataValues{
		Username:  "core",
		PubKey:    "ssh-rsa AAAATEST",
		PublicIP:  "192.0.2.1",
		DNSSuffix: "sslip.io",
	})
	if got := contents["/opt/crc/dns-suffix"]; got != "sslip.io" {
		t.Errorf("dns-suffix file content = %q, want %q", got, "sslip.io")
	}
}
