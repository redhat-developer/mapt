package snc

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/mapt-oss/pulumi-ibmcloud/sdk/go/ibmcloud"
	"github.com/pulumi/pulumi-command/sdk/go/command/remote"
	"github.com/pulumi/pulumi-tls/sdk/v5/go/tls"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/redhat-developer/mapt/pkg/manager"
	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	ibmcloudp "github.com/redhat-developer/mapt/pkg/provider/ibmcloud"
	icdata "github.com/redhat-developer/mapt/pkg/provider/ibmcloud/data"
	"github.com/redhat-developer/mapt/pkg/provider/ibmcloud/modules/network"
	"github.com/redhat-developer/mapt/pkg/provider/util/command"
	"github.com/redhat-developer/mapt/pkg/provider/util/security"
	apiSNC "github.com/redhat-developer/mapt/pkg/target/service/snc"
	"github.com/redhat-developer/mapt/pkg/target/service/snc/profile"
	"github.com/redhat-developer/mapt/pkg/util"
	"github.com/redhat-developer/mapt/pkg/util/file"
	"github.com/redhat-developer/mapt/pkg/util/logging"
	resourcesUtil "github.com/redhat-developer/mapt/pkg/util/resources"
	"github.com/redhat-developer/mapt/pkg/util/ssh"
)

var kubeconfigURLPattern = regexp.MustCompile(`https://api\.crc\.testing:\d+`)

//go:embed cloud-config
var cloudConfigTemplate []byte

type dataValues struct {
	Username          string
	PubKey            string
	PublicIP          string
	PullSecretB64     string
	KubeAdminPassword string
	DeveloperPassword string
	EtcdSurgeryScript string
	EtcdCertScript    string
}

type sncRequest struct {
	mCtx                    *mc.Context
	prefix                  *string
	version                 *string
	disableClusterReadiness bool
	spot                    bool
	pullSecretFile          *string
	offeringCRN             *string
	profile                 string
	diskSize                int
	zone                    *string
	vpcID                   *string
	subnetID                *string
	subnetCIDR              *string
	profiles                []string
	operatorChannels        map[string]string
	catalogSources          map[string]string
	// bareMetal is true when the request needs nested virtualization. IBM
	// Cloud provides it on a bare metal server only.
	bareMetal bool
	// imageID is the VPC image for the catalog offering. A bare metal server
	// takes an image ID, not a catalog offering CRN.
	imageID *string
}

func Create(mCtxArgs *mc.ContextArgs, args *apiSNC.SNCArgs) (*apiSNC.SNCResults, error) {
	ibmcloudProvider := ibmcloudp.Provider()
	mCtx, err := mc.Init(mCtxArgs, ibmcloudProvider)
	if err != nil {
		return nil, err
	}
	if err := profile.Validate(args.Profiles); err != nil {
		return nil, err
	}
	if err := profile.ValidateOperatorOverrides(args.OperatorChannels, args.CatalogSources); err != nil {
		return nil, err
	}
	version := args.Version
	var offeringCRN string
	if version == "" {
		v, crn, err := icdata.GetLatestCatalogOfferingVersionCRN(args.Arch, icdata.OfferingSelectPrivate)
		if err != nil {
			return nil, fmt.Errorf("detecting latest SNC version: %w", err)
		}
		version = v
		offeringCRN = crn
		logging.Infof("version not set, use latest published version %s", version)
		logging.Debugf("Catalog offering CRN: %s", crn)
	} else {
		offeringName := imageName(version, args.Arch)
		logging.Debugf("Looking up catalog offering %s", offeringName)
		crn, err := icdata.GetCatalogOfferingVersionCRN(offeringName, icdata.OfferingSelectPrivate)
		if err != nil {
			return nil, fmt.Errorf("looking up catalog offering for version %s: %w", version, err)
		}
		offeringCRN = crn
		logging.Debugf("Found offering CRN: %s", offeringCRN)
	}
	// Zone comes from IC_ZONE, except in subnet mode where it is discovered
	// from the subnet; a set IC_ZONE is then validated against the subnet's
	// zone (in network.New, and earlier here for the bare metal capacity
	// check).
	var subnetID *string
	if s := strings.TrimSpace(args.SubnetID); s != "" {
		subnetID = &s
	}
	var zone *string
	if subnetID != nil {
		zone = ibmcloudProvider.ZoneIfSet()
	} else {
		z, err := ibmcloudProvider.Zone()
		if err != nil {
			return nil, err
		}
		zone = z
	}

	prefix := util.If(len(args.Prefix) > 0, args.Prefix, "main")
	bareMetal := args.ComputeRequest != nil && args.ComputeRequest.NestedVirt
	diskSize := defaultDiskSize
	computeProfile := defaultProfile
	if args.ComputeRequest != nil {
		if args.ComputeRequest.DiskSize != nil {
			diskSize = *args.ComputeRequest.DiskSize
		}
		if len(args.ComputeRequest.ComputeSizes) > 0 {
			// A named profile wins over the selection. The caller must name a
			// metal profile when nested virtualization is requested.
			computeProfile = args.ComputeRequest.ComputeSizes[0]
		} else if bareMetal {
			profiles, err := icdata.NewBareMetalSelector().Select(args.ComputeRequest)
			if err != nil {
				return nil, fmt.Errorf("selecting bare metal profile: %w", err)
			}
			computeProfile = profiles[0]
		} else if args.ComputeRequest.CPUs > 0 || args.ComputeRequest.MemoryGib > 0 {
			profiles, err := icdata.NewComputeSelector().Select(args.ComputeRequest)
			if err != nil {
				return nil, fmt.Errorf("selecting compute profile: %w", err)
			}
			computeProfile = profiles[0]
		}
	}
	if bareMetal {
		// A bare metal server boots from its local disks. The prototype has no
		// boot volume, so the disk size does not apply.
		if args.ComputeRequest.DiskSize != nil {
			logging.Warnf("--disk-size is ignored for a bare metal server: the server boots from its local disks")
		}
	}
	// A bare metal server takes no spot capacity.
	spot := args.Spot != nil && args.Spot.Spot
	if spot {
		if bareMetal {
			return nil, fmt.Errorf("spot is not available for a bare metal server: omit --spot when nested virtualization is requested")
		}
		ok, err := icdata.ProfileSupportsSpot(computeProfile)
		if err != nil {
			return nil, fmt.Errorf("checking spot support for profile %s: %w", computeProfile, err)
		}
		if !ok {
			return nil, fmt.Errorf("profile %s does not support spot instances", computeProfile)
		}
	}
	var imageID *string
	if bareMetal {
		id, err := icdata.GetImageIDByCatalogOfferingCRN(offeringCRN)
		if err != nil {
			return nil, fmt.Errorf("resolving the image for the bare metal server: %w", err)
		}
		imageID = &id
		logging.Debugf("Image for bare metal server: %s", id)
		// The capacity check needs a plain zone string before Pulumi starts.
		// In subnet mode the zone comes from the subnet lookup.
		capacityZone := zone
		if subnetID != nil {
			sn, err := icdata.GetSubnet(*subnetID)
			if err != nil {
				return nil, fmt.Errorf("resolving subnet %s: %w", *subnetID, err)
			}
			if zone != nil && *zone != sn.Zone {
				return nil, fmt.Errorf("IC_ZONE %s does not match zone %s of subnet %s", *zone, sn.Zone, *subnetID)
			}
			capacityZone = &sn.Zone
		}
		if err := icdata.NewBareMetalSelector().CheckCapacity(computeProfile, *capacityZone); err != nil {
			return nil, err
		}
	}

	var vpcID *string
	if args.VpcID != "" {
		vpcID = &args.VpcID
	}
	var subnetCIDR *string
	if c := strings.TrimSpace(args.SubnetCIDR); c != "" {
		subnetCIDR = &c
	}
	r := &sncRequest{
		mCtx:                    mCtx,
		prefix:                  &prefix,
		version:                 &version,
		disableClusterReadiness: args.DisableClusterReadiness,
		pullSecretFile:          &args.PullSecretFile,
		offeringCRN:             &offeringCRN,
		profile:                 computeProfile,
		diskSize:                diskSize,
		spot:                    spot,
		bareMetal:               bareMetal,
		imageID:                 imageID,
		zone:                    zone,
		vpcID:                   vpcID,
		subnetID:                subnetID,
		subnetCIDR:              subnetCIDR,
		profiles:                args.Profiles,
		operatorChannels:        args.OperatorChannels,
		catalogSources:          args.CatalogSources,
	}
	cs := manager.Stack{
		StackName:           mCtx.StackNameByProject(apiSNC.StackName),
		ProjectName:         mCtx.ProjectName(),
		BackedURL:           mCtx.BackedURL(),
		ProviderCredentials: ibmcloudp.DefaultCredentials,
		DeployFunc:          r.deploy,
	}
	sr, err := manager.UpStack(mCtx, cs)
	if err != nil {
		return nil, fmt.Errorf("stack creation failed: %w", err)
	}
	return apiSNC.Results(sr, &prefix,
		mCtx.GetResultsOutputPath(),
		nil,
		r.disableClusterReadiness)
}

func Destroy(mCtxArgs *mc.ContextArgs) error {
	logging.Debug("Run openshift-snc destroy")
	mCtx, err := mc.Init(mCtxArgs, ibmcloudp.Provider())
	if err != nil {
		return err
	}
	if err := ibmcloudp.DestroyStack(mCtx, apiSNC.StackName); err != nil {
		return err
	}
	return ibmcloudp.CleanupState(mCtx)
}

func (r *sncRequest) deploy(ctx *pulumi.Context) error {
	userTags := ibmcloudp.TagsAsStringArray(r.mCtx.GetTags())

	rg, err := ibmcloud.NewResourceGroup(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "rg"),
		&ibmcloud.ResourceGroupArgs{
			Name: pulumi.String(r.mCtx.ProjectName()),
			Tags: userTags,
		})
	if err != nil {
		return err
	}

	// r.zone is nil in subnet mode; the zone is then discovered from the
	// subnet. Consumers use the resolved n.Zone instead of the raw IC_ZONE.
	n, err := network.New(ctx, &network.NetworkArgs{
		Prefix:      *r.prefix,
		ComponentID: ibmCloudSNCID,
		Name:        fmt.Sprintf("%s-%s", *r.prefix, r.mCtx.ProjectName()),
		Zone:        r.zone,
		RG:          rg,
		Tags:        userTags,
		VpcID:       r.vpcID,
		SubnetID:    r.subnetID,
		SubnetCIDR:  r.subnetCIDR,
	})
	if err != nil {
		return err
	}

	if err := addSNCSecurityGroupRules(ctx, r.prefix, n.SecurityGroup); err != nil {
		return err
	}

	pk, pik, err := isKey(ctx, r.mCtx, *r.prefix, ibmCloudSNCID, rg, userTags)
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputUserPrivateKey),
		pk.PrivateKeyPem)
	if r.mCtx.Debug() {
		pk.PublicKeyOpenssh.ApplyT(func(publicKey string) error {
			logging.Debugf("ssh key fingerprint: %s", ssh.Fingerprint(publicKey))
			return nil
		})
	}

	kaPassword, err := security.CreatePassword(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "kubeadminpassword"))
	if err != nil {
		return err
	}
	devPassword, err := security.CreatePassword(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "devpassword"))
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputKubeAdminPass),
		kaPassword.Result)
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputDeveloperPass),
		devPassword.Result)

	ud, err := r.userData(pk.PublicKeyOpenssh, n.Floatingip.Address,
		kaPassword.Result, devPassword.Result)
	if err != nil {
		return err
	}

	instance, fipAssoc, err := r.provisionServer(ctx, &serverArgs{
		Network:       n,
		ResourceGroup: rg,
		SSHKey:        pik,
		UserData:      ud,
		Tags:          userTags,
	})
	if err != nil {
		return err
	}

	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputUsername),
		pulumi.String(defaultUser))
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputHost),
		n.Floatingip.Address)

	kc, err := kubeconfig(ctx, r.prefix, n.Floatingip.Address, pk,
		*r.version, r.disableClusterReadiness, []pulumi.Resource{fipAssoc})
	if err != nil {
		return err
	}
	ctx.Export(fmt.Sprintf("%s-%s", *r.prefix, apiSNC.OutputKubeconfig),
		pulumi.ToSecret(kc))

	if len(r.profiles) > 0 {
		k8sProvider, err := profile.NewK8sProvider(ctx, "k8s-provider", kc)
		if err != nil {
			return err
		}
		if err := profile.Deploy(ctx, r.profiles, &profile.DeployArgs{
			K8sProvider:      k8sProvider,
			Kubeconfig:       kc,
			Prefix:           *r.prefix,
			DeletedWith:      instance,
			OperatorChannels: r.operatorChannels,
			CatalogSources:   r.catalogSources,
		}); err != nil {
			return err
		}
	}

	return nil
}

// serverArgs holds the resources the server hosts. Both the virtual server
// instance and the bare metal server use the same VPC, subnet, security group
// and floating IP. The zone comes from the network context.
type serverArgs struct {
	Network       *network.Network
	ResourceGroup *ibmcloud.ResourceGroup
	SSHKey        *ibmcloud.IsSshKey
	UserData      pulumi.StringPtrInput
	Tags          pulumi.StringArray
}

// provisionServer creates the compute resource and attaches the floating IP to
// its primary network interface. A request for nested virtualization takes the
// bare metal server, because a virtual server instance cannot supply /dev/kvm
// to the guest.
func (r *sncRequest) provisionServer(ctx *pulumi.Context,
	a *serverArgs,
) (pulumi.Resource, pulumi.Resource, error) {
	if r.bareMetal {
		return r.provisionBareMetalServer(ctx, a)
	}
	return r.provisionInstance(ctx, a)
}

func (r *sncRequest) provisionInstance(ctx *pulumi.Context,
	a *serverArgs,
) (pulumi.Resource, pulumi.Resource, error) {
	instanceArgs := &ibmcloud.IsInstanceArgs{
		Name: pulumi.String(r.mCtx.ProjectName()),
		CatalogOffering: &ibmcloud.IsInstanceCatalogOfferingArgs{
			VersionCrn: pulumi.StringPtr(*r.offeringCRN),
		},
		Profile: pulumi.String(r.profile),
		Vpc:     a.Network.VPCID,
		Zone:    a.Network.Zone,
		BootVolume: &ibmcloud.IsInstanceBootVolumeArgs{
			Size: pulumi.Int(r.diskSize),
		},
		ResourceGroup: a.ResourceGroup.ID(),
		Keys:          pulumi.StringArray{a.SSHKey.ID()},
		Tags:          a.Tags,
		PrimaryNetworkInterface: &ibmcloud.IsInstancePrimaryNetworkInterfaceArgs{
			Subnet: a.Network.SubnetID,
			SecurityGroups: pulumi.StringArray{
				a.Network.SecurityGroup.ID(),
			},
		},
		UserData: a.UserData,
	}
	if r.spot {
		instanceArgs.Availability = ibmcloud.IsInstanceAvailabilityArgs{
			Class: pulumi.String("spot"),
		}
	}
	i, err := ibmcloud.NewIsInstance(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "is"),
		instanceArgs)
	if err != nil {
		return nil, nil, err
	}

	fipAssoc, err := ibmcloud.NewIsInstanceNetworkInterfaceFloatingIp(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "fipassoc"),
		&ibmcloud.IsInstanceNetworkInterfaceFloatingIpArgs{
			FloatingIp: a.Network.Floatingip.ID(),
			Instance:   i.ID(),
			NetworkInterface: i.PrimaryNetworkInterface.ApplyT(
				func(pni ibmcloud.IsInstancePrimaryNetworkInterface) string {
					return *pni.Id
				},
			).(pulumi.StringOutput),
		})
	if err != nil {
		return nil, nil, err
	}
	return i, fipAssoc, nil
}

func (r *sncRequest) provisionBareMetalServer(ctx *pulumi.Context,
	a *serverArgs,
) (pulumi.Resource, pulumi.Resource, error) {
	if r.imageID == nil {
		return nil, nil, fmt.Errorf("bare metal server needs an image ID")
	}
	bms, err := ibmcloud.NewIsBareMetalServer(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "is"),
		&ibmcloud.IsBareMetalServerArgs{
			Name:          pulumi.String(r.mCtx.ProjectName()),
			Image:         pulumi.String(*r.imageID),
			Profile:       pulumi.String(r.profile),
			Vpc:           a.Network.VPCID,
			Zone:          a.Network.Zone,
			ResourceGroup: a.ResourceGroup.ID(),
			Keys:          pulumi.StringArray{a.SSHKey.ID()},
			Tags:          a.Tags,
			PrimaryNetworkInterface: &ibmcloud.IsBareMetalServerPrimaryNetworkInterfaceArgs{
				Subnet: a.Network.SubnetID,
				SecurityGroups: pulumi.StringArray{
					a.Network.SecurityGroup.ID(),
				},
			},
			UserData: a.UserData,
		})
	if err != nil {
		return nil, nil, err
	}

	fipAssoc, err := ibmcloud.NewIsBareMetalServerNetworkInterfaceFloatingIp(ctx,
		resourcesUtil.GetResourceName(*r.prefix, ibmCloudSNCID, "fipassoc"),
		&ibmcloud.IsBareMetalServerNetworkInterfaceFloatingIpArgs{
			FloatingIp:      a.Network.Floatingip.ID(),
			BareMetalServer: bms.ID(),
			NetworkInterface: bms.PrimaryNetworkInterface.ApplyT(
				func(pni ibmcloud.IsBareMetalServerPrimaryNetworkInterface) string {
					// The API fills the primary network interface after the create.
					// An empty value makes the floating IP association fail with
					// the server state instead of a nil dereference.
					if pni.Id == nil {
						return ""
					}
					return *pni.Id
				},
			).(pulumi.StringOutput),
		})
	if err != nil {
		return nil, nil, err
	}
	return bms, fipAssoc, nil
}

func addSNCSecurityGroupRules(ctx *pulumi.Context, prefix *string, sg *ibmcloud.IsSecurityGroup) error {
	for _, port := range []int{apiSNC.PortHTTPS, apiSNC.PortAPI} {
		_, err := ibmcloud.NewIsSecurityGroupRule(ctx,
			resourcesUtil.GetResourceName(*prefix, ibmCloudSNCID, fmt.Sprintf("sgr%d", port)),
			&ibmcloud.IsSecurityGroupRuleArgs{
				Group:     sg.ID(),
				Direction: pulumi.String("inbound"),
				Remote:    pulumi.String("0.0.0.0/0"),
				Protocol:  pulumi.String("tcp"),
				PortMin:   pulumi.Int(port),
				PortMax:   pulumi.Int(port),
			})
		if err != nil {
			return err
		}
	}
	return nil
}

func isKey(ctx *pulumi.Context, mCtx *mc.Context, prefix, cId string,
	rg *ibmcloud.ResourceGroup, tags pulumi.StringArray,
) (*tls.PrivateKey, *ibmcloud.IsSshKey, error) {
	pk, err := tls.NewPrivateKey(ctx,
		resourcesUtil.GetResourceName(prefix, cId, "pk"),
		&tls.PrivateKeyArgs{
			Algorithm: pulumi.String("RSA"),
			RsaBits:   pulumi.Int(4096),
		})
	if err != nil {
		return nil, nil, err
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

func (r *sncRequest) userData(
	pubKey, ip pulumi.StringOutput,
	kaPass, devPass pulumi.StringOutput,
) (pulumi.StringPtrInput, error) {
	ps, err := os.ReadFile(*r.pullSecretFile)
	if err != nil {
		return nil, err
	}
	psB64 := base64.StdEncoding.EncodeToString(ps)

	wrapped := pulumi.All(pubKey, ip, kaPass, devPass).ApplyT(
		func(args []interface{}) (*string, error) {
			data := dataValues{
				Username:          defaultUser,
				PubKey:            args[0].(string),
				PublicIP:          args[1].(string),
				PullSecretB64:     psB64,
				KubeAdminPassword: args[2].(string),
				DeveloperPassword: args[3].(string),
				EtcdSurgeryScript: apiSNC.EtcdSurgeryScript(),
				EtcdCertScript:    apiSNC.EtcdCertScript(),
			}
			rawCC, err := file.Template(data, string(cloudConfigTemplate))
			if err != nil {
				return nil, err
			}
			result := mimeWrapCloudConfig(rawCC)
			return &result, nil
		}).(pulumi.StringPtrOutput)
	return wrapped, nil
}

func mimeWrapCloudConfig(rawCC string) string {
	const boundary = "MAPT-CLOUD-CONFIG"
	encoded := base64.StdEncoding.EncodeToString([]byte(rawCC))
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
	}, "\n")
}

func kubeconfig(ctx *pulumi.Context, prefix *string, ip pulumi.StringOutput,
	mk *tls.PrivateKey, ocpVersion string, disableClusterReadiness bool,
	dependencies []pulumi.Resource,
) (pulumi.StringOutput, error) {
	sshReadyCmd, err := remote.NewCommand(ctx,
		resourcesUtil.GetResourceName(*prefix, ibmCloudSNCID, "ssh-ready"),
		&remote.CommandArgs{
			Connection: remote.ConnectionArgs{
				Host:           ip,
				User:           pulumi.String(defaultUser),
				PrivateKey:     mk.PrivateKeyOpenssh,
				DialErrorLimit: pulumi.Int(-1),
			},
			Create: pulumi.String(command.CommandPing),
			Update: pulumi.String(command.CommandPing),
		},
		pulumi.Timeouts(&pulumi.CustomTimeouts{Create: command.RemoteTimeout, Update: command.RemoteTimeout}),
		pulumi.DependsOn(dependencies))
	if err != nil {
		return pulumi.StringOutput{}, err
	}

	readinessCmd := util.If(disableClusterReadiness,
		apiSNC.CommandKubeconfigExists, apiSNC.CommandCrcReadiness)
	ocpReadyCmd, err := remote.NewCommand(ctx,
		resourcesUtil.GetResourceName(*prefix, ibmCloudSNCID, "ocp-ready"),
		&remote.CommandArgs{
			Connection: remote.ConnectionArgs{
				Host:           ip,
				User:           pulumi.String(defaultUser),
				PrivateKey:     mk.PrivateKeyOpenssh,
				DialErrorLimit: pulumi.Int(-1),
			},
			Create: pulumi.String(readinessCmd),
			Update: pulumi.String(readinessCmd),
		},
		pulumi.Timeouts(&pulumi.CustomTimeouts{Create: command.RemoteTimeout, Update: command.RemoteTimeout}),
		pulumi.DependsOn([]pulumi.Resource{sshReadyCmd}))
	if err != nil {
		return pulumi.StringOutput{}, err
	}

	caCmd := apiSNC.CommandCaServiceRan(ocpVersion)
	ocpCaCmd, err := remote.NewCommand(ctx,
		resourcesUtil.GetResourceName(*prefix, ibmCloudSNCID, "ocp-ca"),
		&remote.CommandArgs{
			Connection: remote.ConnectionArgs{
				Host:           ip,
				User:           pulumi.String(defaultUser),
				PrivateKey:     mk.PrivateKeyOpenssh,
				DialErrorLimit: pulumi.Int(-1),
			},
			Create: pulumi.String(caCmd),
			Update: pulumi.String(caCmd),
		},
		pulumi.Timeouts(&pulumi.CustomTimeouts{Create: command.RemoteTimeout, Update: command.RemoteTimeout}),
		pulumi.DependsOn([]pulumi.Resource{ocpReadyCmd}))
	if err != nil {
		return pulumi.StringOutput{}, err
	}

	getKCCmd := "sudo cat /opt/crc/kubeconfig"
	getKC, err := remote.NewCommand(ctx,
		resourcesUtil.GetResourceName(*prefix, ibmCloudSNCID, "kc"),
		&remote.CommandArgs{
			Connection: remote.ConnectionArgs{
				Host:           ip,
				User:           pulumi.String(defaultUser),
				PrivateKey:     mk.PrivateKeyOpenssh,
				DialErrorLimit: pulumi.Int(-1),
			},
			Create: pulumi.String(getKCCmd),
			Update: pulumi.String(getKCCmd),
			// The kubeconfig carries the cluster admin cert and key, so it must
			// not be streamed to the logs; it is only exposed as a secret output.
			Logging: remote.LoggingNone,
		},
		pulumi.Timeouts(&pulumi.CustomTimeouts{Create: command.RemoteTimeout, Update: command.RemoteTimeout}),
		pulumi.DependsOn([]pulumi.Resource{ocpCaCmd}),
		pulumi.AdditionalSecretOutputs([]string{"stdout"}))
	if err != nil {
		return pulumi.StringOutput{}, err
	}

	kc := pulumi.All(getKC.Stdout, ip).ApplyT(
		func(args []interface{}) string {
			return kubeconfigURLPattern.ReplaceAllString(
				args[0].(string),
				fmt.Sprintf("https://api.%s.nip.io:6443", args[1].(string)))
		}).(pulumi.StringOutput)
	return kc, nil
}
