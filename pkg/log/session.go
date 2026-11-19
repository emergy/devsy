package log

import (
	"fmt"
	"os"
	"path/filepath"
)

// WithSessionLog records diagnostics while an interactive session owns the terminal.
// Session stdout and stderr remain available for guest shell or editor output.
func WithSessionLog(path string, run func() error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create session log directory: %w", err)
	}
	// #nosec G304 -- path is derived from the local workspace configuration.
	journal, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open session log: %w", err)
	}
	defer func() { _ = journal.Close() }()
	Infof("Session diagnostics: %s", path)
	remove := AddSink(journal)
	defer remove()
	restore := SuppressConsoleOutput()
	defer restore()
	return run()
}
