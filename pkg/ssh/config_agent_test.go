package ssh

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const selectedAgentSocket = "/tmp/selected-agent.sock"

func TestFilteredAgentConfigUpdateAndRollback(t *testing.T) {
	f := newOwnerFixture(t)
	owner := f.owner(f.homeA)
	require.NoError(
		t,
		ConfigureSSHConfig(
			SSHConfigParams{
				SSHConfigPath:   f.cfgPath,
				Context:         ownTestContext,
				Workspace:       ownTestWorkspace,
				Owner:           owner,
				AgentForwarding: true,
				User:            "dev",
				DevsyHome:       owner.Home,
			},
		),
	)
	original := f.read()
	params := AgentSocketParams{
		Owner:      owner,
		Workspace:  ownTestWorkspace,
		ConfigPath: f.cfgPath,
		Socket:     selectedAgentSocket,
	}
	failure := errors.New("persistence failed")
	require.ErrorIs(t, UpdateAgentSocket(params, func() error { return failure }), failure)
	require.Equal(t, original, f.read())
	require.NoError(t, UpdateAgentSocket(params, nil))
	require.Contains(t, f.read(), "ForwardAgent \"/tmp/selected-agent.sock\"")
	if _, err := exec.LookPath("ssh"); err == nil {
		require.NoError(t, VerifyAgentSocket(t.Context(), params))
	}
	params.Socket = ""
	require.NoError(t, UpdateAgentSocket(params, nil))
	require.Equal(
		t,
		original,
		f.read(),
		"clearing restrictions restores the old forwarding directive",
	)
}

func TestFilteredAgentConfigPreservesExplicitDisableAndForeignBlocks(t *testing.T) {
	f := newOwnerFixture(t)
	owner := f.owner(f.homeA)
	require.NoError(t, f.configure(owner, ""))
	before := f.read()
	params := AgentSocketParams{
		Owner:      owner,
		Workspace:  ownTestWorkspace,
		ConfigPath: f.cfgPath,
		Socket:     selectedAgentSocket,
	}
	require.NoError(t, UpdateAgentSocket(params, nil))
	require.Equal(t, before, f.read())
	params.Owner = f.owner(f.homeB)
	committed := false
	require.Error(t, UpdateAgentSocket(params, func() error { committed = true; return nil }))
	require.False(t, committed)
	require.Equal(t, before, f.read())
}

func TestFilteredAgentCannotBeOverriddenByEarlierOpenSSHSettings(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("OpenSSH is not installed")
	}
	f := newOwnerFixture(t)
	owner := f.owner(f.homeA)
	require.NoError(
		t,
		ConfigureSSHConfig(
			SSHConfigParams{
				SSHConfigPath:   f.cfgPath,
				Context:         ownTestContext,
				Workspace:       ownTestWorkspace,
				Owner:           owner,
				AgentForwarding: true,
				User:            "dev",
			},
		),
	)
	f.write("ForwardAgent /tmp/original-agent.sock\n" + f.read())
	params := AgentSocketParams{
		Owner:      owner,
		Workspace:  ownTestWorkspace,
		ConfigPath: f.cfgPath,
		Socket:     selectedAgentSocket,
	}
	require.NoError(t, UpdateAgentSocket(params, nil))
	require.ErrorContains(t, VerifyAgentSocket(t.Context(), params), "overrides")
	params.Socket = ""
	require.NoError(
		t,
		VerifyAgentSocket(t.Context(), params),
		"old unrestricted settings must not be inspected",
	)
}

func TestFilteredAgentAddsMissingDirectiveWithoutMovingOwner(t *testing.T) {
	f := newOwnerFixture(t)
	owner := f.owner(f.homeA)
	require.NoError(t, f.configure(owner, ""))
	f.write(strings.ReplaceAll(f.read(), "  ForwardAgent no\n", ""))
	params := AgentSocketParams{
		Owner:      owner,
		Workspace:  ownTestWorkspace,
		ConfigPath: f.cfgPath,
		Socket:     selectedAgentSocket,
	}
	require.NoError(t, UpdateAgentSocket(params, nil))
	data, err := os.ReadFile(f.cfgPath)
	require.NoError(t, err)
	require.Contains(t, string(data), "ForwardAgent \"/tmp/selected-agent.sock\"")
	require.NoError(t, UpdateAgentSocket(params, nil))
	require.Equal(t, 1, strings.Count(f.read(), OwnerLinePrefix))
}
