package devcontainer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
)

// ReadExternalGitConfig reads only the external configuration, never the Git
// repository. It must be sufficient to start a container before cloning.
func ReadExternalGitConfig(ctx context.Context, path string) (*config.DevContainerConfig, error) {
	path, err := provider.ExternalDevContainerPath(path)
	if err != nil {
		return nil, err
	}
	conf, err := config.ParseDevContainerJSONFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("external devcontainer %q: %w", path, err)
	}
	if err := validateExternalGitConfig(conf); err != nil {
		return nil, err
	}
	return conf, nil
}

func validateExternalGitConfig(conf *config.DevContainerConfig) error {
	const unsupportedBuild = "does not support Dockerfile builds"
	checks := []struct {
		invalid bool
		reason  string
	}{
		{conf.Image == "", "requires an image"},
		{conf.Build != nil, unsupportedBuild},
		{conf.Dockerfile != "", unsupportedBuild},
		{conf.Context != "", unsupportedBuild},
		{len(conf.DockerComposeFile) > 0, "does not support Compose"},
		{
			len(conf.InitializeCommand) > 0,
			"does not support initializeCommand before the repository exists",
		},
		{conf.WorkspaceMount != nil, "requires the default workspace mount"},
		{hasLocalGitFeature(conf), "requires registry features, not local feature paths"},
	}
	var reason string
	for _, check := range checks {
		if check.invalid {
			reason = check.reason
			break
		}
	}

	if reason != "" {
		return fmt.Errorf(
			"clone in container with an external devcontainer %s; use --pull-from-inside-container=false for host cloning",
			reason,
		)
	}
	return nil
}

// PrepareExternalGitClone selects the bootstrap route before source preparation.
// Explicit false retains host cloning and the project's previous behavior.
func PrepareExternalGitClone(
	ctx context.Context,
	ws *provider.Workspace,
	opts *provider.CLIOptions,
) (bool, error) {
	if !provider.ExternalGitClone(ws, *opts) {
		return false, nil
	}
	if ws.Source.GitSubPath != "" {
		return false, fmt.Errorf(
			"external Git cloning in the container does not support repository subpaths; use --pull-from-inside-container=false",
		)
	}
	if opts.Prebuild {
		return false, fmt.Errorf(
			"external Git cloning in the container does not support --prebuild; use --pull-from-inside-container=false",
		)
	}
	source := opts.DevContainerSource
	if source == "" {
		source = ws.DevContainerSource
	}
	if _, err := ReadExternalGitConfig(ctx, source); err != nil {
		return false, err
	}
	opts.PullFromInsideContainerOverride = new(true)
	opts.ExternalGitClone = true
	return true, nil
}

func (r *runner) importExternalGitConfig(
	ctx context.Context,
	source string,
) (*config.DevContainerConfig, error) {
	conf, err := ReadExternalGitConfig(ctx, source)
	if err != nil {
		return nil, err
	}
	// Flatten extends on the host; container setup receives no local path references.
	conf.Extends = nil
	dir := filepath.Join(r.localWorkspaceFolder, filepath.FromSlash(r.importedProfileRelDir()))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, importedProfileMarker), nil, 0o600); err != nil {
		return nil, err
	}
	conf.Origin = filepath.Join(dir, "devcontainer.json")
	if err := config.SaveDevContainerJSON(conf); err != nil {
		return nil, err
	}
	r.externalGitConfigDir = dir
	return conf, nil
}

func hasLocalGitFeature(conf *config.DevContainerConfig) bool {
	for id := range conf.Features {
		if strings.HasPrefix(id, ".") || strings.HasPrefix(id, "/") {
			return true
		}
	}
	return false
}
