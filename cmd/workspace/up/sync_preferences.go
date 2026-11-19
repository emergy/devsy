package up

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"

	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
)

func (cmd *UpCmd) requestedSync() *bool {
	if cmd.GitBootstrap && (cmd.syncFlag == nil || !cmd.syncFlag.Changed) {
		enabled := true
		return &enabled
	}
	if cmd.syncFlag != nil {
		if !cmd.syncFlag.Changed {
			return nil
		}
	} else if !cmd.Sync {
		return nil
	}
	selected := cmd.Sync
	return &selected
}

func syncDefaultApplies(workspace *provider.Workspace) bool {
	return runtime.GOOS != "windows" && !workspace.IsPlatform() &&
		workspace.Source.LocalFolder != ""
}

func (cmd *UpCmd) prepareWorkspaceSync(
	ctx context.Context,
	cfg *config.Config,
	client clientpkg.BaseWorkspaceClient,
) error {
	if cmd.Prebuild {
		return cmd.validateSyncSource(client)
	}
	workspace := client.WorkspaceConfig()
	requested := cmd.requestedSync()
	fallback := contextSyncDefault(cfg, workspace)
	cmd.Sync = chooseSync(workspace.SyncEnabled, requested, fallback)
	if err := cmd.validateSyncSource(client); err != nil {
		return err
	}
	if workspace.IsPlatform() {
		return nil
	}
	if err := stopExplicitlyDisabledSync(ctx, workspace, requested); err != nil {
		return err
	}
	enabled, err := provider.ResolveWorkspaceSync(workspace, requested, fallback)
	if err != nil {
		return fmt.Errorf("save workspace sync preference: %w", err)
	}
	cmd.Sync = enabled
	if err := cmd.validateSyncSource(client); err != nil {
		return err
	}
	return nil
}

func chooseSync(saved, requested *bool, fallback bool) bool {
	if requested != nil {
		return *requested
	}
	if saved != nil {
		return *saved
	}
	return fallback
}

func stopExplicitlyDisabledSync(
	ctx context.Context,
	workspace *provider.Workspace,
	requested *bool,
) error {
	if requested == nil || *requested {
		return nil
	}
	dir, err := provider.GetWorkspaceDir(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	if err := workspacesync.Stop(ctx, filepath.Join(dir, "sync")); err != nil {
		return fmt.Errorf("stop disabled workspace sync: %w", err)
	}
	return nil
}

func contextSyncDefault(cfg *config.Config, workspace *provider.Workspace) bool {
	return cfg != nil && cfg.ContextOptionBool(config.ContextOptionWorkspaceSync) &&
		syncDefaultApplies(workspace)
}
