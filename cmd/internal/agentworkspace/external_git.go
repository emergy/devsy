package agentworkspace

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/devsy-org/devsy/pkg/provider"
)

// A former container-only checkout leaves a nonempty host bootstrap directory,
// not a Git repository. Do not mistake it for a complete host checkout.
func checkExternalHostClone(info *provider.AgentWorkspaceInfo) error {
	if !wantsExternalHostClone(info) {
		return nil
	}
	if _, err := os.Stat(filepath.Join(info.ContentFolder, ".git")); err == nil {
		return nil
	}
	entries, err := os.ReadDir(info.ContentFolder)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf(
			"local Git checkout is missing; switching to host cloning requires --recreate --reset",
		)
	}
	return nil
}

func wantsExternalHostClone(info *provider.AgentWorkspaceInfo) bool {
	opts := info.CLIOptions
	return info.Workspace != nil && info.Workspace.Source.GitRepository != "" &&
		filepath.IsAbs(
			info.Workspace.DevContainerSource,
		) && opts.PullFromInsideContainerOverride != nil &&
		!*opts.PullFromInsideContainerOverride && !opts.Reset
}
