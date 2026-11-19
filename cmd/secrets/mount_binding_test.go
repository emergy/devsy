package secrets

import (
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	devsecrets "github.com/devsy-org/devsy/pkg/secrets"
	"github.com/stretchr/testify/require"
)

const mountedTLSBinding = "sops:project/TLS_KEY,type=mount,target=tls.key"

func TestAttachMountUpdatesSameReference(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	cfg := deleteTestConfig([]string{"sops:project/TLS_KEY"})
	cmd := &AttachCmd{Type: "mount", Target: "tls.key"}
	binding, err := cmd.requestedBinding("sops:project/TLS_KEY")
	require.NoError(t, err)
	require.NoError(t, attachToContext(cfg, config.DefaultContext, binding.String()))
	require.Equal(
		t,
		[]string{mountedTLSBinding},
		cfg.Current().Secrets,
	)
	cmd.Target = "server.key"
	binding, err = cmd.requestedBinding("sops:project/TLS_KEY")
	require.NoError(t, err)
	require.NoError(t, attachToContext(cfg, config.DefaultContext, binding.String()))
	require.Len(t, cfg.Current().Secrets, 1)
	require.Equal(t, 0, devsecrets.BindingIndex(cfg.Current().Secrets, "sops:project/TLS_KEY"))
	require.Equal(t, []string{binding.String()}, attachedSourceReferences(cfg, "project"))
	reloaded, err := config.LoadConfig("", "")
	require.NoError(t, err)
	require.Equal(t, cfg.Current().Secrets, reloaded.Current().Secrets)
}

func TestListMountBindingsWithoutDecryptingExternalSources(t *testing.T) {
	cfg := deleteTestConfig(
		[]string{
			"LOCAL,type=mount,target=local.key",
			"sops:project/TLS_KEY,type=mount,target=tls.key",
		},
	)
	store := &listTestStore{
		metas: []devsecrets.SecretMeta{{Name: "LOCAL", Kind: devsecrets.KindSecret}},
	}
	entries, err := listEntries(cfg, store, config.DefaultContext)
	require.NoError(t, err)
	require.Len(t, entries, 1) // Default output remains compatible with Desktop.
	entries, err = requestedListEntries(cfg, store, config.DefaultContext, true)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for _, entry := range entries {
		require.True(t, entry.Attached)
		require.Equal(t, "mount", entry.Type)
	}
	require.Equal(t, "tls.key", entries[1].Target)
	require.Equal(t, devsecrets.SecretStateUnknown, entries[1].Availability)
}

func TestAttachRejectsEmptyFlagsBeforeSecretResolution(t *testing.T) {
	for _, flag := range []string{"--type", "--target"} {
		cmd := NewAttachCmd(&flags.GlobalFlags{})
		cmd.SetArgs([]string{conversionName, flag, ""})
		require.ErrorContains(t, cmd.Execute(), "must not be empty")
	}
}

func TestAttachRejectsDuplicateFileTargetsWithoutChangingConfig(t *testing.T) {
	cfg := deleteTestConfig([]string{"FIRST,type=mount,target=tls.key"})
	err := attachToContext(cfg, config.DefaultContext, "SECOND,type=mount,target=tls.key")
	require.ErrorContains(t, err, "both use mount target")
	require.Equal(t, []string{"FIRST,type=mount,target=tls.key"}, cfg.Current().Secrets)
}

func TestDetachMountUsesReferenceWithoutDeliveryOptions(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	config.ResetPathManager()
	t.Cleanup(config.ResetPathManager)
	cfg := deleteTestConfig([]string{mountedTLSBinding})
	require.NoError(t, config.SaveConfig(cfg))
	cmd := &DetachCmd{GlobalFlags: &flags.GlobalFlags{}}
	require.NoError(t, cmd.Run(t.Context(), "sops:project/TLS_KEY"))
	cfg, err := config.LoadConfig("", "")
	require.NoError(t, err)
	require.Empty(t, cfg.Current().Secrets)
}
