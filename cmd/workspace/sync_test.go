package workspace

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devsy-org/devsy/cmd/flags"
	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
)

type syncTestClient struct {
	clientpkg.BaseWorkspaceClient
	workspace *provider.Workspace
}

func (c *syncTestClient) WorkspaceConfig() *provider.Workspace { return c.workspace }
func (c *syncTestClient) Context() string                      { return c.workspace.Context }
func (c *syncTestClient) Workspace() string                    { return c.workspace.ID }

func TestSyncFlagsAndBackgroundScope(t *testing.T) {
	command := NewSyncCmd(&flags.GlobalFlags{})
	require.NoError(
		t,
		command.ParseFlags([]string{"--initial=local", "--exclude=cache/**", "--delete"}),
	)
	options := &syncCmd{
		GlobalFlags: &flags.GlobalFlags{DevsyHome: "/tmp/devsy alternate"},
		initial:     workspacesync.InitialLocal, remotePath: "/project with spaces", user: "emergy",
		deletions: true, maxSize: 1024, excludes: []string{"cache/**", "!cache/keep"},
	}
	client := &syncTestClient{workspace: &provider.Workspace{ID: "nginx", Context: "awx"}}
	args := options.backgroundArgs(client)
	require.Contains(t, args, client.Context())
	require.Contains(t, args, options.DevsyHome)
	require.Contains(t, args, options.remotePath)
	require.Contains(t, args, "!cache/keep")
	require.Contains(t, args, "--delete")
	require.NotContains(t, args, "--background")
	options.dryRun, options.background = true, true
	require.ErrorContains(t, options.validate(), "--dry-run")
}

func TestSyncSessionOverSSH(t *testing.T) {
	local, remote, state := t.TempDir(), t.TempDir(), t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sshClient := newSyncTestSSH(t, ctx)
	defer func() { _ = sshClient.Close() }()
	tree, err := workspacesync.OpenTree(local, nil, workspacesync.DefaultMaxFileSize)
	require.NoError(t, err)
	defer func() { _ = tree.Close() }()
	d, err := workspacesync.NewDaemon(state, workspacesync.Status{State: "connecting"}, cancel)
	require.NoError(t, err)
	defer d.Close()
	run := &syncRun{
		options: &syncCmd{
			remotePath: remote,
			maxSize:    workspacesync.DefaultMaxFileSize,
			initial:    "conflict",
		},
		workspace: &syncTestClient{workspace: &provider.Workspace{UID: "ssh-test"}},
		tree:      tree,
		dir:       state,
		daemon:    d,
	}
	done := make(chan error, 1)
	go func() { done <- run.session(ctx, sshClient) }()
	require.NoError(t, os.WriteFile(filepath.Join(local, "local.txt"), []byte("local"), 0o600))
	require.Eventually(t, func() bool {
		// #nosec G304 -- remote is a temporary test directory.
		data, err := os.ReadFile(filepath.Join(remote, "local.txt"))
		return err == nil && string(data) == "local"
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, os.WriteFile(filepath.Join(remote, "remote.txt"), []byte("remote"), 0o600))
	require.Eventually(t, func() bool {
		// #nosec G304 -- local is a temporary test directory.
		data, err := os.ReadFile(filepath.Join(local, "remote.txt"))
		return err == nil && string(data) == "remote"
	}, 5*time.Second, 20*time.Millisecond)
	status, err := workspacesync.Control(ctx, state, false)
	require.NoError(t, err)
	require.Equal(t, "watching", status.State)
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("SSH sync session did not stop")
	}
}

func TestSyncBackgroundProcess(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DEVSY_SYNC_TEST_HELPER", dir)
	cmd, _, err := spawnSyncDaemon(dir, []string{"-test.run=^TestSyncDaemonHelperProcess$"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = workspacesync.Stop(context.Background(), dir) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, awaitSyncDaemon(ctx, cmd, dir))
	status, err := workspacesync.Control(ctx, dir, false)
	require.NoError(t, err)
	require.Equal(t, cmd.Process.Pid, status.PID)
	require.NoError(t, workspacesync.Stop(ctx, dir))
	_, err = workspacesync.Control(ctx, dir, false)
	require.Error(t, err)
}

func TestSyncDaemonHelperProcess(t *testing.T) {
	dir := os.Getenv("DEVSY_SYNC_TEST_HELPER")
	if dir == "" {
		t.Skip("subprocess helper")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d, err := workspacesync.NewDaemon(dir, workspacesync.Status{State: "connecting"}, cancel)
	require.NoError(t, err)
	defer d.Close()
	<-ctx.Done()
}

func newSyncTestSSH(t *testing.T, ctx context.Context) *ssh.Client {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(key)
	require.NoError(t, err)
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		server, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			_ = conn.Close()
			return
		}
		defer func() { _ = server.Close() }()
		go ssh.DiscardRequests(requests)
		serveSyncTestChannels(ctx, channels)
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()),
		Timeout:         5 * time.Second,
	})
	require.NoError(t, err)
	return client
}

func serveSyncTestChannels(ctx context.Context, channels <-chan ssh.NewChannel) {
	for incoming := range channels {
		channel, requests, err := incoming.Accept()
		if err != nil {
			return
		}
		for req := range requests {
			if req.Type != "exec" {
				_ = req.Reply(false, nil)
				continue
			}
			_ = req.Reply(true, nil)
			_ = workspacesync.Serve(ctx, channel, channel)
			_ = channel.Close()
			break
		}
	}
}

func TestSyncOptionalFileSizeLimit(t *testing.T) {
	for _, size := range []int64{0, 256 << 20} {
		cmd := &syncCmd{initial: "conflict", maxSize: size}
		require.NoError(t, cmd.validate())
	}
	cmd := &syncCmd{initial: "conflict", maxSize: -1}
	require.ErrorContains(t, cmd.validate(), "--max-file-size")
}
