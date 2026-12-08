package snc

import (
	"strings"
	"testing"
)

func TestCommandCaServiceRanContext(t *testing.T) {
	tests := []struct {
		version string
		want    string
	}{
		{"4.19.0", contextSystemAdmin},
		{"4.20.7", contextSystemAdmin},
		{"4.20.8", contextAdmin},
		{"4.20.10", contextAdmin},
		{"4.21.0", contextAdmin},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			cmd := CommandCaServiceRan(tt.version)
			want := "--kubeconfig /opt/kubeconfig --context " + tt.want + " ||"
			if !strings.Contains(cmd, want) {
				t.Errorf("CommandCaServiceRan(%q) = %q, want it to contain %q", tt.version, cmd, want)
			}
		})
	}
}
