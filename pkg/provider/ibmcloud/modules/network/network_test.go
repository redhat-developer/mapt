package network

import (
	"testing"
)

func TestNetworkMode(t *testing.T) {
	tests := []struct {
		name       string
		vpcID      string
		subnetID   string
		subnetCIDR string
		want       Mode
		wantErr    bool
	}{
		{name: "no flags: create everything", want: ModeCreate},
		{name: "vpc only: reuse vpc", vpcID: "r006-1a2b3c4d-5678", want: ModeReuseVPC},
		{name: "vpc and cidr: reuse vpc", vpcID: "r006-1a2b3c4d-5678", subnetCIDR: "10.10.2.0/24", want: ModeReuseVPC},
		{name: "subnet only: reuse subnet", subnetID: "0717-abc123", want: ModeReuseSubnet},
		{name: "cidr without vpc: rejected", subnetCIDR: "10.10.2.0/24", wantErr: true},
		{name: "cidr with subnet: rejected", subnetID: "0717-abc123", subnetCIDR: "10.10.2.0/24", wantErr: true},
		{name: "vpc with subnet: rejected", vpcID: "r006-1a2b3c4d-5678", subnetID: "0717-abc123", wantErr: true},
		{name: "blank vpc is unset", vpcID: "   ", want: ModeCreate},
		{name: "blank subnet is unset", subnetID: " ", want: ModeCreate},
		{name: "blank cidr is unset", subnetCIDR: "\t", want: ModeCreate},
		{
			name:     "whitespace is trimmed before matching",
			vpcID:    " r006-1a2b3c4d-5678 ",
			subnetID: " 0717-abc123 ",
			wantErr:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NetworkMode(tt.vpcID, tt.subnetID, tt.subnetCIDR)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NetworkMode(%q, %q, %q) = %v; want error", tt.vpcID, tt.subnetID, tt.subnetCIDR, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NetworkMode(%q, %q, %q) unexpected error: %v", tt.vpcID, tt.subnetID, tt.subnetCIDR, err)
			}
			if got != tt.want {
				t.Errorf("NetworkMode(%q, %q, %q) = %v; want %v", tt.vpcID, tt.subnetID, tt.subnetCIDR, got, tt.want)
			}
		})
	}
}

func TestValidateNetworkMode(t *testing.T) {
	if err := ValidateNetworkMode("", "", ""); err != nil {
		t.Errorf("ValidateNetworkMode with no flags = %v; want nil", err)
	}
	if err := ValidateNetworkMode("", "0717-abc123", ""); err != nil {
		t.Errorf("ValidateNetworkMode with subnet only = %v; want nil", err)
	}
	err := ValidateNetworkMode("", "", "10.10.2.0/24")
	if err == nil {
		t.Fatal("ValidateNetworkMode with cidr without vpc = nil; want error")
	}
}
