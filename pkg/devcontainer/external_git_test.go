package devcontainer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestExternalGitBootstrapWithoutHostRepository(t *testing.T) {
	root := t.TempDir()
	configPath := filepath.Join(root, "external.json")
	require.NoError(
		t,
		os.WriteFile(
			configPath,
			[]byte(
				`{"image":"alpine:latest","features":{"ghcr.io/devcontainers/features/common-utils:2":{}}}`,
			),
			0o600,
		),
	)
	ws := &provider.Workspace{
		Source: provider.WorkspaceSource{
			GitRepository: "ssh://unreachable.invalid/repository.git",
		},
		DevContainerSource: configPath,
	}
	opts := provider.CLIOptions{}
	inside, err := PrepareExternalGitClone(t.Context(), ws, &opts)
	require.NoError(t, err)
	require.True(t, inside)
	require.True(t, *opts.PullFromInsideContainerOverride)
	content := filepath.Join(root, "content")
	require.NoError(t, os.Mkdir(content, 0o750))
	r := &runner{
		localWorkspaceFolder: content,
		workspaceConfig:      &provider.AgentWorkspaceInfo{Workspace: ws},
	}
	conf, err := r.getRawConfigWithContext(t.Context(), opts)
	require.NoError(t, err)
	require.Equal(t, "alpine:latest", conf.Image)
	require.FileExists(t, filepath.Join(filepath.Dir(conf.Origin), ".devsy-imported"))
	require.NoDirExists(t, filepath.Join(content, ".git"))
	require.Equal(t, filepath.Dir(conf.Origin), r.externalGitConfigDir)
	result := r.buildResult(&setupContainerParams{rawConfig: conf})
	require.Equal(t, r.externalGitConfigDir, result.ExternalGitConfigDir)
}

func TestExternalGitConfigRejectsSourceDependencies(t *testing.T) {
	for _, body := range []string{
		`{"build":{"dockerfile":"Dockerfile"}}`,
		`{"image":"alpine","build":{"dockerfile":"Dockerfile"}}`,
		`{"image":"alpine","dockerComposeFile":["compose.yml"]}`,
		`{"image":"alpine","initializeCommand":"cat README.md"}`,
		`{"image":"alpine","workspaceMount":"type=bind,source=/tmp,target=/workspaces/x"}`,
		`{"image":"alpine","features":{"./feature":{}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "external.json")
			require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
			_, err := ReadExternalGitConfig(t.Context(), p)
			require.ErrorContains(t, err, "--pull-from-inside-container=false")
		})
	}
}

func TestExternalGitExplicitHostModeAndMissingConfig(t *testing.T) {
	ws := &provider.Workspace{
		Source:             provider.WorkspaceSource{GitRepository: "ssh://invalid/repo"},
		DevContainerSource: filepath.Join(t.TempDir(), "missing.json"),
	}
	opts := provider.CLIOptions{}
	_, err := PrepareExternalGitClone(t.Context(), ws, &opts)
	require.Error(t, err)
	opts.PullFromInsideContainerOverride = new(false)
	inside, err := PrepareExternalGitClone(t.Context(), ws, &opts)
	require.NoError(t, err)
	require.False(t, inside)
}

func TestExternalGitConfigFlattensLocalExtends(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent.json")
	child := filepath.Join(root, "child.json")
	require.NoError(t, os.WriteFile(parent, []byte(`{"image":"alpine:latest"}`), 0o600))
	require.NoError(
		t,
		os.WriteFile(child, []byte(`{"extends":"parent.json","remoteUser":"developer"}`), 0o600),
	)
	r := &runner{localWorkspaceFolder: t.TempDir()}
	conf, err := r.importExternalGitConfig(t.Context(), child)
	require.NoError(t, err)
	require.Empty(t, conf.Extends)
	require.Equal(t, "alpine:latest", conf.Image)
	require.Equal(t, "developer", conf.RemoteUser)
}

func TestExternalGitSourceExpandsQuotedHome(t *testing.T) {
	opts := provider.CLIOptions{DevContainerSource: "~/.devcontainers/remote.json"}
	require.NoError(t, ResolveSourceSpec(&opts))
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, ".devcontainers/remote.json"), opts.DevContainerSource)
	require.Empty(t, opts.DevContainerPath)
}
