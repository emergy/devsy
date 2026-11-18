package agentworkspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestExternalGitPreparationNeverClonesOnHost(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "remote.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"image":"alpine:latest"}`), 0o600))
	info := &provider.AgentWorkspaceInfo{
		Workspace: &provider.Workspace{
			Source: provider.WorkspaceSource{
				GitRepository: "ssh://unreachable.invalid/repo.git",
			},
			DevContainerSource: path,
		},
		ContentFolder: dir,
	}
	require.NoError(
		t,
		prepareGitWorkspace(
			t.Context(),
			prepareGitWorkspaceParams{workspaceInfo: info, logger: workspaceTestLogger{}},
		),
	)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
	require.True(t, *info.CLIOptions.PullFromInsideContainerOverride)
}

func TestExternalGitSwitchToHostRequiresExplicitReset(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, ".devcontainer"), 0o750))
	info := &provider.AgentWorkspaceInfo{
		Workspace: &provider.Workspace{
			DevContainerSource: filepath.Join(t.TempDir(), "external.json"),
			Source: provider.WorkspaceSource{
				GitRepository: "ssh://unreachable.invalid/repo.git",
			},
		},
		ContentFolder: dir,
		CLIOptions:    provider.CLIOptions{PullFromInsideContainerOverride: new(false)},
	}
	require.ErrorContains(t, checkExternalHostClone(info), "--recreate --reset")
	info.CLIOptions.Reset = true
	require.NoError(t, checkExternalHostClone(info))
}
