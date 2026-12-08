package data

import (
	"context"
	"fmt"
	"strings"

	"golang.org/x/mod/semver"
)

const sncAMINamePrefix = "openshift-local-"

// GetLatestSNCVersion returns the highest OpenShift Local version with an AMI
// for arch in region, published by owner. AMI names follow
// openshift-local-<version>-<arch>*.
func GetLatestSNCVersion(ctx context.Context, region, arch, owner string) (string, error) {
	name := fmt.Sprintf("%s*-%s*", sncAMINamePrefix, arch)
	images, err := ListAMIs(ctx, ImageRequest{
		Name:   &name,
		Arch:   &arch,
		Owner:  &owner,
		Region: &region,
	})
	if err != nil {
		return "", fmt.Errorf("listing openshift-local AMIs: %w", err)
	}
	names := make([]string, 0, len(images))
	for _, img := range images {
		if img.Name != nil {
			names = append(names, *img.Name)
		}
	}
	v := latestSNCVersion(names, arch)
	if v == "" {
		return "", fmt.Errorf("no openshift-local AMIs found for arch %s in region %s", arch, region)
	}
	return v, nil
}

// latestSNCVersion returns the highest stable version found in the AMI names,
// or "" when none of them carries one.
func latestSNCVersion(names []string, arch string) string {
	latest := ""
	for _, n := range names {
		rest, ok := strings.CutPrefix(n, sncAMINamePrefix)
		if !ok {
			continue
		}
		i := strings.Index(rest, "-"+arch)
		if i <= 0 {
			continue
		}
		v := rest[:i]
		sv := "v" + v
		if !semver.IsValid(sv) || semver.Prerelease(sv) != "" || semver.Build(sv) != "" {
			continue
		}
		if latest == "" || semver.Compare(sv, "v"+latest) > 0 {
			latest = v
		}
	}
	return latest
}
