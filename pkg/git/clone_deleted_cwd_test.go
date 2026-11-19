//go:build !windows

package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCloneFromDeletedWorkingDirectory(t *testing.T) {
	const childEnv = "DEVSY_TEST_CLONE_DELETED_CWD"
	if os.Getenv(childEnv) != "1" {
		binary, err := os.Executable()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		// #nosec G204 -- re-executes this test binary in an isolated process.
		child := exec.CommandContext(
			ctx,
			binary,
			"-test.run=^TestCloneFromDeletedWorkingDirectory$",
		)
		child.Env = append(os.Environ(), childEnv+"=1")
		output, err := child.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	root := t.TempDir()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	source := filepath.Join(root, "source")
	cloneFixtureGit(t, "init", source)
	require.NoError(
		t,
		os.WriteFile(filepath.Join(source, "hello.txt"), []byte("cloned content"), 0o600),
	)
	cloneFixtureGit(t, "-C", source, "add", "hello.txt")
	cloneFixtureGit(
		t,
		"-C",
		source,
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
	deleted := filepath.Join(root, "deleted-cwd")
	require.NoError(t, os.Mkdir(deleted, 0o700))
	require.NoError(t, os.Chdir(deleted))
	t.Cleanup(func() { require.NoError(t, os.Chdir("/")) })
	require.NoError(t, os.Remove(deleted))
	_, err := os.Getwd()
	require.Error(t, err)
	workspace := filepath.Join(root, "configured-workspace")
	require.NoError(t, os.Mkdir(workspace, 0o700))
	destination := filepath.Join(workspace, ".devsy-git-stage-checkout")
	recorder := &fakeRunner{}
	require.NoError(t, At(destination, WithRunner(recorder)).Clone(t.Context(), "file://"+source))
	require.Equal(t, workspace, recorder.calls[0].Dir)
	// file:// forces fetch-pack/index-pack rather than the local hardlink shortcut.
	require.NoError(t, At(destination).Clone(t.Context(), "file://"+source, WithLFSMode(LFSSkip)))
	// #nosec G304 -- read the test-owned checkout fixture.
	contents, err := os.ReadFile(filepath.Join(destination, "hello.txt"))
	require.NoError(t, err)
	require.Equal(t, "cloned content", string(contents))
}

func cloneFixtureGit(t *testing.T, args ...string) {
	t.Helper()
	// #nosec G204 -- arguments are fixed Git fixture setup commands.
	cmd := exec.CommandContext(t.Context(), "git", args...)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
}
