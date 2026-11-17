// Package workspacesync synchronizes workspace source files over an authenticated stream.
package workspacesync

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/moby/patternmatcher"
)

const (
	DefaultMaxFileSize int64 = 0
	fileKind                 = "file"
	linkKind                 = "symlink"
	internalDir              = ".devsy-internal"
	temporaryPrefix          = ".devsy-sync-"
	InitialLocal             = "local"
	InitialRemote            = "remote"
)

var ErrChanged = errors.New("file changed during synchronization")

// Entry is content identity, independent of timestamps and ownership.
// A zero Entry represents an absent file.
type Entry struct {
	Kind string `json:"kind,omitempty"`
	Hash string `json:"hash,omitempty"`
	Mode uint32 `json:"mode,omitempty"`
}

type Snapshot map[string]Entry

type File struct {
	Entry  Entry         `json:"entry"`
	Data   []byte        `json:"data,omitempty"`
	Reader io.ReadCloser `json:"-"`
}

type Endpoint interface {
	Scan() (Snapshot, error)
	Read(string, Entry) (File, error)
	Apply(string, Entry, File) error
}

type Tree struct {
	root      *os.Root
	info      os.FileInfo
	matcher   *patternmatcher.PatternMatcher
	matcherMu sync.Mutex
	max       int64
}

func OpenTree(dir string, excludes []string, maxSize int64) (*Tree, error) {
	if maxSize < 0 {
		return nil, fmt.Errorf("max file size must be nonnegative (0 means unlimited)")
	}
	matcher, err := patternmatcher.New(excludes)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	info, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &Tree{root: root, info: info, matcher: matcher, max: maxSize}, nil
}

func (t *Tree) Close() error     { return t.root.Close() }
func (t *Tree) RootPath() string { return t.root.Name() }

func (t *Tree) Scan() (Snapshot, error) {
	if err := t.checkRoot(); err != nil {
		return nil, err
	}
	result := Snapshot{}
	err := fs.WalkDir(t.root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return t.scanEntry(name, d, result)
	})
	return result, err
}

func (t *Tree) Read(name string, expected Entry) (File, error) {
	if err := t.validate(name); err != nil {
		return File{}, err
	}
	info, err := t.root.Lstat(name)
	if err == nil && info.Mode().IsRegular() {
		return t.openSource(name, expected, info)
	}
	entry, data, err := t.read(name)
	if err != nil {
		return File{}, err
	}
	if entry != expected {
		return File{}, ErrChanged
	}
	return File{Entry: entry, Data: data}, nil
}

func (t *Tree) Apply(name string, expected Entry, file File) error {
	if err := t.validate(name); err != nil {
		return err
	}
	if file.Entry.Kind == "" {
		return t.remove(name, expected)
	}
	if err := t.validateFile(file); err != nil {
		return err
	}
	if err := t.root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(name), fmt.Sprintf("%s%x", temporaryPrefix, randomBytes()))
	defer func() { _ = t.root.Remove(tmp) }()
	if err := t.stage(tmp, file); err != nil {
		return err
	}
	if err := t.checkCurrent(name, expected); err != nil {
		return err
	}
	return t.root.Rename(tmp, name)
}

func (t *Tree) checkRoot() error {
	current, err := os.Stat(t.root.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(t.info, current) {
		return fmt.Errorf("sync root was replaced")
	}
	return nil
}

func (t *Tree) scanEntry(name string, d fs.DirEntry, result Snapshot) error {
	if name == "." {
		return nil
	}
	ignored, err := t.ignored(name)
	if err != nil {
		return err
	}
	if ignored {
		return skipInternalDirectory(name, d)
	}
	if d.IsDir() {
		return nil
	}
	entry, _, err := t.read(name)
	if err != nil {
		return fmt.Errorf("scan %q: %w", name, err)
	}
	if entry.Kind != "" {
		result[name] = entry
	}
	return nil
}

func skipInternalDirectory(name string, d fs.DirEntry) error {
	// User exclusions are not pruned: later !patterns may reinclude children.
	if d.IsDir() && internalPath(name) {
		return fs.SkipDir
	}
	return nil
}

func internalPath(name string) bool {
	for component := range strings.SplitSeq(name, "/") {
		if component == ".git" || component == internalDir ||
			strings.HasPrefix(component, temporaryPrefix) {
			return true
		}
	}
	return false
}

func (t *Tree) ignored(name string) (bool, error) {
	if internalPath(name) {
		return true, nil
	}
	// PatternMatcher lazily compiles patterns; scans and watcher events overlap.
	t.matcherMu.Lock()
	defer t.matcherMu.Unlock()
	return t.matcher.MatchesOrParentMatches(name)
}

func (t *Tree) validate(name string) error {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") {
		return fmt.Errorf("invalid sync path %q", name)
	}
	ignored, err := t.ignored(name)
	if err != nil {
		return err
	}
	if ignored {
		return fmt.Errorf("excluded sync path %q", name)
	}
	return t.validateAncestors(name)
}

func (t *Tree) validateAncestors(name string) error {
	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		info, err := t.root.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("sync ancestor %q is not a directory", dir)
		}
	}
	return nil
}

func (t *Tree) read(name string) (Entry, []byte, error) {
	if err := t.validate(name); err != nil {
		return Entry{}, nil, err
	}
	info, err := t.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, nil, nil
	}
	if err != nil {
		return Entry{}, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := t.root.Readlink(name)
		return identity(linkKind, []byte(link), 0), []byte(link), err
	}
	if err := t.validateRegular(info); err != nil {
		return Entry{}, nil, err
	}
	return t.readRegular(name, info)
}

func (t *Tree) validateRegular(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported file type: %s", info.Mode().Type())
	}
	if t.max > 0 && info.Size() > t.max {
		return fmt.Errorf(
			"file exceeds %d byte limit; exclude it or increase --max-file-size",
			t.max,
		)
	}
	return nil
}

func (t *Tree) readRegular(name string, info os.FileInfo) (Entry, []byte, error) {
	f, err := t.root.Open(name)
	if err != nil {
		return Entry{}, nil, err
	}
	defer func() { _ = f.Close() }()
	before, err := f.Stat()
	if err != nil {
		return Entry{}, nil, err
	}
	if !before.Mode().IsRegular() || !os.SameFile(info, before) {
		return Entry{}, nil, ErrChanged
	}
	entry, err := t.hashFile(f, before)
	if err != nil {
		return Entry{}, nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return Entry{}, nil, err
	}
	if changedDuringRead(before, after) {
		return Entry{}, nil, ErrChanged
	}
	return entry, nil, nil
}

func changedDuringRead(before, after os.FileInfo) bool {
	return before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) ||
		before.Mode() != after.Mode()
}

func (t *Tree) hashFile(f *os.File, info os.FileInfo) (Entry, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, t.limited(f))
	if err != nil {
		return Entry{}, err
	}
	if t.max > 0 && size > t.max {
		return Entry{}, ErrChanged
	}
	return Entry{
		Kind: fileKind,
		Hash: fmt.Sprintf("%x", hash.Sum(nil)),
		Mode: uint32(info.Mode().Perm()),
	}, nil
}

func identity(kind string, data []byte, mode uint32) Entry {
	hash := sha256.Sum256(data)
	return Entry{Kind: kind, Hash: fmt.Sprintf("%x", hash), Mode: mode}
}

func (t *Tree) validateFile(file File) error {
	if t.max > 0 && int64(len(file.Data)) > t.max {
		return fmt.Errorf("incoming file exceeds size limit")
	}
	if file.Entry.Kind != fileKind && file.Entry.Kind != linkKind {
		return fmt.Errorf("unsupported incoming file type")
	}
	if file.Entry.Mode & ^uint32(0o777) != 0 ||
		(file.Reader == nil && identity(file.Entry.Kind, file.Data, file.Entry.Mode) != file.Entry) ||
		(file.Entry.Kind == linkKind && file.Reader != nil) {
		return fmt.Errorf("invalid incoming file identity")
	}
	return nil
}

func (t *Tree) checkCurrent(name string, expected Entry) error {
	current, _, err := t.read(name)
	if err != nil {
		return err
	}
	if current != expected {
		return ErrChanged
	}
	return nil
}

func (t *Tree) remove(name string, expected Entry) error {
	if expected.Kind == "" {
		return nil
	}
	if err := t.checkCurrent(name, expected); err != nil {
		return err
	}
	return t.root.Remove(name)
}

func (t *Tree) stage(name string, file File) error {
	if file.Entry.Kind == linkKind {
		return t.root.Symlink(string(file.Data), name)
	}
	f, err := t.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = t.writeStagedFile(f, file)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (t *Tree) writeStagedFile(f *os.File, file File) error {
	source := io.Reader(bytes.NewReader(file.Data))
	if file.Reader != nil {
		source = file.Reader
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(f, hash), t.limited(source))
	if err != nil {
		return err
	}
	if t.max > 0 && size > t.max {
		return fmt.Errorf("incoming file exceeds %d byte limit", t.max)
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != file.Entry.Hash {
		return fmt.Errorf("invalid incoming file identity: %w", ErrChanged)
	}
	if err := f.Chmod(fs.FileMode(file.Entry.Mode)); err != nil {
		return err
	}
	return f.Sync()
}

func randomBytes() []byte { b := make([]byte, 16); _, _ = rand.Read(b); return b }

// LocalPath converts a protocol path only after validation by os.Root.
func LocalPath(root, name string) string { return filepath.Join(root, filepath.FromSlash(name)) }
