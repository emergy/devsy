package provider

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestAgentSelectionSurvivesStaleWorkspaceSavesAndPresentationEdits(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{ID: "nginx", UID: "instance", Context: config.DefaultContext}
	require.NoError(t, SaveWorkspaceConfig(workspace))
	stale := *workspace
	keys := []string{"SHA256:public-fingerprint"}
	require.NoError(t, SaveWorkspaceSSHAgentKeys(workspace, keys))
	stale.SSHHostAlias = "editor"
	require.NoError(t, SaveWorkspacePresentation(&stale))
	require.NoError(t, SaveWorkspaceConfig(&stale))
	loaded, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.Equal(t, keys, loaded.SSHAgentKeys)
	require.Equal(t, "editor", loaded.SSHHostAlias)
	require.NoError(t, SaveWorkspaceSSHAgentKeys(workspace, nil))
	loaded, err = LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.Empty(t, loaded.SSHAgentKeys)
	require.Equal(t, SSHAgentKeysWorkspace, loaded.SSHAgentKeysSource)
	recreated := *workspace
	recreated.UID = "new-instance"
	require.NoError(t, SaveWorkspaceConfig(&recreated))
	require.ErrorContains(t, SaveWorkspaceSSHAgentKeys(workspace, keys), "different uid")
}

func TestInheritedAgentKeysRemainInheritedThroughStaleSaves(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{ID: "inherited-agent", UID: "one", Context: config.DefaultContext}
	require.NoError(t, SaveWorkspaceConfig(workspace))
	stale := *workspace
	require.NoError(
		t,
		SaveWorkspaceSSHAgentSelection(workspace, []string{"public-key"}, SSHAgentKeysContext),
	)
	require.NoError(t, SaveWorkspaceConfig(&stale))
	loaded, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.Equal(t, SSHAgentKeysContext, loaded.SSHAgentKeysSource)
	require.Equal(t, []string{"public-key"}, loaded.SSHAgentKeys)
	require.NoError(t, SaveWorkspaceSSHAgentKeys(workspace, nil))
	require.NoError(t, SaveWorkspaceConfig(&stale))
	loaded, err = LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.Equal(t, SSHAgentKeysWorkspace, loaded.SSHAgentKeysSource)
	require.Empty(t, loaded.SSHAgentKeys)
}
