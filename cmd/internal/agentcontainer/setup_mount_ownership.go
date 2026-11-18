//go:build !windows

package agentcontainer

import (
	"errors"
	"fmt"
	"path/filepath"

	copy2 "github.com/devsy-org/devsy/pkg/copy"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/log"
)

// chownStreamedMounts runs after dockerless features have created remoteUser.
// Existing copied volumes are included so an ordinary up can repair old owners.
// Native bind mounts and snapshot restores retain their existing ownership.
func (cmd *SetupContainerCmd) chownStreamedMounts(state *containerState) error {
	if !cmd.StreamMounts || state.workspaceInfo.Source.Snapshot != "" {
		return nil
	}
	user := config.GetRemoteUser(state.setupInfo)
	workspace := config.GetWorkspaceMount(state.setupInfo)
	for _, mount := range config.GetMounts(state.setupInfo) {
		if workspace != nil && filepath.Clean(mount.Target) == filepath.Clean(workspace.Target) {
			continue
		}
		if err := chownStreamedMount(mount.Target, user); err != nil {
			return err
		}
	}
	return nil
}

func chownStreamedMount(target, user string) error {
	log.Debugf("chown copied mount recursively: user=%s, target=%s", user, target)
	err := copy2.ChownR(target, user)
	var failures copy2.ChownFailures
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failures) && failures.AllDenied():
		log.Warnf("copied mount %s: %d entries kept their owner: %v", target, len(failures), err)
		return nil
	default:
		return fmt.Errorf("chown copied mount %s to %s: %w", target, user, err)
	}
}
