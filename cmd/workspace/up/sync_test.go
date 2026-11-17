package up

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	devconfig "github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/stretchr/testify/require"
)

const otherSyncWorkspace = "other"

type upSyncClient struct {
	clientpkg.BaseWorkspaceClient
	workspace *provider.Workspace
}

func (c *upSyncClient) WorkspaceConfig() *provider.Workspace { return c.workspace }
func (c *upSyncClient) Workspace() string                    { return c.workspace.ID }
func (c *upSyncClient) Context() string                      { return c.workspace.Context }

func TestUpSyncLaunchUsesResolvedWorkspace(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	client := &upSyncClient{workspace: &provider.Workspace{
		ID: "nginx", Context: "awx", Source: provider.WorkspaceSource{LocalFolder: t.TempDir()},
	}}
	args := &finalizeUpArgs{client: client, wctx: &workspaceContext{
		user: "emergy",
		result: &devconfig.Result{SubstitutionContext: &devconfig.SubstitutionContext{
			WorkspaceMount: "type=bind,source=/local,target=/remote project",
		}},
	}}
	var launched []string
	cmd := &UpCmd{
		GlobalFlags: &flags.GlobalFlags{DevsyHome: "/custom home"}, Sync: true,
		runSyncCommand: func(_ context.Context, arguments []string) ([]byte, error) {
			launched = arguments
			return []byte("started"), nil
		},
	}
	require.NoError(t, cmd.validateSyncSource(client))
	require.NoError(t, cmd.startWorkspaceSync(t.Context(), args))
	require.Contains(t, launched, "--background")
	require.Contains(t, launched, "--delete")
	require.Contains(t, launched, "--initial=local")
	require.Contains(t, launched, "awx")
	require.Contains(t, launched, "emergy")
	require.Contains(t, launched, "/remote project")
	require.Contains(t, launched, "/custom home")
	cmd.Sync = false
	launched = nil
	require.NoError(t, cmd.startWorkspaceSync(t.Context(), args))
	require.Nil(t, launched)
}

func TestUpSyncReuseAndPolicyMismatch(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	client := &upSyncClient{workspace: &provider.Workspace{ID: "nginx", Context: "awx"}}
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	require.NoError(t, err)
	d, err := workspacesync.NewDaemon(filepath.Join(dir, "sync"), workspacesync.Status{
		Delete: true, Initial: workspacesync.InitialLocal,
	}, func() {})
	require.NoError(t, err)
	defer d.Close()
	cmd := &UpCmd{Sync: true, runSyncCommand: func(context.Context, []string) ([]byte, error) {
		return nil, errors.New("must not start a second worker")
	}}
	require.NoError(t, cmd.startWorkspaceSync(t.Context(), &finalizeUpArgs{client: client}))
	d.Update("reconnecting", "file exceeds configured limit", nil)
	require.ErrorContains(
		t,
		cmd.startWorkspaceSync(t.Context(), &finalizeUpArgs{client: client}),
		"file exceeds configured limit",
	)
	d.Update("watching", "", nil)
	other, err := provider.GetWorkspaceDir(client.Context(), otherSyncWorkspace)
	require.NoError(t, err)
	otherDaemon, err := workspacesync.NewDaemon(
		filepath.Join(other, "sync"),
		workspacesync.Status{},
		func() {},
	)
	require.NoError(t, err)
	defer otherDaemon.Close()
	client.workspace.ID = otherSyncWorkspace
	require.ErrorContains(
		t,
		cmd.startWorkspaceSync(t.Context(), &finalizeUpArgs{client: client}),
		"different options",
	)
}

func TestUpSyncRejectsUnsupportedSources(t *testing.T) {
	command := NewUpCmd(&flags.GlobalFlags{})
	require.NotNil(t, command.Flags().Lookup("sync"))
	cmd := &UpCmd{Sync: true}
	client := &upSyncClient{
		workspace: &provider.Workspace{
			Source: provider.WorkspaceSource{GitRepository: "https://example.invalid/repo"},
		},
	}
	require.ErrorContains(t, cmd.validateSyncSource(client), "local folder")
	cmd.Prebuild = true
	require.ErrorContains(t, cmd.validateSyncSource(client), "--prebuild")
}
