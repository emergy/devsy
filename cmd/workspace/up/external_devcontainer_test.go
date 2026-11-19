package up

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devsy-org/devsy/cmd/flags"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/devcontainer"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestContextExternalDevContainerDefault(t *testing.T) {
	cfg, _ := syncPreferenceTestConfig(t, false)
	cfg.Current().Options[config.ContextOptionDevContainer] = config.OptionValue{
		Value: "~/.devcontainers/remote.json",
	}
	cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
	require.NoError(t, cmd.resolveContextDevContainer(cfg))
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	require.Equal(
		t,
		filepath.Join(home, ".devcontainers/remote.json"),
		cmd.contextDevContainerSource,
	)
	cfg.Current().Options[config.ContextOptionDevContainer] = config.OptionValue{
		Value: "relative.json",
	}
	require.NoError(t, cmd.resolveContextDevContainer(cfg))
	require.Equal(t, "relative.json", cmd.contextDevContainerPath)
	cmd.DevContainerSource = probeNone
	require.NoError(t, cmd.resolveContextDevContainer(cfg))
}

func TestExternalGitSecretDiscoveryDoesNotContactRepository(t *testing.T) {
	path := filepath.Join(t.TempDir(), "external.json")
	require.NoError(
		t,
		os.WriteFile(filepath.Join(filepath.Dir(path), "secrets.enc.yaml"), []byte("{}"), 0o600),
	)
	require.NoError(
		t,
		os.WriteFile(
			path,
			[]byte(
				`{"image":"alpine:latest","customizations":{"devsy":{
"secretSources":[{"name":"project","type":"sops","path":"secrets.enc.yaml","format":"yaml"}],
"secrets":["sops:project/API_TOKEN"]}}}`,
			),
			0o600,
		),
	)
	cmd := &UpCmd{CLIOptions: provider.CLIOptions{DevContainerSource: path}}
	cfg, err := cmd.discoverProjectSecrets(
		t.Context(),
		&provider.WorkspaceSource{GitRepository: "ssh://unreachable.invalid/repository.git"},
	)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, []string{"sops:project/API_TOKEN"}, cfg.attachedSecrets())
}

func TestExternalGitExplicitAddressesSkipHostProbe(t *testing.T) {
	cmd := &UpCmd{
		CLIOptions: provider.CLIOptions{
			DevContainerSource: filepath.Join(t.TempDir(), "external.json"),
		},
	}
	for _, url := range []string{
		"git@unreachable.invalid:team/project.git@v1",
		"https://unreachable.invalid/team/project.git@main",
		"github.com/team/project@main",
	} {
		source := cmd.externalGitSource([]string{url}, nil)
		require.NotNil(t, source)
		require.NotEmpty(t, source.GitRepository)
	}
	require.Nil(t, cmd.externalGitSource([]string{"existing-workspace"}, nil))
	cmd.DevContainerSource = probeNone
	require.Nil(t, cmd.externalGitSource([]string{"github.com/team/project"}, nil))
}

func TestContextDevContainerUsesWorkspaceSelectorParser(t *testing.T) {
	for _, selector := range []string{
		".devcontainer/remote.json", "image:alpine:3.20", "id:ansible", probeNone, "/tmp/remote.json", "~/remote.json", "  ",
	} {
		t.Run(selector, func(t *testing.T) {
			cfg, _ := syncPreferenceTestConfig(t, false)
			cfg.Current().Options[config.ContextOptionDevContainer] = config.OptionValue{
				Value: selector,
			}
			cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
			require.NoError(t, cmd.resolveContextDevContainer(cfg))
			expected := provider.CLIOptions{DevContainerSource: strings.TrimSpace(selector)}
			require.NoError(t, devcontainer.ResolveSourceSpec(&expected))
			params := cmd.resolveParams(nil, nil, cfg)
			require.Equal(t, expected.DevContainerSource, params.DefaultDevContainerSource)
			require.Equal(t, expected.DevContainerPath, params.DefaultDevContainerPath)
			require.Equal(t, expected.DevContainerID, params.DefaultDevContainerID)
			require.Equal(
				t,
				filepath.IsAbs(expected.DevContainerSource),
				cmd.externalGitSource(
					[]string{"git@unreachable.invalid:team/project.git"},
					nil,
				) != nil,
			)
		})
	}
}

func TestContextDevContainerRejectsMalformedSelectorsAndAllowsOverride(t *testing.T) {
	for _, selector := range []string{"image:", "id:"} {
		cfg, _ := syncPreferenceTestConfig(t, false)
		cfg.Current().Options[config.ContextOptionDevContainer] = config.OptionValue{
			Value: selector,
		}
		cmd := &UpCmd{GlobalFlags: &flags.GlobalFlags{}}
		require.ErrorContains(
			t,
			cmd.resolveContextDevContainer(cfg),
			config.ContextOptionDevContainer,
		)
		cmd.DevContainerPath = ".devcontainer/explicit.json"
		require.NoError(t, cmd.resolveContextDevContainer(cfg))
		require.Empty(t, cmd.contextDevContainerSource)
		require.Empty(t, cmd.contextDevContainerPath)
		require.Empty(t, cmd.contextDevContainerID)
	}
}
