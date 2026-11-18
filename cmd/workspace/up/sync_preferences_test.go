package up

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func syncPreferenceTestConfig(t *testing.T, local bool) (*config.Config, *upSyncClient) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("workspace sync requires a Linux or macOS host")
	}
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	cfg := &config.Config{
		DefaultContext: config.DefaultContext,
		Contexts: map[string]*config.ContextConfig{
			config.DefaultContext: {Options: map[string]config.OptionValue{
				config.ContextOptionWorkspaceSync: {Value: config.BoolTrue},
			}},
		},
	}
	workspace := &provider.Workspace{
		ID:      "sync-preference",
		UID:     "instance",
		Context: config.DefaultContext,
	}
	if local {
		workspace.Source.LocalFolder = t.TempDir()
	} else {
		workspace.Source.GitRepository = "https://example.invalid/project"
	}
	require.NoError(t, provider.SaveWorkspaceConfig(workspace))
	return cfg, &upSyncClient{workspace: workspace}
}

func syncPreferenceTestCommand(t *testing.T, args ...string) *UpCmd {
	t.Helper()
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	cli := &cobra.Command{}
	cmd.registerFlags(cli)
	require.NoError(t, cli.ParseFlags(args))
	return cmd
}

func TestContextSyncIsSavedAndExplicitFlagsOverrideIt(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, true)
	cmd := syncPreferenceTestCommand(t)
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.True(t, cmd.Sync)
	cfg.Current().Options[config.ContextOptionWorkspaceSync] = config.OptionValue{
		Value: config.BoolFalse,
	}
	cmd = syncPreferenceTestCommand(t)
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.True(t, cmd.Sync)
	cmd = syncPreferenceTestCommand(t, "--sync=false")
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.False(t, cmd.Sync)
	cfg.Current().Options[config.ContextOptionWorkspaceSync] = config.OptionValue{
		Value: config.BoolTrue,
	}
	cmd = syncPreferenceTestCommand(t)
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.False(t, cmd.Sync)
	cmd = syncPreferenceTestCommand(t, "--sync")
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.True(t, cmd.Sync)
}

func TestContextSyncSkipsGitAndPrebuildWithoutEnablingIt(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, false)
	cmd := syncPreferenceTestCommand(t)
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.False(t, cmd.Sync)
	cmd = syncPreferenceTestCommand(t, "--sync")
	require.ErrorContains(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client), "local folder")
	client.workspace.SyncEnabled = nil
	cmd = syncPreferenceTestCommand(t)
	cmd.Prebuild = true
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.Nil(t, client.workspace.SyncEnabled)
}

func TestExplicitSyncFalseStopsAnExistingDaemon(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, true)
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	require.NoError(t, err)
	dir = filepath.Join(dir, "sync")
	stopped := make(chan struct{})
	var daemon *workspacesync.Daemon
	daemon, err = workspacesync.NewDaemon(dir, workspacesync.Status{}, func() { close(stopped) })
	require.NoError(t, err)
	defer daemon.Close()
	go func() { <-stopped; daemon.Close() }()
	cmd := syncPreferenceTestCommand(t, "--sync=false")
	require.NoError(t, cmd.prepareWorkspaceSync(t.Context(), cfg, client))
	require.False(t, cmd.Sync)
	require.False(t, *client.workspace.SyncEnabled)
	select {
	case <-stopped:
	default:
		t.Fatal("the existing daemon must stop")
	}
}
