//go:build !windows

package agentcontainer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestExternalGitConfigDirectory(t *testing.T) {
	for _, path := range []string{
		"../outside/devcontainer.json",
		".devcontainer/devsy/../../outside/devcontainer.json",
		".devcontainer/devsy/nested/devcontainer.json",
	} {
		result := &config.Result{
			DevContainerConfigWithPath: &config.DevContainerConfigWithPath{Path: path},
		}
		_, err := externalGitConfigDir(result)
		require.Error(t, err)
	}
	result := &config.Result{
		DevContainerConfigWithPath: &config.DevContainerConfigWithPath{
			Path: ".devcontainer/devsy/devcontainer.json",
		},
	}
	dir, err := externalGitConfigDir(result)
	require.NoError(t, err)
	require.Equal(t, ".devcontainer/devsy", dir)
}

type externalGitMountTunnel struct {
	tunnel.TunnelClient
	request string
}

func (t *externalGitMountTunnel) StreamMount(
	_ context.Context,
	request *tunnel.StreamMountRequest,
	_ ...grpc.CallOption,
) (grpc.ServerStreamingClient[tunnel.Chunk], error) {
	t.request = request.Mount
	return nil, errors.New("fixture recorded the mount")
}

func TestExternalGitStreamsOnlyBootstrapEvenWithExistingCheckout(t *testing.T) {
	target := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(target, ".git"), 0o750))
	transport := &externalGitMountTunnel{}
	mount := "type=bind,source=/host/checkout,target=" + target
	result := &config.Result{
		DevContainerConfigWithPath: &config.DevContainerConfigWithPath{
			Path: ".devcontainer/devsy/devcontainer.json",
		},
		SubstitutionContext: &config.SubstitutionContext{WorkspaceMount: mount},
	}
	info := &provider.ContainerWorkspaceInfo{
		Source:     provider.WorkspaceSource{GitRepository: "ssh://unreachable.invalid/repo.git"},
		CLIOptions: provider.CLIOptions{DevContainerSource: "/host/external.json"},
	}
	state := &containerState{workspaceInfo: info, setupInfo: result, tunnelClient: transport}
	cmd := &SetupContainerCmd{StreamMounts: true}
	require.ErrorContains(t, cmd.syncMounts(t.Context(), state), "fixture recorded the mount")
	sent := config.ParseMount(transport.request)
	require.Equal(t, "/host/checkout/.devcontainer/devsy", sent.Source)
	require.Equal(t, filepath.Join(target, ".devcontainer/devsy"), sent.Target)
	require.DirExists(t, filepath.Join(target, ".git"))
}

func TestExternalGitDoesNotOverwriteForeignProfile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".devcontainer/devsy")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	file := filepath.Join(dir, "user.json")
	require.NoError(t, os.WriteFile(file, []byte("user data"), 0o600))
	require.ErrorContains(
		t,
		checkExternalGitProfileTarget(root, ".devcontainer/devsy"),
		"refusing to replace",
	)
	require.FileExists(t, file)
}
