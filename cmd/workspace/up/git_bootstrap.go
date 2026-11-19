package up

import (
	"context"
	"fmt"
	"path/filepath"

	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/spf13/pflag"
)

func requestedBootstrapFlag(flag *pflag.Flag, value bool) *bool {
	if flag != nil && !flag.Changed || flag == nil && !value {
		return nil
	}
	return &value
}

func (cmd *UpCmd) requestedBootstrapRepo() *string {
	if cmd.gitBootstrapRepoFlag != nil && !cmd.gitBootstrapRepoFlag.Changed ||
		cmd.gitBootstrapRepoFlag == nil && cmd.GitBootstrapRepo == "" {
		return nil
	}
	value := cmd.GitBootstrapRepo
	return &value
}

func (cmd *UpCmd) prepareGitBootstrap(
	ctx context.Context,
	cfg *config.Config,
	client clientpkg.BaseWorkspaceClient,
) error {
	workspace := client.WorkspaceConfig()
	requested := requestedBootstrapFlag(cmd.gitBootstrapFlag, cmd.GitBootstrap)
	repository := cmd.requestedBootstrapRepo()
	if cmd.Prebuild || !syncDefaultApplies(workspace) {
		cmd.GitBootstrap = false
		return validateBootstrapSource(requested, repository)
	}
	defaults := provider.GitBootstrapDefaults{}
	if cfg != nil {
		defaults.Enabled = cfg.ContextOptionBool(config.ContextOptionGitBootstrap)
		defaults.Repository = cfg.ContextOption(config.ContextOptionGitBootstrapRepo)
	}
	cmd.GitBootstrap = chooseSync(workspace.GitBootstrapEnabled, requested, defaults.Enabled)
	if err := cmd.validateBootstrapOptions(repository); err != nil {
		return err
	}
	if err := provider.ResolveGitBootstrap(workspace, requested, repository, defaults); err != nil {
		return err
	}
	cmd.GitBootstrap, cmd.GitBootstrapRepo = *workspace.GitBootstrapEnabled, *workspace.GitBootstrapRepo
	cmd.CLIOptions.GitBootstrap = nil
	if !cmd.GitBootstrap {
		return nil
	}
	plan, err := workspacesync.DiscoverGitBootstrap(
		ctx,
		workspace.Source.LocalFolder,
		cmd.GitBootstrapRepo,
	)
	if err != nil {
		log.Warnf("Git bootstrap unavailable (%v); using ordinary local copying", err)
		return nil
	}
	cmd.CLIOptions.GitBootstrap = plan
	return stopSyncForBootstrap(ctx, workspace)
}

func validateBootstrapSource(requested *bool, repository *string) error {
	if repository != nil || requested != nil && *requested {
		return fmt.Errorf("--git-bootstrap requires a local-folder workspace without prebuild")
	}
	return nil
}

func (cmd *UpCmd) validateBootstrapOptions(repository *string) error {
	disabled := cmd.syncFlag != nil && cmd.syncFlag.Changed && !cmd.Sync
	if cmd.GitBootstrap && (cmd.Prebuild || disabled) {
		return fmt.Errorf(
			"git bootstrap requires sync and cannot be combined with prebuild or --sync=false",
		)
	}
	if repository != nil && !cmd.GitBootstrap {
		return fmt.Errorf("--git-bootstrap-repo requires Git bootstrap to be enabled")
	}
	return nil
}

func stopSyncForBootstrap(ctx context.Context, workspace *provider.Workspace) error {
	dir, err := provider.GetWorkspaceDir(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	if err := workspacesync.Stop(ctx, filepath.Join(dir, "sync")); err != nil {
		return fmt.Errorf("stop sync before Git bootstrap setup: %w", err)
	}
	return nil
}
