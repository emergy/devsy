package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	copypkg "github.com/devsy-org/devsy/pkg/copy"
	"github.com/devsy-org/devsy/pkg/log"
)

// CloneExternalGitWorkspace stages the complete checkout before replacing any
// existing source. Recreate keeps edits; only reset replaces a completed checkout.
func CloneExternalGitWorkspace(
	ctx context.Context,
	params CloneWorkspaceParams,
	profile string,
) error {
	target := params.WorkspaceDir
	if _, err := os.Lstat(filepath.Join(target, ".git")); err == nil && !params.Options.Reset {
		log.Debug("repository already present in container; keeping checkout")
		return nil
	}
	if err := validateBootstrapTree(target, profile, params.Options.Reset); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(target, ".devsy-git-stage-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	staged := params
	staged.WorkspaceDir, staged.OverwriteContent = stage, false
	if err := CloneRepositoryForWorkspace(ctx, staged); err != nil {
		return err
	}
	if err := retainBootstrapProfile(target, stage, profile); err != nil {
		return err
	}
	return promoteGitCheckout(target, stage)
}

const bootstrapParent = ".devcontainer"

func validateBootstrapTree(target, profile string, reset bool) error {
	clean := filepath.Clean(profile)
	if filepath.IsAbs(clean) || filepath.Dir(clean) != bootstrapParent ||
		!strings.HasPrefix(filepath.Base(clean), "devsy") {
		return fmt.Errorf("invalid Git bootstrap profile %q", profile)
	}
	if err := validateBootstrapDirectories(target, clean); err != nil {
		return err
	}
	if reset {
		return nil
	}
	if err := onlyBootstrapEntry(target, bootstrapParent); err != nil {
		return err
	}
	return onlyBootstrapEntry(filepath.Join(target, bootstrapParent), filepath.Base(clean))
}

func validateBootstrapDirectories(target, profile string) error {
	for _, part := range []string{bootstrapParent, profile} {
		info, err := os.Lstat(filepath.Join(target, part))
		if err != nil {
			return fmt.Errorf("read bootstrap profile: %w", err)
		}
		if !info.IsDir() {
			return fmt.Errorf("bootstrap path %q must be a real directory", part)
		}
	}
	if _, err := os.Stat(filepath.Join(target, profile, ".devsy-imported")); err != nil {
		return fmt.Errorf("missing external Git bootstrap marker: %w", err)
	}
	return nil
}

func onlyBootstrapEntry(dir, allowed string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != allowed {
			return fmt.Errorf(
				"workspace contains %q without a completed checkout; inspect it before using --reset",
				entry.Name(),
			)
		}
	}
	return nil
}

func retainBootstrapProfile(target, stage, profile string) error {
	if _, err := os.Stat(filepath.Join(stage, ".git")); err != nil {
		return fmt.Errorf("staged clone has no Git metadata: %w", err)
	}
	if err := stagedProfileAvailable(stage, profile); err != nil {
		return err
	}
	dest := filepath.Join(stage, profile)
	if err := copypkg.Directory(filepath.Join(target, profile), dest); err != nil {
		return err
	}
	exclude := filepath.Join(stage, ".git", "info", "exclude")
	// #nosec G304 -- path is inside the newly cloned staging Git directory.
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(f, "\n/%s/\n", filepath.ToSlash(profile))
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func promoteGitCheckout(target, stage string) error {
	if err := clearCheckoutTarget(target, stage); err != nil {
		return err
	}
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	// Install .git last so an interrupted promotion is never considered complete.
	sort.SliceStable(
		entries,
		func(i, j int) bool { return entries[i].Name() != ".git" && entries[j].Name() == ".git" },
	)
	for _, entry := range entries {
		if err := os.Rename(
			filepath.Join(stage, entry.Name()),
			filepath.Join(target, entry.Name()),
		); err != nil {
			return fmt.Errorf("install checkout entry %q: %w", entry.Name(), err)
		}
	}
	return nil
}

func stagedProfileAvailable(stage, profile string) error {
	parent := filepath.Join(stage, bootstrapParent)
	info, err := os.Lstat(parent)
	if err == nil && !info.IsDir() {
		return fmt.Errorf("repository .devcontainer must be a real directory")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	_, err = os.Lstat(filepath.Join(stage, profile))
	if err == nil {
		return fmt.Errorf("repository conflicts with external bootstrap profile %q", profile)
	}
	if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func clearCheckoutTarget(target, stage string) error {
	entries, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Join(target, entry.Name()) != stage {
			if err := os.RemoveAll(filepath.Join(target, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}
