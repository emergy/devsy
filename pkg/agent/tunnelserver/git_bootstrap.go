package tunnelserver

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/devsy-org/devsy/pkg/agent/tunnel"
	"github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/extract"
	"github.com/devsy-org/devsy/pkg/workspacesync"
)

type BootstrapRequest struct {
	Mount  string `json:"mount"`
	Commit string `json:"commit"`
	Branch string `json:"branch"`
	Root   string `json:"root"`
}

func (t *tunnelServer) BootstrapWorkspace(stream tunnel.Tunnel_BootstrapWorkspaceServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	var request BootstrapRequest
	if err := json.Unmarshal(first.Content, &request); err != nil {
		return err
	}
	mount, err := t.validateBootstrapRequest(stream, request)
	if err != nil {
		return err
	}
	if err := runBootstrapMirror(stream, mount, request); err != nil {
		return err
	}
	_, err = t.validateBootstrapRequest(stream, request)
	return err
}

func (t *tunnelServer) validateBootstrapRequest(
	stream tunnel.Tunnel_BootstrapWorkspaceServer,
	request BootstrapRequest,
) (*config.Mount, error) {
	mount := t.workspaceMount
	if t.platformStreamBlocked() || mount == nil || mount.String() != request.Mount ||
		!t.gitBootstrapAllowed() {
		return nil, fmt.Errorf("git bootstrap workspace transfer is not authorized")
	}
	plan, err := workspacesync.DiscoverGitBootstrap(
		stream.Context(),
		mount.Source,
		"file:///unused",
	)
	if err != nil || plan.Commit != request.Commit || plan.Branch != request.Branch {
		return nil, fmt.Errorf("local Git HEAD changed during bootstrap")
	}
	return mount, nil
}

func (t *tunnelServer) gitBootstrapAllowed() bool {
	return t.workspace != nil && t.workspace.GitBootstrapEnabled != nil &&
		*t.workspace.GitBootstrapEnabled
}

func runBootstrapMirror(
	stream tunnel.Tunnel_BootstrapWorkspaceServer,
	mount *config.Mount,
	request BootstrapRequest,
) error {
	policy, err := loadWorkspaceIgnore(mount.Source)
	if err != nil {
		return err
	}
	local, err := workspacesync.OpenTree(mount.Source, policy.patterns, 0)
	if err != nil {
		return err
	}
	defer func() { _ = local.Close() }()
	bytes := &tunnel.ChunkStream{Stream: stream}
	remote, err := workspacesync.Connect(bytes, bytes, func() {}, workspacesync.Hello{
		Version: workspacesync.ProtocolVersion, Root: request.Root, Excludes: policy.patterns,
	})
	if err != nil {
		return err
	}
	reconciler := &workspacesync.Reconciler{
		Base:          &workspacesync.Baseline{Entries: workspacesync.Snapshot{}},
		InitialMirror: true, Delete: true,
	}
	conflicts, err := reconciler.Reconcile(local, remote)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("bootstrap encountered %d changing paths", len(conflicts))
	}
	return nil
}

func (t *tunnelServer) bootstrapConfigOptions(
	mount *config.Mount,
	opts extract.TarOptions,
) (extract.TarOptions, error) {
	if t.workspaceMount == nil || mount.String() != t.workspaceMount.String() ||
		!t.gitBootstrapAllowed() {
		return opts, fmt.Errorf("git bootstrap configuration transfer is not authorized")
	}
	opts.ScopePaths = []string{".devcontainer", ".devcontainer.json", ".devcontainer.devsy.json"}
	if selected := filepath.ToSlash(
		t.workspace.DevContainerPath,
	); selected != "" &&
		!filepath.IsAbs(selected) {
		opts.ScopePaths = append(opts.ScopePaths, filepath.ToSlash(filepath.Clean(selected)))
	}
	return opts, nil
}
