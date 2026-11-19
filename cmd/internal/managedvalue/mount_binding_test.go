package managedvalue

import (
	"errors"
	"testing"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestDeleteMountBindingRestoresExactOptionsOnFailure(t *testing.T) {
	const followingBinding = "AFTER"
	const precedingBinding = "BEFORE"
	binding := testManagedValueName + ",type=mount,target=tls.key"
	cfg := testConfig(SecretBinding, []string{precedingBinding, binding, followingBinding})
	err := Delete(DeleteRequest{
		Config:  cfg,
		Context: config.DefaultContext,
		Name:    testManagedValueName,
		Binding: SecretBinding,
		Store: &testStore{
			deleteErr: errors.New("backend failure"),
		},
		Save: func(*config.Config) error { return nil },
	})
	require.Error(t, err)
	require.Equal(t, []string{precedingBinding, binding, followingBinding}, cfg.Current().Secrets)
}
