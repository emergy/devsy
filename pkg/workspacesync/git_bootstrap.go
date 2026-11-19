package workspacesync

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/devsy-org/devsy/pkg/provider"
)

// DiscoverGitBootstrap reads local metadata only; the clone endpoint probes the remote.
func DiscoverGitBootstrap(
	ctx context.Context,
	root, repository string,
) (*provider.GitBootstrapOptions, error) {
	if err := validateBootstrapRoot(ctx, root); err != nil {
		return nil, err
	}
	head, err := bootstrapGit(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return nil, fmt.Errorf("local repository has no commit")
	}
	branch, _ := bootstrapGit(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if repository == "" {
		remote := bootstrapRemote(ctx, root, branch)
		if remote == "" {
			return nil, fmt.Errorf("no unambiguous Git remote; set --git-bootstrap-repo")
		}
		repository, err = bootstrapGit(ctx, root, "remote", "get-url", remote)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve fetch URL")
		}
	}
	if !strings.Contains(repository, ":") || strings.HasPrefix(repository, "-") {
		return nil, fmt.Errorf("clone URL must be an explicit HTTPS, SSH or file URL")
	}
	return &provider.GitBootstrapOptions{Repository: repository, Branch: branch, Commit: head}, nil
}

func validateBootstrapRoot(ctx context.Context, root string) error {
	top, err := bootstrapGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("local source is not a Git checkout")
	}
	actual, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	top, err = filepath.EvalSymlinks(top)
	if err != nil || actual != top {
		return fmt.Errorf("local source must be the Git working tree root")
	}
	return nil
}

func bootstrapRemote(ctx context.Context, root, branch string) string {
	if branch != "" {
		remote, _ := bootstrapGit(ctx, root, "config", "--get", "branch."+branch+".remote")
		if remote != "" && remote != "." {
			return remote
		}
	}
	remotes, _ := bootstrapGit(ctx, root, "remote")
	names := strings.Fields(remotes)
	for _, name := range names {
		if name == "origin" {
			return name
		}
	}
	if len(names) == 1 {
		return names[0]
	}
	return ""
}

func bootstrapGit(ctx context.Context, root string, args ...string) (string, error) {
	// #nosec G204 -- Git arguments are separate and operate only on the selected local checkout.
	command := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	output, err := command.Output()
	return strings.TrimSpace(string(output)), err
}
