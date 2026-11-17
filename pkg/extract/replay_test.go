package extract

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

const (
	replayEntry  = "entry"
	replayTarget = "target"
	replayFirst  = "first"
	replayEscape = "escape/entry"
)

type ReplaySuite struct {
	suite.Suite
	dest string
}

func TestReplaySuite(t *testing.T) { suite.Run(t, new(ReplaySuite)) }

func (s *ReplaySuite) SetupTest() { s.dest = s.T().TempDir() }

func (s *ReplaySuite) TestRepeatedCollectionSymlink() {
	s.symlinksAvailable()
	entries := []tarEntry{
		{name: "tests/utils/shippable/remote.sh", body: replayFirst},
		{name: "tests/utils/shippable/aix.sh", symlink: true, linkTarget: "remote.sh"},
	}
	s.unpack(entries)
	name := filepath.Join(s.dest, entries[1].name)
	before, err := os.Lstat(name)
	s.Require().NoError(err)
	entries[0].body = "updated"
	s.unpack(entries)
	after, err := os.Lstat(name)
	s.Require().NoError(err)
	s.True(os.SameFile(before, after), "an identical symlink should be preserved")
	s.Equal("remote.sh", s.link(entries[1].name))
	s.Equal("updated", s.content(entries[1].name))
}

func (s *ReplaySuite) TestDuplicateAndDanglingSymlinks() {
	s.symlinksAvailable()
	entry := tarEntry{name: "aix.sh", symlink: true, linkTarget: "not-present-yet.sh"}
	s.unpack([]tarEntry{entry, entry})
	s.unpack([]tarEntry{entry})
	s.Equal(entry.linkTarget, s.link(entry.name))
}

func (s *ReplaySuite) TestChangedSymlinkAndFileType() {
	s.symlinksAvailable()
	s.unpack([]tarEntry{{name: replayEntry, body: "old file"}})
	s.unpack([]tarEntry{{name: replayEntry, symlink: true, linkTarget: replayFirst}})
	s.Equal(replayFirst, s.link(replayEntry))
	s.unpack([]tarEntry{{name: replayEntry, symlink: true, linkTarget: "second"}})
	s.Equal("second", s.link(replayEntry))
	s.unpack([]tarEntry{{name: replayEntry, body: "new file"}})
	s.Equal("new file", s.content(replayEntry))
}

func (s *ReplaySuite) TestHardLinksReplayAndRejoinUpdatedTarget() {
	entries := []tarEntry{
		{name: replayTarget, body: replayFirst},
		{name: "alias", linkTarget: replayTarget},
	}
	s.unpack(entries)
	s.unpack([]tarEntry{entries[1], entries[1]})
	entries[0].body = "updated"
	s.unpack(entries)
	source, err := os.Stat(filepath.Join(s.dest, replayTarget))
	s.Require().NoError(err)
	alias, err := os.Stat(filepath.Join(s.dest, "alias"))
	s.Require().NoError(err)
	s.True(os.SameFile(source, alias))
	s.Equal("updated", s.content("alias"))
	s.unpack([]tarEntry{{name: "alias", body: "independent file"}})
	s.Equal(
		"updated",
		s.content(replayTarget),
		"replacing a hard link must not truncate its old target",
	)
}

func (s *ReplaySuite) TestDirectoryContentsArePreserved() {
	s.unpack(
		[]tarEntry{
			{name: "entry/keep", body: "workspace-only content"},
			{name: replayTarget, body: replayTarget},
		},
	)
	entries := []tarEntry{
		{name: replayEntry, body: "file"},
		{name: replayEntry, linkTarget: replayTarget},
	}
	if runtime.GOOS != windowsOS {
		entries = append(
			entries,
			tarEntry{name: replayEntry, symlink: true, linkTarget: replayTarget},
		)
	}
	for _, entry := range entries {
		s.ErrorContains(
			Extract(newTarGz(s.T(), []tarEntry{entry}), s.dest),
			"cannot replace directory",
		)
		s.Equal("workspace-only content", s.content("entry/keep"))
	}
	s.noStagedEntries()
}

func (s *ReplaySuite) TestFileReplacementDoesNotFollowOldSymlink() {
	s.symlinksAvailable()
	outside := filepath.Join(s.T().TempDir(), "sentinel")
	s.Require().NoError(os.WriteFile(outside, []byte("untouched"), 0o600))
	s.Require().NoError(os.Symlink(outside, filepath.Join(s.dest, replayEntry)))
	s.unpack([]tarEntry{{name: replayEntry, body: "new file"}})
	s.Equal("new file", s.content(replayEntry))
	data, err := os.ReadFile(outside) //nolint:gosec // The sentinel is in a test-owned directory.
	s.Require().NoError(err)
	s.Equal("untouched", string(data))
}

func (s *ReplaySuite) TestExistingParentSymlinkCannotEscapeRoot() {
	s.symlinksAvailable()
	outside := s.T().TempDir()
	s.Require().NoError(os.Symlink(outside, filepath.Join(s.dest, "escape")))
	for _, entry := range []tarEntry{
		{name: replayEscape, body: "file"},
		{name: replayEscape, symlink: true, linkTarget: replayTarget},
		{name: replayEscape, linkTarget: replayTarget},
	} {
		s.Error(Extract(newTarGz(s.T(), []tarEntry{entry}), s.dest))
	}
	files, err := os.ReadDir(outside)
	s.Require().NoError(err)
	s.Empty(files)
}

func (s *ReplaySuite) TestTruncatedFileDoesNotDestroyExistingCopy() {
	s.unpack([]tarEntry{{name: replayEntry, body: "original contents"}})
	var truncated bytes.Buffer
	writer := tar.NewWriter(&truncated)
	s.Require().NoError(writer.WriteHeader(&tar.Header{Name: replayEntry, Mode: 0o644, Size: 100}))
	_, err := writer.Write([]byte("partial"))
	s.Require().NoError(err)
	s.Error(Extract(&truncated, s.dest))
	s.Equal("original contents", s.content(replayEntry))
	s.noStagedEntries()
}

func (s *ReplaySuite) TestRepeatedExtractionWithStripLevels() {
	s.symlinksAvailable()
	entries := []tarEntry{
		{name: "bundle/target", body: "payload"},
		{name: "bundle/link", symlink: true, linkTarget: replayTarget},
		{name: "bundle/hard-link", linkTarget: "bundle/target"},
	}
	for range 2 {
		s.Require().NoError(Extract(newTarGz(s.T(), entries), s.dest, StripLevels(1)))
	}
	s.Equal("payload", s.content("link"))
	s.Equal("payload", s.content("hard-link"))
}

func (s *ReplaySuite) TestRegularFilePreservesExecutableModeAndTimestamp() {
	if runtime.GOOS == windowsOS {
		s.T().Skip("Unix executable permissions")
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	modified := time.Unix(1700000000, 0)
	data := []byte("#!/bin/sh\nexit 0\n")
	s.Require().NoError(writer.WriteHeader(&tar.Header{
		Name: replayEntry, Mode: 0o755, Size: int64(len(data)), ModTime: modified,
	}))
	_, err := writer.Write(data)
	s.Require().NoError(err)
	s.Require().NoError(writer.Close())
	s.Require().NoError(Extract(&archive, s.dest))
	info, err := os.Stat(filepath.Join(s.dest, replayEntry))
	s.Require().NoError(err)
	s.Equal(os.FileMode(0o755), info.Mode().Perm())
	s.Equal(modified.Unix(), info.ModTime().Unix())
}

func (s *ReplaySuite) unpack(entries []tarEntry) {
	s.T().Helper()
	s.Require().NoError(Extract(newTarGz(s.T(), entries), s.dest))
	s.noStagedEntries()
}

func (s *ReplaySuite) content(name string) string {
	s.T().Helper()
	// #nosec G304 -- name selects a file in the test-owned extraction tree.
	data, err := os.ReadFile(
		filepath.Join(s.dest, name),
	)
	s.Require().NoError(err)
	return string(data)
}

func (s *ReplaySuite) link(name string) string {
	s.T().Helper()
	value, err := os.Readlink(filepath.Join(s.dest, name))
	s.Require().NoError(err)
	return value
}

func (s *ReplaySuite) noStagedEntries() {
	s.T().Helper()
	err := filepath.WalkDir(s.dest, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		matches, err := filepath.Match(".devsy-sync-extract-*", filepath.Base(path))
		s.False(matches, "temporary archive entry was left behind: %s", path)
		return err
	})
	s.Require().NoError(err)
}

func (s *ReplaySuite) symlinksAvailable() {
	if runtime.GOOS == windowsOS {
		s.T().Skip("creating symlinks requires additional privileges")
	}
}
