package extract

import (
	"archive/tar"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Share the reserved sync prefix so an active watcher ignores staging entries.
func temporaryEntryName(name string) string {
	return filepath.Join(filepath.Dir(name), ".devsy-sync-extract-"+rand.Text())
}

func extractSymlink(header *tar.Header, target entryTarget) error {
	if existing, err := target.root.Readlink(
		target.name,
	); err == nil &&
		existing == header.Linkname {
		return nil
	}
	tempName := temporaryEntryName(target.name)
	defer func() { _ = target.root.Remove(tempName) }()
	if err := target.root.Symlink(header.Linkname, tempName); err != nil {
		return err
	}
	return replaceEntry(target.root, tempName, target.name)
}

func extractHardLink(header *tar.Header, target entryTarget, options *Options) error {
	from, err := filepath.Rel(target.destFolder, resolveLinkTarget(header, target, options))
	if err != nil {
		return err
	}
	if sameHardLink(target.root, from, target.name) {
		return nil
	}
	tempName := temporaryEntryName(target.name)
	defer func() { _ = target.root.Remove(tempName) }()
	if err := target.root.Link(from, tempName); err != nil {
		return err
	}
	return replaceEntry(target.root, tempName, target.name)
}

func sameHardLink(root *os.Root, from, to string) bool {
	source, err := root.Lstat(from)
	if err != nil || source.IsDir() {
		return false
	}
	destination, err := root.Lstat(to)
	return err == nil && os.SameFile(source, destination)
}

// Rename replaces a final file or symlink without following its old target.
// Never recursively remove a directory that may contain workspace-only files.
func replaceEntry(root *os.Root, staged, destination string) error {
	info, err := root.Lstat(destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && info.IsDir() {
		return fmt.Errorf("cannot replace directory %q with an archive file or link", destination)
	}
	return root.Rename(staged, destination)
}
