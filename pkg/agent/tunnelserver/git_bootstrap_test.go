package tunnelserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestBootstrapConfigScopeHonorsIgnoreAndAuthority(t *testing.T) {
	root := t.TempDir()
	writeFiles(
		t,
		root,
		".devcontainer/devcontainer.json",
		".devcontainer/secret",
		"ordinary",
		".devcontainer-other/config",
	)
	require.NoError(
		t,
		os.WriteFile(filepath.Join(root, ".devsyignore"), []byte(".devcontainer/secret\n"), 0o600),
	)
	enabled := true
	workspace := &provider.Workspace{GitBootstrapEnabled: &enabled}
	mount := &config.Mount{Type: mountRPCBindType, Source: root, Target: mountRPCWorkspaceTarget}
	server := New(
		WithWorkspace(workspace),
		WithWorkspaceMount(mount),
		WithMounts([]*config.Mount{mount}),
	)
	stream := &mockStreamMountServer{}
	require.NoError(
		t,
		server.StreamMount(
			&tunnel.StreamMountRequest{Mount: mount.String(), BootstrapConfigOnly: true},
			stream,
		),
	)
	require.NotContains(t, stream.content.String(), "ordinary")
	require.NotContains(t, stream.content.String(), ".devcontainer/secret")
	require.NotContains(t, stream.content.String(), ".devcontainer-other")
	require.Contains(t, stream.content.String(), ".devcontainer/devcontainer.json")
	enabled = false
	require.ErrorContains(
		t,
		server.StreamMount(
			&tunnel.StreamMountRequest{Mount: mount.String(), BootstrapConfigOnly: true},
			&mockStreamMountServer{},
		),
		"not authorized",
	)
}

func TestBootstrapWorkspaceRejectsUnauthorisedMount(t *testing.T) {
	root := t.TempDir()
	enabled := true
	mount := &config.Mount{Type: mountRPCBindType, Source: root, Target: mountRPCWorkspaceTarget}
	server := New(
		WithWorkspace(&provider.Workspace{GitBootstrapEnabled: &enabled}),
		WithWorkspaceMount(mount),
		WithMounts([]*config.Mount{mount}),
	)
	ctx, client := localMountRPCClient(t, server)
	stream, err := client.BootstrapWorkspace(ctx)
	require.NoError(t, err)
	header, err := json.Marshal(
		BootstrapRequest{Mount: "type=bind,src=/etc,dst=/etc", Root: filepath.Join(root, "target")},
	)
	require.NoError(t, err)
	require.NoError(t, stream.Send(&tunnel.Chunk{Content: header}))
	_, err = stream.Recv()
	require.ErrorContains(t, err, "not authorized")
}
