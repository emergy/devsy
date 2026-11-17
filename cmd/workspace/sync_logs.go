package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	devssh "github.com/devsy-org/devsy/pkg/ssh"
	workspacepkg "github.com/devsy-org/devsy/pkg/workspace"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"golang.org/x/crypto/ssh"
)

const (
	sourceSyncLocal  = "sync-local"
	sourceSyncRemote = "sync-remote"
)

func (cmd *LogsCmd) validateSyncLogs(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("at most one workspace argument is allowed for sync logs")
	}
	if cmd.Limit < 0 || cmd.Limit > 10000 {
		return fmt.Errorf("sync --limit must be between 1 and 10000 (default 200)")
	}
	return cmd.rejectSyncSetupSelectors()
}

func (cmd *LogsCmd) rejectSyncSetupSelectors() error {
	if cmd.List || cmd.RunID != "" || cmd.Hook != "" || cmd.Invocation != "" || cmd.After != "" {
		return fmt.Errorf("--list, --run, --hook, --invocation and --after require --source setup")
	}
	return nil
}

func (cmd *LogsCmd) runSyncLogs(ctx context.Context, args []string) error {
	cfg, err := config.LoadConfig(cmd.Context, cmd.Provider)
	if err != nil {
		return err
	}
	client, err := workspacepkg.Get(
		ctx,
		workspacepkg.GetOptions{DevsyConfig: cfg, Args: args, Owner: cmd.Owner, LocalOnly: true},
	)
	if err != nil {
		return err
	}
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "sync")
	if cmd.Source == sourceSyncLocal {
		return cmd.readLocalSyncLogs(ctx, dir)
	}
	return cmd.readRemoteSyncLogs(ctx, client, dir)
}

func (cmd *LogsCmd) readLocalSyncLogs(ctx context.Context, dir string) error {
	path := filepath.Join(dir, workspacesync.JournalName)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		path = filepath.Join(dir, "daemon.log")
	}
	return workspacesync.ReadLog(ctx, path, workspacesync.LogOptions{
		Limit: cmd.Limit, Follow: cmd.Follow, Output: os.Stdout,
	})
}

func (cmd *LogsCmd) readRemoteSyncLogs(
	ctx context.Context,
	client clientpkg.BaseWorkspaceClient,
	dir string,
) error {
	if err := requireSyncLogContainer(ctx, client); err != nil {
		return err
	}
	root, user, err := cmd.syncLogTarget(client, dir)
	if err != nil {
		return err
	}
	return withSyncSSH(
		ctx,
		syncSSHOptions{client: client, user: user, home: cmd.DevsyHome},
		func(_ context.Context, client *ssh.Client) error {
			return cmd.streamRemoteSyncLogs(client, root)
		},
	)
}

func requireSyncLogContainer(ctx context.Context, client clientpkg.BaseWorkspaceClient) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	state, err := client.Status(ctx, clientpkg.StatusOptions{ContainerStatus: true})
	if err != nil {
		return err
	}
	if state != clientpkg.StatusRunning {
		return fmt.Errorf(
			"remote sync journal requires a running workspace; local logs remain available with --source sync-local",
		)
	}
	return nil
}

func (cmd *LogsCmd) syncLogTarget(
	client clientpkg.BaseWorkspaceClient,
	dir string,
) (string, string, error) {
	base, err := syncLogBaseline(dir, client.WorkspaceConfig().UID)
	if err != nil {
		return "", "", err
	}
	root := strings.TrimPrefix(base.Remote, client.WorkspaceConfig().UID+":")
	if root == "" {
		root = savedSyncMount(client)
	}
	if cmd.SyncRemotePath != "" {
		root = cmd.SyncRemotePath
	}
	user := base.RemoteUser
	if cmd.SyncUser != "" {
		user = cmd.SyncUser
	}
	if user == "" {
		user, err = devssh.GetUser(
			client.Workspace(),
			client.Context(),
			client.WorkspaceConfig().SSHConfigPath,
			client.WorkspaceConfig().SSHConfigIncludePath,
		)
	}
	return root, user, err
}

func syncLogBaseline(dir, uid string) (*workspacesync.Baseline, error) {
	// #nosec G304 -- dir is this workspace's private synchronization state directory.
	data, err := os.ReadFile(filepath.Join(dir, "baseline.json"))
	if errors.Is(err, os.ErrNotExist) {
		return &workspacesync.Baseline{}, nil
	}
	if err != nil {
		return nil, err
	}
	var base workspacesync.Baseline
	if err := json.Unmarshal(data, &base); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(base.Remote, uid+":") {
		return nil, fmt.Errorf("sync baseline belongs to a different workspace generation")
	}
	return &base, nil
}

func (cmd *LogsCmd) streamRemoteSyncLogs(client *ssh.Client, root string) error {
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	session.Stdout, session.Stderr = os.Stdout, os.Stderr
	return session.Run(cmd.remoteSyncLogsCommand(root))
}

func (cmd *LogsCmd) remoteSyncLogsCommand(root string) string {
	args := []string{
		shellescape.Quote(config.ContainerDevsyHelperLocation),
		cmdInternal,
		"sync-logs",
	}
	if root != "" {
		args = append(args, "--root", shellescape.Quote(root))
	}
	if cmd.Follow {
		args = append(args, "--follow")
	}
	args = append(args, "--limit", strconv.Itoa(cmd.Limit))
	return strings.Join(args, " ")
}
