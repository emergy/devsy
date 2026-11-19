package context

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/secrets"
	"github.com/stretchr/testify/require"
)

func TestContextCleanupRecognizesMountedSecretIdentity(t *testing.T) {
	store := &cleanupSecretStore{values: map[string]cleanupSecretValue{
		cleanupContext + "/TLS_KEY": {
			meta: secrets.SecretMeta{
				Name:    "TLS_KEY",
				Context: cleanupContext,
				Kind:    secrets.KindSecret,
				Backend: secrets.BackendFile,
			},
			value: "fixture",
		},
	}}
	request := contextDeleteRequest{context: cleanupContext, secrets: store}
	snapshot, found, err := snapshotContextSecret(request, "TLS_KEY,type=mount,target=tls.key")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "TLS_KEY", snapshot.meta.Name)
	_, found, err = snapshotContextSecret(request, "sops:project/TLS_KEY,type=mount,target=tls.key")
	require.NoError(t, err)
	require.False(t, found)
}
