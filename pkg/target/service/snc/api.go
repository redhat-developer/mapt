package snc

import (
	"fmt"
	"strings"

	cr "github.com/redhat-developer/mapt/pkg/provider/api/compute-request"
	spotTypes "github.com/redhat-developer/mapt/pkg/provider/api/spot"
	"github.com/redhat-developer/mapt/pkg/util"
	"golang.org/x/mod/semver"
)

var (
	StackName = "stackOpenshiftSNC"
	OCPSNCID  = "snc"

	// DefaultDNSSuffix is used when no custom suffix is set on SNCArgs.
	DefaultDNSSuffix = "nip.io"

	// minDNSSuffixVersion is the first OpenShift version whose SNC bundle
	// reads /opt/crc/dns-suffix (crc-org/snc#1266, merged on master and
	// backported to the release-4.22 and release-5.0 bundle branches).
	minDNSSuffixVersion = "v4.22"

	OutputHost           = "aosHost"
	OutputUsername       = "aosUsername"
	OutputUserPrivateKey = "aosPrivatekey"
	OutputKubeconfig     = "aosKubeconfig"
	OutputKubeAdminPass  = "aosKubeAdminPasss"
	OutputDeveloperPass  = "aosDeveloperPass"

	PortHTTPS = 443
	PortAPI   = 6443
)

var (
	ClientKubeconfigPath       = "/opt/crc/kubeconfig"
	ContextAdminStarterVersion = "4.20.8"
	contextAdmin               = "admin"
	contextSystemAdmin         = "system:admin"
	CommandKubeconfigExists    = fmt.Sprintf("while [ ! -f %s ]; do sleep 5; done", ClientKubeconfigPath)
	CommandCrcReadiness        = "while [ ! -f /tmp/.crc-cluster-ready ]; do sleep 5; done"
	commandCaServiceRan        = "sudo bash -c 'until oc get node --kubeconfig /opt/kubeconfig --context %s || oc get node --kubeconfig /opt/crc/kubeconfig --context system:admin; do sleep 5; done'"
)

func CommandCaServiceRan(version string) string {
	return fmt.Sprintf(commandCaServiceRan, util.If(semver.Compare(version, ContextAdminStarterVersion) < 0, contextSystemAdmin, contextAdmin))
}

// DNSSuffixOrDefault returns dnsSuffix when set, DefaultDNSSuffix otherwise.
func DNSSuffixOrDefault(dnsSuffix string) string {
	return util.If(dnsSuffix != "", dnsSuffix, DefaultDNSSuffix)
}

// ValidateDNSSuffix checks that dnsSuffix, when set, is a bare DNS suffix
// and that the requested OpenShift version runs a bundle which reads
// /opt/crc/dns-suffix (crc-org/snc#1266). An empty version means the latest
// available bundle, which always includes the change.
func ValidateDNSSuffix(version, dnsSuffix string) error {
	if dnsSuffix == "" {
		return nil
	}
	if strings.ContainsAny(dnsSuffix, " \t\n/") || strings.HasPrefix(dnsSuffix, ".") {
		return fmt.Errorf("invalid dns suffix %q: expected a bare suffix like sslip.io", dnsSuffix)
	}
	if version == "" {
		return nil
	}
	v := "v" + strings.TrimPrefix(version, "v")
	if !semver.IsValid(v) {
		return fmt.Errorf("cannot check the dns suffix support against version %q: not a semantic version", version)
	}
	if semver.Compare(v, minDNSSuffixVersion) < 0 {
		return fmt.Errorf("the dns suffix requires OpenShift >= 4.22 or 5.x: the bundle for %s does not read /opt/crc/dns-suffix (crc-org/snc#1266) and the cluster endpoints would stay on %s", version, DefaultDNSSuffix)
	}
	return nil
}

// ConsoleURL returns the URL of the OpenShift console for the cluster
// reachable at ip, using dnsSuffix (or the default one when empty) as the
// DNS suffix.
func ConsoleURL(ip, dnsSuffix string) string {
	return fmt.Sprintf("https://console-openshift-console.apps.%s.%s", ip, DNSSuffixOrDefault(dnsSuffix))
}

// APIServerURL returns the URL of the OpenShift API server for the cluster
// reachable at ip, using dnsSuffix (or the default one when empty) as the
// DNS suffix.
func APIServerURL(ip, dnsSuffix string) string {
	return fmt.Sprintf("https://api.%s.%s:6443", ip, DNSSuffixOrDefault(dnsSuffix))
}

type SNCArgs struct {
	Prefix                  string
	ComputeRequest          *cr.ComputeRequestArgs
	Version                 string
	DisableClusterReadiness bool
	Arch                    string
	PullSecretFile          string
	Spot                    *spotTypes.SpotArgs
	Timeout                 string
	ServiceEndpoints        []string
	Profiles                []string
	OperatorChannels        map[string]string
	CatalogSources          map[string]string
	// DNSSuffix overrides the nip.io default used for the cluster endpoints.
	// When empty the SNC bundle falls back to its own default (nip.io). It
	// requires a bundle including https://github.com/crc-org/snc/pull/1266.
	DNSuffix string
	// VpcID, when non-empty, reuses an existing IBM Cloud VPC instead of
	// creating a new one. A new subnet is still provisioned inside it.
	VpcID string
}

type SNCResults struct {
	Username      string   `json:"username"`
	PrivateKey    string   `json:"private_key"`
	Host          string   `json:"host"`
	Kubeconfig    string   `json:"kubeconfig"`
	KubeadminPass string   `json:"kubeadmin_pass"`
	SpotPrice     *float64 `json:"spot_price,omitempty"`
	ConsoleUrl    string   `json:"console_url,omitempty"`
}
