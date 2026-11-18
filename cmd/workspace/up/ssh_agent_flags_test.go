package up

import (
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/flags/names"
	"github.com/stretchr/testify/require"
)

const (
	agentFlagFirst  = "first"
	agentFlagSecond = "second"
)

func TestUpSSHAgentKeyFlagIsOptInAndRepeatable(t *testing.T) {
	cmd := NewUpCmd(&flags.GlobalFlags{})
	keys, err := cmd.Flags().GetStringArray(names.SSHAgentKey)
	require.NoError(t, err)
	require.Empty(t, keys)
	require.False(t, cmd.Flags().Changed(names.SSHAgentKey))
	require.NoError(
		t,
		cmd.ParseFlags(
			[]string{"--ssh-agent-key", agentFlagFirst, "--ssh-agent-key", agentFlagSecond},
		),
	)
	keys, err = cmd.Flags().GetStringArray(names.SSHAgentKey)
	require.NoError(t, err)
	require.Equal(t, []string{agentFlagFirst, agentFlagSecond}, keys)
	require.ErrorContains(t, (&UpCmd{SSHAgentKeys: keys}).validate(), "fingerprint")
}

func TestUpAgentContextSelectionPassesValidation(t *testing.T) {
	cmd := NewUpCmd(&flags.GlobalFlags{})
	require.NoError(t, cmd.ParseFlags([]string{"--ssh-agent-key", "context"}))
	keys, err := cmd.Flags().GetStringArray(names.SSHAgentKey)
	require.NoError(t, err)
	require.NoError(t, (&UpCmd{SSHAgentKeys: keys}).validate())
}
