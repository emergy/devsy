//go:build !windows

package agent

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	provider2 "github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestDockerlessBuildProtectsForwardedAgent(t *testing.T) {
	root, socket := dockerlessTestAgentSocket(t)
	dir := filepath.Dir(socket)
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".owner.lock"), nil, 0o600))
	alias := filepath.Join(root, "alias")
	require.NoError(t, os.Symlink(dir, alias))
	for _, path := range []string{socket, filepath.Join(alias, "listener.sock")} {
		t.Run(filepath.Base(filepath.Dir(path)), func(t *testing.T) {
			t.Setenv("SSH_AUTH_SOCK", path)
			args := buildDockerlessArgs("/usr/local/bin/devsy", DockerlessBuildOptions{
				DockerlessOptions: &provider2.ProviderDockerlessOptions{},
				SetupInfo: &config.Result{
					SubstitutionContext: &config.SubstitutionContext{},
					MergedConfig:        &config.MergedDevContainerConfig{},
				},
			})
			ignored := dockerlessIgnoredPaths(args)
			require.Contains(t, ignored, dir)
			require.Contains(t, ignored, filepath.Dir(path))
			require.NotContains(t, ignored, root, "unrelated temporary files must remain buildable")
			require.NotContains(t, ignored, os.TempDir())
		})
	}
}

func TestDockerlessBuildIgnoresOnlyActiveAbsoluteAgentSockets(t *testing.T) {
	regular := filepath.Join(t.TempDir(), "not-a-socket")
	require.NoError(t, os.WriteFile(regular, nil, 0o600))
	for _, path := range []string{"", "relative.sock", regular, regular + "-missing"} {
		t.Run(path, func(t *testing.T) {
			t.Setenv("SSH_AUTH_SOCK", path)
			args := buildDockerlessArgs("/usr/local/bin/devsy", DockerlessBuildOptions{
				DockerlessOptions: &provider2.ProviderDockerlessOptions{},
				SetupInfo: &config.Result{
					SubstitutionContext: &config.SubstitutionContext{},
					MergedConfig:        &config.MergedDevContainerConfig{},
				},
			})
			require.Equal(t, []string{"/usr/local/bin/devsy"}, dockerlessIgnoredPaths(args))
		})
	}
}

func dockerlessIgnoredPaths(args []string) []string {
	var paths []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--ignore-path" {
			paths = append(paths, args[i+1])
			i++
		}
	}
	return paths
}

func TestDockerlessAgentInSharedTemporaryDirectory(t *testing.T) {
	_, socket := dockerlessTestAgentSocket(t)
	dir := filepath.Dir(socket)
	t.Setenv("TMPDIR", dir)
	require.Equal(t, []string{"--ignore-path", socket}, dockerlessSSHAgentIgnorePaths(socket))
}

func dockerlessTestAgentSocket(t *testing.T) (string, string) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "ds-agent-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(root)) })
	dir := filepath.Join(root, "forwarded")
	require.NoError(t, os.Mkdir(dir, 0o700))
	socket := filepath.Join(dir, "listener.sock")
	listener, err := net.Listen("unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, listener.Close()) })
	return root, socket
}
