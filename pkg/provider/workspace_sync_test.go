package provider

import (
	"sync"
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/require"
)

const syncTestInstance = "instance"

func TestWorkspaceSyncKeepsFirstChoiceAndExplicitFalse(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{
		ID:      "sync-choice",
		UID:     syncTestInstance,
		Context: config.DefaultContext,
	}
	require.NoError(t, SaveWorkspaceConfig(workspace))
	stale := *workspace
	enabled, err := ResolveWorkspaceSync(workspace, nil, true)
	require.NoError(t, err)
	require.True(t, enabled)
	enabled, err = ResolveWorkspaceSync(&stale, nil, false)
	require.NoError(t, err)
	require.True(t, enabled, "a changed context default cannot override the saved choice")
	disabled := false
	enabled, err = ResolveWorkspaceSync(workspace, &disabled, true)
	require.NoError(t, err)
	require.False(t, enabled)
	require.NoError(t, SaveWorkspaceConfig(&stale))
	enabled, err = ResolveWorkspaceSync(&stale, nil, true)
	require.NoError(t, err)
	require.False(t, enabled, "stale saves cannot erase explicit false")
	loaded, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.NotNil(t, loaded.SyncEnabled)
	require.False(t, *loaded.SyncEnabled)
}

func TestWorkspaceSyncFirstFalseIsSaved(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{
		ID:      "sync-default-off",
		UID:     syncTestInstance,
		Context: config.DefaultContext,
	}
	require.NoError(t, SaveWorkspaceConfig(workspace))
	enabled, err := ResolveWorkspaceSync(workspace, nil, false)
	require.NoError(t, err)
	require.False(t, enabled)
	enabled, err = ResolveWorkspaceSync(workspace, nil, true)
	require.NoError(t, err)
	require.False(t, enabled)
	selected := true
	enabled, err = ResolveWorkspaceSync(workspace, &selected, false)
	require.NoError(t, err)
	require.True(t, enabled)
}

func TestWorkspaceSyncConcurrentFirstUpUsesOneChoice(t *testing.T) {
	setupTestHome(t)
	workspace := Workspace{ID: "sync-race", UID: syncTestInstance, Context: config.DefaultContext}
	require.NoError(t, SaveWorkspaceConfig(&workspace))
	var wg sync.WaitGroup
	var values [2]bool
	var errors [2]error
	for i := range values {
		wg.Go(func() {
			instance := workspace
			values[i], errors[i] = ResolveWorkspaceSync(&instance, nil, i == 0)
		})
	}
	wg.Wait()
	require.NoError(t, errors[0])
	require.NoError(t, errors[1])
	require.Equal(t, values[0], values[1])
}

func TestWorkspaceSyncRejectsStaleAndMissingInstances(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{ID: "sync-stale", UID: syncTestInstance, Context: config.DefaultContext}
	_, err := ResolveWorkspaceSync(workspace, nil, true)
	require.ErrorContains(t, err, "no longer exists")
	require.NoError(t, SaveWorkspaceConfig(workspace))
	recreated := *workspace
	recreated.UID = "new-instance"
	require.NoError(t, SaveWorkspaceConfig(&recreated))
	_, err = ResolveWorkspaceSync(workspace, nil, true)
	require.ErrorContains(t, err, "different uid")
	loaded, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.Nil(t, loaded.SyncEnabled)
}
