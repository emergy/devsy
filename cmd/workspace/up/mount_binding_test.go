package up

import (
	"testing"

	secretspkg "github.com/devsy-org/devsy/pkg/secrets"
	"github.com/stretchr/testify/require"
)

func TestAttachedMountUsesFileDeliveryWithoutSessionEnvironment(t *testing.T) {
	requests, err := collectSecretRequests(nil, testConfig("TOKEN,type=mount,target=tls.key"), nil)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.True(t, requests[0].mount)
	require.False(t, requests[0].session)
	resolver := secretspkg.NewResolver()
	require.NoError(
		t,
		resolver.Register(
			"local",
			"local",
			fixedSource{values: map[string]string{"TOKEN": "test-mount-value"}},
		),
	)
	cmd := &UpCmd{}
	require.NoError(t, cmd.applyLifecycleSecrets(t.Context(), requests, resolver))
	require.Equal(t, []string{"tls.key=test-mount-value"}, cmd.SecretsMount)
	require.Empty(t, cmd.SecretsEnv)
	require.Empty(t, cmd.TerminalSecretEnvNames)
}

func TestAttachedMountFlagOverrideAndCollision(t *testing.T) {
	cfg := testConfig("TOKEN,type=mount,target=tls.key")
	requests, err := collectSecretRequests([]string{"TOKEN,target=TOKEN_ENV"}, cfg, nil)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.False(t, requests[0].mount)
	require.Equal(t, "TOKEN_ENV", requests[0].target)
	_, err = collectSecretRequests(
		nil,
		testConfig("TOKEN,type=mount,target=key", "OTHER,type=mount,target=key"),
		nil,
	)
	require.ErrorContains(t, err, "both mount to target")
}

func TestAttachedMountSurvivesProjectReferenceDefaults(t *testing.T) {
	const ref = "sops:project/TLS_KEY"
	requests, err := collectSecretRequests(
		nil,
		testConfig(ref+",type=mount,target=tls.key"),
		[]string{ref},
	)
	require.NoError(t, err)
	require.Len(t, requests, 1)
	require.True(t, requests[0].mount)
	require.False(t, requests[0].session)
	require.Equal(t, "tls.key", requests[0].target)
}
