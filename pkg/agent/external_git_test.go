package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/types"
	"github.com/stretchr/testify/require"
)

func externalGitFixture(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	externalGitRun(t, repo, "init", "--initial-branch=main")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "source.txt"), []byte("original"), 0o600))
	require.NoError(t, os.Symlink("source.txt", filepath.Join(repo, "link.txt")))
	externalGitRun(t, repo, "add", ".")
	externalGitRun(
		t,
		repo,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"-c",
		"commit.gpgsign=false",
		"commit",
		"-m",
		"fixture",
	)
	externalGitRun(t, repo, "tag", "v1.2.3")
	target := t.TempDir()
	profile := filepath.Join(target, ".devcontainer/devsy")
	require.NoError(t, os.MkdirAll(profile, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(profile, ".devsy-imported"), nil, 0o600))
	require.NoError(
		t,
		os.WriteFile(
			filepath.Join(profile, "devcontainer.json"),
			[]byte(`{"image":"alpine"}`),
			0o600,
		),
	)
	return repo, target
}

func externalGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	// #nosec G204 -- arguments are supplied by these local Git fixtures.
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	// A fixture must not inherit a real workspace's Git config or signing setup.
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
}

func externalGitParams(repo, target string) CloneWorkspaceParams {
	return CloneWorkspaceParams{
		Source:       &provider.WorkspaceSource{GitRepository: repo, GitBranch: "v1.2.3"},
		WorkspaceDir: target,
		AgentConfig:  &provider.ProviderAgentConfig{Local: types.StrBool("true")},
	}
}

func TestExternalGitCloneTagRecreateAndReset(t *testing.T) {
	repo, target := externalGitFixture(t)
	params := externalGitParams(repo, target)
	require.NoError(t, CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"))
	require.FileExists(t, filepath.Join(target, ".devcontainer/devsy/devcontainer.json"))
	link, err := os.Readlink(filepath.Join(target, "link.txt"))
	require.NoError(t, err)
	require.Equal(t, "source.txt", link)
	require.NoError(
		t,
		os.WriteFile(filepath.Join(target, "source.txt"), []byte("local edit"), 0o600),
	)
	params.Options.Recreate = true
	require.NoError(t, CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"))
	// #nosec G304 -- read the checkout produced in t.TempDir.
	data, err := os.ReadFile(filepath.Join(target, "source.txt"))
	require.NoError(t, err)
	require.Equal(t, "local edit", string(data))
	params.Options.Reset = true
	require.NoError(t, CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"))
	// #nosec G304 -- read the checkout produced in t.TempDir.
	data, err = os.ReadFile(filepath.Join(target, "source.txt"))
	require.NoError(t, err)
	require.Equal(t, "original", string(data))
}

func TestExternalGitFailedResetKeepsCheckout(t *testing.T) {
	repo, target := externalGitFixture(t)
	params := externalGitParams(repo, target)
	require.NoError(t, CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"))
	require.NoError(t, os.WriteFile(filepath.Join(target, "source.txt"), []byte("keep me"), 0o600))
	params.Options.Reset = true
	params.Source.GitRepository = filepath.Join(t.TempDir(), "missing.git")
	require.Error(t, CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"))
	// #nosec G304 -- read the checkout produced in t.TempDir.
	data, err := os.ReadFile(filepath.Join(target, "source.txt"))
	require.NoError(t, err)
	require.Equal(t, "keep me", string(data))
	require.DirExists(t, filepath.Join(target, ".git"))
}

func TestExternalGitCloneProtectsExistingFiles(t *testing.T) {
	repo, target := externalGitFixture(t)
	params := externalGitParams(repo, target)
	require.NoError(t, os.WriteFile(filepath.Join(target, "notes.txt"), []byte("keep"), 0o600))
	require.ErrorContains(
		t,
		CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"),
		"inspect it before using --reset",
	)
	require.FileExists(t, filepath.Join(target, "notes.txt"))
}

func TestExternalGitCloneRejectsRepositoryBootstrapSymlink(t *testing.T) {
	repo, target := externalGitFixture(t)
	outside := t.TempDir()
	require.NoError(t, os.Symlink(outside, filepath.Join(repo, ".devcontainer")))
	externalGitRun(t, repo, "add", "-f", ".devcontainer")
	externalGitRun(
		t,
		repo,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"-c",
		"commit.gpgsign=false",
		"commit",
		"-m",
		"symlink",
	)
	params := externalGitParams(repo, target)
	params.Source.GitBranch = "main"
	require.ErrorContains(
		t,
		CloneExternalGitWorkspace(t.Context(), params, ".devcontainer/devsy"),
		"real directory",
	)
	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	require.Empty(t, entries)
	require.FileExists(t, filepath.Join(target, ".devcontainer/devsy/devcontainer.json"))
}
