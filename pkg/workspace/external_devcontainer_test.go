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
