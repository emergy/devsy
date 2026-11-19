//go:build linux || darwin || unix

package agentcontainer

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/stretchr/testify/require"
)

func TestStreamedMountOwnershipRepairsExistingVolume(t *testing.T) {
	state, home, workspace := mountOwnershipFixture(t)
	owner, err := user.Current()
	require.NoError(t, err)
	if os.Geteuid() == 0 {
		owner, err = user.Lookup("nobody")
		require.NoError(t, err)
	}
	state.setupInfo.MergedConfig.RemoteUser = owner.Username
	private := filepath.Join(home, ".netrc")
	require.NoError(t, os.WriteFile(private, []byte("private fixture"), 0o600))
	outside := filepath.Join(t.TempDir(), mountExternalFixture)
	require.NoError(t, os.WriteFile(outside, nil, 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(home, "external-link")))
	workspaceOwner := fileOwner(t, workspace)
	outsideOwner := fileOwner(t, outside)
	cmd := &SetupContainerCmd{StreamMounts: true}
	// Populated volumes skip the transfer, but their old root owner still needs repair.
	require.NoError(t, cmd.syncMounts(context.Background(), state))
	require.NoError(t, cmd.chownStreamedMounts(state))
	require.NoError(t, cmd.chownStreamedMounts(state))
	uid, err := strconv.Atoi(owner.Uid)
	require.NoError(t, err)
	gid, err := strconv.Atoi(owner.Gid)
	require.NoError(t, err)
	want := [2]uint32{uint32(uid), uint32(gid)} // #nosec G115 -- system account IDs fit uint32.
	require.Equal(t, want, fileOwner(t, home))
	require.Equal(t, want, fileOwner(t, private))
	require.Equal(t, want, fileOwner(t, filepath.Join(home, "external-link")))
	info, err := os.Stat(private)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	require.Equal(t, workspaceOwner, fileOwner(t, workspace))
	require.Equal(t, outsideOwner, fileOwner(t, outside))
}

func TestStreamedMountOwnershipLeavesOtherMountsAlone(t *testing.T) {
	for _, kind := range []string{"native", mountSnapshotFixture, mountReadonlyFixture, mountExternalFixture} {
		t.Run(kind, func(t *testing.T) {
			state, home, _ := mountOwnershipFixture(t)
			state.setupInfo.MergedConfig.RemoteUser = "devsy-missing-mount-owner"
			cmd := &SetupContainerCmd{StreamMounts: true}
			switch kind {
			case "native":
				cmd.StreamMounts = false
			case mountSnapshotFixture:
				state.workspaceInfo.Source.Snapshot = "fixture-snapshot"
			case mountReadonlyFixture:
				state.setupInfo.MergedConfig.Mounts[0].Type = "volume"
				state.setupInfo.MergedConfig.Mounts[0].Other = []string{mountReadonlyFixture}
			case mountExternalFixture:
				state.setupInfo.MergedConfig.Mounts[0].Type = "volume"
				state.setupInfo.MergedConfig.Mounts[0].External = true
			}
			before := fileOwner(t, home)
			require.NoError(t, cmd.chownStreamedMounts(state))
			require.Equal(t, before, fileOwner(t, home))
		})
	}
}

func TestStreamedMountOwnershipReportsUnknownUser(t *testing.T) {
	state, home, _ := mountOwnershipFixture(t)
	state.setupInfo.MergedConfig.RemoteUser = "devsy-missing-mount-owner"
	err := (&SetupContainerCmd{StreamMounts: true}).chownStreamedMounts(state)
	require.ErrorContains(t, err, "chown copied mount "+home)
	require.ErrorContains(t, err, "lookup user")
}

func mountOwnershipFixture(t *testing.T) (*containerState, string, string) {
	t.Helper()
	parent := t.TempDir()
	home, workspace := filepath.Join(parent, "home"), filepath.Join(parent, "project")
	require.NoError(t, os.Mkdir(home, 0o700))
	require.NoError(t, os.Mkdir(workspace, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(workspace, "keep"), nil, 0o600))
	state := &containerState{
		workspaceInfo: &provider.ContainerWorkspaceInfo{},
		setupInfo: &config.Result{
			SubstitutionContext: &config.SubstitutionContext{
				WorkspaceMount: "type=bind,source=/host/project,target=" + workspace,
			},
			MergedConfig: &config.MergedDevContainerConfig{
				NonComposeBase: config.NonComposeBase{
					Mounts: []*config.Mount{{Type: "bind", Source: "/host/home", Target: home}},
				},
			},
		},
	}
	return state, home, workspace
}

func fileOwner(t *testing.T, path string) [2]uint32 {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	stat, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok)
	return [2]uint32{stat.Uid, stat.Gid}
}
