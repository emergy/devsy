package up

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestGitBootstrapFlagAndContextPreferences(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, true)
	cfg.Current().Options[config.ContextOptionGitBootstrap] = config.OptionValue{
		Value: config.BoolTrue,
	}
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	require.NoError(t, cmd.prepareGitBootstrap(context.Background(), cfg, client))
	require.True(t, cmd.GitBootstrap)
	require.NoError(t, cmd.prepareWorkspaceSync(context.Background(), cfg, client))
	require.True(
		t,
		cmd.Sync,
		"bootstrap implies synchronization even if no repository was discovered",
	)
	cfg.Current().Options[config.ContextOptionGitBootstrap] = config.OptionValue{
		Value: config.BoolFalse,
	}
	next := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	require.NoError(t, next.prepareGitBootstrap(context.Background(), cfg, client))
	require.True(t, next.GitBootstrap, "context changes must not override a saved workspace choice")
}

func TestGitBootstrapShortFlagAndExplicitSyncFalse(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, true)
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	command := &cobra.Command{}
	cmd.registerFlags(command)
	require.NoError(t, command.Flags().Parse([]string{"-R", "--sync=false"}))
	require.True(t, cmd.GitBootstrap)
	require.ErrorContains(
		t,
		cmd.prepareGitBootstrap(context.Background(), cfg, client),
		"--sync=false",
	)
}

func TestGitBootstrapRequiresLocalSource(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, false)
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}, GitBootstrap: true}
	require.ErrorContains(
		t,
		cmd.prepareGitBootstrap(context.Background(), cfg, client),
		"local-folder",
	)
}

func TestGitBootstrapDefaultDoesNotEnablePrebuildSync(t *testing.T) {
	cfg, client := syncPreferenceTestConfig(t, true)
	cfg.Current().Options[config.ContextOptionGitBootstrap] = config.OptionValue{
		Value: config.BoolTrue,
	}
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	cmd.Prebuild = true
	require.NoError(t, cmd.prepareGitBootstrap(context.Background(), cfg, client))
	require.False(t, cmd.GitBootstrap)
	require.Nil(t, cmd.CLIOptions.GitBootstrap)
}

func TestGitBootstrapStopsWorkerBeforeSetup(t *testing.T) {
	_, client := syncPreferenceTestConfig(t, true)
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	require.NoError(t, err)
	stopped := make(chan struct{})
	daemon, err := workspacesync.NewDaemon(
		filepath.Join(dir, "sync"),
		workspacesync.Status{},
		func() { close(stopped) },
	)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { <-stopped; daemon.Close(); close(done) }()
	require.NoError(t, stopSyncForBootstrap(context.Background(), client.workspace))
	<-done
	_, err = workspacesync.Control(context.Background(), filepath.Join(dir, "sync"), false)
	require.Error(t, err)
}
