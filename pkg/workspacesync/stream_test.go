package workspacesync

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/suite"
)

type StreamSuite struct{ SyncSuite }

func TestStreamSuite(t *testing.T) { suite.Run(t, new(StreamSuite)) }

func (s *StreamSuite) TestLargeFilesBothDirectionsWithBoundedAllocations() {
	const size = 96<<20 + 37
	s.patternFile(s.left, "upload", size)
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	conflicts, err := s.r.Reconcile(s.left, remote)
	runtime.ReadMemStats(&after)
	s.Require().NoError(err)
	s.Empty(conflicts)
	s.Less(
		after.TotalAlloc-before.TotalAlloc,
		uint64(16<<20),
		"copying a 96 MiB file must not allocate its body",
	)
	s.equalFile(s.left, s.right, "upload", size)
	s.patternFile(s.right, "download", size+1)
	runtime.ReadMemStats(&before)
	conflicts, err = s.r.Reconcile(s.left, remote)
	runtime.ReadMemStats(&after)
	s.Require().NoError(err)
	s.Empty(conflicts)
	s.Less(after.TotalAlloc-before.TotalAlloc, uint64(16<<20))
	s.equalFile(s.left, s.right, "download", size+1)
}

func (s *StreamSuite) TestMissingCompletionNeverPublishesEvenWhenBodyHashMatches() {
	data := []byte("body matches expected hash but transport was cut")
	for _, terminal := range []bool{false, true} {
		s.put(s.right, "target", "previous")
		snapshot, err := s.right.Scan()
		s.Require().NoError(err)
		var wire bytes.Buffer
		// #nosec G115 -- data is a short fixed test payload.
		s.Require().NoError(binary.Write(&wire, binary.BigEndian, uint32(len(data))))
		_, err = wire.Write(data)
		s.Require().NoError(err)
		if terminal {
			s.Require().NoError(binary.Write(&wire, binary.BigEndian, uint32(0)))
		}
		reader := newChunkReader(&wire, nil)
		err = s.right.Apply(
			"target",
			snapshot["target"],
			File{Entry: identity(fileKind, data, 0o644), Reader: reader},
		)
		s.ErrorIs(err, io.ErrUnexpectedEOF)
		s.Equal("previous", s.get(s.right, "target"))
		s.noTemporaryFiles(s.right)
	}
}

func (s *StreamSuite) TestSourceFailurePreservesDestinationAndProtocolAlignment() {
	s.put(s.right, "target", "previous")
	snapshot, err := s.right.Scan()
	s.Require().NoError(err)
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	data := []byte("complete-looking body")
	file := File{
		Entry:  identity(fileKind, data, 0o644),
		Reader: io.NopCloser(io.MultiReader(bytes.NewReader(data), errorReader{})),
	}
	err = remote.Apply("target", snapshot["target"], file)
	s.ErrorContains(err, "source failed")
	s.Equal("previous", s.get(s.right, "target"))
	_, err = remote.Scan()
	s.NoError(err, "a failed source must leave the request stream aligned")
	s.noTemporaryFiles(s.right)
}

func (s *StreamSuite) TestChangedDownloadPreservesDestinationAndProtocolAlignment() {
	s.put(s.left, "target", "previous")
	s.put(s.right, "target", "scanned")
	source, err := s.right.Scan()
	s.Require().NoError(err)
	dest, err := s.left.Scan()
	s.Require().NoError(err)
	s.put(s.right, "target", "changed after scan")
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	file, err := remote.Read("target", source["target"])
	s.Require().NoError(err)
	err = s.left.Apply("target", dest["target"], file)
	s.ErrorIs(err, ErrChanged)
	s.Require().NoError(file.Reader.Close())
	s.Equal("previous", s.get(s.left, "target"))
	_, err = remote.Scan()
	s.NoError(err)
	s.noTemporaryFiles(s.left)
}

func (s *StreamSuite) TestExplicitLimitStillRejectsIncomingStream() {
	limited, err := OpenTree(s.right.RootPath(), nil, 3)
	s.Require().NoError(err)
	defer func() { _ = limited.Close() }()
	data := []byte("longer than allowed")
	err = limited.Apply(
		"target",
		Entry{},
		File{Entry: identity(fileKind, data, 0o644), Reader: io.NopCloser(bytes.NewReader(data))},
	)
	s.ErrorContains(err, "limit")
	s.NoFileExists(LocalPath(s.right.RootPath(), "target"))
	s.noTemporaryFiles(s.right)
	_, err = OpenTree(s.T().TempDir(), nil, -1)
	s.Error(err)
	largeLimit, err := OpenTree(s.T().TempDir(), nil, 256<<20)
	s.Require().NoError(err)
	s.NoError(largeLimit.Close())
}

func (s *StreamSuite) TestInvalidChunkSizeIsRejectedWithoutBodyAllocation() {
	var wire bytes.Buffer
	s.Require().NoError(binary.Write(&wire, binary.BigEndian, uint32(chunkSize+1)))
	_, err := newChunkReader(&wire, nil).Read(make([]byte, 16))
	s.ErrorContains(err, "chunk size")
}

func (s *StreamSuite) TestCorruptStreamNeverPublishesAndKeepsSessionUsable() {
	s.put(s.right, "target", "previous")
	snapshot, err := s.right.Scan()
	s.Require().NoError(err)
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	file := File{
		Entry:  identity(fileKind, []byte("expected"), 0o644),
		Reader: io.NopCloser(bytes.NewReader([]byte("corrupt"))),
	}
	s.ErrorIs(remote.Apply("target", snapshot["target"], file), ErrChanged)
	s.Equal("previous", s.get(s.right, "target"))
	_, err = remote.Scan()
	s.NoError(err)
	s.noTemporaryFiles(s.right)
}

func (s *StreamSuite) TestInPlaceSourceEditDuringReadPreservesDestination() {
	s.put(s.left, "target", "original source body")
	s.put(s.right, "target", "previous")
	source, err := s.left.Scan()
	s.Require().NoError(err)
	dest, err := s.right.Scan()
	s.Require().NoError(err)
	file, err := s.left.Read("target", source["target"])
	s.Require().NoError(err)
	defer func() { _ = file.Reader.Close() }()
	prefix := make([]byte, 4)
	_, err = io.ReadFull(file.Reader, prefix)
	s.Require().NoError(err)
	s.put(s.left, "target", "changed source body!")
	incoming := File{
		Entry:  file.Entry,
		Reader: io.NopCloser(io.MultiReader(bytes.NewReader(prefix), file.Reader)),
	}
	s.ErrorIs(s.right.Apply("target", dest["target"], incoming), ErrChanged)
	s.Equal("previous", s.get(s.right, "target"))
	s.noTemporaryFiles(s.right)
}

func (s *StreamSuite) TestClosingUnreadDownloadUnblocksServer() {
	s.patternFile(s.right, "download", 2*chunkSize)
	snapshot, err := s.right.Scan()
	s.Require().NoError(err)
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	defer closeRemote()
	file, err := remote.Read("download", snapshot["download"])
	s.Require().NoError(err)
	s.Require().NoError(file.Reader.Close())
	_, err = remote.Scan()
	s.Error(err, "an abandoned body must close the transport rather than desynchronize requests")
}

func (s *StreamSuite) patternFile(tree *Tree, name string, size int64) {
	s.T().Helper()
	f, err := tree.root.Create(name)
	s.Require().NoError(err)
	// Repeated nonzero data keeps setup and checksum verification independent of file size.
	_, err = io.CopyN(f, repeatingReader{}, size)
	s.Require().NoError(err)
	s.Require().NoError(f.Chmod(0o750))
	s.Require().NoError(f.Close())
}

func (s *StreamSuite) equalFile(left, right *Tree, name string, size int64) {
	a, _, err := left.read(name)
	s.Require().NoError(err)
	b, _, err := right.read(name)
	s.Require().NoError(err)
	s.Equal(a, b)
	info, err := right.root.Stat(name)
	s.Require().NoError(err)
	s.Equal(size, info.Size())
}

func (s *StreamSuite) noTemporaryFiles(tree *Tree) {
	names, err := filepath.Glob(filepath.Join(tree.RootPath(), temporaryPrefix+"*"))
	s.Require().NoError(err)
	s.Empty(names)
}

type repeatingReader struct{}

func (repeatingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(i%251 + 1)
	}
	return len(p), nil
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, errors.New("source failed") }
