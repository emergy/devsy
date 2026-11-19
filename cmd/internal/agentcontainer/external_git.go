//go:build !windows

package agentcontainer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
)

func externalContainerGit(info *provider.ContainerWorkspaceInfo) bool {
	return provider.ExternalGitClone(&provider.Workspace{Source: info.Source}, info.CLIOptions)
}

// The external bootstrap profile and generated feature build files are the
// only workspace files needed from the host. Never stream its Git checkout.
func streamExternalGitConfig(
	ctx context.Context,
	state *containerState,
	mount *config.Mount,
) error {
	rel, err := externalGitConfigDir(state.setupInfo)
	if err != nil {
		return err
	}
	profile := *mount
	profile.Source = filepath.Join(mount.Source, rel)
	profile.Target = filepath.Join(mount.Target, rel)
	if err := checkExternalGitProfileTarget(mount.Target, rel); err != nil {
		return err
	}
	return streamMount(ctx, state.workspaceInfo, &profile, state.tunnelClient)
}

func externalGitConfigDir(result *config.Result) (string, error) {
	if result.DevContainerConfigWithPath == nil {
		return "", fmt.Errorf("missing external Git bootstrap config")
	}
	rel := filepath.Clean(filepath.FromSlash(result.DevContainerConfigWithPath.Path))
	if filepath.IsAbs(rel) {
		var err error
		rel, err = filepath.Rel(result.SubstitutionContext.LocalWorkspaceFolder, rel)
		if err != nil {
			return "", err
		}
	}
	dir := filepath.Dir(rel)
	if filepath.Dir(dir) != ".devcontainer" || !strings.HasPrefix(filepath.Base(dir), "devsy") {
		return "", fmt.Errorf("invalid external Git bootstrap directory %q", dir)
	}
	return dir, nil
}

func checkExternalGitProfileTarget(root, rel string) error {
	for _, part := range []string{filepath.Dir(rel), rel} {
		path := filepath.Join(root, part)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("external Git bootstrap target %q must be a real directory", path)
		}
	}
	return checkExternalGitProfileOwner(filepath.Join(root, rel))
}

func checkExternalGitProfileOwner(path string) error {
	entries, err := os.ReadDir(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(path, ".devsy-imported")); err != nil {
		return fmt.Errorf("refusing to replace existing non-Devsy profile %q", path)
	}
	return nil
}
