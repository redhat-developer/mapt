package snc

import "testing"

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
