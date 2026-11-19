package provider

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExternalDevContainerAbsolutePaths(t *testing.T) {
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	path, err := ExternalDevContainerPath("~/my/config.json")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(home, "my/config.json"), path)
	_, err = ExternalDevContainerPath("my/config.json")
	require.Error(t, err)
	_, err = ExternalDevContainerPath("~other/config.json")
	require.Error(t, err)
	absolute := filepath.Join(t.TempDir(), "config.json")
	path, err = ExternalDevContainerPath(absolute)
	require.NoError(t, err)
	require.Equal(t, absolute, path)
}

func TestExternalGitCloneDecisionSurvivesHostPathStyle(t *testing.T) {
	ws := &Workspace{
		Source:             WorkspaceSource{GitRepository: "ssh://host/repo.git"},
		DevContainerSource: `C:\configs\remote.json`,
	}
	opts := CLIOptions{ExternalGitClone: true}
	require.True(t, ExternalGitClone(ws, opts))
	opts.PullFromInsideContainerOverride = new(false)
	require.False(t, ExternalGitClone(ws, opts))
}
