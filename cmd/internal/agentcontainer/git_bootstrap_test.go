//go:build !windows

//nolint:gosec // These fixtures use generated paths and temporary Git repositories only.
package agentcontainer

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/agent/tunnelserver"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/git"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

const bootstrapBindKind = "bind"

func bootstrapGitFixture(t *testing.T, root string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", root}, args...)...)
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	return strings.TrimSpace(string(output))
}

type bootstrapCountClient struct {
	tunnel.TunnelClient
	bytes int
}

type bootstrapCountStream struct {
	tunnel.Tunnel_BootstrapWorkspaceClient
	owner *bootstrapCountClient
}

func (s *bootstrapCountStream) Recv() (*tunnel.Chunk, error) {
	chunk, err := s.Tunnel_BootstrapWorkspaceClient.Recv()
	if chunk != nil {
		s.owner.bytes += len(chunk.Content)
	}
	return chunk, err
}

func (c *bootstrapCountClient) BootstrapWorkspace(
	ctx context.Context,
	opts ...grpc.CallOption,
) (tunnel.Tunnel_BootstrapWorkspaceClient, error) {
	stream, err := c.TunnelClient.BootstrapWorkspace(ctx, opts...)
	if err != nil {
		return nil, err
	}
	return &bootstrapCountStream{stream, c}, nil
}

//nolint:funlen // Assemble an isolated Git repository and authenticated in-memory setup tunnel.
func bootstrapFixture(
	t *testing.T,
) (context.Context, *containerState, *config.Mount) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	remote, local, target := t.TempDir(), t.TempDir(), t.TempDir()
	bootstrapGitFixture(t, remote, "init", "-b", "feature")
	require.NoError(t, os.Mkdir(filepath.Join(remote, ".devcontainer"), 0o700))
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(remote, ".devcontainer/devcontainer.json"),
			[]byte(`{"image":"fixture"}`),
			0o600,
		),
	)
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(remote, "same"),
			[]byte(strings.Repeat("unchanged data", 150000)),
			0o600,
		),
	)
	require.NoError(t, os.WriteFile(filepath.Join(remote, "edit"), []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "delete"), []byte("old"), 0o600))
	require.NoError(
		t,
		os.WriteFile(filepath.Join(remote, ".devsyignore"), []byte(".git\n../outside\n"), 0o600),
	)
	bootstrapGitFixture(t, remote, "add", ".")
	bootstrapGitFixture(
		t,
		remote,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"commit",
		"-m",
		"seed",
	)
	bootstrapGitFixture(t, local, "clone", "file://"+remote, ".")
	require.NoError(t, os.WriteFile(filepath.Join(local, "edit"), []byte("local edit"), 0o700))
	require.NoError(t, os.Chmod(filepath.Join(local, "edit"), 0o700))
	require.NoError(t, os.Remove(filepath.Join(local, "delete")))
	require.NoError(t, os.WriteFile(filepath.Join(local, "new"), []byte("local untracked"), 0o600))
	require.NoError(t, os.Symlink("edit", filepath.Join(local, "link")))
	require.NoError(
		t,
		os.WriteFile(filepath.Join(local, ".devsyignore"), []byte("secret\n"), 0o600),
	)
	require.NoError(t, os.WriteFile(filepath.Join(local, "secret"), []byte("excluded"), 0o600))
	plan, err := workspacesync.DiscoverGitBootstrap(context.Background(), local, "")
	require.NoError(t, err)
	enabled := true
	workspace := &provider.Workspace{
		Source:              provider.WorkspaceSource{LocalFolder: local},
		GitBootstrapEnabled: &enabled,
	}
	mount := &config.Mount{Type: bootstrapBindKind, Source: local, Target: target}
	server := tunnelserver.New(
		tunnelserver.WithWorkspace(workspace),
		tunnelserver.WithWorkspaceMount(mount),
		tunnelserver.WithMounts([]*config.Mount{mount}),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	clientR, serverW := io.Pipe()
	serverR, clientW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, serverR, serverW) }()
	t.Cleanup(func() {
		cancel()
		_ = clientW.Close()
		_ = serverW.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("bootstrap tunnel did not stop")
		}
	})
	client, err := tunnelserver.NewTunnelClient(clientR, clientW)
	require.NoError(t, err)
	counted := &bootstrapCountClient{TunnelClient: client}
	state := &containerState{
		workspaceInfo: &provider.ContainerWorkspaceInfo{
			CLIOptions: provider.CLIOptions{GitBootstrap: plan, GitLFSMode: git.LFSSkip},
		},
		setupInfo: &config.Result{
			SubstitutionContext: &config.SubstitutionContext{WorkspaceMount: mount.String()},
			MergedConfig:        &config.MergedDevContainerConfig{},
		},
		tunnelClient: counted,
	}
	return ctx, state, mount
}

func TestGitBootstrapCloneAndLocalDeltaBeforeHooks(t *testing.T) {
	ctx, state, mount := bootstrapFixture(t)
	client := state.tunnelClient.(*bootstrapCountClient)
	cmd := &SetupContainerCmd{StreamMounts: true}
	handled, err := cmd.stageGitBootstrap(ctx, state, mount)
	require.NoError(t, err)
	require.True(t, handled)
	_, err = os.Stat(filepath.Join(mount.Target, "same"))
	require.True(t, os.IsNotExist(err), "initial transfer must contain only configuration")
	require.NoError(t, cmd.finishGitBootstrap(ctx, state))
	require.Less(
		t,
		client.bytes,
		64*1024,
		"unchanged large files must come from remote Git, not the local sync stream",
	)
	require.Equal(
		t,
		state.workspaceInfo.CLIOptions.GitBootstrap.Commit,
		bootstrapGitFixture(t, mount.Target, "rev-parse", "HEAD"),
	)
	require.Equal(t, "feature", bootstrapGitFixture(t, mount.Target, "branch", "--show-current"))
	data, err := os.ReadFile(filepath.Join(mount.Target, "edit"))
	require.NoError(t, err)
	require.Equal(t, "local edit", string(data))
	_, err = os.Stat(filepath.Join(mount.Target, "delete"))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(mount.Source, "delete"))
	require.True(t, os.IsNotExist(err), "remote-only files cannot be pulled into local source")
	_, err = os.Stat(filepath.Join(mount.Target, "secret"))
	require.True(t, os.IsNotExist(err))
	link, err := os.Readlink(filepath.Join(mount.Target, "link"))
	require.NoError(t, err)
	require.Equal(t, "edit", link)
	info, err := os.Stat(filepath.Join(mount.Target, "edit"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	handled, err = cmd.stageGitBootstrap(ctx, state, mount)
	require.NoError(t, err)
	require.False(t, handled, "existing checkout must not be reset")
}

func TestGitBootstrapUnavailableBranchFallsBackToLocalCopy(t *testing.T) {
	ctx, state, mount := bootstrapFixture(t)
	bootstrapGitFixture(t, mount.Source, "checkout", "-b", "local-only")
	state.workspaceInfo.CLIOptions.GitBootstrap.Branch = "local-only"
	cmd := &SetupContainerCmd{StreamMounts: true}
	handled, err := cmd.stageGitBootstrap(ctx, state, mount)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, cmd.finishGitBootstrap(ctx, state))
	require.Equal(t, "local-only", bootstrapGitFixture(t, mount.Target, "branch", "--show-current"))
	data, err := os.ReadFile(filepath.Join(mount.Target, "new"))
	require.NoError(t, err)
	require.Equal(t, "local untracked", string(data))
}

func TestGitBootstrapPrivateCommitFallsBack(t *testing.T) {
	ctx, state, mount := bootstrapFixture(t)
	bootstrapGitFixture(
		t,
		mount.Source,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"commit",
		"--allow-empty",
		"-m",
		"private local commit",
	)
	state.workspaceInfo.CLIOptions.GitBootstrap.Commit = bootstrapGitFixture(
		t,
		mount.Source,
		"rev-parse",
		"HEAD",
	)
	cmd := &SetupContainerCmd{StreamMounts: true}
	handled, err := cmd.stageGitBootstrap(ctx, state, mount)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, cmd.finishGitBootstrap(ctx, state))
	require.Equal(
		t,
		state.workspaceInfo.CLIOptions.GitBootstrap.Commit,
		bootstrapGitFixture(t, mount.Target, "rev-parse", "HEAD"),
	)
}

func TestGitBootstrapDetachedHead(t *testing.T) {
	ctx, state, mount := bootstrapFixture(t)
	bootstrapGitFixture(t, mount.Source, "checkout", "--detach")
	state.workspaceInfo.CLIOptions.GitBootstrap.Branch = ""
	cmd := &SetupContainerCmd{StreamMounts: true}
	handled, err := cmd.stageGitBootstrap(ctx, state, mount)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, cmd.finishGitBootstrap(ctx, state))
	require.Empty(t, bootstrapGitFixture(t, mount.Target, "branch", "--show-current"))
}

func TestGitBootstrapLocalBuildContextUsesNormalCopy(t *testing.T) {
	ctx, state, mount := bootstrapFixture(t)
	state.setupInfo.MergedConfig.Dockerfile = "Dockerfile"
	cmd := &SetupContainerCmd{StreamMounts: true}
	require.NoError(t, cmd.syncMounts(ctx, state))
	require.False(t, state.gitBootstrapPending)
	_, err := os.Stat(filepath.Join(mount.Target, "same"))
	require.NoError(t, err)
}
