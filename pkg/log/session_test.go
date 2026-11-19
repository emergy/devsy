package log_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devsy-org/devsy/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestSessionLogIsolatesBackgroundOutput(t *testing.T) {
	for _, sessionError := range []error{nil, context.Canceled, errors.New("remote Neovim failed")} {
		name := "success"
		if sessionError != nil {
			name = sessionError.Error()
		}
		t.Run(name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			require.NoError(t, err)
			original := os.Stderr
			os.Stderr = writer
			t.Cleanup(
				func() { os.Stderr = original; log.Init(log.Config{}); _ = reader.Close(); _ = writer.Close() },
			)
			log.Init(log.Config{Verbosity: 2})
			path := filepath.Join(t.TempDir(), "workspace", "nvim.log")
			for range 2 {
				err = log.WithSessionLog(path, func() error {
					done := make(chan struct{})
					go func() { defer close(done); log.Warn("background services diagnostic") }()
					raw := log.PassthroughWriter()
					_, writeErr := raw.Write([]byte("raw tunnel diagnostic\ntrailing diagnostic"))
					require.NoError(t, writeErr)
					require.NoError(t, raw.Close())
					<-done
					_, _ = fmt.Fprintln(os.Stderr, "guest shell stderr remains visible")
					return sessionError
				})
				require.Equal(t, sessionError, err)
			}
			log.Error("console restored after editor")
			_ = log.Sync()
			require.NoError(t, writer.Close())
			console, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Contains(t, string(console), "Session diagnostics:")
			require.Contains(t, string(console), "console restored after editor")
			require.Contains(t, string(console), "guest shell stderr remains visible")
			require.NotContains(t, string(console), "background services diagnostic")
			require.NotContains(t, string(console), "raw tunnel diagnostic")
			require.NotContains(t, string(console), "trailing diagnostic")
			// #nosec G304 -- path is inside the test temporary directory.
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, 2, strings.Count(string(data), "background services diagnostic"))
			require.Equal(t, 2, strings.Count(string(data), "raw tunnel diagnostic"))
			require.Contains(t, string(data), "trailing diagnostic")
			require.NotContains(t, string(data), "console restored after editor")
			require.NotContains(t, string(data), "guest shell stderr remains visible")
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		})
	}
}

func TestSessionLogFailureDoesNotStartEditor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(path, []byte("not a directory"), 0o600))
	called := false
	err := log.WithSessionLog(
		filepath.Join(path, "nvim.log"),
		func() error { called = true; return nil },
	)
	require.ErrorContains(t, err, "session log directory")
	require.False(t, called)
}
