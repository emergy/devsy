//go:build !windows

package agentcontainer

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"github.com/devsy-org/devsy/pkg/agent"
	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/agent/tunnelserver"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/extract"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
)

func (cmd *SetupContainerCmd) stageGitBootstrap(
	ctx context.Context,
	state *containerState,
	mount *config.Mount,
) (bool, error) {
	if !eligibleBootstrapMount(state, mount) {
		return false, nil
	}
	empty, err := emptyBootstrapTarget(state, mount)
	if err != nil || !empty {
		return false, err
	}
	if err := bootstrapConfig(ctx, state, mount, mount.Target); err != nil {
		return true, err
	}
	entries, err := os.ReadDir(mount.Target)
	if err != nil {
		return true, err
	}
	state.gitBootstrapEntries = map[string]bool{}
	for _, entry := range entries {
		state.gitBootstrapEntries[entry.Name()] = true
	}
	state.gitBootstrapPending = true
	return true, nil
}

func eligibleBootstrapMount(state *containerState, mount *config.Mount) bool {
	workspace := config.GetWorkspaceMount(state.setupInfo)
	return state.workspaceInfo.CLIOptions.GitBootstrap != nil && workspace != nil &&
		workspace.String() == mount.String()
}

func emptyBootstrapTarget(state *containerState, mount *config.Mount) (bool, error) {
	if state.setupInfo.MergedConfig.GetDockerfile() != "" ||
		len(state.setupInfo.MergedConfig.DockerComposeFile) > 0 {
		log.Info("Git bootstrap: local build context required; using ordinary copying")
		return false, nil
	}
	entries, err := os.ReadDir(mount.Target)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}

func bootstrapConfig(
	ctx context.Context,
	state *containerState,
	mount *config.Mount,
	target string,
) error {
	stream, err := state.tunnelClient.StreamMount(
		ctx,
		&tunnel.StreamMountRequest{Mount: mount.String(), BootstrapConfigOnly: true},
	)
	if err != nil {
		return err
	}
	return extract.Extract(tunnelserver.NewStreamReader(stream), target)
}

func (cmd *SetupContainerCmd) finishGitBootstrap(ctx context.Context, state *containerState) error {
	if !state.gitBootstrapPending {
		return nil
	}
	mount := config.GetWorkspaceMount(state.setupInfo)
	if err := bootstrapClone(ctx, state, mount); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Warn(
			"Git bootstrap branch/commit or transfer unavailable; using ordinary local copying",
		)
		// Clone failures may contain credential-bearing URLs; keep them out of journals.
		return streamMount(ctx, state.workspaceInfo, mount, state.tunnelClient)
	}
	log.Info("Git bootstrap completed; local changes synchronized before lifecycle hooks")
	return nil
}

func bootstrapClone(ctx context.Context, state *containerState, mount *config.Mount) error {
	stage, err := os.MkdirTemp(mount.Target, ".devsy-sync-git-bootstrap-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	plan := state.workspaceInfo.CLIOptions.GitBootstrap
	source := provider.WorkspaceSource{
		GitRepository: plan.Repository,
		GitBranch:     plan.Branch,
		GitCommit:     plan.Commit,
	}
	if err := agent.CloneRepositoryForWorkspace(ctx, agent.CloneWorkspaceParams{
		SkipIgnoreCleanup: true,
		Source:            &source,
		AgentConfig:       &state.workspaceInfo.Agent,
		WorkspaceDir:      stage,
		Options:           state.workspaceInfo.CLIOptions,
	}); err != nil {
		return err
	}
	if plan.Branch == "" {
		// #nosec G204 -- Checkout only the validated local commit in a private staged clone.
		command := exec.CommandContext(ctx, "git", "-C", stage, "checkout", "--detach", plan.Commit)
		if err := command.Run(); err != nil {
			return err
		}
	}
	if err := bootstrapConfig(ctx, state, mount, stage); err != nil {
		return err
	}
	if err := bootstrapInitialSync(ctx, state, mount, stage); err != nil {
		return err
	}
	return promoteBootstrap(stage, mount.Target, state.gitBootstrapEntries)
}

func bootstrapInitialSync(
	ctx context.Context,
	state *containerState,
	mount *config.Mount,
	root string,
) error {
	stream, err := state.tunnelClient.BootstrapWorkspace(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = stream.CloseSend() }()
	header, err := json.Marshal(
		tunnelserver.BootstrapRequest{
			Mount:  mount.String(),
			Commit: state.workspaceInfo.CLIOptions.GitBootstrap.Commit,
			Branch: state.workspaceInfo.CLIOptions.GitBootstrap.Branch,
			Root:   root,
		},
	)
	if err != nil {
		return err
	}
	if err := stream.Send(&tunnel.Chunk{Content: header}); err != nil {
		return err
	}
	bytes := &tunnel.ChunkStream{Stream: stream}
	return workspacesync.Serve(ctx, bytes, bytes)
}

func promoteBootstrap(stage, target string, expected map[string]bool) error {
	if err := clearBootstrapConfig(stage, target, expected); err != nil {
		return err
	}
	return moveBootstrap(stage, target)
}

func clearBootstrapConfig(stage, target string, expected map[string]bool) error {
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == filepath.Base(stage) {
			continue
		}
		if !expected[entry.Name()] {
			return fmt.Errorf("workspace changed during Git bootstrap")
		}
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(stage) {
			if err := os.RemoveAll(filepath.Join(target, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func moveBootstrap(stage, target string) error {
	cloned, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	sort.SliceStable(
		cloned,
		func(i, j int) bool { return cloned[i].Name() != ".git" && cloned[j].Name() == ".git" },
	)
	for _, entry := range cloned {
		if err := os.Rename(
			filepath.Join(stage, entry.Name()),
			filepath.Join(target, entry.Name()),
		); err != nil {
			return err
		}
	}
	return nil
}
