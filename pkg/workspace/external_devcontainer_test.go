package workspace

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestContextDevContainerKeepsWorkspaceOverride(t *testing.T) {
	ws := &provider.Workspace{}
	p := ResolveParams{DefaultDevContainerSource: "/home/user/external.json"}
	require.True(t, applyDevContainerSelection(ws, p))
	require.Equal(t, p.DefaultDevContainerSource, ws.DevContainerSource)
	p.DefaultDevContainerSource = "/home/user/another.json"
	require.False(t, applyDevContainerSelection(ws, p))
	p.DevContainerSource = "none"
	require.True(t, applyDevContainerSelection(ws, p))
	require.Equal(t, "none", ws.DevContainerSource)
	p.DevContainerSource = ""
	require.False(t, applyDevContainerSelection(ws, p))
}

func TestContextDevContainerPersistsNormalizedSelection(t *testing.T) {
	setupTestPathManager(t)
	cases := []ResolveParams{
		{DefaultDevContainerPath: ".devcontainer/remote.json"},
		{DefaultDevContainerID: "ansible"},
		{DefaultDevContainerSource: "image:alpine:3.20"},
		{DefaultDevContainerSource: "none"},
	}
	for _, params := range cases {
		ws := &provider.Workspace{ID: "context-selector", Context: testDefaultContext}
		require.NoError(t, applyDevContainerOverrides(ws, params))
		loaded, err := provider.LoadWorkspaceConfig(ws.Context, ws.ID)
		require.NoError(t, err)
		ws = loaded
		require.Equal(t, params.DefaultDevContainerSource, ws.DevContainerSource)
		require.Equal(t, params.DefaultDevContainerPath, ws.DevContainerPath)
		require.Equal(t, params.DefaultDevContainerID, ws.DevContainerID)
		require.False(
			t,
			applyDevContainerSelection(ws, ResolveParams{DefaultDevContainerSource: "image:other"}),
		)
		require.True(
			t,
			applyDevContainerSelection(ws, ResolveParams{DevContainerSource: "image:override"}),
		)
		require.Equal(t, "image:override", ws.DevContainerSource)
		require.Empty(t, ws.DevContainerPath)
		require.Empty(t, ws.DevContainerID)
	}
}
