package workspace

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

const (
	agentTestAll     = "all"
	agentTestContext = "context"
)

const contextAgentTestKey = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"

func agentContextConfig(value string) *config.Config {
	return &config.Config{
		DefaultContext: config.DefaultContext,
		Contexts: map[string]*config.ContextConfig{
			config.DefaultContext: {Options: map[string]config.OptionValue{
				config.ContextOptionSSHAgentKeys: {Value: value},
			}},
		},
	}
}

func TestContextAgentKeySelectionPriority(t *testing.T) {
	cfg := agentContextConfig(contextAgentTestKey)
	ws := &provider.Workspace{}
	selected, err := resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	require.Equal(t, []string{contextAgentTestKey}, selected.SSHAgentKeys)
	require.Equal(t, provider.SSHAgentKeysContext, selected.SSHAgentKeysSource)
	ws.SSHAgentKeys = []string{agentTestKey}
	selected, err = resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	require.Equal(
		t,
		[]string{agentTestKey},
		selected.SSHAgentKeys,
		"keep legacy workspace selections",
	)
	require.Equal(t, provider.SSHAgentKeysWorkspace, selected.SSHAgentKeysSource)
	selected, err = resolveAgentSelection(ws, []string{agentTestContext}, cfg)
	require.NoError(t, err)
	require.Equal(t, []string{contextAgentTestKey}, selected.SSHAgentKeys)
	ws.SSHAgentKeysSource = provider.SSHAgentKeysContext
	selected, err = resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	require.Equal(
		t,
		[]string{contextAgentTestKey},
		selected.SSHAgentKeys,
		"refresh inherited snapshots",
	)
	selected, err = resolveAgentSelection(ws, []string{agentTestAll}, cfg)
	require.NoError(t, err)
	require.Empty(t, selected.SSHAgentKeys)
	require.Equal(t, provider.SSHAgentKeysWorkspace, selected.SSHAgentKeysSource)
	selected, err = resolveAgentSelection(selected, nil, cfg)
	require.NoError(t, err)
	require.Empty(t, selected.SSHAgentKeys, "all remains an explicit override of the context")
	selected, err = resolveAgentSelection(selected, []string{agentTestContext}, cfg)
	require.NoError(t, err)
	require.Equal(t, []string{contextAgentTestKey}, selected.SSHAgentKeys)
}

func TestContextAgentKeysValidationAndRemoval(t *testing.T) {
	cfg := agentContextConfig("  " + agentTestKey + ", " + contextAgentTestKey + "," + agentTestKey)
	ws := &provider.Workspace{}
	selected, err := resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{agentTestKey, contextAgentTestKey}, selected.SSHAgentKeys)
	cfg.Current().Options[config.ContextOptionSSHAgentKeys] = config.OptionValue{Value: "invalid"}
	_, err = resolveAgentSelection(ws, nil, cfg)
	require.ErrorContains(t, err, "SSH_AGENT_KEYS")
	selected, err = resolveAgentSelection(ws, []string{agentTestAll}, cfg)
	require.NoError(t, err, "an explicit choice takes priority over an invalid default")
	require.Empty(t, selected.SSHAgentKeys)
	cfg.Current().Options[config.ContextOptionSSHAgentKeys] = config.OptionValue{Value: ""}
	ws.SSHAgentKeys, ws.SSHAgentKeysSource = []string{agentTestKey}, provider.SSHAgentKeysContext
	selected, err = resolveAgentSelection(ws, nil, cfg)
	require.NoError(t, err)
	require.Empty(t, selected.SSHAgentKeys)
	require.Empty(t, selected.SSHAgentKeysSource)
	_, err = resolveAgentSelection(ws, nil, nil)
	require.ErrorContains(t, err, "context configuration is required")
	_, err = resolveAgentSelection(ws, []string{agentTestContext}, nil)
	require.ErrorContains(t, err, "context configuration is required")
	ws.SSHAgentKeysSource = "unsupported"
	_, err = resolveAgentSelection(ws, nil, cfg)
	require.ErrorContains(t, err, "unknown SSH agent key selection source")
}
