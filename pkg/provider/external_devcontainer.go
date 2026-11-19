package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ExternalDevContainerPath expands the current host user's home, never the
// container user's home. Relative selectors retain their existing semantics.
func ExternalDevContainerPath(value string) (string, error) {
	if strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve devcontainer home: %w", err)
		}
		value = filepath.Join(home, value[2:])
	}
	if !filepath.IsAbs(value) {
		return "", fmt.Errorf(
			"external devcontainer requires an absolute path or ~/path: %q",
			value,
		)
	}
	return filepath.Clean(value), nil
}

// ExternalGitClone avoids downloading a Git source on the provider host when
// an external config can bootstrap the container independently of its source.
func ExternalGitClone(workspace *Workspace, options CLIOptions) bool {
	if !externalGitEligible(workspace, options) {
		return false
	}
	if options.PullFromInsideContainerOverride != nil && !*options.PullFromInsideContainerOverride {
		return false
	}
	if options.ExternalGitClone {
		return true
	}
	source := options.DevContainerSource
	if source == "" {
		source = workspace.DevContainerSource
	}
	return filepath.IsAbs(source)
}

func externalGitEligible(workspace *Workspace, options CLIOptions) bool {
	return workspace != nil && !options.Platform.Enabled && !workspace.IsPlatform() &&
		workspace.Source.GitRepository != ""
}
