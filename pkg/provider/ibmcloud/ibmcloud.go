package ibmcloud

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/redhat-developer/mapt/pkg/manager"
	mc "github.com/redhat-developer/mapt/pkg/manager/context"
	"github.com/redhat-developer/mapt/pkg/manager/credentials"
	"github.com/redhat-developer/mapt/pkg/provider/aws/services/s3"
	icConstants "github.com/redhat-developer/mapt/pkg/provider/ibmcloud/constants"
	"github.com/redhat-developer/mapt/pkg/util/logging"
)

const (
	LOCATION_ENV    = "IC_REGION"
	pulumiLocksPath = ".pulumi/locks"
)

type IBMCloud struct{}

func (i *IBMCloud) Init(ctx context.Context, backedURL string) (string, error) {
	if isCOSBackend(backedURL) {
		return initCOSBackend(backedURL)
	}
	return "", nil
}

func (a *IBMCloud) DefaultHostingPlace() (*string, error) {
	hp := os.Getenv("IC_REGION")
	if len(hp) > 0 {
		return &hp, nil
	}
	return nil, fmt.Errorf("missing default value for IBM Cloud Region: IC_REGION")
}

func (a *IBMCloud) Zone() (*string, error) {
	hp := os.Getenv("IC_ZONE")
	if len(hp) > 0 {
		return &hp, nil
	}
	return nil, fmt.Errorf("missing default value for IBM Cloud Region: IC_ZONE")
}

// ZoneIfSet returns the zone from the IC_ZONE environment variable, or nil
// when it is unset. Unlike Zone it does not error, so callers that deploy
// into an existing subnet — where the zone is discovered from the subnet —
// can still pass an explicitly set IC_ZONE for a consistency check.
func (a *IBMCloud) ZoneIfSet() *string {
	hp := os.Getenv("IC_ZONE")
	if len(hp) > 0 {
		return &hp
	}
	return nil
}

func Provider() *IBMCloud {
	return &IBMCloud{}
}

func GetClouProviderCredentials(fixedCredentials map[string]string) credentials.ProviderCredentials {
	return credentials.ProviderCredentials{
		SetCredentialFunc: nil,
		FixedCredentials:  fixedCredentials}
}

var (
	DefaultCredentials = GetClouProviderCredentials(nil)
)

const (
	cosHostSuffix = "cloud-object-storage.appdomain.cloud"
	// cosScheme is a shorthand for IBM Cloud Object Storage, translated to the
	// s3:// form with the regional endpoint Pulumi needs
	cosScheme = "cos://"
)

func isCOSBackend(backedURL string) bool {
	return strings.HasPrefix(backedURL, cosScheme) ||
		strings.HasPrefix(backedURL, "s3://") ||
		strings.Contains(backedURL, cosHostSuffix)
}

func ensureHTTPS(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if strings.HasPrefix(endpoint, "https://") {
		return endpoint
	}
	if strings.HasPrefix(endpoint, "http://") {
		return "https://" + strings.TrimPrefix(endpoint, "http://")
	}
	return "https://" + endpoint
}

func requireEnv(name string) (string, error) {
	v, ok := os.LookupEnv(name)
	if !ok || v == "" {
		return "", fmt.Errorf("%s is required when using S3-compatible backend", name)
	}
	return v, nil
}

func extractBucketAndPath(backedURL string) (bucket, path string, err error) {
	u, parseErr := url.Parse(backedURL)
	if parseErr != nil {
		return "", "", fmt.Errorf("failed to parse backed URL %q: %w", backedURL, parseErr)
	}
	if strings.HasPrefix(backedURL, "s3://") || strings.HasPrefix(backedURL, cosScheme) {
		if u.Host == "" {
			return "", "", fmt.Errorf("backed URL %q missing bucket name (expected s3://bucket-name or cos://bucket-name)", backedURL)
		}
		return u.Host, strings.TrimPrefix(u.Path, "/"), nil
	}
	rest := strings.TrimPrefix(u.Path, "/")
	if rest == "" {
		return "", "", fmt.Errorf("backed URL %q missing bucket name in path (expected https://<endpoint>/<bucket>)", backedURL)
	}
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) == 2 {
		return parts[0], parts[1], nil
	}
	return parts[0], "", nil
}

func initCOSBackend(backedURL string) (string, error) {
	accessKey, err := requireEnv(icConstants.EnvIBMCosAccessKeyID)
	if err != nil {
		return "", err
	}
	secretKey, err := requireEnv(icConstants.EnvIBMCosSecretAccessKey)
	if err != nil {
		return "", err
	}
	region, err := requireEnv(LOCATION_ENV)
	if err != nil {
		return "", err
	}

	endpoint, _ := os.LookupEnv(icConstants.EnvIBMCosEndpoint)
	if endpoint == "" {
		endpoint = fmt.Sprintf("s3.%s.cloud-object-storage.appdomain.cloud", region)
	}

	bucket, path, err := extractBucketAndPath(backedURL)
	if err != nil {
		return "", err
	}

	resolvedBase := bucket
	if path != "" {
		resolvedBase = bucket + "/" + path
	}
	resolvedURL := fmt.Sprintf("s3://%s?endpoint=%s&s3ForcePathStyle=true",
		resolvedBase, ensureHTTPS(endpoint))

	for k, v := range map[string]string{
		"AWS_ACCESS_KEY_ID":     accessKey,
		"AWS_SECRET_ACCESS_KEY": secretKey,
		"AWS_ENDPOINT_URL":      ensureHTTPS(endpoint),
		"AWS_REGION":            region,
		"AWS_DEFAULT_REGION":    region,
		"AWS_S3_USE_PATH_STYLE": "true",
		"PULUMI_BACKEND_URL":    resolvedURL,
	} {
		if err := os.Setenv(k, v); err != nil {
			return "", err
		}
	}
	logging.Debugf("COS backend configured: %s", resolvedURL)
	return resolvedURL, nil
}

func parseCOSBackedURL(mCtx *mc.Context) (*string, *string, error) {
	backendURL := os.Getenv("PULUMI_BACKEND_URL")
	if backendURL == "" {
		backendURL = mCtx.BackedURL()
	}
	if !strings.HasPrefix(backendURL, "s3://") {
		return nil, nil, fmt.Errorf("invalid S3 URI %q: must start with s3://", backendURL)
	}
	u, err := url.Parse(backendURL)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse S3 URI: %w", err)
	}
	key := strings.TrimPrefix(u.Path, "/")
	if key == "" {
		return nil, nil, fmt.Errorf("invalid S3 URI %q: missing object key after bucket name", backendURL)
	}
	return &u.Host, &key, nil
}

func DestroyStack(mCtx *mc.Context, stackName string) error {
	logging.Debug("Running destroy operation")
	if len(stackName) == 0 {
		return fmt.Errorf("stackname is required")
	}
	if mCtx.IsForceDestroy() {
		bucket, key, err := parseCOSBackedURL(mCtx)
		if err != nil {
			logging.Error(err)
		} else {
			lockPathKey := fmt.Sprintf("%s/%s", *key, pulumiLocksPath)
			if err := s3.Delete(mCtx.Context(), bucket, &lockPathKey); err != nil {
				logging.Error(err)
			}
		}
	}
	stack := manager.Stack{
		StackName:           mCtx.StackNameByProject(stackName),
		ProjectName:         mCtx.ProjectName(),
		BackedURL:           mCtx.BackedURL(),
		ProviderCredentials: DefaultCredentials,
	}
	return manager.DestroyStack(mCtx, stack)
}

func CleanupState(mCtx *mc.Context) error {
	if mCtx.IsKeepState() {
		return nil
	}

	bucket, key, parseErr := parseCOSBackedURL(mCtx)
	if parseErr != nil {
		logging.Warnf("Failed to parse S3 backend URL, skipping state cleanup: %v", parseErr)
		return nil
	}

	logging.Infof("Cleaning up Pulumi state from s3://%s/%s", *bucket, *key)
	if deleteErr := s3.Delete(mCtx.Context(), bucket, key); deleteErr != nil {
		logging.Warnf("Failed to cleanup S3 state: %v", deleteErr)
	} else {
		logging.Info("Successfully cleaned up Pulumi state from S3")
	}

	return nil
}

// TagsAsStringArray converts the map[string]string tags supplied via the
// --tags CLI flag to the key:value string format expected by IBM Cloud
// resource user tags (PiUserTags / Tags fields on Pulumi resources).
func TagsAsStringArray(tags map[string]string) pulumi.StringArray {
	result := make(pulumi.StringArray, 0, len(tags))
	for k, v := range tags {
		result = append(result, pulumi.String(fmt.Sprintf("%s:%s", k, v)))
	}
	return result
}

func Destroy(mCtx *mc.Context, stackName string) error {
	stack := manager.Stack{
		StackName:           mCtx.StackNameByProject(stackName),
		ProjectName:         mCtx.ProjectName(),
		BackedURL:           mCtx.BackedURL(),
		ProviderCredentials: DefaultCredentials}
	return manager.DestroyStack(mCtx, stack)
}

type gen2Location struct {
	region, zone string
}

type classicLocation string

var LocationMapping = map[classicLocation]gen2Location{
	"dal10": {region: "us-south", zone: "us-south-1"},
	"dal12": {region: "us-south", zone: "us-south-2"},
	"dal13": {region: "us-south", zone: "us-south-3"},
	"wdc06": {region: "us-east", zone: "us-east-1"},
	"tor01": {region: "ca-tor", zone: "ca-tor-1"},
	"mon01": {region: "ca-mon", zone: "us-south-2"},
	"lon04": {region: "eu-gb", zone: "eu-gb-1"},
	"fra04": {region: "eu-de", zone: "eu-de-1"},
	"fra05": {region: "eu-de", zone: "eu-de-2"},
	"syd04": {region: "au-syd", zone: "au-syd-1"},
	"tok04": {region: "jp-tok", zone: "jp-tok-1"}}

func ClassicLocation() *classicLocation {
	for k, v := range LocationMapping {
		if v.region == os.Getenv("IC_REGION") && v.zone == os.Getenv("IC_ZONE") {
			return &k
		}
	}
	return nil
}
