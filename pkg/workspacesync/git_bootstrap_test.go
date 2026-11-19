package workspacesync

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func bootstrapTestGit(t *testing.T, root string, args ...string) {
	t.Helper()
	// #nosec G204 -- Test-owned Git fixture and separate arguments.
	command := exec.Command("git", append([]string{"-C", root}, args...)...)
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
}

func TestDiscoverGitBootstrapUsesBranchRemoteAndExactCommit(t *testing.T) {
	root := t.TempDir()
	bootstrapTestGit(t, root, "init", "-b", "work")
	bootstrapTestGit(
		t,
		root,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"commit",
		"--allow-empty",
		"-m",
		"seed",
	)
	bootstrapTestGit(t, root, "remote", "add", "origin", "https://example.invalid/origin.git")
	bootstrapTestGit(t, root, "remote", "add", "work-remote", "git@example.invalid:work.git")
	bootstrapTestGit(t, root, "config", "branch.work.remote", "work-remote")
	plan, err := DiscoverGitBootstrap(context.Background(), root, "")
	require.NoError(t, err)
	require.Equal(t, "work", plan.Branch)
	require.Equal(t, "git@example.invalid:work.git", plan.Repository)
	require.Len(t, plan.Commit, 40)
	override, err := DiscoverGitBootstrap(
		context.Background(),
		root,
		"https://example.invalid/override.git",
	)
	require.NoError(t, err)
	require.Equal(t, plan.Commit, override.Commit)
	require.Equal(t, "https://example.invalid/override.git", override.Repository)
	bootstrapTestGit(t, root, "checkout", "--detach", plan.Commit)
	detached, err := DiscoverGitBootstrap(context.Background(), root, "")
	require.NoError(t, err)
	require.Empty(t, detached.Branch)
	require.Equal(t, plan.Commit, detached.Commit)
}

func TestDiscoverGitBootstrapFallbackCases(t *testing.T) {
	root := t.TempDir()
	_, err := DiscoverGitBootstrap(context.Background(), root, "")
	require.Error(t, err)
	bootstrapTestGit(t, root, "init")
	_, err = DiscoverGitBootstrap(context.Background(), root, "")
	require.Error(t, err)
	bootstrapTestGit(
		t,
		root,
		"-c",
		"user.name=Fixture",
		"-c",
		"user.email=fixture@example.invalid",
		"commit",
		"--allow-empty",
		"-m",
		"seed",
	)
	_, err = DiscoverGitBootstrap(context.Background(), root, "")
	require.ErrorContains(t, err, "remote")
	bootstrapTestGit(t, root, "remote", "add", "single", "ssh://git@example.invalid/repo")
	plan, err := DiscoverGitBootstrap(context.Background(), root, "")
	require.NoError(t, err)
	require.Equal(t, "ssh://git@example.invalid/repo", plan.Repository)
	bootstrapTestGit(t, root, "remote", "add", "another", "https://example.invalid/repo")
	_, err = DiscoverGitBootstrap(context.Background(), root, "")
	require.ErrorContains(t, err, "unambiguous")
	sub := filepath.Join(root, "sub")
	require.NoError(t, os.Mkdir(sub, 0o700))
	_, err = DiscoverGitBootstrap(context.Background(), sub, "https://example.invalid/repo")
	require.ErrorContains(t, err, "root")
}

func (s *SyncSuite) TestBootstrapMirrorDeletesRemoteOnlyAndDoesNotPull() {
	s.put(s.left, "same", "unchanged")
	s.put(s.right, "same", "unchanged")
	s.put(s.left, "edit", "local version")
	s.put(s.right, "edit", "remote version")
	s.put(s.left, "new", "untracked local content")
	s.put(s.right, "deleted", "remote only")
	before, err := s.left.Scan()
	s.Require().NoError(err)
	s.r.InitialMirror, s.r.Delete = true, true
	s.Empty(s.pass())
	after, err := s.left.Scan()
	s.Require().NoError(err)
	s.Equal(before, after, "bootstrap never modifies the local tree")
	remote, err := s.right.Scan()
	s.Require().NoError(err)
	s.Equal(before, remote)
	for _, change := range s.r.Changes {
		s.NotEqual("same", change.Path)
		s.Equal("push", change.Direction)
	}
}
