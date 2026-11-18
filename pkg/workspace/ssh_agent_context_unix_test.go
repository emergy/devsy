//go:build !windows

package workspace

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	devssh "github.com/devsy-org/devsy/pkg/ssh"
	"github.com/devsy-org/devsy/pkg/ssh/agentfilter"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestInheritedAgentFilterRefreshAndDisable(t *testing.T) {
	setupTestPathManager(t)
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	source, key, hidden := newContextTestAgent(t)
	upstream := filepath.Join(t.TempDir(), "source.sock")
	listener, err := net.Listen("unix", upstream)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go serveTestAgent(listener, source)
	t.Setenv("SSH_AUTH_SOCK", upstream)
	t.Setenv(agentfilter.SocketEnvironment, "")
	cfg := agentContextConfig(ssh.FingerprintSHA256(key))
	ws := &provider.Workspace{
		ID: agentTestWorkspace, UID: agentTestUID, Context: config.DefaultContext,
		SSHConfigPath: filepath.Join(t.TempDir(), "config"),
	}
	require.NoError(t, provider.SaveWorkspaceConfig(ws))
	next, err := resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	socket, err := SSHAgentSocket(next)
	require.NoError(t, err)
	stopped := make(chan error, 1)
	go func() { stopped <- agentfilter.Serve(t.Context(), socket, upstream, next.SSHAgentKeys) }()
	require.Eventually(
		t,
		func() bool { _, err := os.Stat(socket + ".json"); return err == nil },
		3*time.Second,
		10*time.Millisecond,
	)
	cleanup, err := PrepareSSHAgent(t.Context(), ws, nil, cfg)
	require.NoError(t, err)
	defer cleanup()
	require.Equal(t, socket, os.Getenv(agentfilter.SocketEnvironment))
	require.Equal(t, upstream, os.Getenv("SSH_AUTH_SOCK"))
	verifyContextForwardedKeys(t, socket, key, hidden)
	verifyContextFilterRemoval(t, ws, cfg, socket)
}

func serveTestAgent(listener net.Listener, source agent.Agent) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() { defer func() { _ = conn.Close() }(); _ = agent.ServeAgent(source, conn) }()
	}
}

func verifyContextFilterRemoval(
	t *testing.T,
	ws *provider.Workspace,
	cfg *config.Config,
	socket string,
) {
	t.Helper()
	owner, err := devssh.NewOwner(ws.Context, ws.ID, ws.UID)
	require.NoError(t, err)
	require.NoError(t, devssh.ConfigureSSHConfig(devssh.SSHConfigParams{
		SSHConfigPath: ws.SSHConfigPath, Workspace: ws.ID, Context: ws.Context,
		Owner: owner, AgentForwarding: true, AgentSocket: socket,
	}))
	cfg.Current().Options[config.ContextOptionSSHAgentKeys] = config.OptionValue{
		Value: agentTestAll,
	}
	cleanup, err := PrepareSSHAgent(t.Context(), ws, nil, cfg)
	require.NoError(t, err)
	defer cleanup()
	require.Empty(t, os.Getenv(agentfilter.SocketEnvironment))
	loaded, err := provider.LoadWorkspaceConfig(ws.Context, ws.ID)
	require.NoError(t, err)
	require.Empty(t, loaded.SSHAgentKeys)
	require.Equal(t, provider.SSHAgentKeysContext, loaded.SSHAgentKeysSource)
	data, err := os.ReadFile(filepath.Clean(ws.SSHConfigPath))
	require.NoError(t, err)
	require.Contains(t, string(data), "ForwardAgent yes")
	require.NotContains(t, string(data), socket)
}

func newContextTestAgent(t *testing.T) (agent.Agent, ssh.PublicKey, ssh.PublicKey) {
	t.Helper()
	source := agent.NewKeyring()
	var keys []ssh.PublicKey
	for range 2 {
		public, private, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		require.NoError(t, source.Add(agent.AddedKey{PrivateKey: private}))
		key, err := ssh.NewPublicKey(public)
		require.NoError(t, err)
		keys = append(keys, key)
	}
	return source, keys[0], keys[1]
}

func TestContextDefaultCannotOverrideAConcurrentWorkspaceAll(t *testing.T) {
	setupTestPathManager(t)
	t.Setenv("SSH_AUTH_SOCK", "")
	t.Setenv(agentfilter.SocketEnvironment, "")
	ws := &provider.Workspace{
		ID: agentTestWorkspace, UID: agentTestUID, Context: config.DefaultContext,
		SSHConfigPath: filepath.Join(t.TempDir(), "config"),
	}
	require.NoError(t, provider.SaveWorkspaceConfig(ws))
	stale := *ws
	require.NoError(t, provider.SaveWorkspaceSSHAgentKeys(ws, nil))
	cleanup, err := PrepareSSHAgent(t.Context(), &stale, nil, agentContextConfig(agentTestKey))
	require.NoError(t, err)
	defer cleanup()
	require.Empty(t, stale.SSHAgentKeys)
	require.Equal(t, provider.SSHAgentKeysWorkspace, stale.SSHAgentKeysSource)
	require.Empty(t, os.Getenv(agentfilter.SocketEnvironment))
}

func verifyContextForwardedKeys(t *testing.T, socket string, key, hidden ssh.PublicKey) {
	t.Helper()
	conn, err := net.Dial("unix", socket)
	require.NoError(t, err)
	require.NoError(t, conn.SetDeadline(time.Now().Add(3*time.Second)))
	forwarded := agent.NewClient(conn)
	keys, err := forwarded.List()
	require.NoError(t, err)
	require.Len(t, keys, 1)
	require.Equal(t, key.Marshal(), keys[0].Blob)
	_, err = forwarded.Sign(hidden, []byte("excluded key"))
	require.Error(t, err)
	_, err = forwarded.List()
	require.NoError(t, err, "the connection remains usable after denying a hidden key")
	require.NoError(t, conn.Close())
}
