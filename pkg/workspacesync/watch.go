package workspacesync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fsnotify/fsnotify"
)

type treeWatcher struct {
	tree     *Tree
	watcher  *fsnotify.Watcher
	changed  chan struct{}
	failures chan error
}

// Watch uses inotify on Linux. The buffered channel coalesces editor save bursts.
func (t *Tree) Watch(ctx context.Context) (<-chan struct{}, <-chan error, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, err
	}
	tw := &treeWatcher{
		tree:     t,
		watcher:  w,
		changed:  make(chan struct{}, 1),
		failures: make(chan error, 1),
	}
	if err := tw.addDirectories(); err != nil {
		_ = w.Close()
		return nil, nil, err
	}
	go tw.run(ctx)
	return tw.changed, tw.failures, nil
}

func (w *treeWatcher) addDirectories() error {
	return fs.WalkDir(w.tree.root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if internalPath(name) {
			return fs.SkipDir
		}
		return w.watcher.Add(LocalPath(w.tree.RootPath(), name))
	})
}

func (w *treeWatcher) run(ctx context.Context) {
	defer func() { _ = w.watcher.Close(); close(w.changed); close(w.failures) }()
	for {
		select {
		case <-ctx.Done():
			return
		case err, ok := <-w.watcher.Errors:
			if ok {
				w.failures <- fmt.Errorf("file watcher: %w", err)
			}
			return
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			if err := w.event(event); err != nil {
				w.failures <- err
				return
			}
		}
	}
}

func (w *treeWatcher) event(event fsnotify.Event) error {
	if event.Op&fsnotify.Create != 0 {
		if err := w.created(event.Name); err != nil {
			return err
		}
	}
	name, err := filepath.Rel(w.tree.RootPath(), event.Name)
	if err != nil {
		return nil
	}
	ignored, err := w.tree.ignored(filepath.ToSlash(name))
	if err != nil {
		return err
	}
	if !ignored {
		select {
		case w.changed <- struct{}{}:
		default:
		}
	}
	return nil
}

func (w *treeWatcher) created(name string) error {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	// Linux watch registrations are not recursive. A directory may disappear
	// while traversing an atomic save; reconciliation still checks the tree.
	if err := w.addDirectories(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("watch new directories: %w", err)
	}
	return nil
}
