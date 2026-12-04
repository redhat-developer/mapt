package network

import (
	"fmt"
	"strings"

	"github.com/mapt-oss/pulumi-ibmcloud/sdk/go/ibmcloud"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	resourcesUtil "github.com/redhat-developer/mapt/pkg/util/resources"
)

const (
	cidrVN = "10.0.0.0/16"
	cidrSN = "10.0.2.0/24"
)

// Mode is the network provisioning mode selected by the target flags.
type Mode int

const (
	// ModeCreate is the default mode: mapt creates and owns the VPC, subnet,
	// public gateway, security group, and floating IP.
	ModeCreate Mode = iota
	// ModeReuseVPC reuses an existing VPC (--vpc-id): mapt creates its own
	// subnet, security group, and floating IP inside it. No public gateway is
	// created — a real VPC typically has a public gateway in every zone
	// already, and IBM Cloud allows only one per zone per VPC.
	ModeReuseVPC
	// ModeReuseSubnet reuses an existing subnet (--subnet-id): the VPC and
	// zone are discovered from the subnet, and mapt only creates a security
	// group and a floating IP. mapt never modifies or destroys the VPC or the
	// subnet.
	ModeReuseSubnet
)

// NetworkMode returns the provisioning mode for the --vpc-id, --subnet-id and
// --subnet-cidr flag values. It only validates the local flag combinations;
// cloud-dependent checks (subnet existence, zone consistency) happen in New.
func NetworkMode(vpcID, subnetID, subnetCIDR string) (Mode, error) {
	vpcID = strings.TrimSpace(vpcID)
	subnetID = strings.TrimSpace(subnetID)
	subnetCIDR = strings.TrimSpace(subnetCIDR)
	switch {
	case subnetID != "":
		if vpcID != "" {
			return ModeCreate, fmt.Errorf("--vpc-id and --subnet-id are mutually exclusive: the VPC is discovered from the subnet")
		}
		if subnetCIDR != "" {
			return ModeCreate, fmt.Errorf("--subnet-cidr cannot be combined with --subnet-id: the subnet already exists")
		}
		return ModeReuseSubnet, nil
	case subnetCIDR != "" && vpcID == "":
		return ModeCreate, fmt.Errorf("--subnet-cidr requires --vpc-id")
	case vpcID != "":
		return ModeReuseVPC, nil
	default:
		return ModeCreate, nil
	}
}

// ValidateNetworkMode checks the network mode flag combinations. It is called
// from the cmd layer before Pulumi starts, and again from New as defense in
// depth.
func ValidateNetworkMode(vpcID, subnetID, subnetCIDR string) error {
	_, err := NetworkMode(vpcID, subnetID, subnetCIDR)
	return err
}

type NetworkArgs struct {
	Prefix      string
	ComponentID string
	Name        string
	RG          *ibmcloud.ResourceGroup
	// Zone is the availability zone, resolved from the IC_ZONE environment
	// variable by the caller. It is required unless SubnetID is set; in
	// subnet mode the zone is discovered from the subnet, and Zone, when
	// set, must match it.
	Zone *string
	Tags pulumi.StringArray
	// VpcID, when set, reuses an existing VPC instead of creating one. A new
	// subnet, security group, and floating IP are still created inside the
	// existing VPC. Mutually exclusive with SubnetID.
	VpcID *string
	// SubnetID, when set, reuses an existing subnet instead of creating one.
	// The VPC and zone are discovered from the subnet. Mutually exclusive
	// with VpcID and SubnetCIDR.
	SubnetID *string
	// SubnetCIDR, when set, overrides the default subnet CIDR (10.0.2.0/24)
	// of the subnet created inside an existing VPC. It requires VpcID.
	SubnetCIDR *string
}

type Network struct {
	// VPCID is the resolved VPC ID — set regardless of whether the VPC was
	// created by mapt, reused via VpcID, or discovered from the subnet.
	VPCID pulumi.StringOutput
	// SubnetID is the resolved subnet ID — the subnet created by mapt or the
	// one reused via SubnetID.
	SubnetID pulumi.StringOutput
	// Zone is the resolved availability zone — the Zone argument, or the zone
	// of the reused subnet. Consumers must use it instead of the raw IC_ZONE
	// value.
	Zone          pulumi.StringOutput
	SecurityGroup *ibmcloud.IsSecurityGroup
	Floatingip    *ibmcloud.IsFloatingIp
}

// SecurityGroupArgs defines the inputs for NewSecurityGroupWithSSH.
type SecurityGroupArgs struct {
	Prefix      string
	ComponentID string
	Name        string
	VPC         pulumi.StringInput
	RG          *ibmcloud.ResourceGroup
	Tags        pulumi.StringArray
}

// NewSecurityGroupWithSSH creates a security group with inbound SSH (port 22)
// and unrestricted outbound rules. RG may be nil to use the account default.
func NewSecurityGroupWithSSH(ctx *pulumi.Context, args *SecurityGroupArgs) (*ibmcloud.IsSecurityGroup, error) {
	sgArgs := &ibmcloud.IsSecurityGroupArgs{
		Name: pulumi.String(args.Name),
		Vpc:  args.VPC,
		Tags: args.Tags,
	}
	if args.RG != nil {
		sgArgs.ResourceGroup = args.RG.ID()
	}
	sg, err := ibmcloud.NewIsSecurityGroup(ctx,
		resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "sg"),
		sgArgs)
	if err != nil {
		return nil, err
	}
	_, err = ibmcloud.NewIsSecurityGroupRule(ctx,
		resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "ssh"),
		&ibmcloud.IsSecurityGroupRuleArgs{
			Group:     sg.ID(),
			Direction: pulumi.String("inbound"),
			Remote:    pulumi.String("0.0.0.0/0"),
			Protocol:  pulumi.String("tcp"),
			PortMin:  pulumi.Int(22),
			PortMax:  pulumi.Int(22),
		})
	if err != nil {
		return nil, err
	}
	_, err = ibmcloud.NewIsSecurityGroupRule(ctx,
		resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "outb"),
		&ibmcloud.IsSecurityGroupRuleArgs{
			Group:     sg.ID(),
			Direction: pulumi.String("outbound"),
			Remote:    pulumi.String("0.0.0.0/0"),
		})
	if err != nil {
		return nil, err
	}
	return sg, nil
}

// FloatingIPArgs defines the inputs for NewFloatingIP.
type FloatingIPArgs struct {
	Prefix      string
	ComponentID string
	Name        string
	Zone        pulumi.StringInput
	RG          *ibmcloud.ResourceGroup
	Tags        pulumi.StringArray
}

// NewFloatingIP creates an IBM Cloud VPC floating IP.
// RG may be nil to use the account default resource group.
func NewFloatingIP(ctx *pulumi.Context, args *FloatingIPArgs) (*ibmcloud.IsFloatingIp, error) {
	fipArgs := &ibmcloud.IsFloatingIpArgs{
		Name: pulumi.String(args.Name),
		Zone: args.Zone,
		Tags: args.Tags,
	}
	if args.RG != nil {
		fipArgs.ResourceGroup = args.RG.ID()
	}
	return ibmcloud.NewIsFloatingIp(ctx,
		resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "fip"),
		fipArgs)
}

// New provisions the network context for an IBM Cloud target. Exactly one of
// three modes runs, selected by VpcID / SubnetID (see Mode). Resources not
// created by mapt are resolved through Pulumi data-source lookups, which are
// never destroyed — mapt never modifies or destroys externally managed
// network resources.
func New(ctx *pulumi.Context, args *NetworkArgs) (*Network, error) {
	mode, err := NetworkMode(ptrValue(args.VpcID), ptrValue(args.SubnetID), ptrValue(args.SubnetCIDR))
	if err != nil {
		return nil, err
	}

	var vpcID pulumi.StringOutput
	var zone pulumi.StringOutput
	var subnetID pulumi.StringOutput
	var subnetDeps []pulumi.Resource
	createSubnet := false

	switch mode {
	case ModeReuseSubnet:
		subnetInfo, err := ibmcloud.LookupIsSubnet(ctx, &ibmcloud.LookupIsSubnetArgs{
			Identifier: args.SubnetID,
		})
		if err != nil {
			return nil, fmt.Errorf("looking up subnet %s: %w", *args.SubnetID, err)
		}
		if args.Zone != nil && *args.Zone != subnetInfo.Zone {
			return nil, fmt.Errorf("IC_ZONE %q does not match zone %q of subnet %s",
				*args.Zone, subnetInfo.Zone, *args.SubnetID)
		}
		vpcID = pulumi.String(subnetInfo.Vpc).ToStringOutput()
		zone = pulumi.String(subnetInfo.Zone).ToStringOutput()
		subnetID = pulumi.String(*args.SubnetID).ToStringOutput()

	case ModeReuseVPC:
		if args.Zone == nil {
			return nil, fmt.Errorf("a zone (IC_ZONE) is required with --vpc-id")
		}
		vpcID = pulumi.String(*args.VpcID).ToStringOutput()
		zone = pulumi.String(*args.Zone).ToStringOutput()
		createSubnet = true

	default: // ModeCreate
		if args.Zone == nil {
			return nil, fmt.Errorf("a zone (IC_ZONE) is required")
		}
		zone = pulumi.String(*args.Zone).ToStringOutput()
		vpcArgs := &ibmcloud.IsVpcArgs{
			Name: pulumi.String(args.Name),
			Tags: args.Tags,
		}
		if args.RG != nil {
			vpcArgs.ResourceGroup = args.RG.ID()
		}
		vpc, err := ibmcloud.NewIsVpc(ctx,
			resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "isvpc"),
			vpcArgs)
		if err != nil {
			return nil, err
		}
		vpcap, err := ibmcloud.NewIsVpcAddressPrefix(ctx,
			resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "isvpcaddpre"),
			&ibmcloud.IsVpcAddressPrefixArgs{
				Vpc:  vpc.ID(),
				Zone: zone,
				Cidr: pulumi.String(cidrVN),
				Name: pulumi.String(args.Name),
			})
		if err != nil {
			return nil, err
		}
		vpcID = vpc.ID().ToStringOutput()
		subnetDeps = []pulumi.Resource{vpcap}
		createSubnet = true
	}

	if createSubnet {
		cidr := cidrSN
		if args.SubnetCIDR != nil && strings.TrimSpace(*args.SubnetCIDR) != "" {
			cidr = strings.TrimSpace(*args.SubnetCIDR)
		}
		subnetArgs := &ibmcloud.IsSubnetArgs{
			Name:          pulumi.String(args.Name),
			Vpc:           vpcID,
			Zone:          zone,
			Ipv4CidrBlock: pulumi.String(cidr),
			Tags:          args.Tags,
		}
		if args.RG != nil {
			subnetArgs.ResourceGroup = args.RG.ID()
		}
		subnet, err := ibmcloud.NewIsSubnet(ctx,
			resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "issubnet"),
			subnetArgs, pulumi.DependsOn(subnetDeps))
		if err != nil {
			return nil, err
		}
		subnetID = subnet.ID().ToStringOutput()
	}

	// The public gateway is created in the default mode only. A real VPC has
	// a public gateway in every zone already (IBM Cloud allows one per zone
	// per VPC), and the floating IP carries the public connectivity for the
	// instances.
	if mode == ModeCreate {
		pgwArgs := &ibmcloud.IsPublicGatewayArgs{
			Name: pulumi.String(args.Name),
			Vpc:  vpcID,
			Zone: zone,
			Tags: args.Tags,
		}
		if args.RG != nil {
			pgwArgs.ResourceGroup = args.RG.ID()
		}
		publicGateway, err := ibmcloud.NewIsPublicGateway(ctx,
			resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "pgw"),
			pgwArgs)
		if err != nil {
			return nil, err
		}
		_, err = ibmcloud.NewIsSubnetPublicGatewayAttachment(ctx,
			resourcesUtil.GetResourceName(args.Prefix, args.ComponentID, "pgwa"),
			&ibmcloud.IsSubnetPublicGatewayAttachmentArgs{
				Subnet:        subnetID,
				PublicGateway: publicGateway.ID(),
			})
		if err != nil {
			return nil, err
		}
	}

	securityGroup, err := NewSecurityGroupWithSSH(ctx, &SecurityGroupArgs{
		Prefix:      args.Prefix,
		ComponentID: args.ComponentID,
		Name:        args.Name,
		VPC:         vpcID,
		RG:          args.RG,
		Tags:        args.Tags,
	})
	if err != nil {
		return nil, err
	}
	fip, err := NewFloatingIP(ctx, &FloatingIPArgs{
		Prefix:      args.Prefix,
		ComponentID: args.ComponentID,
		Name:        args.Name,
		Zone:        zone,
		RG:          args.RG,
		Tags:        args.Tags,
	})
	if err != nil {
		return nil, err
	}
	return &Network{
		VPCID:         vpcID,
		SubnetID:      subnetID,
		Zone:          zone,
		SecurityGroup: securityGroup,
		Floatingip:    fip,
	}, nil
}

func ptrValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
