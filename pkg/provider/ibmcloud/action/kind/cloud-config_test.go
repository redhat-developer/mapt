package kind

import (
	"strings"
	"testing"

	utilKind "github.com/redhat-developer/mapt/pkg/target/service/kind"
	"github.com/redhat-developer/mapt/pkg/util/file"
)

// TestCloudConfigInstallsKubectlOfTheNodeImage checks that the kubectl client
// follows the Kubernetes version of the cluster, not dl.k8s.io stable.txt.
func TestCloudConfigInstallsKubectlOfTheNodeImage(t *testing.T) {
	images := utilKind.KindK8sVersions["v1.32"]
	cc, err := file.Template(&utilKind.CloudConfigArgs{
		Arch:        utilKind.X86_64,
		KindVersion: images.KindVersion,
		KindImage:   images.KindImage,
		PublicIP:    "192.0.2.10",
		Username:    defaultUser,
	}, string(cloudConfigTemplate))
	if err != nil {
		t.Fatalf("rendering the cloud config: %v", err)
	}
	want := "https://dl.k8s.io/release/v1.32.11/bin/linux/amd64/kubectl"
	if !strings.Contains(cc, want) {
		t.Errorf("the cloud config does not download %s", want)
	}
	if strings.Contains(cc, "stable.txt") {
		t.Error("the cloud config installs the latest stable kubectl")
	}
}
