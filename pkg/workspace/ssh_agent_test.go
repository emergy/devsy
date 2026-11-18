package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/ssh"
	"github.com/devsy-org/devsy/pkg/ssh/agentfilter"
	"github.com/stretchr/testify/require"
)

const agentTestUID = "one"

const agentTestWorkspace = "nginx"

const agentTestKey = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func TestNoAgentSelectionLeavesLegacyConnectionsUntouched(t *testing.T) {
	setupTestPathManager(t)
	t.Setenv("SSH_AUTH_SOCK", "/existing/keepass-agent.sock")
	t.Setenv(agentfilter.SocketEnvironment, "")
	ws := &provider.Workspace{
		ID:      agentTestWorkspace,
		Context: config.DefaultContext,
		UID:     agentTestUID,
	}
	path := filepath.Join(t.TempDir(), "config")
	original := []byte("Host existing-ide\n  ForwardAgent /existing/custom-agent.sock\n")
	require.NoError(t, os.WriteFile(path, original, 0o600))
	ws.SSHConfigPath = path
	cleanup, err := PrepareSSHAgent(t.Context(), ws, nil, agentContextConfig(""))
	require.NoError(t, err)
	require.Equal(t, "/existing/keepass-agent.sock", os.Getenv("SSH_AUTH_SOCK"))
	require.Empty(t, os.Getenv(agentfilter.SocketEnvironment))
	cleanup()
	data, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	require.Equal(t, original, data)
	require.Empty(t, ws.SSHAgentKeys)
}

func TestClearingAgentSelectionRestoresLegacyOpenSSHAndPersists(t *testing.T) {
	setupTestPathManager(t)
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	t.Setenv("SSH_AUTH_SOCK", "")
	path := filepath.Join(t.TempDir(), "config")
	ws := &provider.Workspace{
		ID:            "nginx",
		Context:       config.DefaultContext,
		UID:           "one",
		SSHAgentKeys:  []string{agentTestKey},
		SSHConfigPath: path,
	}
	require.NoError(t, provider.SaveWorkspaceConfig(ws))
	owner, err := ssh.NewOwner(ws.Context, ws.ID, ws.UID)
	require.NoError(t, err)
	require.NoError(
		t,
		ssh.ConfigureSSHConfig(
			ssh.SSHConfigParams{
				SSHConfigPath:   path,
				Workspace:       ws.ID,
				Context:         ws.Context,
				Owner:           owner,
				AgentForwarding: true,
				AgentSocket:     "/tmp/previous-filter.sock",
			},
		),
	)
	cfg := agentContextConfig(contextAgentTestKey)
	cleanup, err := PrepareSSHAgent(t.Context(), ws, []string{agentTestAll}, cfg)
	require.NoError(t, err)
	defer cleanup()
	require.Empty(t, ws.SSHAgentKeys)
	committed, err := provider.LoadWorkspaceConfig(ws.Context, ws.ID)
	require.NoError(t, err)
	require.Empty(t, committed.SSHAgentKeys)
	data, err := os.ReadFile(filepath.Clean(path))
	require.NoError(t, err)
	require.Contains(t, string(data), "ForwardAgent yes")
	require.NotContains(t, string(data), "previous-filter")
	second, err := PrepareSSHAgent(t.Context(), ws, nil, cfg)
	require.NoError(t, err, "the saved all override must not enable a context filter")
	second()
}

func TestCommittedAgentSelectionOverridesStaleUpSnapshot(t *testing.T) {
	setupTestPathManager(t)
	ws := &provider.Workspace{
		ID:      agentTestWorkspace,
		Context: config.DefaultContext,
		UID:     agentTestUID,
	}
	require.NoError(t, provider.SaveWorkspaceConfig(ws))
	require.NoError(t, provider.SaveWorkspaceSSHAgentKeys(ws, []string{agentTestKey}))
	socket, err := CommittedSSHAgentSocket(ws)
	require.NoError(t, err)
	require.NotEmpty(
		t,
		socket,
		"a stale unrestricted up must not broaden a concurrently saved selection",
	)
	ws.UID = "old-instance"
	_, err = CommittedSSHAgentSocket(ws)
	require.ErrorContains(t, err, "recreated")
}
