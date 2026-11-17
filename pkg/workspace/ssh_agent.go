package workspace

import (
	"context"
	"fmt"
	"os"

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
) (func(), error) {
	next, err := resolveAgentSelection(workspace, requested)
	if err != nil {
		return nil, err
	}
	if next == nil {
		return func() {}, nil
	}
	socket, err := SSHAgentSocket(next)
	if err != nil {
		return nil, err
	}
	if requested != nil || socket != "" {
		if err := configureAgentSelection(
			ctx,
			agentSelectionChange{workspace, next, socket, requested != nil},
		); err != nil {
			return nil, err
		}
	}
	return activateAgentFilter(ctx, socket, next.SSHAgentKeys)
}

func resolveAgentSelection(
	workspace *provider.Workspace,
	requested []string,
) (*provider.Workspace, error) {
	if workspace == nil {
		if requested != nil {
			return nil, fmt.Errorf("SSH agent key selection requires a workspace")
		}
		return nil, nil
	}
	selected := requested
	if requested == nil {
		selected = workspace.SSHAgentKeys
	}
	keys, err := agentfilter.Normalize(selected)
	if err != nil {
		return nil, err
	}
	if workspace.IsPlatform() && (requested != nil || len(keys) > 0) {
		return nil, fmt.Errorf(
			"SSH agent key selection currently requires a locally managed workspace",
		)
	}
	next := *workspace
	next.SSHAgentKeys = keys
	return &next, nil
}

type agentSelectionChange struct {
	workspace, next *provider.Workspace
	socket          string
	save            bool
}

func configureAgentSelection(ctx context.Context, change agentSelectionChange) error {
	workspace, next, socket, save := change.workspace, change.next, change.socket, change.save
	owner, err := devssh.NewOwner(workspace.Context, workspace.ID, workspace.UID)
	if err != nil {
		return err
	}
	params := devssh.AgentSocketParams{
		Owner:       owner,
		Workspace:   workspace.ID,
		ConfigPath:  workspace.SSHConfigPath,
		IncludePath: workspace.SSHConfigIncludePath,
		Socket:      socket,
	}
	var commit func() error
	if !save {
		params.ResolveSocket = func() (string, error) { return CommittedSSHAgentSocket(workspace) }
	}
	if save {
		commit = func() error { return provider.SaveWorkspaceSSHAgentKeys(workspace, next.SSHAgentKeys) }
	}
	if err := devssh.UpdateAgentSocket(params, commit); err != nil {
		return err
	}
	if save {
		workspace.SSHAgentKeys = next.SSHAgentKeys
	}
	return devssh.VerifyAgentSocket(ctx, params)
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
