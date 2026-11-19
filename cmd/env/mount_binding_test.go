package env

import (
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestMountedLocalSecretKeepsEnvironmentConflictProtection(t *testing.T) {
	cfg := &config.ContextConfig{Secrets: []string{"TLS_KEY,type=mount,target=tls.key"}}
	require.True(t, attachedLocalSecret(cfg, "TLS_KEY"))
	require.False(t, attachedLocalSecret(cfg, "OTHER"))
}
