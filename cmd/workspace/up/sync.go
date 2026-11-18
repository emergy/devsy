package up

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	clientpkg "github.com/devsy-org/devsy/pkg/client"
	devconfig "github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
)

func (cmd *UpCmd) validateSyncSource(client clientpkg.BaseWorkspaceClient) error {
	if !cmd.Sync {
		return nil
	}
	if cmd.Prebuild {
		return fmt.Errorf("--sync cannot be combined with --prebuild")
	}
	if runtime.GOOS == "windows" {
		return fmt.Errorf("--sync currently requires a Linux or macOS host")
	}
	if client.WorkspaceConfig().IsPlatform() {
		return fmt.Errorf("--sync requires a locally managed workspace")
	}
	if client.WorkspaceConfig().Source.LocalFolder == "" {
		return fmt.Errorf("--sync requires a workspace created from a local folder")
	}
	return nil
}

func (cmd *UpCmd) startWorkspaceSync(ctx context.Context, args *finalizeUpArgs) error {
	if !cmd.Sync {
		return nil
	}
	running, err := reusableSync(ctx, args)
	if err != nil {
		return err
	}
	if running {
		log.Info("workspace sync is already running with --delete --initial=local")
		return nil
	}
	run := cmd.runSyncCommand
	if run == nil {
		run = runSyncCLI
	}
	output, err := run(ctx, cmd.workspaceSyncArgs(args))
	if err != nil {
		return fmt.Errorf("start workspace sync: %w: %s", err, strings.TrimSpace(string(output)))
	}
	log.Info(strings.TrimSpace(string(output)))
	return nil
}

func reusableSync(ctx context.Context, args *finalizeUpArgs) (bool, error) {
	client := args.client
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	if err != nil {
		return false, err
	}
	status, err := workspacesync.Control(ctx, filepath.Join(dir, "sync"), false)
	if err != nil {
		return false, nil
	}
	if !status.Delete || status.Initial != workspacesync.InitialLocal {
		return false, fmt.Errorf(
			"workspace sync is running with different options; stop it with workspace sync --stop before using up --sync",
		)
	}
	if err := validateExistingSyncRoots(status, args); err != nil {
		return false, err
	}
	if status.ProtocolVersion != workspacesync.ProtocolVersion {
		return false, fmt.Errorf(
			"workspace sync uses an older protocol; stop it with workspace sync --stop and rerun up --sync",
		)
	}
	if status.Error != "" {
		return false, fmt.Errorf(
			"workspace sync is running but unhealthy (%s): %s; inspect workspace logs --source sync-local",
			status.State,
			status.Error,
		)
	}
	return true, nil
}

func validateExistingSyncRoots(status workspacesync.Status, args *finalizeUpArgs) error {
	local := args.client.WorkspaceConfig().Source.LocalFolder
	if local != "" && filepath.Clean(status.Local) != filepath.Clean(local) {
		return fmt.Errorf(
			"workspace sync uses a different local source; stop it before using up --sync",
		)
	}
	if args.wctx == nil {
		return nil
	}
	if mount := devconfig.GetWorkspaceMount(
		args.wctx.result,
	); mount != nil &&
		status.Remote != mount.Target {
		return fmt.Errorf(
			"workspace sync uses a different remote source; stop it before using up --sync",
		)
	}
	return nil
}

func (cmd *UpCmd) workspaceSyncArgs(args *finalizeUpArgs) []string {
	result := []string{
		"workspace", "sync", args.client.Workspace(), "--context", args.client.Context(),
		"--background", "--delete", "--initial=local", "--result-format=plain",
	}
	if cmd.DevsyHome != "" {
		result = append(result, "--home", cmd.DevsyHome)
	}
	if args.wctx.user != "" {
		result = append(result, "--user", args.wctx.user)
	}
	if mount := devconfig.GetWorkspaceMount(args.wctx.result); mount != nil {
		result = append(result, "--remote-path", mount.Target)
	}
	return result
}

func runSyncCLI(ctx context.Context, args []string) ([]byte, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	//nolint:gosec // Re-execute this CLI with parsed arguments after successful workspace setup.
	return exec.CommandContext(ctx, executable, args...).CombinedOutput()
}
