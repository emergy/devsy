package agent

import (
	"os"
	"path/filepath"
)

// Kaniko replaces the root filesystem during a dockerless build. Keep the live
// forwarding socket and its directory lock available to Git and lifecycle hooks.
func dockerlessSSHAgentIgnorePaths(socket string) []string {
	if !filepath.IsAbs(socket) {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(socket)
	if err != nil {
		return nil
	}
	// #nosec G703 -- inspect only the local SSH_AUTH_SOCK type; no file content is read.
	info, err := os.Stat(resolved)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil
	}
	paths := []string{socket}
	if resolved != socket {
		paths = append(paths, resolved)
	}
	var args []string
	for _, path := range paths {
		args = append(args, "--ignore-path", dockerlessSSHAgentProtectedPath(path))
	}
	return args
}

func dockerlessSSHAgentProtectedPath(path string) string {
	dir := filepath.Dir(path)
	// A socket directly in a shared temporary directory must not exempt all
	// temporary build output (or the entire filesystem) from the snapshot.
	if dir != filepath.Dir(dir) && dir != filepath.Clean(os.TempDir()) {
		return dir
	}
	return path
}
