package up

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/devcontainer"
	"github.com/devsy-org/devsy/pkg/file"
	"github.com/devsy-org/devsy/pkg/git"
	"github.com/devsy-org/devsy/pkg/provider"
)

func (cmd *UpCmd) resolveContextDevContainer(cfg *config.Config) error {
	cmd.contextDevContainerSource, cmd.contextDevContainerPath, cmd.contextDevContainerID = "", "", ""
	if cmd.hasDevContainerSelection() {
		return nil
	}
	value := cfg.ContextOption(config.ContextOptionDevContainer)
	if value == "" {
		return nil
	}
	selection := provider.CLIOptions{DevContainerSource: strings.TrimSpace(value)}
	if err := devcontainer.ResolveSourceSpec(&selection); err != nil {
		return fmt.Errorf("%s: %w", config.ContextOptionDevContainer, err)
	}
	cmd.contextDevContainerSource = selection.DevContainerSource
	cmd.contextDevContainerPath = selection.DevContainerPath
	cmd.contextDevContainerID = selection.DevContainerID
	return nil
}

func (cmd *UpCmd) hasDevContainerSelection() bool {
	return cmd.DevContainerSource != "" || cmd.DevContainerPath != "" || cmd.DevContainerID != "" ||
		cmd.DevContainerImage != "" || cmd.FromSnapshot != ""
}

// Explicit Git addresses need no host-side ls-remote or project-picture fetch
// when an external config makes source preparation independent of the host.
func (cmd *UpCmd) externalGitSource(
	args []string,
	source *provider.WorkspaceSource,
) *provider.WorkspaceSource {
	if source != nil || len(args) == 0 {
		return source
	}
	selected := cmd.DevContainerSource
	if selected == "" {
		selected = cmd.contextDevContainerSource
	}
	if !filepath.IsAbs(selected) {
		return source
	}
	raw := args[0]
	if local, _ := file.IsLocalDir(raw); local {
		return source
	}
	if !explicitExternalGitAddress(raw) {
		return source
	}
	return provider.ParseWorkspaceSource("git:" + strings.TrimPrefix(raw, "git:"))
}

func explicitExternalGitAddress(value string) bool {
	for _, prefix := range []string{
		"git@", "ssh://", "https://", "http://", "git:",
		"github.com/", "gitlab.com/", "bitbucket.org/",
	} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return strings.HasSuffix(git.NormalizeRepository(value).Repository, ".git")
}
