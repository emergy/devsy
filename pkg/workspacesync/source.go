package workspacesync

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"io"
	"math"
	"os"
)

// A zero limit leaves file size unrestricted without changing the copy buffer.
func (t *Tree) limited(reader io.Reader) io.Reader {
	if t.max > 0 && t.max < math.MaxInt64 {
		return io.LimitReader(reader, t.max+1)
	}
	return reader
}

type sourceReader struct {
	file     *os.File
	before   os.FileInfo
	expected Entry
	hash     hash.Hash
	size     int64
	max      int64
	finished bool
}

func (t *Tree) openSource(name string, expected Entry, info os.FileInfo) (File, error) {
	f, err := t.root.Open(name)
	if err != nil {
		return File{}, err
	}
	before, err := f.Stat()
	if err == nil {
		err = t.validateRegular(before)
	}
	if err == nil &&
		(!os.SameFile(info, before) || expected.Kind != fileKind || uint32(before.Mode().Perm()) != expected.Mode) {
		err = ErrChanged
	}
	if err != nil {
		_ = f.Close()
		return File{}, err
	}
	return File{
		Entry: expected,
		Reader: &sourceReader{
			file:     f,
			before:   before,
			expected: expected,
			hash:     sha256.New(),
			max:      t.max,
		},
	}, nil
}

func (r *sourceReader) Read(p []byte) (int, error) {
	if r.finished {
		return 0, io.EOF
	}
	n, err := r.file.Read(p)
	r.size += int64(n)
	_, _ = r.hash.Write(p[:n])
	if r.max > 0 && r.size > r.max {
		return n, ErrChanged
	}
	if err != io.EOF {
		return n, err
	}
	return n, r.finish()
}

func (r *sourceReader) Close() error { return r.file.Close() }

func (r *sourceReader) finish() error {
	r.finished = true
	after, err := r.file.Stat()
	if err != nil {
		return err
	}
	if changedDuringRead(r.before, after) || r.size != r.before.Size() ||
		fmt.Sprintf("%x", r.hash.Sum(nil)) != r.expected.Hash {
		return ErrChanged
	}
	return io.EOF
}
