package extract

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTarScopeRetainsExclusionsAndProtectedArtifacts(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{
		".devcontainer/config", ".devcontainer/private", ".devcontainer-other/file",
		"large-repo/file", "generated/tool",
	} {
		path := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
		require.NoError(t, os.WriteFile(path, []byte(name), 0o600))
	}
	var output bytes.Buffer
	require.NoError(t, WriteTarWithOptions(&output, root, TarOptions{
		ScopePaths: []string{
			".devcontainer",
		},
		Excludes: []string{".devcontainer/private", "generated"},
		ProtectedFiles: map[string]ProtectedFile{
			"generated/tool": {Reader: bytes.NewBufferString("immutable"), Size: 9},
		},
	}))
	reader := tar.NewReader(&output)
	names := map[string]bool{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		names[header.Name] = true
	}
	require.True(t, names[".devcontainer/config"])
	require.True(t, names["generated/tool"])
	require.False(t, names[".devcontainer/private"])
	require.False(t, names[".devcontainer-other/file"])
	require.False(t, names["large-repo/file"])
	require.Error(
		t,
		WriteTarWithOptions(io.Discard, root, TarOptions{ScopePaths: []string{"../outside"}}),
	)
}
