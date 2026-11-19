//go:build !windows

package workspace

import (
	"os"
	"testing"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"
)

func TestSSHSessionLogOnlyOwnsInteractiveShell(t *testing.T) {
	master, terminal, err := pty.Open()
	require.NoError(t, err)
	originalIn, originalOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = terminal, terminal
	t.Cleanup(
		func() { os.Stdin, os.Stdout = originalIn, originalOut; _ = master.Close(); _ = terminal.Close() },
	)
	require.True(t, (&SSHCmd{}).ownsInteractiveShell())
	for name, cmd := range map[string]*SSHCmd{
		"proxy":   {Stdio: true},
		"command": {Command: "printf hello"},
		"forward": {ForwardPorts: []string{"8080:8080"}},
		"reverse": {ReverseForwardPorts: []string{"8080:8080"}},
	} {
		t.Run(name, func(t *testing.T) { require.False(t, cmd.ownsInteractiveShell()) })
	}
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	os.Stdin = reader
	require.False(t, (&SSHCmd{}).ownsInteractiveShell())
	os.Stdin, os.Stdout = terminal, writer
	require.False(t, (&SSHCmd{}).ownsInteractiveShell())
}
