package params

import (
	"fmt"
	"os"
	"strings"

	"github.com/redhat-developer/mapt/pkg/integrations/github"
	"github.com/redhat-developer/mapt/pkg/integrations/gitlab"
	cr "github.com/redhat-developer/mapt/pkg/provider/api/compute-request"
	spotTypes "github.com/redhat-developer/mapt/pkg/provider/api/spot"
	"github.com/redhat-developer/mapt/pkg/util"
	"github.com/redhat-developer/mapt/pkg/util/logging"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

const (
	ProjectName                  string = "project-name"
	ProjectNameDesc              string = "project name to identify the instance of the stack"
	BackedURL                    string = "backed-url"
	BackedURLDesc                string = "backed for stack state. (local) file:///path/subpath (s3) s3://existing-bucket, (ibm cos) cos://existing-bucket, (azure) azblob://existing-blobcontainer. See more https://www.pulumi.com/docs/iac/concepts/state-and-backends/#using-a-self-managed-backend"
	ConnectionDetailsOutput      string = "conn-details-output"
	ConnectionDetailsOutputDesc  string = "path to export host connection information (host, username and privateKey)"
	Debug                        string = "debug"
	DebugDesc                    string = "Enable debug traces and set verbosity to max. Typically to get information to troubleshooting an issue."
	DebugLevel                   string = "debug-level"
	DebugLevelDefault            uint   = 3
	DebugLevelDesc               string = "Set the level of verbosity on debug. You can set from minimum 1 to max 9."
	LinuxArch                    string = "arch"
	LinuxArchDesc                string = "architecture for the machine. Allowed x86_64 or arm64"
	LinuxArchDefault             string = "x86_64"
	SupportedHostID              string = "host-id"
	SupportedHostIDDesc          string = "host id from supported hosts list"
	AvailabilityZones            string = "availability-zones"
	AvailabilityZonesDesc        string = "List of comma separated azs to check. If empty all will be searched"
	RHMajorVersion               string = "rh-major-version"
	RHMajorVersionDesc           string = "major version for rhel image 7, 8 or 9"
	RHSubcriptionUsername        string = "rh-subscription-username"
	RHSubcriptionUsernameDesc    string = "username for rhel subcription"
	RHSubcriptionPassword        string = "rh-subscription-password"
	RHSubcriptionPasswordDesc    string = "password for rhel subcription"
	FedoraMajorVersion           string = "fedora-major-version"
	FedoraMajorVersionDesc       string = "major version for fedora image 36, 37, ..."
	MacOSMajorVersion            string = "macos-major-version"
	MacOSMajorVersionDesc        string = "major version for macos image 12, 13, ..."
	AMIIDName                    string = "ami-id"
	AMIIDDesc                    string = "id for the source ami"
	AMINameName                  string = "ami-name"
	AMINameDesc                  string = "name for the source ami"
	AMISourceRegion              string = "ami-region"
	AMISourceRegionDesc          string = "region for the ami to be copied worldwide"
	Tags                         string = "tags"
	TagsDesc                     string = "tags to add on each resource (--tags name1=value1,name2=value2)"
	GHActionsRunnerTokenDesc     string = "Token needed for registering the Github Actions Runner token"
	GHActionsRunnerRepoDesc      string = "Full URL of the repository where the Github Actions Runner should be registered"
	GHActionsRunnerOrgDesc       string = "GitHub organization name where the runner should be registered (mutually exclusive with --ghactions-runner-repo)"
	GHActionsRunnerLabelsDesc    string = "List of labels separated by comma to be added to the self-hosted runner"
	GHActionsRunnerEphemeralDesc string = "Configure the runner as ephemeral: it executes a single job then deregisters automatically"

	GHActionsRunnerJITConfigFileDesc string = "Path to a file holding a just-in-time runner config (base64, from the GitHub API). The runner takes one job and GitHub then removes it. Not combinable with the token, App, labels or ephemeral options"

	// Compute request
	memory              string = "memory"
	memoryDesc          string = "Amount of RAM for the cloud instance in GiB"
	cpus                string = "cpus"
	cpusDesc            string = "Number of CPUs for the cloud instance"
	gpus                string = "gpus"
	gpusDesc            string = "Number of GPUs for the cloud instance"
	gpuManufacturer     string = "gpu-manufacturer"
	gpuManufacturerDesc string = "Manufacturer company name for GPU. (i.e. NVIDIA)"
	nestedVirt          string = "nested-virt"
	nestedVirtDesc      string = "Use cloud instance that has nested virtualization support"
	computeSizes        string = "compute-sizes"
	computeSizesDesc    string = "Comma seperated list of sizes for the machines to be requested. If set this takes precedence over compute by args"
	computeFamilies     string = "compute-families"
	computeFamiliesDesc string = "Comma-separated allowlist of compute family prefixes (e.g. m5,m6i,m7i for AWS; D8v3,E16v4 for Azure). Empty means no restriction. Only used when --compute-sizes is not set."
	diskSize            string = "disk-size"
	diskSizeDesc        string = "Disk size in GB for the cloud instance"
	diskSizeDefault     int    = 200

	CreateCmdName  string = "create"
	DestroyCmdName string = "destroy"

	ghActionsRunnerToken     string = "ghactions-runner-token"
	ghActionsRunnerRepo      string = "ghactions-runner-repo"
	ghActionsRunnerOrg       string = "ghactions-runner-org"
	ghActionsRunnerLabels    string = "ghactions-runner-labels"
	ghActionsRunnerEphemeral string = "ghactions-runner-ephemeral"

	ghActionsRunnerJITConfigFile string = "ghactions-runner-jitconfig-file"

	ghActionsAppID                 string = "ghactions-app-id"
	ghActionsAppIDDesc             string = "GitHub App ID used to authenticate and generate a runner registration token"
	ghActionsAppInstallationID     string = "ghactions-app-installation-id"
	ghActionsAppInstallationIDDesc string = "GitHub App installation ID for the target organization or repository"
	ghActionsAppPrivateKey         string = "ghactions-app-private-key"
	ghActionsAppPrivateKeyDesc     string = "Path to the GitHub App RSA private key PEM file"

	glRunnerToken         string = "glrunner-token"
	glRunnerTokenDesc     string = "GitLab token with create_runner scope (personal access token, group/project access token, or service account token)"
	glRunnerProjectID     string = "glrunner-project-id"
	glRunnerProjectIDDesc string = "GitLab project ID for project runner registration"
	glRunnerGroupID       string = "glrunner-group-id"
	glRunnerGroupIDDesc   string = "GitLab group ID for group runner registration (alternative to --glrunner-project-id)"
	glRunnerURL           string = "glrunner-url"
	glRunnerURLDesc       string = "GitLab instance URL (e.g., https://gitlab.com, https://gitlab.example.com)"
	glRunnerURLDefault    string = "https://gitlab.com"
	glRunnerTags          string = "glrunner-tags"
	glRunnerTagsDesc      string = "List of tags separated by comma to be added to the self-hosted runner"
	glRunnerUnsecure      string = "glrunner-unsecure"
	glRunnerUnsecureDesc  string = "when set, the runner service runs as the default OS user instead of a dedicated system account; by default a locked-down gitlab-runner system user is created"

	glRunnerHTTPProxy     string = "glrunner-http-proxy"
	glRunnerHTTPProxyDesc string = "HTTP proxy URL for the runner's jobs (e.g., http://proxy.example.com:3128). Sets HTTP_PROXY and HTTPS_PROXY in upper and lower case"
	glRunnerNoProxy       string = "glrunner-no-proxy"
	glRunnerNoProxyDesc   string = "Comma-separated host names, domains or IP addresses the runner's jobs reach without the proxy. CIDR ranges are rejected"

	GlRunnerConcurrent             string = "glrunner-concurrent"
	GlRunnerConcurrentDesc         string = "maximum number of jobs the runner executes concurrently"
	GlRunnerConcurrentPowerDefault int    = 2
	GlRunnerConcurrentS390xDefault int    = 3

	//RHEL
	SubsUsername              string = "rh-subscription-username"
	SubsUsernameDesc          string = "username to register the subscription"
	SubsUserpass              string = "rh-subscription-password"
	SubsUserpassDesc          string = "password to register the subscription"
	ProfileSNC                string = "snc"
	ProfileSNCDesc            string = "if this flag is set the RHEL will be setup with SNC profile. Setting up all requirements to run https://github.com/crc-org/snc"
	RhelVersion               string = "version"
	RhelVersionDesc           string = "version for the RHEL OS"
	RhelVersionDefault        string = "9.4"
	RhelAIVersion             string = "version"
	RhelAIVersionDesc         string = "version for the RHELAI OS"
	RhelAIVersionDefault      string = "3.0.0"
	RhelAIAccelerator         string = "accelerator"
	RhelAIAccelearatorDesc    string = "accelerator type. Valid types: cuda and rocm"
	RhelAIAccelearatorDefault string = "cuda"
	RhelAICustomImage         string = "custom-image"
	RhelAICustomImageDesc     string = "custom image name to spin RHEL AI OS (AMI name for AWS, image name for Azure)"
	RhelAIMarketplace         string = "marketplace"
	RhelAIMarketplaceDesc     string = "use the cloud provider's marketplace RHEL AI image instead of a shared gallery or custom image"
	RhelAIModel               string = "model"
	RhelAIModelDesc           string = "Hugging Face model ID for RHAIIS (e.g. meta-llama/Llama-3.2-1B-Instruct)"
	RhelAIHFToken             string = "hf-token"
	RhelAIHFTokenDesc         string = "Hugging Face Hub token for model download"
	RhelAIAPIKey              string = "api-key"
	RhelAIAPIKeyDesc          string = "API key to enforce secure connections to vLLM"
	RhelAIAutoStart           string = "auto-start"
	RhelAIAutoStartDesc       string = "automatically configure and start RHAIIS after provisioning"
	RhelAIExposePorts         string = "expose-ports"
	RhelAIExposePortsDesc     string = "comma-separated list of ports to expose through the load balancer and security group (e.g. 8000,8080)"
	RhelAIVLLMExtraArgs       string = "vllm-extra-args"
	RhelAIVLLMExtraArgsDesc   string = "extra vLLM arguments appended to the RHAIIS Exec line (e.g. '--enable-auto-tool-choice --tool-call-parser llama3_json --max-model-len 16384')"

	// Serverless
	Timeout        string = "timeout"
	TimeoutDesc    string = "if timeout is set a serverless destroy actions will be set on the time according to the timeout. The Timeout value is a duration conforming to Go ParseDuration format."
	Serverless     string = "serverless"
	ServerlessDesc string = "if serverless is set the command will be executed as a serverless action."

	// Destroy
	ForceDestroy     string = "force-destroy"
	ForceDestroyDesc string = "if force-destroy is set the command will destroy even if there is a lock."
	KeepState        string = "keep-state"
	KeepStateDesc    string = "keep Pulumi state files in backend storage after successful destroy (by default, state files are removed)"

	// IBM Cloud
	SubnetID              string = "subnet-id"
	SubnetIDDesc          string = "ID of an existing VPC subnet to deploy the instance into"
	SubnetIDIbmCloudDesc  string = "ID of an existing IBM Cloud VPC subnet to deploy into. The VPC and zone are discovered from the subnet; IC_ZONE is optional (when set it must match the subnet's zone). mapt never modifies or destroys the VPC or subnet"
	SubnetCIDR            string = "subnet-cidr"
	SubnetCIDRDesc        string = "IPv4 CIDR block for the subnet mapt creates inside an existing VPC. Requires --vpc-id and cannot be combined with --subnet-id (default \"10.0.2.0/24\")"
	VpcIDIbmCloudDesc     string = "ID of an existing IBM Cloud VPC to deploy into. mapt creates its own subnet, security group and floating IP inside it and never modifies or destroys the VPC"
	WorkspaceID           string = "workspace-id"
	WorkspaceIDDesc       string = "ID of an existing Power VS workspace (cloud instance)"
	PIPrivateSubnetID     string = "pi-private-subnet-id"
	PIPrivateSubnetIDDesc string = "ID of an existing Power VS private subnet to attach the instance to"
	VPCPublicSubnetID     string = "vpc-public-subnet-id"
	VPCPublicSubnetIDDesc string = "ID of an existing VPC subnet (with public gateway, connected to Transit Gateway) for the SSH bastion"

	// IBM Power instance sizing
	PIMemory             string  = "pi-memory"
	PIMemoryDesc         string  = "PowerVS instance memory in GB"
	PIMemoryDefault      float64 = 96.0
	PIProcessors         string  = "pi-processors"
	PIProcessorsDesc     string  = "PowerVS instance processor count (shared cores)"
	PIProcessorsDefault  float64 = 24.0
	PIProcType           string  = "pi-proc-type"
	PIProcTypeDesc       string  = "PowerVS processor type (shared, dedicated, capped)"
	PIProcTypeDefault    string  = "shared"
	PISysType            string  = "pi-sys-type"
	PISysTypeDesc        string  = "PowerVS system type (e.g. e1080, s1022, s1122)"
	PISysTypeDefault     string  = "e1080"
	PIStorageType        string  = "pi-storage-type"
	PIStorageTypeDesc    string  = "PowerVS storage tier for instance and data volume (tier1, tier3)"
	PIStorageTypeDefault string  = "tier1"
	PIDiskSize           string  = "pi-disk-size"
	PIDiskSizeDesc       string  = "data volume size in GB attached to the PowerVS instance"
	PIDiskSizeDefault    int     = 300

	// IBM Z instance sizing
	IZProfile         string = "iz-profile"
	IZProfileDesc     string = "IBM Z VPC instance profile name"
	IZProfileDefault  string = "mz2-16x128"
	IZDiskSize        string = "iz-disk-size"
	IZDiskSizeDesc    string = "boot volume size in GB for the IBM Z instance (10-250 for general-purpose profile)"
	IZDiskSizeDefault int    = 250

	OtelAppCode        string = "otel-app-code"
	OtelAppCodeDesc    string = "OpenTelemetry appcode identifier (e.g. MAPT-001); when set together with --otel-auth-token, installs the otelcol-contrib filelog collector on the instance"
	OtelAuthToken      string = "otel-auth-token"
	OtelAuthTokenDesc  string = "OpenTelemetry authentication token (UUID) used to authenticate against the OTLP endpoint"
	OtelEndpoint       string = "otel-endpoint"
	OtelEndpointDesc   string = "OTLP HTTP endpoint to export logs to"
	OtelIndex          string = "otel-index"
	OtelIndexDesc      string = "Splunk index name for log routing (e.g. rh_linux)"
	OtelExtraAttrs     string = "otel-extra-attrs"
	OtelExtraAttrsDesc string = "Additional resource attributes to attach to all otelcol log records (key=value pairs)"

	// Kind
	KindCmd                   = "kind"
	KindCmdDesc               = "Manage a Kind cluster. This is not intended for production use"
	KindK8SVersion            = "version"
	KindK8SVersionDesc        = "version for k8s offered through Kind."
	KindK8SVersionDefault     = "v1.35"
	KindExtraPortMappings     = "extra-port-mappings"
	KindExtraPortMappingsDesc = "Additional port mappings for the Kind cluster. Value should be a JSON array of objects with containerPort, hostPort, and protocol properties. Example: '[{\"containerPort\": 8080, \"hostPort\": 8080, \"protocol\": \"TCP\"}]'"

	// Network
	ServiceEndpoints = "service-endpoints"
	VpcID            = "vpc-id"
	VpcIDDesc        = "ID of an existing VPC to deploy the instance into. When set, airgap is not supported and spot search is restricted to AZs with subnets in that VPC."

	// Spot
	Spot                         = "spot"
	spotDesc                     = "if spot is set the spot prices across all regions will be checked and machine will be started on best spot option (price / eviction)"
	SpotEvictionTolerance        = "spot-eviction-tolerance"
	spotToleranceDesc            = "if spot is enable we can define the minimum tolerance level of eviction. Allowed value are: lowest, low, medium, high or highest"
	spotToleranceDefault         = "lowest"
	SpotIncreaseRate             = "spot-increase-rate"
	spotPriceIncreaseRateDesc    = "Percentage to be added on top of the current calculated spot price to increase chances to get the machine"
	spotPriceIncreaseRateDefault = 30
	SpotExcludedRegions          = "spot-excluded-regions"
	spotExcludedHostedZonesDesc  = "Comma-separated list of zone IDs to exclude from spot selection"
)

func AddNetworkFlags(fs *pflag.FlagSet, desc string) {
	fs.StringSliceP(ServiceEndpoints, "", []string{}, desc)
	fs.StringP(VpcID, "", "", VpcIDDesc)
}

func NetworkServiceEndpoints() []string {
	return viper.GetStringSlice(ServiceEndpoints)
}

func NetworkVpcID() *string {
	if viper.IsSet(VpcID) {
		v := viper.GetString(VpcID)
		return &v
	}
	return nil
}

func NetworkSubnetID() *string {
	if viper.IsSet(SubnetID) {
		v := viper.GetString(SubnetID)
		return &v
	}
	return nil
}

func NetworkSubnetCIDR() *string {
	if viper.IsSet(SubnetCIDR) {
		v := viper.GetString(SubnetCIDR)
		return &v
	}
	return nil
}

func AddSpotFlags(fs *pflag.FlagSet) {
	fs.Bool(Spot, false, spotDesc)
	fs.StringP(SpotEvictionTolerance, "", spotToleranceDefault, spotToleranceDesc)
	fs.IntP(SpotIncreaseRate, "", spotPriceIncreaseRateDefault, spotPriceIncreaseRateDesc)
	fs.StringSliceP(SpotExcludedRegions, "", []string{}, spotExcludedHostedZonesDesc)
}

func SpotArgs() *spotTypes.SpotArgs {
	if viper.IsSet(Spot) {
		sa := &spotTypes.SpotArgs{
			Spot:                  viper.GetBool(Spot),
			IncreaseRate:          viper.GetInt(SpotIncreaseRate),
			ExcludedHostingPlaces: viper.GetStringSlice(SpotExcludedRegions),
		}
		if t, b := spotTypes.ParseTolerance(viper.GetString(SpotEvictionTolerance)); b {
			sa.Tolerance = t
		}
		return sa
	}
	return nil
}

func AddComputeRequestFlags(fs *pflag.FlagSet) {
	fs.Int32P(cpus, "", 8, cpusDesc)
	fs.Int32P(gpus, "", 0, gpusDesc)
	fs.StringP(gpuManufacturer, "", "", gpuManufacturerDesc)
	fs.Int32P(memory, "", 64, memoryDesc)
	fs.BoolP(nestedVirt, "", false, nestedVirtDesc)
	fs.StringSliceP(computeSizes, "", []string{}, computeSizesDesc)
	fs.StringSliceP(computeFamilies, "", []string{}, computeFamiliesDesc)
	fs.IntP(diskSize, "", diskSizeDefault, diskSizeDesc)
}

func ComputeRequestArgs() *cr.ComputeRequestArgs {
	cra := &cr.ComputeRequestArgs{
		CPUs:            viper.GetInt32(cpus),
		GPUs:            viper.GetInt32(gpus),
		GPUManufacturer: viper.GetString(gpuManufacturer),
		MemoryGib:       viper.GetInt32(memory),
		Arch: util.If(viper.GetString(LinuxArch) == "arm64",
			cr.Arm64, cr.Amd64),
		NestedVirt:      viper.GetBool(ProfileSNC) || viper.GetBool(nestedVirt),
		ComputeSizes:    viper.GetStringSlice(computeSizes),
		ComputeFamilies: viper.GetStringSlice(computeFamilies),
	}
	if viper.IsSet(diskSize) {
		ds := viper.GetInt(diskSize)
		cra.DiskSize = &ds
	}
	return cra
}

func AddCommonFlags(fs *pflag.FlagSet) {
	fs.StringP(ProjectName, "", "", ProjectNameDesc)
	fs.StringP(BackedURL, "", "", BackedURLDesc)
}

func AddDebugFlags(fs *pflag.FlagSet) {
	fs.Bool(Debug, false, DebugDesc)
	fs.Uint(DebugLevel, DebugLevelDefault, DebugLevelDesc)
}

func AddGHActionsFlags(fs *pflag.FlagSet) {
	fs.StringP(ghActionsRunnerToken, "", "", GHActionsRunnerTokenDesc)
	fs.StringP(ghActionsRunnerRepo, "", "", GHActionsRunnerRepoDesc)
	fs.StringP(ghActionsRunnerOrg, "", "", GHActionsRunnerOrgDesc)
	fs.StringSlice(ghActionsRunnerLabels, nil, GHActionsRunnerLabelsDesc)
	fs.StringP(ghActionsAppID, "", "", ghActionsAppIDDesc)
	fs.StringP(ghActionsAppInstallationID, "", "", ghActionsAppInstallationIDDesc)
	fs.StringP(ghActionsAppPrivateKey, "", "", ghActionsAppPrivateKeyDesc)
	fs.Bool(ghActionsRunnerEphemeral, false, GHActionsRunnerEphemeralDesc)
	fs.StringP(ghActionsRunnerJITConfigFile, "", "", GHActionsRunnerJITConfigFileDesc)
}

// GithubRunnerArgs builds the GitHub Actions runner args for a target platform and arch.
func GithubRunnerArgs(platform *github.Platform, arch *github.Arch) *github.GithubRunnerArgs {
	if jitConfigFile := viper.GetString(ghActionsRunnerJITConfigFile); jitConfigFile != "" {
		jitConfig, err := readJITConfig(jitConfigFile)
		if err != nil {
			logging.Fatalf("%v", err)
		}
		return &github.GithubRunnerArgs{
			JITConfig: jitConfig,
			RepoURL:   viper.GetString(ghActionsRunnerRepo),
			Org:       viper.GetString(ghActionsRunnerOrg),
			Platform:  platform,
			Arch:      arch,
		}
	}

	token := viper.GetString(ghActionsRunnerToken)
	repoURL := viper.GetString(ghActionsRunnerRepo)
	org := viper.GetString(ghActionsRunnerOrg)
	appID := viper.GetString(ghActionsAppID)
	installationID := viper.GetString(ghActionsAppInstallationID)
	privateKeyPath := viper.GetString(ghActionsAppPrivateKey)
	ephemeral := viper.GetBool(ghActionsRunnerEphemeral)
	pat := os.Getenv("GITHUB_TOKEN")

	if token == "" && appID == "" && pat == "" {
		return nil
	}

	if repoURL != "" && org != "" {
		logging.Error("--ghactions-runner-repo and --ghactions-runner-org are mutually exclusive")
		return nil
	}

	if repoURL == "" && org == "" {
		logging.Error("one of --ghactions-runner-repo or --ghactions-runner-org is required for GitHub Actions runner setup")
		return nil
	}

	// App auth: validate required companion flags; token is fetched later inside
	// the Pulumi context via github.SetupRunner.
	if appID != "" {
		if installationID == "" {
			logging.Error("--ghactions-app-installation-id is required when --ghactions-app-id is set")
			return nil
		}
		if privateKeyPath == "" {
			logging.Error("--ghactions-app-private-key is required when --ghactions-app-id is set")
			return nil
		}
		return &github.GithubRunnerArgs{
			RepoURL:        repoURL,
			Org:            org,
			Labels:         viper.GetStringSlice(ghActionsRunnerLabels),
			Platform:       platform,
			Arch:           arch,
			AppID:          appID,
			InstallationID: installationID,
			PrivateKeyPath: privateKeyPath,
			Ephemeral:      ephemeral,
		}
	}

	// PAT path: auto-generate registration token before Pulumi runs.
	if token == "" {
		logging.Info("no --ghactions-runner-token provided, auto-generating from GITHUB_TOKEN")
		var err error
		if org != "" {
			token, err = github.GenerateOrgRegistrationToken(pat, org)
		} else {
			token, err = github.GenerateRegistrationToken(pat, repoURL)
		}
		if err != nil {
			logging.Errorf("failed to auto-generate runner registration token: %v", err)
			return nil
		}
		logging.Info("runner registration token generated successfully")
	}

	return &github.GithubRunnerArgs{
		Token:     token,
		RepoURL:   repoURL,
		Org:       org,
		Labels:    viper.GetStringSlice(ghActionsRunnerLabels),
		Platform:  platform,
		Arch:      arch,
		Ephemeral: ephemeral,
	}
}

// readJITConfig reads a just-in-time runner config from path. The config names
// the runner, its labels and its target itself, so the options that would set
// them another way are rejected.
func readJITConfig(path string) (string, error) {
	for _, flag := range []string{ghActionsRunnerToken, ghActionsAppID, ghActionsAppInstallationID, ghActionsAppPrivateKey} {
		if viper.GetString(flag) != "" {
			return "", fmt.Errorf("--%s cannot be combined with --%s", ghActionsRunnerJITConfigFile, flag)
		}
	}
	if len(viper.GetStringSlice(ghActionsRunnerLabels)) > 0 {
		return "", fmt.Errorf("--%s cannot be combined with --%s: the config sets the labels", ghActionsRunnerJITConfigFile, ghActionsRunnerLabels)
	}
	if viper.GetBool(ghActionsRunnerEphemeral) {
		return "", fmt.Errorf("--%s cannot be combined with --%s: a just-in-time runner is always ephemeral", ghActionsRunnerJITConfigFile, ghActionsRunnerEphemeral)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading --%s: %w", ghActionsRunnerJITConfigFile, err)
	}
	jitConfig := strings.TrimSpace(string(content))
	if jitConfig == "" {
		return "", fmt.Errorf("--%s %s is empty", ghActionsRunnerJITConfigFile, path)
	}
	return jitConfig, nil
}

// GithubRunnerDeregisterArgs returns the GitHub credentials needed to deregister
// a runner at destroy time. Unlike GithubRunnerArgs it never generates a
// registration token, so it is safe to call without consuming a one-time token.
func GithubRunnerDeregisterArgs(arch *github.Arch) *github.GithubRunnerArgs {
	appID := viper.GetString(ghActionsAppID)
	installationID := viper.GetString(ghActionsAppInstallationID)
	privateKeyPath := viper.GetString(ghActionsAppPrivateKey)
	pat := os.Getenv("GITHUB_TOKEN")

	if appID == "" && pat == "" {
		return nil
	}

	if appID != "" {
		if installationID == "" || privateKeyPath == "" {
			logging.Error("--ghactions-app-id requires --ghactions-app-installation-id and --ghactions-app-private-key")
			return nil
		}
		return &github.GithubRunnerArgs{
			AppID:          appID,
			InstallationID: installationID,
			PrivateKeyPath: privateKeyPath,
			Platform:       &github.Linux,
			Arch:           arch,
		}
	}

	// PAT path: GetManagementToken() will read GITHUB_TOKEN at call time.
	return &github.GithubRunnerArgs{
		Platform: &github.Linux,
		Arch:     arch,
	}
}

func AddGitLabRunnerFlags(fs *pflag.FlagSet) {
	fs.StringP(glRunnerToken, "", "", glRunnerTokenDesc)
	fs.StringP(glRunnerProjectID, "", "", glRunnerProjectIDDesc)
	fs.StringP(glRunnerGroupID, "", "", glRunnerGroupIDDesc)
	fs.StringP(glRunnerURL, "", glRunnerURLDefault, glRunnerURLDesc)
	fs.StringSlice(glRunnerTags, nil, glRunnerTagsDesc)
	fs.Bool(glRunnerUnsecure, false, glRunnerUnsecureDesc)
	fs.StringP(glRunnerHTTPProxy, "", "", glRunnerHTTPProxyDesc)
	fs.StringP(glRunnerNoProxy, "", "", glRunnerNoProxyDesc)
}

// GitLabRunnerArgs builds the GitLab runner args for a target platform and arch.
func GitLabRunnerArgs(platform *gitlab.Platform, arch *gitlab.Arch) *gitlab.GitLabRunnerArgs {
	if viper.IsSet(glRunnerToken) {
		if viper.IsSet(glRunnerProjectID) && viper.IsSet(glRunnerGroupID) {
			logging.Error("--glrunner-project-id and --glrunner-group-id are mutually exclusive; ignoring GitLab runner configuration")
			return nil
		}
		env, err := gitlab.ProxyEnv(viper.GetString(glRunnerHTTPProxy), viper.GetString(glRunnerNoProxy))
		if err != nil {
			logging.Fatalf("invalid GitLab runner proxy settings: %v", err)
		}
		return &gitlab.GitLabRunnerArgs{
			GitLabToken: viper.GetString(glRunnerToken),
			ProjectID:   viper.GetString(glRunnerProjectID),
			GroupID:     viper.GetString(glRunnerGroupID),
			URL:         viper.GetString(glRunnerURL),
			Tags:        viper.GetStringSlice(glRunnerTags),
			Platform:    platform,
			Arch:        arch,
			Unsecure:    viper.GetBool(glRunnerUnsecure),
			Concurrent:  viper.GetInt(GlRunnerConcurrent),
			Env:         env,
		}
	}
	if viper.GetString(glRunnerHTTPProxy) != "" || viper.GetString(glRunnerNoProxy) != "" {
		logging.Warn("--glrunner-http-proxy and --glrunner-no-proxy are ignored without --glrunner-token")
	}
	return nil
}

func LinuxGitLabArch() *gitlab.Arch {
	return linuxArchAsGitLabArch(viper.GetString(LinuxArch))
}

func LinuxGithubArch() *github.Arch {
	return linuxArchAsGithubActionsArch(viper.GetString(LinuxArch))
}

func linuxArchAsGithubActionsArch(arch string) *github.Arch {
	switch arch {
	case "x86_64":
		return &github.Amd64
	case "ppc64le":
		return &github.Ppc64le
	case "s390x":
		return &github.S390x
	}
	return &github.Arm64
}

func linuxArchAsGitLabArch(arch string) *gitlab.Arch {
	switch arch {
	case "x86_64":
		return &gitlab.Amd64
	}
	return &gitlab.Arm64
}

// MACArchAsGithubArch maps a mac arch (x86, m1, m2, ...) to the GitHub runner arch.
func MACArchAsGithubArch(arch string) *github.Arch {
	switch arch {
	case "x86":
		return &github.Amd64
	}
	return &github.Arm64
}

// MACArchAsGitLabArch maps a mac arch (x86, m1, m2, ...) to the GitLab runner arch.
func MACArchAsGitLabArch(arch string) *gitlab.Arch {
	switch arch {
	case "x86":
		return &gitlab.Amd64
	}
	return &gitlab.Arm64
}
