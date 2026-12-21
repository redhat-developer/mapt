package cmd

import (
	"testing"

	"github.com/redhat-developer/mapt/cmd/mapt/cmd/params"
	"github.com/spf13/cobra"
)

func TestTelemetryCounted(t *testing.T) {
	root := &cobra.Command{Use: "mapt"}
	aws := &cobra.Command{Use: "aws", RunE: noopRunE}
	hosts := &cobra.Command{Use: "hosts"}
	create := &cobra.Command{Use: "create", RunE: noopRunE}
	list := &cobra.Command{Use: "list"}

	root.AddCommand(aws)
	aws.AddCommand(hosts)
	hosts.AddCommand(create, list)

	tests := []struct {
		name string
		cmd  *cobra.Command
		want bool
	}{
		{"root shows help", root, false},
		{"group with RunE", aws, false},
		{"intermediate group", hosts, false},
		{"leaf with RunE", create, true},
		{"leaf without RunE shows help", list, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := telemetryCounted(tt.cmd); got != tt.want {
				t.Fatalf("telemetryCounted(%q) = %t, want %t", tt.cmd.CommandPath(), got, tt.want)
			}
		})
	}
}

func noopRunE(cmd *cobra.Command, args []string) error { return nil }

func TestSpotRequested(t *testing.T) {
	withSpotFlags := &cobra.Command{Use: "create", RunE: noopRunE}
	params.AddSpotFlags(withSpotFlags.Flags())

	if got := spotRequested(withSpotFlags); got != nil {
		t.Fatalf("spotRequested without --spot = %+v, want nil", got)
	}

	if err := withSpotFlags.Flags().Set(params.Spot, "true"); err != nil {
		t.Fatal(err)
	}
	if err := withSpotFlags.Flags().Set(params.SpotExcludedRegions, "us-east-1,us-west-2"); err != nil {
		t.Fatal(err)
	}
	got := spotRequested(withSpotFlags)
	if got == nil {
		t.Fatal("spotRequested with --spot returned nil")
	}
	if got.Tolerance != "lowest" {
		t.Fatalf("tolerance = %q, want the flag default", got.Tolerance)
	}
	if got.IncreaseRate != 30 {
		t.Fatalf("increase rate = %d, want the flag default", got.IncreaseRate)
	}
	if len(got.ExcludedRegions) != 2 {
		t.Fatalf("excluded regions = %v, want the two set values", got.ExcludedRegions)
	}

	withoutSpotFlags := &cobra.Command{Use: "create", RunE: noopRunE}
	if got := spotRequested(withoutSpotFlags); got != nil {
		t.Fatalf("spotRequested on a command without spot flags = %+v, want nil", got)
	}
}
