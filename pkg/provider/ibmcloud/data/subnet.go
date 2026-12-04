package data

import (
	"fmt"

	"github.com/IBM/vpc-go-sdk/vpcv1"
)

// SubnetInfo is the subset of an IBM Cloud VPC subnet the actions need
// before Pulumi starts.
type SubnetInfo struct {
	ID        string
	VPCID     string
	Zone      string
	IPv4CIDR  string
	Name      string
}

// GetSubnet fetches an existing VPC subnet by ID through the IBM Cloud VPC
// API. It is used before Pulumi starts — e.g. to resolve the zone of a
// user-provided subnet for a capacity check. The existence of the subnet is
// validated again, inside the stack, by the network module.
func GetSubnet(subnetID string) (*SubnetInfo, error) {
	svc, err := vpcService()
	if err != nil {
		return nil, err
	}
	sn, _, err := svc.GetSubnet(&vpcv1.GetSubnetOptions{
		ID: &subnetID,
	})
	if err != nil {
		return nil, fmt.Errorf("getting subnet %s: %w", subnetID, err)
	}
	return &SubnetInfo{
		ID:       *sn.ID,
		VPCID:    *sn.VPC.ID,
		Zone:     *sn.Zone.Name,
		IPv4CIDR: *sn.Ipv4CIDRBlock,
		Name:     *sn.Name,
	}, nil
}
