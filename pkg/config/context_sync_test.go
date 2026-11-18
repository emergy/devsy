package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkspaceSyncContextDefaultsOff(t *testing.T) {
	cfg := &Config{DefaultContext: DefaultContext, Contexts: map[string]*ContextConfig{
		DefaultContext: {Options: map[string]OptionValue{}},
	}}
	require.False(t, cfg.ContextOptionBool(ContextOptionWorkspaceSync))
	cfg.Current().Options[ContextOptionWorkspaceSync] = OptionValue{Value: BoolTrue}
	require.True(t, cfg.ContextOptionBool(ContextOptionWorkspaceSync))
	for _, option := range ContextOptions {
		if option.Name == ContextOptionWorkspaceSync {
			require.Equal(t, BoolFalse, option.Default)
			require.ElementsMatch(t, []string{BoolTrue, BoolFalse}, option.Enum)
			return
		}
	}
	t.Fatal("WORKSPACE_SYNC must be registered as a context option")
}
