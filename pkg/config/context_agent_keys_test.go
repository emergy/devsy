package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestContextAgentKeysDefaultIsUnrestricted(t *testing.T) {
	cfg := &Config{DefaultContext: DefaultContext, Contexts: map[string]*ContextConfig{
		DefaultContext: {Options: map[string]OptionValue{}},
	}}
	require.Empty(t, cfg.ContextOption(ContextOptionSSHAgentKeys))
	require.True(t, cfg.ContextOptionBool(ContextOptionSSHAgentForwarding))
	selected := "SHA256:first,SHA256:second"
	cfg.Current().Options[ContextOptionSSHAgentKeys] = OptionValue{Value: selected}
	require.Equal(t, selected, cfg.ContextOption(ContextOptionSSHAgentKeys))
}
