package workspace

import (
	"context"
	"fmt"
	"os"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/provider"
	devssh "github.com/devsy-org/devsy/pkg/ssh"
	"github.com/devsy-org/devsy/pkg/ssh/agent"
	"github.com/devsy-org/devsy/pkg/ssh/agentfilter"
)

func SSHAgentSocket(workspace *provider.Workspace) (string, error) {
	if workspace == nil || len(workspace.SSHAgentKeys) == 0 {
		return "", nil
	}
	dir, err := provider.GetWorkspaceDir(workspace.Context, workspace.ID)
	if err != nil {
		return "", err
	}
	return agentfilter.SocketPath(dir, workspace.SSHAgentKeys)
}

// CommittedSSHAgentSocket resolves policy while the SSH config lock is held,
// preventing an older up process from restoring a broader forwarding policy.
func CommittedSSHAgentSocket(workspace *provider.Workspace) (string, error) {
	if workspace == nil || workspace.ID == "" {
		return SSHAgentSocket(workspace)
	}
	committed, err := provider.LoadWorkspaceConfig(workspace.Context, workspace.ID)
	if err != nil {
		if len(workspace.SSHAgentKeys) == 0 {
			return "", nil
		}
		return "", err
	}
	if len(committed.SSHAgentKeys) == 0 && len(workspace.SSHAgentKeys) == 0 {
		return "", nil
	}
	if committed.UID != workspace.UID {
		return "", fmt.Errorf(
			"workspace %s was recreated while configuring SSH agent forwarding",
			workspace.ID,
		)
	}
	return SSHAgentSocket(committed)
}

// PrepareSSHAgent retains the host agent unchanged and routes only Devsy's
// forwarding through a per-workspace filter. Native OpenSSH uses ForwardAgent.
func PrepareSSHAgent(
	ctx context.Context,
	workspace *provider.Workspace,
	requested []string,
	cfg *config.Config,
) (func(), error) {
	next, err := resolveAgentSelection(workspace, requested, cfg)
	if err != nil {
		return nil, err
	}
	if next == nil {
		return func() {}, nil
	}
	if requested != nil || len(next.SSHAgentKeys) > 0 ||
		workspace.SSHAgentKeysSource != "" || next.SSHAgentKeysSource != "" {
		if err := configureAgentSelection(
			ctx,
			agentSelectionChange{workspace, next, requested, cfg},
		); err != nil {
			return nil, err
		}
	}
	socket, err := SSHAgentSocket(next)
	if err != nil {
		return nil, err
	}
	return activateAgentFilter(ctx, socket, next.SSHAgentKeys)
}

type agentSelectionChange struct {
	workspace, next *provider.Workspace
	requested       []string
	config          *config.Config
}

func configureAgentSelection(ctx context.Context, change agentSelectionChange) error {
	workspace := change.workspace
	owner, err := devssh.NewOwner(workspace.Context, workspace.ID, workspace.UID)
	if err != nil {
		return err
	}
	params := devssh.AgentSocketParams{
		Owner: owner, Workspace: workspace.ID,
		ConfigPath: workspace.SSHConfigPath, IncludePath: workspace.SSHConfigIncludePath,
	}
	params.ResolveSocket = func() (string, error) { return resolveAgentChange(change) }
	commit := func() error {
		return provider.SaveWorkspaceSSHAgentSelection(
			workspace,
			change.next.SSHAgentKeys,
			change.next.SSHAgentKeysSource,
		)
	}
	if err := devssh.UpdateAgentSocket(params, commit); err != nil {
		return err
	}
	workspace.SSHAgentKeys = change.next.SSHAgentKeys
	workspace.SSHAgentKeysSource = change.next.SSHAgentKeysSource
	params.Socket, err = SSHAgentSocket(change.next)
	if err != nil {
		return err
	}
	return devssh.VerifyAgentSocket(ctx, params)
}

// Resolve again under the SSH config lock so stale up processes cannot overwrite
// a workspace override saved by a newer connection.
func resolveAgentChange(change agentSelectionChange) (string, error) {
	committed, err := provider.LoadWorkspaceConfig(change.workspace.Context, change.workspace.ID)
	if err != nil {
		return "", err
	}
	if committed.UID != change.workspace.UID {
		return "", fmt.Errorf(
			"workspace %s was recreated while configuring SSH agent forwarding",
			change.workspace.ID,
		)
	}
	next, err := resolveAgentSelection(committed, change.requested, change.config)
	if err != nil {
		return "", err
	}
	*change.next = *next
	return SSHAgentSocket(next)
}

func activateAgentFilter(ctx context.Context, socket string, keys []string) (func(), error) {
	previous, present := os.LookupEnv(agentfilter.SocketEnvironment)
	restore := func() {
		if present {
			_ = os.Setenv(agentfilter.SocketEnvironment, previous)
		} else {
			_ = os.Unsetenv(agentfilter.SocketEnvironment)
		}
	}
	if socket == "" {
		_ = os.Unsetenv(agentfilter.SocketEnvironment)
		return restore, nil
	}
	lease, err := agentfilter.Acquire(
		ctx,
		socket,
		agentfilter.SourceSocket(agent.UnfilteredSocket()),
		keys,
	)
	if err != nil {
		return nil, err
	}
	if err := os.Setenv(agentfilter.SocketEnvironment, socket); err != nil {
		_ = lease.Close()
		return nil, err
	}
	return func() { restore(); _ = lease.Close() }, nil
}
