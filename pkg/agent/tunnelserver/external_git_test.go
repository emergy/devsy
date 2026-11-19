package tunnelserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/stretchr/testify/require"
)

const externalGitWorkspaceTarget = "/workspaces/project"

func TestExternalGitBootstrapMountAuthorization(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, ".devcontainer", "devsy")
	writeFiles(
		t,
		profile,
		"devcontainer.json",
		".devsy-imported",
		".devsy-internal/feature/install.sh",
	)
	writeFiles(t, root, "private.txt")
	workspace := &config.Mount{
		Type:   mountRPCBindType,
		Source: root,
		Target: externalGitWorkspaceTarget,
	}
	info := &config.Result{
		ExternalGitConfigDir: profile,
		SubstitutionContext:  &config.SubstitutionContext{WorkspaceMount: workspace.String()},
		MergedConfig:         &config.MergedDevContainerConfig{},
	}
	server, err := newSetupServer(info)
	require.NoError(t, err)
	mount := &config.Mount{
		Type:   "bind",
		Source: profile,
		Target: "/workspaces/project/.devcontainer/devsy",
	}
	require.Equal(
		t,
		[]string{".devsy-imported", ".devsy-internal/feature/install.sh", "devcontainer.json"},
		streamMountEntries(t, server, mount),
	)
	for _, candidate := range []*config.Mount{
		{Type: mountRPCBindType, Source: filepath.Join(root, ".devcontainer"), Target: "/workspaces/project/.devcontainer"},
		{Type: mountRPCBindType, Source: profile, Target: "/workspaces/other/.devcontainer/devsy"},
		{
			Type:   mountRPCBindType,
			Source: filepath.Join(profile, ".devsy-internal"),
			Target: mount.Target + "/.devsy-internal",
		},
	} {
		require.ErrorContains(
			t,
			server.StreamMount(
				&tunnel.StreamMountRequest{Mount: candidate.String()},
				&mockStreamMountServer{},
			),
			"not allowed",
		)
	}
	assertExternalGitGrantNotSerialized(t, info, mount)
}

func assertExternalGitGrantNotSerialized(t *testing.T, info *config.Result, mount *config.Mount) {
	t.Helper()
	// A serialized result cannot grant access to host paths.
	data, err := json.Marshal(info)
	require.NoError(t, err)
	var remote config.Result
	require.NoError(t, json.Unmarshal(data, &remote))
	require.Empty(t, remote.ExternalGitConfigDir)
	require.NoError(t, json.Unmarshal([]byte(`{"ExternalGitConfigDir":"/private"}`), &remote))
	require.Empty(t, remote.ExternalGitConfigDir)
	server, err := newSetupServer(&remote)
	require.NoError(t, err)
	require.ErrorContains(
		t,
		server.StreamMount(
			&tunnel.StreamMountRequest{Mount: mount.String()},
			&mockStreamMountServer{},
		),
		"not allowed",
	)
}

func TestExternalGitBootstrapRejectsInvalidSources(t *testing.T) {
	const symlinkCase = "symlink"
	const windowsOS = "windows"
	for _, name := range []string{"outside", symlinkCase} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			profile := filepath.Join(t.TempDir(), "devsy")
			writeFiles(t, profile, "devcontainer.json")
			if name == symlinkCase {
				if runtime.GOOS == windowsOS {
					t.Skip("symlink creation requires privileges")
				}
				require.NoError(t, os.Mkdir(filepath.Join(root, ".devcontainer"), 0o750))
				link := filepath.Join(root, ".devcontainer", "devsy")
				require.NoError(t, os.Symlink(profile, link))
				profile = link
			}
			workspace := &config.Mount{
				Type:   "bind",
				Source: root,
				Target: externalGitWorkspaceTarget,
			}
			_, err := newSetupServer(&config.Result{
				ExternalGitConfigDir: profile,
				SubstitutionContext: &config.SubstitutionContext{
					WorkspaceMount: workspace.String(),
				},
				MergedConfig: &config.MergedDevContainerConfig{},
			})
			require.Error(t, err)
		})
	}
}
