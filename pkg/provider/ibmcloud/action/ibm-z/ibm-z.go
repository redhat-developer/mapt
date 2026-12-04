package ibmz

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/mapt-oss/pulumi-ibmcloud/sdk/go/ibmcloud"
	"github.com/pulumi/pulumi-command/sdk/go/command/remote"
	"github.com/pulumi/pulumi-tls/sdk/v5/go/tls"
	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/redhat-developer/mapt/pkg/integrations"
	"github.com/redhat-developer/mapt/pkg/integrations/github"
	"github.com/redhat-developer/mapt/pkg/integrations/gitlab"
	"github.com/redhat-developer/mapt/pkg/integrations/otelcol"
	"github.com/redhat-developer/mapt/pkg/manager"
	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	ibmcloudp "github.com/redhat-developer/mapt/pkg/provider/ibmcloud"
	icdata "github.com/redhat-developer/mapt/pkg/provider/ibmcloud/data"
	"github.com/redhat-developer/mapt/pkg/provider/ibmcloud/modules/network"
	"github.com/redhat-developer/mapt/pkg/provider/util/command"
	"github.com/redhat-developer/mapt/pkg/provider/util/output"
	"github.com/redhat-developer/mapt/pkg/util"
	"github.com/redhat-developer/mapt/pkg/util/file"
	"github.com/redhat-developer/mapt/pkg/util/logging"
	"github.com/redhat-developer/mapt/pkg/util/ssh"
	resourcesUtil "github.com/redhat-developer/mapt/pkg/util/resources"
)

//go:embed cloud-config
var CloudConfig []byte

type userDataValues struct {
	OtelColScript         string
	GitLabRunnerScript    string
	GHActionsRunnerScript string
}

const (
	stackIBMS390         = "ics390"
	outputHost           = "alsHost"
	outputUsername       = "alsUsername"
	outputUserPrivateKey = "alsUserPrivatekey"

	defaultUser = "ubuntu"
)

type ZArgs struct {
	Prefix string
	// VpcID, when set, reuses an existing VPC instead of creating one.
	// A new subnet is still provisioned inside the VPC.
	VpcID string
	// SubnetID, when set, deploys the instance into an existing VPC subnet
	// instead of provisioning a new VPC and subnet. The VPC and zone are
	// discovered from the subnet; IC_ZONE is not required when this field is
	// provided (when set, it must match the subnet's zone).
	SubnetID string
	// SubnetCIDR, when set, overrides the default subnet CIDR (10.0.2.0/24)
	// of the subnet created inside an existing VPC. It requires VpcID and
	// cannot be combined with SubnetID.
	SubnetCIDR string
	// Instance sizing
	Profile  string
	DiskSize int
	// OtelAppCode, OtelAuthToken, and OtelEndpoint are optional. When AppCode
	// and AuthToken are both set, the otelcol-contrib filelog collector is
	// installed and started, shipping logs to OtelEndpoint.
	OtelAppCode    string
	OtelAuthToken  string
	OtelEndpoint   string
	OtelIndex      string
	OtelExtraAttrs map[string]string
}

type zRequest struct {
	mCtx             *mc.Context
	prefix           *string
	zone             *string
	vpcID            *string
	subnetID         *string
	subnetCIDR       *string
	profile          string
	diskSize         int
	otelAppCode      string
	otelAuthToken    string
	otelEndpoint     string
	otelIndex        string
	otelExtraAttrs   map[string]string
	glAuthToken      *pulumi.StringOutput
	glRunnerArgsCopy *gitlab.GitLabRunnerArgs
}

// New provisions an IBM Z (s390x) VPC instance. When SubnetID is set the
// instance is placed in the existing subnet; otherwise a new VPC, subnet,
// and gateway are created using the IC_ZONE environment variable.
func New(ctx *mc.ContextArgs, args *ZArgs) error {
	ibmcloudProvider := ibmcloudp.Provider()
	mCtx, err := mc.Init(ctx, ibmcloudProvider)
	if err != nil {
		return err
	}

	prefix := util.If(len(args.Prefix) > 0, args.Prefix, "main")

	var zone *string
	var vpcID *string
	var subnetID *string
	var subnetCIDR *string
	if args.VpcID != "" {
		v := args.VpcID
		vpcID = &v
	}
	if s := strings.TrimSpace(args.SubnetID); s != "" {
		subnetID = &s
	}
	if c := strings.TrimSpace(args.SubnetCIDR); c != "" {
		subnetCIDR = &c
	}
	// Zone comes from IC_ZONE, except in subnet mode where it is discovered
	// from the subnet; a set IC_ZONE is then validated against the subnet's
	// zone in network.New.
	if subnetID != nil {
		zone = ibmcloudProvider.ZoneIfSet()
	} else {
		z, err := ibmcloudProvider.Zone()
		if err != nil {
			return err
		}
		zone = z
	}

	r := &zRequest{
		mCtx:           mCtx,
		prefix:         &prefix,
		zone:           zone,
		vpcID:          vpcID,
		subnetID:       subnetID,
		subnetCIDR:     subnetCIDR,
		profile:        args.Profile,
		diskSize:       args.DiskSize,
		otelAppCode:    args.OtelAppCode,
		otelAuthToken:  args.OtelAuthToken,
		otelEndpoint:   args.OtelEndpoint,
		otelIndex:      args.OtelIndex,
		otelExtraAttrs: args.OtelExtraAttrs,
	}
	cs := manager.Stack{
		StackName:           mCtx.StackNameByProject(stackIBMS390),
		ProjectName:         mCtx.ProjectName(),
		BackedURL:           mCtx.BackedURL(),
		ProviderCredentials: ibmcloudp.DefaultCredentials,
		DeployFunc:          r.deploy,
	}
	sr, err := manager.UpStack(r.mCtx, cs)
	if err != nil {
		return fmt.Errorf("stack creation failed: %w", err)
	}
	return manageResults(mCtx, sr, prefix)
}

// Destroy tears down the IBM Z VPC stack identified by mCtxArgs.
func Destroy(mCtxArgs *mc.ContextArgs) (err error) {
	mCtx, err := mc.Init(mCtxArgs, ibmcloudp.Provider())
	if err != nil {
		return err
	}
	if pat, err := github.GetManagementToken(); err == nil {
		if stack, err := manager.CheckStack(mCtx, manager.Stack{
			StackName:           mCtx.StackNameByProject(stackIBMS390),
			ProjectName:         mCtx.ProjectName(),
			BackedURL:           mCtx.BackedURL(),
			ProviderCredentials: ibmcloudp.DefaultCredentials,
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
	if err := ibmcloudp.DestroyStack(mCtx, stackIBMS390); err != nil {
		return err
	}
	return ibmcloudp.CleanupState(mCtx)
}

func (r *zRequest) deploy(ctx *pulumi.Context) error {
	if ghRunnerArgs := github.GetRunnerArgs(); ghRunnerArgs != nil {
		if err := github.SetupRunner(ctx, ghRunnerArgs); err != nil {
			return err
		}
		github.ExportRunnerOutputs(ctx)
	}

	if glRunnerArgs := gitlab.GetRunnerArgs(); glRunnerArgs != nil && r.glAuthToken == nil {
		authToken, err := gitlab.CreateRunner(ctx, glRunnerArgs)
		if err != nil {
			return err
		}
		r.glAuthToken = &authToken
		argsCopy := *glRunnerArgs
		r.glRunnerArgsCopy = &argsCopy
	}
	// r.zone is nil in subnet mode; the zone is then discovered from the
	// subnet. Consumers use the resolved n.Zone instead of the raw IC_ZONE.
	userTags := ibmcloudp.TagsAsStringArray(r.mCtx.GetTags())

	// In subnet mode no resource group is created: the security group and
	// floating IP land in the account default resource group.
	var rg *ibmcloud.ResourceGroup
	if r.subnetID == nil {
		var err error
		rg, err = ibmcloud.NewResourceGroup(
			ctx,
			resourcesUtil.GetResourceName(*r.prefix, stackIBMS390, "rg"),
			&ibmcloud.ResourceGroupArgs{
				Name: pulumi.String(r.mCtx.ProjectName()),
				Tags: userTags,
			})
		if err != nil {
			return err
		}
	}
	n, err := network.New(ctx,
		&network.NetworkArgs{
			Prefix:      *r.prefix,
			Zone:        r.zone,
			RG:          rg,
			ComponentID: stackIBMS390,
			Name:        fmt.Sprintf("%s-%s", *r.prefix, r.mCtx.ProjectName()),
			Tags:        userTags,
			VpcID:       r.vpcID,
			SubnetID:    r.subnetID,
			SubnetCIDR:  r.subnetCIDR,
		})
	if err != nil {
		return err
	}
	pk, pik, err := isKey(ctx, r.mCtx, *r.prefix, stackIBMS390, rg, userTags)
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputUserPrivateKey), pk.PrivateKeyPem)
	imageId, err := icdata.GetVPCImage(&icdata.VPCImageArgs{
		Name: "ibm-ubuntu-24-04",
		Arch: icdata.VPC_ARCH_IBMZ,
	})
	if err != nil {
		return err
	}
	instanceArgs := &ibmcloud.IsInstanceArgs{
		Name:    pulumi.String(r.mCtx.ProjectName()),
		Image:   pulumi.String(*imageId),
		Profile: pulumi.String(r.profile),
		Vpc:     n.VPCID,
		Zone:    n.Zone,
		BootVolume: &ibmcloud.IsInstanceBootVolumeArgs{
			Size: pulumi.Int(r.diskSize),
		},
		Keys: pulumi.StringArray{pik.ID()},
		Tags: userTags,
		PrimaryNetworkInterface: &ibmcloud.IsInstancePrimaryNetworkInterfaceArgs{
			Subnet: n.SubnetID,
			SecurityGroups: pulumi.StringArray{
				n.SecurityGroup.ID(),
			},
		},
	}
	if rg != nil {
		instanceArgs.ResourceGroup = rg.ID()
	}
	userData, err := r.buildUserDataInput()
	if err != nil {
		return err
	}
	instanceArgs.UserData = userData
	// https://cloud.ibm.com/docs/vpc?topic=vpc-profiles&interface=ui&q=s390x&tags=vpc
	i, err := ibmcloud.NewIsInstance(ctx,
		resourcesUtil.GetResourceName(*r.prefix, stackIBMS390, "is"),
		instanceArgs)
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputUsername), pulumi.String(defaultUser))
	_, err = ibmcloud.NewIsInstanceNetworkInterfaceFloatingIp(ctx,
		resourcesUtil.GetResourceName(*r.prefix, stackIBMS390, "fipassoc"),
		&ibmcloud.IsInstanceNetworkInterfaceFloatingIpArgs{
			FloatingIp: n.Floatingip.ID(),
			Instance:   i.ID(),
			NetworkInterface: i.PrimaryNetworkInterface.ApplyT(
				func(pni ibmcloud.IsInstancePrimaryNetworkInterface) string {
					return *pni.Id
				},
			).(pulumi.StringOutput),
		})
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, outputHost), n.Floatingip.Address)
	_, err = remote.NewCommand(ctx,
		resourcesUtil.GetResourceName(*r.prefix, stackIBMS390, "readiness-cmd"),
		&remote.CommandArgs{
			Connection: remote.ConnectionArgs{
				Host:       n.Floatingip.Address,
				User:       pulumi.String(defaultUser),
				PrivateKey: pk.PrivateKeyOpenssh,
			},
			Create: pulumi.String(command.CommandPing),
			Update: pulumi.String(command.CommandPing),
		}, pulumi.Timeouts(
			&pulumi.CustomTimeouts{
				Create: command.RemoteTimeout,
				Update: command.RemoteTimeout}),
		pulumi.DependsOn([]pulumi.Resource{i}))
	return err
}

// buildUserDataInput returns a pulumi.StringPtrInput for the IBM Z instance
// UserData field. If a GitLab runner token output is available it uses ApplyT
// to embed the runner setup script after the token is resolved; otherwise it
// renders the cloud-config synchronously.
func (r *zRequest) buildUserDataInput() (pulumi.StringPtrInput, error) {
	otelSet := 0
	for _, f := range []string{r.otelAppCode, r.otelAuthToken, r.otelIndex} {
		if f != "" {
			otelSet++
		}
	}
	if otelSet > 0 && otelSet < 3 {
		return nil, fmt.Errorf("partial otel configuration: --otel-app-code, --otel-auth-token, and --otel-index must all be set together")
	}
	hasOtel := otelSet == 3

	ghRunnerScript := ""
	if ghRunnerArgs := github.GetRunnerArgs(); ghRunnerArgs != nil {
		s, err := integrations.GetIntegrationSnippetAsCloudInitWritableFile(ghRunnerArgs, defaultUser)
		if err != nil {
			return nil, err
		}
		ghRunnerScript = *s
	}

	if r.glAuthToken != nil {
		localArgs := *r.glRunnerArgsCopy
		localGHScript := ghRunnerScript
		localArgs.LogToJournald = hasOtel
		return r.glAuthToken.ApplyT(func(token string) (*string, error) {
			localArgs.AuthToken = token
			glSnippet, err := integrations.GetIntegrationSnippetAsCloudInitWritableFile(&localArgs, defaultUser)
			if err != nil {
				return nil, err
			}
			var otelArgs *otelcol.OtelcolArgs
			if hasOtel {
				otelArgs = r.otelArgs(true)
			}
			ud, err := izUserData(otelArgs, *glSnippet, localGHScript)
			if err != nil {
				return nil, err
			}
			return &ud, nil
		}).(pulumi.StringPtrOutput), nil
	}
	if hasOtel || ghRunnerScript != "" {
		var otelArgs *otelcol.OtelcolArgs
		if hasOtel {
			otelArgs = r.otelArgs(false)
		}
		ud, err := izUserData(otelArgs, "", ghRunnerScript)
		if err != nil {
			return nil, fmt.Errorf("failed to render user data: %w", err)
		}
		return pulumi.StringPtr(ud), nil
	}
	return nil, nil
}

func (r *zRequest) otelArgs(monitorGitLabRunner bool) *otelcol.OtelcolArgs {
	return &otelcol.OtelcolArgs{
		AppCode:             r.otelAppCode,
		AuthToken:           r.otelAuthToken,
		Index:               r.otelIndex,
		Endpoint:            r.otelEndpoint,
		Arch:                otelcol.S390x,
		SyslogPath:          "/var/log/syslog",
		SecurePath:          "/var/log/auth.log",
		ExtraAttrs:          r.otelExtraAttrs,
		MonitorGitLabRunner: monitorGitLabRunner,
	}
}

func izUserData(otelArgs *otelcol.OtelcolArgs, glRunnerScript, ghRunnerScript string) (string, error) {
	otelScript := ""
	if otelArgs != nil {
		s, err := otelcol.GetSnippetAsCloudInitWritableFile(otelArgs)
		if err != nil {
			return "", err
		}
		otelScript = *s
	}
	script, err := file.Template(
		userDataValues{
			OtelColScript:         otelScript,
			GitLabRunnerScript:    glRunnerScript,
			GHActionsRunnerScript: ghRunnerScript,
		},
		string(CloudConfig))
	if err != nil {
		return "", err
	}
	// IBM Cloud VPC passes user_data as-is to cloud-init, so we cannot
	// send a bare base64 string (cloud-init won't recognise it). Wrapping in
	// a MIME multipart envelope with Content-Transfer-Encoding: base64 tells
	// cloud-init to decode the payload before processing.
	const boundary = "MAPT-CLOUD-CONFIG"
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	return strings.Join([]string{
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="` + boundary + `"`,
		"",
		"--" + boundary,
		`Content-Type: text/cloud-config; charset="us-ascii"`,
		"Content-Transfer-Encoding: base64",
		"",
		encoded,
		"--" + boundary + "--",
		"",
	}, "\n"), nil
}

func manageResults(mCtx *mc.Context, stackResult auto.UpResult, prefix string) error {
	return output.Write(stackResult, mCtx.GetResultsOutputPath(), map[string]string{
		fmt.Sprintf("%s-%s", prefix, outputUsername):       "username",
		fmt.Sprintf("%s-%s", prefix, outputUserPrivateKey): "id_rsa",
		fmt.Sprintf("%s-%s", prefix, outputHost):           "host",
	})
}

// isKey creates a 4096-bit RSA TLS key pair and registers the public key as
// an IBM Cloud VPC SSH key. Pass rg=nil to place the key in the account
// default resource group.
func isKey(ctx *pulumi.Context, mCtx *mc.Context, prefix, cId string, rg *ibmcloud.ResourceGroup, tags pulumi.StringArray) (*tls.PrivateKey, *ibmcloud.IsSshKey, error) {
	pk, err := tls.NewPrivateKey(
		ctx,
		resourcesUtil.GetResourceName(prefix, cId, "pk"),
		&tls.PrivateKeyArgs{
			Algorithm: pulumi.String("RSA"),
			RsaBits:   pulumi.Int(4096),
		})
	if err != nil {
		return nil, nil, err
	}
	if mCtx.Debug() {
		pk.PublicKeyOpenssh.ApplyT(
			func(publicKey string) error {
				logging.Debugf("ssh key fingerprint: %s", ssh.Fingerprint(publicKey))
				return nil
			})
	}
	sshKeyArgs := &ibmcloud.IsSshKeyArgs{
		Name:      pulumi.String(mCtx.ProjectName()),
		PublicKey: pk.PublicKeyOpenssh,
		Tags:      tags,
	}
	if rg != nil {
		sshKeyArgs.ResourceGroup = rg.ID()
	}
	pik, err := ibmcloud.NewIsSshKey(ctx,
		resourcesUtil.GetResourceName(prefix, cId, "pik"),
		sshKeyArgs)
	return pk, pik, err
}
