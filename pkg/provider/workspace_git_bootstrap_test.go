package provider

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestWorkspaceGitBootstrapKeepsSavedChoice(t *testing.T) {
	setupTestHome(t)
	workspace := &Workspace{ID: "bootstrap", UID: syncTestInstance, Context: config.DefaultContext}
	require.NoError(t, SaveWorkspaceConfig(workspace))
	stale := *workspace
	require.NoError(
		t,
		ResolveGitBootstrap(
			workspace,
			nil,
			nil,
			GitBootstrapDefaults{true, "https://example.invalid/first"},
		),
	)
	require.True(t, *workspace.GitBootstrapEnabled)
	require.NoError(
		t,
		ResolveGitBootstrap(
			&stale,
			nil,
			nil,
			GitBootstrapDefaults{false, "https://example.invalid/changed"},
		),
	)
	require.True(t, *stale.GitBootstrapEnabled)
	require.Equal(t, "https://example.invalid/first", *stale.GitBootstrapRepo)
	no := false
	empty := ""
	require.NoError(
		t,
		ResolveGitBootstrap(
			workspace,
			&no,
			&empty,
			GitBootstrapDefaults{true, "https://example.invalid/default"},
		),
	)
	require.NoError(t, SaveWorkspaceConfig(&stale))
	loaded, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	require.NoError(t, err)
	require.False(t, *loaded.GitBootstrapEnabled)
	require.Empty(t, *loaded.GitBootstrapRepo)
}
