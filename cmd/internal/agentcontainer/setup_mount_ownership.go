//go:build !windows

package agentcontainer

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	copy2 "github.com/devsy-org/devsy/pkg/copy"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/log"
)

// chownStreamedMounts runs after image preparation has created the remote user.
// Additional writable volumes and copied binds are repaired on every setup.
// Native binds and snapshot restores retain their ownership.
func (cmd *SetupContainerCmd) chownStreamedMounts(state *containerState) error {
	if state.workspaceInfo.Source.Snapshot != "" || state.setupInfo.MergedConfig == nil {
		return nil
	}
	owner := config.GetRemoteUser(state.setupInfo)
	workspace := config.GetWorkspaceMount(state.setupInfo)
	for _, mount := range state.setupInfo.MergedConfig.Mounts {
		if !cmd.ownsAdditionalMount(mount, workspace) {
			continue
		}
		if mount.Type == "volume" {
			if err := chownVolumeMount(
				mount.Target,
				owner,
				protectedMountParents(state.setupInfo, cmd.StreamMounts),
			); err != nil {
				return err
			}
		} else if err := chownStreamedMount(mount.Target, owner); err != nil {
			return err
		}
	}
	return nil
}

func (cmd *SetupContainerCmd) ownsAdditionalMount(mount, workspace *config.Mount) bool {
	if mount == nil || mount.IsReadOnly() || mount.External {
		return false
	}
	if workspace != nil && filepath.Clean(mount.Target) == filepath.Clean(workspace.Target) {
		return false
	}
	return mount.Type == "volume" || (cmd.StreamMounts && mount.Type == "bind")
}

func protectedMountParents(result *config.Result, streamed bool) []string {
	var paths []string
	mounts := append(
		[]*config.Mount{config.GetWorkspaceMount(result)},
		result.MergedConfig.Mounts...)
	for _, mount := range mounts {
		if mount != nil &&
			(mount.IsReadOnly() || mount.External || (mount.Type == "bind" && !streamed)) {
			paths = append(paths, filepath.Clean(mount.Target))
		}
	}
	return paths
}

func chownVolumeMount(target, owner string, protected []string) error {
	name, _, _ := strings.Cut(owner, ":")
	account, err := user.Lookup(name)
	if _, numericErr := strconv.Atoi(name); numericErr == nil {
		account, err = user.LookupId(name)
	}
	if err != nil {
		return fmt.Errorf("lookup volume owner %s: %w", owner, err)
	}
	if err := prepareVolumeParents(
		target,
		account.HomeDir,
		account.Username,
		protected,
	); err != nil {
		return err
	}
	return chownAdditionalMount(target, account.Username, "volume")
}

// prepareVolumeParents only repairs root-owned directories inside the user's
// home. It never recurses into siblings or crosses native/read-only mount paths.
func prepareVolumeParents(target, home, owner string, protected []string) error {
	parents := volumeParentPaths(target, home)
	for _, parent := range parents {
		if protectedParent(parent, protected) {
			return nil
		}
		info, err := os.Lstat(parent)
		if err != nil {
			return fmt.Errorf("inspect volume parent %s: %w", parent, err)
		}
		// Do not follow symbolic links outside the home.
		if !info.IsDir() {
			return nil
		}
		if !copy2.IsUID(info, 0) {
			continue
		}
		if err := copy2.Chown(parent, owner); err != nil {
			return fmt.Errorf("chown volume parent %s: %w", parent, err)
		}
	}
	return nil
}

func volumeParentPaths(target, home string) []string {
	home = filepath.Clean(home)
	if !filepath.IsAbs(home) || home == string(filepath.Separator) {
		return nil
	}
	relative, err := filepath.Rel(home, filepath.Dir(target))
	if err != nil || !filepath.IsLocal(relative) {
		return nil
	}
	parents := []string{home}
	if relative != "." {
		current := home
		for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			parents = append(parents, current)
		}
	}
	return parents
}

func protectedParent(parent string, protected []string) bool {
	for _, root := range protected {
		relative, err := filepath.Rel(root, parent)
		if err == nil && (relative == "." || filepath.IsLocal(relative)) {
			return true
		}
	}
	return false
}

func chownStreamedMount(target, user string) error {
	return chownAdditionalMount(target, user, "copied mount")
}

func chownAdditionalMount(target, user, kind string) error {
	log.Debugf("chown %s recursively: user=%s, target=%s", kind, user, target)
	err := copy2.ChownR(target, user)
	var failures copy2.ChownFailures
	switch {
	case err == nil:
		return nil
	case errors.As(err, &failures) && failures.AllDenied():
		log.Warnf("%s %s: %d entries kept their owner: %v", kind, target, len(failures), err)
		return nil
	default:
		return fmt.Errorf("chown %s %s to %s: %w", kind, target, user, err)
	}
}
