package snc

import (
	"strings"
	"testing"
)

func kubeconfigWithServer(server string) string {
	return `apiVersion: v1
clusters:
- cluster:
    insecure-skip-tls-verify: true
    server: ` + server + `
  name: crc
contexts:
- context:
    cluster: crc
    namespace: default
    user: admin
  name: admin
current-context: admin
kind: Config
users:
- name: admin
  user:
    client-certificate-data: REDACTED
    client-key-data: REDACTED
`
}

func TestRewriteAPIServerURL(t *testing.T) {
	const ip = "192.0.2.10"
	tests := []struct {
		name      string
		server    string
		dnsSuffix string
		want      string
	}{
		{
			name:   "bundle left the internal address",
			server: "https://api.crc.testing:6443",
			want:   "https://api.192.0.2.10.nip.io:6443",
		},
		{
			name:   "bundle already rewrote it to the external nip.io address",
			server: "https://api.192.0.2.10.nip.io:6443",
			want:   "https://api.192.0.2.10.nip.io:6443",
		},
		{
			// The case crc-org/snc#1287 is about: the cluster is on the
			// custom suffix but the bundle wrote nip.io anyway.
			name:      "bundle ignored the configured suffix",
			server:    "https://api.192.0.2.10.nip.io:6443",
			dnsSuffix: "sslip.io",
			want:      "https://api.192.0.2.10.sslip.io:6443",
		},
		{
			name:      "bundle already honoured the configured suffix",
			server:    "https://api.192.0.2.10.sslip.io:6443",
			dnsSuffix: "sslip.io",
			want:      "https://api.192.0.2.10.sslip.io:6443",
		},
		{
			name:      "internal address with a custom suffix",
			server:    "https://api.crc.testing:6443",
			dnsSuffix: "nip.example.com",
			want:      "https://api.192.0.2.10.nip.example.com:6443",
		},
		{
			name:   "non default port",
			server: "https://api.crc.testing:443",
			want:   "https://api.192.0.2.10.nip.io:6443",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RewriteAPIServerURL(kubeconfigWithServer(tt.server), ip, tt.dnsSuffix)
			if !strings.Contains(got, "server: "+tt.want+"\n") {
				t.Errorf("server not rewritten to %q, got:\n%s", tt.want, got)
			}
			if !strings.Contains(got, "REDACTED") {
				t.Error("rewrite dropped the rest of the kubeconfig")
			}
		})
	}
}

// api-int is a different host and must survive untouched, otherwise a
// kubeconfig naming the internal endpoint would be silently repointed.
func TestRewriteAPIServerURLLeavesAPIIntAlone(t *testing.T) {
	in := "server: https://api-int.crc.testing:6443\n"
	if got := RewriteAPIServerURL(in, "192.0.2.10", ""); got != in {
		t.Errorf("api-int was rewritten: %q", got)
	}
}

func TestValidateDNSSuffix(t *testing.T) {
	tests := []struct {
		name    string
		version string
		suffix  string
		wantErr bool
	}{
		{name: "no suffix is always valid", version: "4.21.0", suffix: ""},
		{name: "supported version", version: "4.22.14", suffix: "sslip.io"},
		{name: "major version", version: "5.0.0", suffix: "sslip.io"},
		{name: "autodetected version", version: "", suffix: "sslip.io"},
		{name: "default aws version is too old", version: "4.21.0", suffix: "sslip.io", wantErr: true},
		{name: "short version below minimum", version: "4.21", suffix: "sslip.io", wantErr: true},
		{name: "suffix with space", version: "4.22.0", suffix: "ssl ip.io", wantErr: true},
		{name: "suffix with leading dot", version: "4.22.0", suffix: ".example.com", wantErr: true},
		{name: "suffix with path separator", version: "4.22.0", suffix: "example.com/x", wantErr: true},
		{name: "not a semantic version", version: "latest", suffix: "sslip.io", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateDNSSuffix(tt.version, tt.suffix)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateDNSSuffix(%q, %q) error = %v, wantErr %v", tt.version, tt.suffix, err, tt.wantErr)
			}
		})
	}
}
