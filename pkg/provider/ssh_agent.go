package provider

import (
	"fmt"
	"slices"
)

const (
	SSHAgentKeysWorkspace = "workspace"
	SSHAgentKeysContext   = "context"
)

// SaveWorkspaceSSHAgentKeys updates only the host's agent selection under the
// shared persistence lock, rejecting stale instances and deleted workspaces.
func SaveWorkspaceSSHAgentKeys(workspace *Workspace, keys []string) error {
	return SaveWorkspaceSSHAgentSelection(workspace, keys, SSHAgentKeysWorkspace)
}

// SaveWorkspaceSSHAgentSelection retains whether keys were explicit or inherited.
func SaveWorkspaceSSHAgentSelection(workspace *Workspace, keys []string, source string) error {
	if !slices.Contains([]string{"", SSHAgentKeysWorkspace, SSHAgentKeysContext}, source) {
		return fmt.Errorf("unknown SSH agent key selection source %q", source)
	}
	unlock, err := lockWorkspacePersistence(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	defer unlock()
	dir, err := GetWorkspaceDir(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	file, err := requireWorkspaceConfigFile(dir, workspace.ID)
	if err != nil {
		return err
	}
	committed, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	if committed.UID != workspace.UID {
		return fmt.Errorf("workspace %s was recreated with a different uid", workspace.ID)
	}
	committed.SSHAgentKeys = append([]string(nil), keys...)
	committed.SSHAgentKeysSource = source
	return writeJSONFile(file, committed, 0o644)
}
