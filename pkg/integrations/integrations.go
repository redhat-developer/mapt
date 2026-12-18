package integrations

import (
	cloudinit "github.com/redhat-developer/mapt/pkg/util/cloud-init"
	"github.com/redhat-developer/mapt/pkg/util/file"
)

type UserDataValues struct {
	CliURL         string
	User           string
	Name           string
	Token          string
	Labels         string
	Port           string
	RepoURL        string
	Executor       string
	Unsecure       bool
	Concurrent     int
	LogToJournald  bool
	PowerVSRegion  string
	PowerVSDNS     []string
	PowerVSMTU     int
	Ephemeral      bool
	JITConfig      string
	RunnerImageRepo        string
	RunnerImageRepoVersion string
	// RunnerEnv holds KEY=VALUE pairs for the runner's job environment, already quoted
	// for the script they are rendered into.
	RunnerEnv []string
	// ProxyEnv holds the proxy KEY=VALUE pairs from RunnerEnv, quoted the same way. The
	// setup script uses them for its own downloads and for the services it installs.
	ProxyEnv []string
}

type IntegrationConfig interface {
	GetUserDataValues() *UserDataValues
	GetSetupScriptTemplate() string
}

func GetIntegrationSnippet(intCfg IntegrationConfig, username string) (*string, error) {
	userDataValues := intCfg.GetUserDataValues()
	if userDataValues == nil {
		noSnippet := ""
		return &noSnippet, nil
	}
	userDataValues.User = username
	snippet, err := file.Template(userDataValues, intCfg.GetSetupScriptTemplate())
	return &snippet, err
}

// GetIntegrationSnippetAsCloudInitWritableFile wraps GetIntegrationSnippet
// and indents the result for use inside a cloud-init write_files block.
func GetIntegrationSnippetAsCloudInitWritableFile(intCfg IntegrationConfig, username string) (*string, error) {
	snippet, err := GetIntegrationSnippet(intCfg, username)
	if err != nil || len(*snippet) == 0 {
		return snippet, err
	}
	return cloudinit.IndentWriteFile(snippet)
}
