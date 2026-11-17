package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/workspacesync"
)

func (s *syncCmd) backgroundArgs(client clientpkg.BaseWorkspaceClient) []string {
	args := []string{
		cmdWorkspace,
		"sync",
		client.Workspace(),
		"--context",
		client.Context(),
		"--initial",
		s.initial,
		"--max-file-size",
		strconv.FormatInt(s.maxSize, 10),
		"--result-format=plain",
	}
	if s.DevsyHome != "" {
		args = append(args, "--home", s.DevsyHome)
	}
	if s.user != "" {
		args = append(args, "--user", s.user)
	}
	if s.remotePath != "" {
		args = append(args, "--remote-path", s.remotePath)
	}
	if s.deletions {
		args = append(args, "--delete")
	}
	for _, exclude := range s.excludes {
		args = append(args, "--exclude", exclude)
	}
	return args
}

func (s *syncCmd) detach(
	ctx context.Context,
	client clientpkg.BaseWorkspaceClient,
	dir string,
) error {
	if _, err := workspacesync.Control(ctx, dir, false); err == nil {
		return fmt.Errorf("workspace synchronization is already running")
	}
	cmd, logPath, err := spawnSyncDaemon(dir, s.backgroundArgs(client))
	if err != nil {
		return err
	}
	if err := awaitSyncDaemon(ctx, cmd, dir); err != nil {
		return fmt.Errorf("%w; see %s", err, logPath)
	}
	_, err = fmt.Fprintf(
		os.Stdout,
		"Workspace sync daemon started (pid %d); log: %s\n",
		cmd.Process.Pid,
		logPath,
	)
	return err
}

func spawnSyncDaemon(dir string, args []string) (*exec.Cmd, string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", err
	}
	// #nosec G304 -- dir is the selected workspace's private sync state directory.
	file, err := os.OpenFile(
		filepath.Join(dir, "daemon.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = file.Close() }()
	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = null.Close() }()
	executable, err := os.Executable()
	if err != nil {
		return nil, "", err
	}
	//nolint:gosec // This is the current executable with parsed CLI arguments.
	cmd := exec.Command(executable, args...)
	detachSyncProcess(cmd)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, file, file
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	return cmd, file.Name(), nil
}

func awaitSyncDaemon(ctx context.Context, cmd *exec.Cmd, dir string) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ready := time.NewTicker(100 * time.Millisecond)
	defer ready.Stop()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case err := <-done:
			return fmt.Errorf("sync daemon exited before startup: %v", err)
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return ctx.Err()
		case <-timeout.C:
			_ = cmd.Process.Kill()
			return fmt.Errorf("sync daemon did not start")
		case <-ready.C:
			status, err := workspacesync.Control(ctx, dir, false)
			if err == nil && status.PID == cmd.Process.Pid {
				return nil
			}
		}
	}
}
