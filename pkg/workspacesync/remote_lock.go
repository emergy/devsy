package workspacesync

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gofrs/flock"
)

// A remote root has one active writer, even when clients use different hosts or
// local workspace names. The stable lock file lives outside synchronized data.
func lockRemoteRoot(tree *Tree) (*flock.Flock, error) {
	root, err := filepath.EvalSymlinks(tree.RootPath())
	if err != nil {
		return nil, err
	}
	identity := sha256.Sum256([]byte(root))
	name := fmt.Sprintf("devsy-sync-%d-%x.lock", os.Getuid(), identity)
	lock := flock.New(filepath.Join(os.TempDir(), name))
	locked, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !locked {
		_ = lock.Close()
		return nil, fmt.Errorf("another sync client is already using remote root %q", root)
	}
	return lock, nil
}
