//go:build linux || darwin || unix

package agentcontainer

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/stretchr/testify/require"
)

const (
	mountWorkspaceFixture = "workspace"
	mountSnapshotFixture  = "snapshot"
	mountReadonlyFixture  = "readonly"
	mountExternalFixture  = "external"
	mountVolumeFixture    = "volume"
)

func volumeTestOwner(t *testing.T) *user.User {
	t.Helper()
	name := "nobody"
	if os.Geteuid() != 0 {
		account, err := user.Current()
		require.NoError(t, err)
		return account
	}
	account, err := user.Lookup(name)
	require.NoError(t, err)
	return account
}

func requireAccountOwner(t *testing.T, path string, account *user.User) {
	t.Helper()
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	require.NoError(t, err)
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	require.NoError(t, err)
	require.Equal(t, [2]uint32{uint32(uid), uint32(gid)}, fileOwner(t, path))
}

func TestNamedVolumeOwnershipUsesResolvedUser(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		for _, numeric := range []bool{false, true} {
			state, target, workspace := mountOwnershipFixture(t)
			account := volumeTestOwner(t)
			state.setupInfo.MergedConfig.ContainerUser = account.Username
			if numeric {
				state.setupInfo.MergedConfig.ContainerUser = account.Uid
			}
			state.setupInfo.MergedConfig.Mounts = []*config.Mount{
				nil,
				{Type: mountVolumeFixture, Source: "nvim", Target: target},
			}
			nested := filepath.Join(target, "private")
			require.NoError(t, os.WriteFile(nested, []byte("preserve contents"), 0o600))
			outside := filepath.Join(t.TempDir(), "outside")
			require.NoError(t, os.WriteFile(outside, nil, 0o600))
			require.NoError(t, os.Symlink(outside, filepath.Join(target, "link")))
			beforeWorkspace, beforeOutside := fileOwner(t, workspace), fileOwner(t, outside)
			cmd := &SetupContainerCmd{StreamMounts: streamed}
			require.NoError(t, cmd.chownStreamedMounts(state))
			require.NoError(t, cmd.chownStreamedMounts(state))
			requireAccountOwner(t, target, account)
			requireAccountOwner(t, nested, account)
			info, err := os.Stat(nested)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			require.Equal(t, beforeWorkspace, fileOwner(t, workspace))
			require.Equal(t, beforeOutside, fileOwner(t, outside))
		}
	}
}

func TestNamedVolumeOwnershipHonorsRemoteUserAndExclusions(t *testing.T) {
	state, target, _ := mountOwnershipFixture(t)
	account := volumeTestOwner(t)
	state.setupInfo.MergedConfig.ContainerUser = "devsy-missing-owner"
	state.setupInfo.MergedConfig.RemoteUser = account.Username
	state.setupInfo.MergedConfig.Mounts[0].Type = mountVolumeFixture
	require.NoError(t, (&SetupContainerCmd{}).chownStreamedMounts(state))
	requireAccountOwner(t, target, account)
	for _, mode := range []string{
		mountReadonlyFixture, mountExternalFixture, mountSnapshotFixture, mountWorkspaceFixture,
	} {
		t.Run(mode, func(t *testing.T) {
			state, target, workspace := mountOwnershipFixture(t)
			state.setupInfo.MergedConfig.RemoteUser = "devsy-missing-owner"
			mount := state.setupInfo.MergedConfig.Mounts[0]
			mount.Type = mountVolumeFixture
			switch mode {
			case mountReadonlyFixture:
				mount.Other = []string{"ro"}
			case mountExternalFixture:
				mount.External = true
			case mountSnapshotFixture:
				state.workspaceInfo.Source.Snapshot = "fixture"
			case mountWorkspaceFixture:
				mount.Target = workspace
			}
			before := fileOwner(t, target)
			require.NoError(t, (&SetupContainerCmd{}).chownStreamedMounts(state))
			require.Equal(t, before, fileOwner(t, target))
		})
	}
}

func TestVolumeParentOwnershipIsScoped(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to reassign root-owned 0700 ancestors")
	}
	account := volumeTestOwner(t)
	for _, mode := range []string{"repair", "protected", "symlink", "outside-home"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			cache := filepath.Join(home, ".cache")
			target := filepath.Join(cache, "nvim")
			require.NoError(t, os.MkdirAll(target, 0o700))
			sibling := filepath.Join(cache, "other-cache")
			require.NoError(t, os.WriteFile(sibling, []byte("keep root owner"), 0o600))
			var protected []string
			switch mode {
			case "protected":
				protected = []string{cache}
			case "symlink":
				home = filepath.Join(root, "linked-home")
				require.NoError(t, os.Symlink(filepath.Join(root, "home"), home))
				target = filepath.Join(home, ".cache/nvim")
			case "outside-home":
				home = filepath.Join(root, "unrelated-home")
			}
			rootOwner, cacheOwner, siblingOwner := fileOwner(
				t,
				root,
			), fileOwner(
				t,
				cache,
			), fileOwner(
				t,
				sibling,
			)
			require.NoError(t, prepareVolumeParents(target, home, account.Username, protected))
			if mode == "repair" {
				requireAccountOwner(t, cache, account)
				requireAccountOwner(t, home, account)
			} else {
				require.Equal(t, cacheOwner, fileOwner(t, cache))
			}
			require.Equal(t, rootOwner, fileOwner(t, root))
			require.Equal(t, siblingOwner, fileOwner(t, sibling))
			info, err := os.Stat(cache)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
		})
	}
}

func TestVolumeParentsAllowUserAccess(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to exercise user access after ownership repair")
	}
	account := volumeTestOwner(t)
	base := t.TempDir()
	// #nosec G302 -- Only test fixture ancestors need traversal by the test account.
	require.NoError(t, os.Chmod(filepath.Dir(base), 0o755))
	// #nosec G302 -- Only test fixture ancestors need traversal by the test account.
	require.NoError(t, os.Chmod(base, 0o755))
	home := filepath.Join(base, "home")
	target := filepath.Join(home, ".cache/nvim")
	require.NoError(t, os.MkdirAll(target, 0o700))
	require.NoError(t, prepareVolumeParents(target, home, account.Username, nil))
	require.NoError(t, chownAdditionalMount(target, account.Username, "volume"))
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	require.NoError(t, err)
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	require.NoError(t, err)
	// #nosec G204 -- Fixed command writes only into the generated fixture as the test account.
	cmd := exec.Command("/bin/sh", "-c", `printf ready > "$1/probe"`, "sh", target)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)},
	}
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	requireAccountOwner(t, filepath.Join(target, "probe"), account)
}
