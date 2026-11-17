//nolint:gosec // Temporary test trees intentionally exercise source permissions and path handling.
package workspacesync

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type SyncSuite struct {
	suite.Suite
	left, right *Tree
	r           *Reconciler
}

func TestSyncSuite(t *testing.T) { suite.Run(t, new(SyncSuite)) }

func (s *SyncSuite) SetupTest() {
	var err error
	s.left, err = OpenTree(s.T().TempDir(), nil, DefaultMaxFileSize)
	s.Require().NoError(err)
	s.right, err = OpenTree(s.T().TempDir(), nil, DefaultMaxFileSize)
	s.Require().NoError(err)
	s.T().Cleanup(func() { _ = s.left.Close(); _ = s.right.Close() })
	s.r = &Reconciler{
		Base: &Baseline{
			Version: 1,
			Local:   s.left.RootPath(),
			Remote:  s.right.RootPath(),
			Entries: Snapshot{},
		},
		Initial: "conflict",
	}
}

func (s *SyncSuite) TestBidirectionalAndAtomicSave() {
	s.put(s.left, "local.txt", "local")
	s.put(s.right, "remote.txt", "remote")
	s.Empty(s.pass())
	s.Equal("local", s.get(s.right, "local.txt"))
	s.Equal("remote", s.get(s.left, "remote.txt"))
	s.put(s.right, "remote.txt", "remote edited")
	s.put(s.left, "temporary", "atomic")
	s.Require().
		NoError(os.Rename(LocalPath(s.left.RootPath(), "temporary"), LocalPath(s.left.RootPath(), "local.txt")))
	s.Empty(s.pass())
	s.Equal("atomic", s.get(s.right, "local.txt"))
	s.Equal("remote edited", s.get(s.left, "remote.txt"))
}

func (s *SyncSuite) TestConflictPreservesBothSides() {
	s.put(s.left, "a", "base")
	s.Empty(s.pass())
	s.put(s.left, "a", "local edit")
	s.put(s.right, "a", "remote edit")
	s.Equal([]string{"a"}, s.pass())
	s.Equal("local edit", s.get(s.left, "a"))
	s.Equal("remote edit", s.get(s.right, "a"))
	s.r.Initial = InitialLocal
	s.Equal([]string{"a"}, s.pass(), "initial preference cannot override established history")
	s.put(s.right, "a", "local edit")
	s.Empty(s.pass())
	s.put(s.right, "a", "next edit")
	s.Empty(s.pass())
	s.Equal("next edit", s.get(s.left, "a"))
}

func (s *SyncSuite) TestInitialPreferenceAndDeletionPolicy() {
	s.put(s.left, "a", "local")
	s.put(s.right, "a", "remote")
	s.Equal([]string{"a"}, s.pass())
	s.r.Initial = InitialLocal
	s.Empty(s.pass())
	s.Equal("local", s.get(s.right, "a"))
	s.Require().NoError(os.Remove(LocalPath(s.left.RootPath(), "a")))
	s.Equal([]string{"a"}, s.pass())
	s.Equal("local", s.get(s.right, "a"))
	s.r.Delete = true
	s.Empty(s.pass())
	_, err := os.Stat(LocalPath(s.right.RootPath(), "a"))
	s.True(os.IsNotExist(err))
	s.Empty(s.r.Base.Entries)
}

func (s *SyncSuite) TestDeleteVersusEditConflicts() {
	s.put(s.left, "a", "base")
	s.Empty(s.pass())
	s.r.Delete = true
	s.Require().NoError(os.Remove(LocalPath(s.left.RootPath(), "a")))
	s.put(s.right, "a", "new remote content")
	s.Equal([]string{"a"}, s.pass())
	s.Equal("new remote content", s.get(s.right, "a"))
}

func (s *SyncSuite) TestRestartKeepsConflictHistory() {
	s.put(s.left, "a", "base")
	s.Empty(s.pass())
	state := filepath.Join(s.T().TempDir(), "baseline.json")
	s.Require().NoError(SaveBaseline(state, s.r.Base))
	s.put(s.left, "a", "offline local")
	s.put(s.right, "a", "offline remote")
	base, err := LoadBaseline(state, s.left.RootPath(), s.right.RootPath())
	s.Require().NoError(err)
	s.r = &Reconciler{Base: base, Initial: "local"}
	s.Equal([]string{"a"}, s.pass())
	_, err = LoadBaseline(state, "another root", s.right.RootPath())
	s.Error(err)
}

func (s *SyncSuite) TestCompareBeforeApplyAndRead() {
	s.put(s.left, "a", "before")
	snapshot, err := s.left.Scan()
	s.Require().NoError(err)
	s.put(s.left, "a", "concurrent edit")
	file, err := s.left.Read("a", snapshot["a"])
	s.Require().NoError(err)
	_, err = io.Copy(io.Discard, file.Reader)
	s.Require().NoError(file.Reader.Close())
	s.ErrorIs(err, ErrChanged)
	data := []byte("would overwrite")
	err = s.left.Apply("a", snapshot["a"], File{Entry: identity("file", data, 0o644), Data: data})
	s.ErrorIs(err, ErrChanged)
	s.Equal("concurrent edit", s.get(s.left, "a"))
}

func (s *SyncSuite) TestSymlinkMetadataWithoutTraversal() {
	if runtime.GOOS == "windows" {
		s.T().Skip("symlink creation requires privileges")
	}
	outside := s.T().TempDir()
	s.Require().NoError(os.WriteFile(filepath.Join(outside, "secret"), []byte("untouched"), 0o600))
	s.Require().NoError(os.Symlink(outside, LocalPath(s.left.RootPath(), "link")))
	s.Empty(s.pass())
	link, err := os.Readlink(LocalPath(s.right.RootPath(), "link"))
	s.Require().NoError(err)
	s.Equal(outside, link)
	data := []byte("bad")
	err = s.right.Apply(
		"link/secret",
		Entry{},
		File{Entry: identity("file", data, 0o600), Data: data},
	)
	s.Error(err)
	content, err := os.ReadFile(filepath.Join(outside, "secret"))
	s.Require().NoError(err)
	s.Equal("untouched", string(content))
	for _, name := range []string{"../escape", "/escape", ".git/config", "a/../../escape", "a\\b"} {
		s.Error(
			s.right.Apply(name, Entry{}, File{Entry: identity("file", data, 0o600), Data: data}),
			name,
		)
	}
}

func (s *SyncSuite) TestExclusionsAndExecutableMode() {
	tree, err := OpenTree(
		s.left.RootPath(),
		[]string{"ignored/**", "!ignored/keep"},
		DefaultMaxFileSize,
	)
	s.Require().NoError(err)
	defer func() { _ = tree.Close() }()
	s.put(s.left, ".git/config", "private metadata")
	s.put(s.left, "ignored/drop", "skip")
	s.put(s.left, "ignored/keep", "keep")
	s.put(s.left, "run.sh", "#!/bin/sh")
	s.Require().NoError(os.Chmod(LocalPath(s.left.RootPath(), "run.sh"), 0o755))
	conflicts, err := s.r.Reconcile(tree, s.right)
	s.Require().NoError(err)
	s.Empty(conflicts)
	s.Equal("keep", s.get(s.right, "ignored/keep"))
	_, err = os.Stat(LocalPath(s.right.RootPath(), "ignored/drop"))
	s.True(os.IsNotExist(err))
	info, err := os.Stat(LocalPath(s.right.RootPath(), "run.sh"))
	s.Require().NoError(err)
	if runtime.GOOS != "windows" {
		s.Equal(os.FileMode(0o755), info.Mode().Perm())
	}
}

func (s *SyncSuite) TestFileSizeLimitAndMalformedFile() {
	tree, err := OpenTree(s.left.RootPath(), nil, 3)
	s.Require().NoError(err)
	defer func() { _ = tree.Close() }()
	s.put(s.left, "large", "larger")
	_, err = tree.Scan()
	s.ErrorContains(err, "exceeds")
	s.Error(
		s.right.Apply(
			"corrupt",
			Entry{},
			File{Entry: identity("file", []byte("expected"), 0o644), Data: []byte("different")},
		),
	)
}

func (s *SyncSuite) TestDryRunPreservesFilesAndBaseline() {
	s.put(s.left, "a", "local content")
	s.put(s.right, "a", "remote content")
	s.put(s.left, "new", "new file")
	s.r.Initial, s.r.DryRun = InitialLocal, true
	s.Empty(s.pass())
	s.Len(s.r.Changes, 2)
	s.False(s.r.Base.Initialized)
	s.Empty(s.r.Base.Entries)
	s.Equal("remote content", s.get(s.right, "a"))
	_, err := os.Stat(LocalPath(s.right.RootPath(), "new"))
	s.True(os.IsNotExist(err))
}

func (s *SyncSuite) TestRemoteLockRejectsSecondClient() {
	_, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	done := make(chan error, 1)
	go func() {
		defer func() { _ = server.Close() }()
		done <- Serve(context.Background(), server, server)
	}()
	_, err := Connect(client, client, func() { _ = client.Close() }, Hello{
		Version: ProtocolVersion, Root: s.right.RootPath(), MaxFileSize: DefaultMaxFileSize,
	})
	s.ErrorContains(err, "another sync client")
	s.ErrorContains(<-done, "another sync client")
}

func connectTestServer(t *testing.T, root string) (*Remote, func()) {
	t.Helper()
	client, server := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { defer func() { _ = server.Close() }(); done <- Serve(ctx, server, server) }()
	remote, err := Connect(
		client,
		client,
		func() { _ = client.Close() },
		Hello{Version: ProtocolVersion, Root: root, MaxFileSize: DefaultMaxFileSize},
	)
	require.NoError(t, err)
	return remote, func() {
		cancel()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("sync server leaked")
		}
	}
}

func (s *SyncSuite) TestRemoteWatchAndReconnect() {
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	s.put(s.left, "a", "initial")
	conflicts, err := s.r.Reconcile(s.left, remote)
	s.Require().NoError(err)
	s.Empty(conflicts)
	closeRemote()
	s.put(s.right, "a", "edited while disconnected")
	remote, closeRemote = connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	conflicts, err = s.r.Reconcile(s.left, remote)
	s.Require().NoError(err)
	s.Empty(conflicts)
	s.Equal("edited while disconnected", s.get(s.left, "a"))
	s.put(s.right, "new/deep/file", "new directory")
	s.Eventually(
		func() bool { changed, err := remote.Changed(); return err == nil && changed },
		5*time.Second,
		20*time.Millisecond,
	)
	// Allow the directory's creation to be processed before testing later writes.
	s.Eventually(func() bool {
		s.put(s.right, "new/deep/file", "later edit")
		changed, err := remote.Changed()
		return err == nil && changed
	}, 5*time.Second, 20*time.Millisecond)
}

func (s *SyncSuite) TestRunObservesBothSidesAndStops() {
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, RunOptions{
			Tree: s.left, Remote: remote, Reconciler: s.r,
			BaselinePath: filepath.Join(s.T().TempDir(), "baseline.json"), Report: func([]string) {},
		})
	}()
	s.put(s.left, "from-local", "first")
	s.Require().Eventually(func() bool {
		data, err := os.ReadFile(LocalPath(s.right.RootPath(), "from-local"))
		return err == nil && string(data) == "first"
	}, 5*time.Second, 20*time.Millisecond)
	s.put(s.right, "from-remote", "second")
	s.Require().Eventually(func() bool {
		data, err := os.ReadFile(LocalPath(s.left.RootPath(), "from-remote"))
		return err == nil && string(data) == "second"
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		s.ErrorIs(err, context.Canceled)
	case <-time.After(5 * time.Second):
		s.Fail("sync loop leaked")
	}
}

func TestSyncProtocolRejectsOversizedFrame(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	done := make(chan error, 1)
	go func() { defer func() { _ = server.Close() }(); done <- Serve(context.Background(), server, server) }()
	require.NoError(t, binary.Write(client, binary.BigEndian, uint32(maxFrameSize+1)))
	require.ErrorContains(t, <-done, "message size")
}

func TestSyncDaemonControlAndLock(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d, err := NewDaemon(dir, Status{State: "connecting"}, cancel)
	require.NoError(t, err)
	defer d.Close()
	_, err = NewDaemon(dir, Status{}, func() {})
	require.ErrorContains(t, err, "already running")
	d.Update("conflict", "resolve", []string{"a"})
	status, err := Control(ctx, dir, false)
	require.NoError(t, err)
	require.Equal(t, "conflict", status.State)
	require.Equal(t, []string{"a"}, status.Conflicts)
	_, err = Control(context.Background(), dir, true)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return ctx.Err() != nil }, time.Second, 10*time.Millisecond)
}

func (s *SyncSuite) put(tree *Tree, name, data string) {
	s.Require().NoError(os.MkdirAll(filepath.Dir(LocalPath(tree.RootPath(), name)), 0o755))
	s.Require().NoError(os.WriteFile(LocalPath(tree.RootPath(), name), []byte(data), 0o644))
}

func (s *SyncSuite) get(tree *Tree, name string) string {
	data, err := os.ReadFile(LocalPath(tree.RootPath(), name))
	s.Require().NoError(err)
	return string(data)
}

func (s *SyncSuite) pass() []string {
	conflicts, err := s.r.Reconcile(s.left, s.right)
	s.Require().NoError(err)
	return conflicts
}
