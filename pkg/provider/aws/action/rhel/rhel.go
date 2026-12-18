package rhel

import (
	"fmt"

	"github.com/go-playground/validator/v10"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/redhat-developer/mapt/pkg/integrations/github"
	"github.com/redhat-developer/mapt/pkg/manager"
	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	infra "github.com/redhat-developer/mapt/pkg/provider"
	cr "github.com/redhat-developer/mapt/pkg/provider/api/compute-request"
	spotTypes "github.com/redhat-developer/mapt/pkg/provider/api/spot"
	"github.com/redhat-developer/mapt/pkg/provider/aws"
	awsConstants "github.com/redhat-developer/mapt/pkg/provider/aws/constants"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/allocation"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/bastion"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/ec2/compute"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/network"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/serverless"
	"github.com/redhat-developer/mapt/pkg/provider/aws/modules/spot"
	amiSVC "github.com/redhat-developer/mapt/pkg/provider/aws/services/ec2/ami"
	"github.com/redhat-developer/mapt/pkg/provider/aws/services/ec2/keypair"
	securityGroup "github.com/redhat-developer/mapt/pkg/provider/aws/services/ec2/security-group"
	"github.com/redhat-developer/mapt/pkg/provider/util/command"
	"github.com/redhat-developer/mapt/pkg/provider/util/output"
	rhelApi "github.com/redhat-developer/mapt/pkg/target/host/rhel"
	"github.com/redhat-developer/mapt/pkg/util"
	"github.com/redhat-developer/mapt/pkg/util/logging"
	resourcesUtil "github.com/redhat-developer/mapt/pkg/util/resources"
)

type RHELArgs struct {
	Prefix         string
	Version        string
	Arch           string
	AMIID          string
	Username       string
	ComputeRequest *cr.ComputeRequestArgs
	SubsUsername   string
	SubsUserpass   string
	ProfileSNC     bool
	Spot           *spotTypes.SpotArgs
	Airgap         bool
	ServiceEndpoints []string
	VpcID *string
	// If timeout is set a severless scheduled task will be created to self destroy the resources
	Timeout string
}

type rhelRequest struct {
	mCtx           *mc.Context
	prefix         *string
	version        *string
	arch           *string
	amiID          *string
	username       *string
	spot           bool
	subsUsername   *string
	subsUserpass   *string
	profileSNC     *bool
	timeout        *string
	serviceEndpoints []string
	vpcID          *string
	allocationData *allocation.AllocationResult
	airgap         *bool
	diskSize       *int
	// internal management
	// For airgap scenario there is an orchestation of
	// a phase with connectivity on the machine (allowing bootstraping)
	// a pahase with connectivyt off where the subnet for the target lost the nat gateway
	airgapPhaseConnectivity network.Connectivity
}

func (r *rhelRequest) validate() error {
	v := validator.New(validator.WithRequiredStructEnabled())
	err := v.Var(r.mCtx, "required")
	if err != nil {
		return err
	}
	return v.Struct(r)
}

// Create orchestrate 2 stacks:
// If spot is enable it will run best spot option to get the best option to spin the machine
// Then it will run the stack for windows dedicated host
func Create(mCtxArgs *mc.ContextArgs, args *RHELArgs) (err error) {
	// Create mapt Context
	mCtx, err := mc.Init(mCtxArgs, aws.Provider())
	if err != nil {
		return err
	}
	// Compose request
	if args.VpcID != nil && args.Airgap {
		return fmt.Errorf("--vpc-id and --airgap are mutually exclusive")
	}
	if len(args.AMIID) > 0 && args.Spot != nil && args.Spot.Spot {
		return fmt.Errorf("--ami-id and --spot are mutually exclusive")
	}
	prefix := util.If(len(args.Prefix) > 0, args.Prefix, "main")
	username := util.If(len(args.Username) > 0, args.Username, amiUserDefault)
	r := rhelRequest{
		mCtx:             mCtx,
		prefix:           &prefix,
		version:          &args.Version,
		arch:             &args.Arch,
		amiID:            &args.AMIID,
		username:         &username,
		timeout:          &args.Timeout,
		subsUsername:     &args.SubsUsername,
		subsUserpass:     &args.SubsUserpass,
		profileSNC:       &args.ProfileSNC,
		serviceEndpoints: args.ServiceEndpoints,
		vpcID:            args.VpcID,
		airgap:           &args.Airgap,
		diskSize:         args.ComputeRequest.DiskSize}
	if args.Spot != nil {
		r.spot = args.Spot.Spot
	}
	r.allocationData, err = allocation.Allocation(mCtx,
		&allocation.AllocationArgs{
			Prefix:                &args.Prefix,
			ComputeRequest:        args.ComputeRequest,
			AMIProductDescription: &amiProduct,
			Spot:                  args.Spot,
			VpcID:                 args.VpcID,
		})
	if err != nil {
		return err
	}
	// if not only host the mac machine will be created
	if !*r.airgap {
		return r.createMachine()
	}
	// Airgap scneario requires orchestration
	return r.createAirgapMachine()
}

// Will destroy resources related to machine
func Destroy(mCtxArgs *mc.ContextArgs) error {
	logging.Debug("Run rhel destroy")
	// Create mapt Context
	mCtx, err := mc.Init(mCtxArgs, aws.Provider())
	if err != nil {
		return err
	}

	if pat, err := github.GetManagementToken(); err == nil {
		if stack, err := manager.CheckStack(mCtx, manager.Stack{
			StackName:           mCtx.StackNameByProject(stackName),
			ProjectName:         mCtx.ProjectName(),
			BackedURL:           mCtx.BackedURL(),
			ProviderCredentials: aws.DefaultCredentials,
		}); err == nil {
			if stackOutputs, err := manager.GetOutputs(mCtx, stack); err == nil {
				raw := make(map[string]interface{}, len(stackOutputs))
				for k, v := range stackOutputs {
					raw[k] = v.Value
				}
				github.TryDeregister(pat, raw)
			}
		}
	}

	if err := aws.DestroyStack(
		mCtx,
		aws.DestroyStackRequest{
			Stackname: stackName,
		}); err != nil {
		return err
	}
	if spot.Exist(mCtx) {
		if err := spot.Destroy(mCtx); err != nil {
			return err
		}
	}

	// Cleanup S3 state after all stacks have been destroyed
	return aws.CleanupState(mCtx)
}

func (r *rhelRequest) createMachine() error {
	cs := manager.Stack{
		StackName:   r.mCtx.StackNameByProject(stackName),
		ProjectName: r.mCtx.ProjectName(),
		BackedURL:   r.mCtx.BackedURL(),
		ProviderCredentials: aws.GetClouProviderCredentials(
			map[string]string{
				awsConstants.CONFIG_AWS_REGION: *r.allocationData.Region}),
		DeployFunc: r.deploy,
	}

	sr, err := manager.UpStack(r.mCtx, cs)
	if err != nil {
		return err
	}
	return manageResults(r.mCtx, sr, r.prefix, r.airgap)
}

// Abstract this with a stackAirgapHandle receives a fn (connectivty on / off) err executes
// first on then off
func (r *rhelRequest) createAirgapMachine() error {
	r.airgapPhaseConnectivity = network.ON
	err := r.createMachine()
	if err != nil {
		return nil
	}
	r.airgapPhaseConnectivity = network.OFF
	return r.createMachine()
}

// function wil all the logic to deploy resources required by windows
// * create AMI Copy if needed
// * networking
// * key
// * security group
// * compute
// * checks
func (r *rhelRequest) deploy(ctx *pulumi.Context) error {
	if err := r.validate(); err != nil {
		return err
	}
	// Get AMI
	var ami *ec2.LookupAmiResult
	var err error
	if len(*r.amiID) > 0 {
		ami, err = amiSVC.GetAMIByID(ctx, *r.amiID)
	} else {
		ami, err = amiSVC.GetAMIByName(ctx,
			fmt.Sprintf(amiRegex, *r.version, *r.arch),
			nil,
			map[string]string{
				"architecture": *r.arch})
	}
	if err != nil {
		return err
	}
	// Networking
	nw, err := network.Create(ctx, r.mCtx,
		&network.NetworkArgs{
			Prefix:                  *r.prefix,
			ID:                      awsRHELDedicatedID,
			Region:                  *r.allocationData.Region,
			AZ:                      *r.allocationData.AZ,
			CreateLoadBalancer:      r.allocationData.SpotPrice != nil,
			Airgap:                  *r.airgap,
			AirgapPhaseConnectivity: r.airgapPhaseConnectivity,
			ServiceEndpoints:        r.serviceEndpoints,
			VpcID:                   r.vpcID,
		})
	if err != nil {
		return err
	}
	// Create Keypair
	kpr := keypair.KeyPairRequest{
		Name: resourcesUtil.GetResourceName(
			*r.prefix, awsRHELDedicatedID, "pk")}
	keyResources, err := kpr.Create(ctx, r.mCtx)
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputUserPrivateKey),
		keyResources.PrivateKey.PrivateKeyPem)
	// Security groups
	securityGroups, err := securityGroups(ctx, r.mCtx, r.prefix, nw.Vpc, nw.IsPublic)
	if err != nil {
		return err
	}
	// Compute
	rhelCloudConfig := &rhelApi.CloudConfigArgs{
		SNCProfile:   *r.profileSNC,
		SubsUsername: *r.subsUsername,
		SubsPassword: *r.subsUserpass,
		Username:     *r.username}

	// Generate cloud config
	userDataB64, err := rhelCloudConfig.GenerateCloudConfig(ctx, r.mCtx.RunID())
	if err != nil {
		return err
	}

	effectiveDiskSize := diskSize
	if r.diskSize != nil {
		effectiveDiskSize = *r.diskSize
	}
	cr := compute.ComputeRequest{
		MCtx:             r.mCtx,
		Prefix:           *r.prefix,
		ID:               awsRHELDedicatedID,
		VPC:              nw.Vpc,
		Subnet:           nw.Subnet,
		AMI:              ami,
		UserDataAsBase64: userDataB64,
		KeyResources:     keyResources,
		SecurityGroups:   securityGroups,
		InstaceTypes:     r.allocationData.InstanceTypes,
		DiskSize:         &effectiveDiskSize,
		Airgap:           *r.airgap,
		LB:               nw.LoadBalancer,
		Eip:              nw.Eip,
		LBTargetGroups:   []int{22}}
	if r.allocationData.SpotPrice != nil && nw.IsPublic {
		cr.Spot = true
		cr.SpotPrice = *r.allocationData.SpotPrice
	}
	c, err := cr.NewCompute(ctx)
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputUsername),
		pulumi.String(*r.username))
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputHost),
		c.GetHostDnsName(!*r.airgap))
	if len(*r.timeout) > 0 {
		if err = serverless.OneTimeDelayedTask(ctx, r.mCtx,
			*r.allocationData.Region, *r.prefix,
			awsRHELDedicatedID,
			fmt.Sprintf("aws %s destroy --project-name %s --backed-url %s --serverless",
				"rhel",
				r.mCtx.ProjectName(),
				r.mCtx.BackedURL()),
			*r.timeout); err != nil {
			return err
		}
	}
	if !nw.IsPublic {
		return nil
	}
	return c.Readiness(ctx, command.CommandCloudInitWait, *r.prefix, awsRHELDedicatedID,
		keyResources.PrivateKey, *r.username, nw.Bastion, c.Dependencies)
}

// Write exported values in context to files o a selected target folder
func manageResults(mCtx *mc.Context, stackResult auto.UpResult, prefix *string, airgap *bool) error {
	results := map[string]string{
		fmt.Sprintf("%s-%s", *prefix, outputUsername):       "username",
		fmt.Sprintf("%s-%s", *prefix, outputUserPrivateKey): "id_rsa",
		fmt.Sprintf("%s-%s", *prefix, outputHost):           "host",
	}
	if *airgap {
		err := bastion.WriteOutputs(stackResult, *prefix, mCtx.GetResultsOutputPath())
		if err != nil {
			return err
		}
	}
	return output.Write(stackResult, mCtx.GetResultsOutputPath(), results)
}

func securityGroups(ctx *pulumi.Context, mCtx *mc.Context, prefix *string,
	vpc *ec2.Vpc, public bool) (pulumi.StringArray, error) {
	var ingressRules []securityGroup.IngressRules
	if public {
		sshIngressRule := securityGroup.SSH_TCP
		sshIngressRule.CidrBlocks = infra.NETWORKING_CIDR_ANY_IPV4
		ingressRules = []securityGroup.IngressRules{sshIngressRule}
	}
	sg, err := securityGroup.SGRequest{
		Name:         resourcesUtil.GetResourceName(*prefix, awsRHELDedicatedID, "sg"),
		VPC:          vpc,
		Description:  fmt.Sprintf("sg for %s", awsRHELDedicatedID),
		IngressRules: ingressRules,
	}.Create(ctx, mCtx)
	if err != nil {
		return nil, err
	}
	sgs := util.ArrayConvert([]*ec2.SecurityGroup{sg.SG},
		func(sg *ec2.SecurityGroup) pulumi.StringInput {
			return sg.ID()
		})
	return pulumi.StringArray(sgs[:]), nil
}
