package secrets

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSecretBindingCompatibilityAndCanonicalization(t *testing.T) {
	for _, value := range []string{
		testResolverToken,
		"sops:project/TLS_KEY,type=mount,target=tls.key",
		"TOKEN,target=RENAMED",
	} {
		binding, err := ParseBinding(value)
		require.NoError(t, err)
		require.Equal(t, value, binding.String())
		require.Equal(t, 0, BindingIndex([]string{value}, binding.Ref.String()))
	}
	binding, err := ParseBinding("TOKEN,type=env,target=TOKEN")
	require.NoError(t, err)
	require.Equal(t, testResolverToken, binding.String())
	_, err = ParseRef("TOKEN,type=mount")
	require.Error(t, err)
}

func TestSecretBindingRejectsUnsafeMountTargets(t *testing.T) {
	for _, target := range []string{"../tls.key", "/tmp/tls.key", "a/b", "a\\b", ".", "..", "tls=key", "a\nkey", ""} {
		_, err := ParseBinding("TOKEN,type=mount,target=" + target)
		require.Error(t, err, target)
	}
	_, err := ParseBinding("TOKEN,type=unknown")
	require.Error(t, err)
}
