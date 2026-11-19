package provider

// GitBootstrapDefaults holds context preferences for a new workspace.
type GitBootstrapDefaults struct {
	Enabled    bool
	Repository string
}

// ResolveGitBootstrap persists the first choice or an explicit override.
func ResolveGitBootstrap(
	workspace *Workspace,
	requested *bool,
	repository *string,
	defaults GitBootstrapDefaults,
) error {
	unlock, err := lockWorkspacePersistence(workspace.Context, workspace.ID)
	if err != nil {
		return err
	}
	defer unlock()
	file, committed, err := loadWorkspaceForSync(workspace)
	if err != nil {
		return err
	}
	enabled := storedSyncChoice(committed.GitBootstrapEnabled, requested, defaults.Enabled)
	repo := defaults.Repository
	if committed.GitBootstrapRepo != nil {
		repo = *committed.GitBootstrapRepo
	}
	if repository != nil {
		repo = *repository
	}
	committed.GitBootstrapEnabled, committed.GitBootstrapRepo = &enabled, &repo
	if err := writeJSONFile(file, committed, 0o644); err != nil {
		return err
	}
	workspace.GitBootstrapEnabled, workspace.GitBootstrapRepo = &enabled, &repo
	return nil
}
