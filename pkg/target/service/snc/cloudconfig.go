package snc

import (
	_ "embed"
	"encoding/base64"
	"strings"

	"github.com/redhat-developer/mapt/pkg/util/file"
)

type DataValues struct {
	// user auth information
	Username string
	PubKey   string
	// IP
	PublicIP string
	// Secret information will be moved through ssm
	SSMPullSecretName        string
	SSMKubeAdminPasswordName string
	SSMDeveloperPasswordName string
}

//go:embed cloud-config
var CloudConfigFile []byte

//go:embed etcd-domain-surgery.sh
var etcdSurgeryScript []byte

//go:embed etcd-domain-cert.sh
var etcdCertScript []byte

// cloudConfigData carries the user supplied values plus the etcd domain
// scripts, rendered separately so each stays a plain shell file with no
// templating inside.
type cloudConfigData struct {
	DataValues
	EtcdSurgeryScript string
	EtcdCertScript    string
}

// indentBlock indents every non-empty line of s by width spaces, for
// embedding as a YAML block scalar, and drops the trailing newline so the
// insertion does not leave a blank line before the next key.
func indentBlock(s string, width int) string {
	pad := strings.Repeat(" ", width)
	lines := strings.Split(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	for i, l := range lines {
		if l != "" {
			lines[i] = pad + l
		}
	}
	return strings.Join(lines, "\n")
}

func CloudConfig(data DataValues) (*string, error) {
	templateConfig := string(CloudConfigFile[:])
	cc, err := file.Template(cloudConfigData{
		DataValues:        data,
		EtcdSurgeryScript: EtcdSurgeryScript(),
		EtcdCertScript:    EtcdCertScript(),
	}, templateConfig)
	if err != nil {
		return nil, err
	}
	ccB64 := base64.StdEncoding.EncodeToString([]byte(cc))
	return &ccB64, nil
}

// EtcdSurgeryScript returns the etcd domain surgery script indented for
// embedding as a YAML block scalar, so providers assembling their own
// cloud-config can ship the same file.
func EtcdSurgeryScript() string {
	return indentBlock(string(etcdSurgeryScript), 6)
}

// EtcdCertScript returns the router certificate wiring script indented
// for embedding as a YAML block scalar.
func EtcdCertScript() string {
	return indentBlock(string(etcdCertScript), 6)
}
