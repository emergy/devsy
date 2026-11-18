package provider

import "fmt"

// ResolveWorkspaceSync saves a first choice or an explicit override atomically.
// Later invocations keep the committed preference, including false, regardless
// of context defaults or stale copies of the workspace metadata.
func ResolveWorkspaceSync(workspace *Workspace, requested *bool, fallback bool) (bool, error) {
	unlock, err := lockWorkspacePersistence(workspace.Context, workspace.ID)
	if err != nil {
		return false, err
	}
	defer unlock()
	file, committed, err := loadWorkspaceForSync(workspace)
	if err != nil {
		return false, err
	}
	enabled := storedSyncChoice(committed.SyncEnabled, requested, fallback)
	committed.SyncEnabled = &enabled
	if err := writeJSONFile(file, committed, 0o644); err != nil {
		return false, err
	}
	workspace.SyncEnabled = &enabled
	return enabled, nil
}

func loadWorkspaceForSync(workspace *Workspace) (string, *Workspace, error) {
	dir, err := GetWorkspaceDir(workspace.Context, workspace.ID)
	if err != nil {
		return "", nil, err
	}
	file, err := requireWorkspaceConfigFile(dir, workspace.ID)
	if err != nil {
		return "", nil, err
	}
	committed, err := LoadWorkspaceConfig(workspace.Context, workspace.ID)
	if err != nil {
		return "", nil, err
	}
	if committed.UID != workspace.UID {
		return "", nil, fmt.Errorf("workspace %s was recreated with a different uid", workspace.ID)
	}
	return file, committed, nil
}

func storedSyncChoice(saved, requested *bool, fallback bool) bool {
	if requested != nil {
		return *requested
	}
	if saved != nil {
		return *saved
	}
	return fallback
}
