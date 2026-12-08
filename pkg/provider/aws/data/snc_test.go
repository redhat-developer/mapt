package data

import "testing"

func TestLatestSNCVersion(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		arch  string
		want  string
	}{
		{
			name:  "highest by semver, not by string order",
			names: []string{"openshift-local-4.9.0-x86_64", "openshift-local-4.21.0-x86_64", "openshift-local-4.20.14-x86_64"},
			arch:  "x86_64",
			want:  "4.21.0",
		},
		{
			name:  "patch versions above 9",
			names: []string{"openshift-local-4.22.9-x86_64", "openshift-local-4.22.14-x86_64"},
			arch:  "x86_64",
			want:  "4.22.14",
		},
		{
			name:  "suffix after the arch",
			names: []string{"openshift-local-4.21.0-arm64-1764000000", "openshift-local-4.20.8-arm64"},
			arch:  "arm64",
			want:  "4.21.0",
		},
		{
			name:  "other arch is ignored",
			names: []string{"openshift-local-4.22.0-arm64", "openshift-local-4.21.0-x86_64"},
			arch:  "x86_64",
			want:  "4.21.0",
		},
		{
			name:  "pre-releases are skipped",
			names: []string{"openshift-local-4.23.0-ec.1-x86_64", "openshift-local-4.22.3-x86_64"},
			arch:  "x86_64",
			want:  "4.22.3",
		},
		{
			name:  "names that do not parse are skipped",
			names: []string{"openshift-local--x86_64", "openshift-local-latest-x86_64", "rhel-ai-cuda-aws-4.30.0-x86_64", "openshift-local-4.20.1-x86_64"},
			arch:  "x86_64",
			want:  "4.20.1",
		},
		{
			name:  "nothing usable",
			names: []string{"openshift-local-nightly-x86_64"},
			arch:  "x86_64",
			want:  "",
		},
		{
			name: "empty list",
			arch: "x86_64",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := latestSNCVersion(tt.names, tt.arch); got != tt.want {
				t.Errorf("latestSNCVersion(%v, %q) = %q, want %q", tt.names, tt.arch, got, tt.want)
			}
		})
	}
}
