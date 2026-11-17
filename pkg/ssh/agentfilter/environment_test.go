package agentfilter

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const keptProviderOption = "OPTION=kept"

func TestExternalProviderAgentEnvironmentIsOptIn(t *testing.T) {
	t.Setenv(SocketEnvironment, "")
	original := []string{"SSH_AUTH_SOCK=/original", keptProviderOption}
	require.Equal(t, original, ProviderEnvironment(original))
	require.Nil(t, ProviderEnvironment(nil))
	t.Setenv(SocketEnvironment, "/filtered")
	require.Equal(
		t,
		[]string{keptProviderOption, "SSH_AUTH_SOCK=/filtered", SocketEnvironment + "=/filtered"},
		ProviderEnvironment(original),
	)
	require.Equal(
		t,
		[]string{"SSH_AUTH_SOCK=/original", keptProviderOption},
		original,
		"provider options are not mutated",
	)
}
