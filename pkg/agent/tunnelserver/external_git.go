package tunnelserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
)

// The local runner grants this exact bootstrap path separately from regular
// mounts. It must not add a second volume to snapshots or trust remote metadata.
func externalGitProfileMount(info *config.Result) (*config.Mount, error) {
	if info.ExternalGitConfigDir == "" {
		return nil, nil
	}
	workspace := config.GetWorkspaceMount(info)
	if workspace == nil || workspace.Type != "bind" {
		return nil, fmt.Errorf("external Git bootstrap requires a bind workspace mount")
	}
	rel, err := filepath.Rel(workspace.Source, info.ExternalGitConfigDir)
	if err != nil {
		return nil, fmt.Errorf("external Git bootstrap source: %w", err)
	}
	if filepath.Dir(rel) != ".devcontainer" || !strings.HasPrefix(filepath.Base(rel), "devsy") {
		return nil, fmt.Errorf(
			"invalid external Git bootstrap source %q",
			info.ExternalGitConfigDir,
		)
	}
	if err := validateExternalGitProfileDirectories(workspace.Source, rel); err != nil {
		return nil, err
	}
	profile := *workspace
	profile.Source = filepath.Join(workspace.Source, rel)
	profile.Target = filepath.Join(workspace.Target, rel)
	return &profile, nil
}

func validateExternalGitProfileDirectories(root, rel string) error {
	for _, part := range []string{filepath.Dir(rel), rel} {
		entry, err := os.Lstat(filepath.Join(root, part))
		if err != nil {
			return fmt.Errorf("external Git bootstrap source: %w", err)
		}
		if !entry.IsDir() {
			return fmt.Errorf(
				"external Git bootstrap source %q must be a real directory",
				part,
			)
		}
	}
	return nil
}
