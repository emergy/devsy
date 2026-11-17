package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/devsy-org/devsy/cmd/flags"
	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/config"
	devconfig "github.com/devsy-org/devsy/pkg/devcontainer/config"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
	devssh "github.com/devsy-org/devsy/pkg/ssh"
	workspacepkg "github.com/devsy-org/devsy/pkg/workspace"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/moby/patternmatcher/ignorefile"
	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

type syncCmd struct {
	*flags.GlobalFlags
	background, stop, status  bool
	deletions, dryRun         bool
	initial, remotePath, user string
	excludes                  []string
	maxSize                   int64
}

type syncRun struct {
	options   *syncCmd
	workspace clientpkg.BaseWorkspaceClient
	tree      *workspacesync.Tree
	excludes  []string
	dir       string
	daemon    *workspacesync.Daemon
	previous  string
	journal   *workspacesync.Journal
}

func NewSyncCmd(global *flags.GlobalFlags) *cobra.Command {
	s := &syncCmd{GlobalFlags: global}
	cmd := &cobra.Command{
		Use:   "sync [workspace-folder|workspace-name]",
		Short: "Watch and synchronize local workspace files in both directions",
		Args:  cobra.MaximumNArgs(1),
		RunE:  func(cmd *cobra.Command, args []string) error { return s.execute(cmd.Context(), args) },
	}
	f := cmd.Flags()
	f.BoolVar(&s.background, "background", false, "Run synchronization as a detached daemon")
	f.BoolVar(&s.stop, "stop", false, "Stop the workspace's synchronization daemon")
	f.BoolVar(&s.status, "status", false, "Show the synchronization daemon's status as JSON")
	f.StringVar(
		&s.initial,
		"initial",
		"conflict",
		"Resolve initial divergent files: conflict, local, or remote",
	)
	f.BoolVar(
		&s.deletions,
		"delete",
		false,
		"Propagate file deletions after a common baseline exists",
	)
	f.BoolVar(
		&s.dryRun,
		"dry-run",
		false,
		"List planned changes once without modifying files or the baseline",
	)
	f.StringVar(
		&s.remotePath,
		"remote-path",
		"",
		"Container source directory (default: saved workspace mount or SSH working directory)",
	)
	f.StringVar(&s.user, "user", "", "Workspace user (default: saved SSH configuration)")
	f.StringArrayVar(
		&s.excludes,
		"exclude",
		nil,
		"Additional .devsyignore-style exclusion (repeatable)",
	)
	f.Int64Var(&s.maxSize, "max-file-size", workspacesync.DefaultMaxFileSize,
		"Maximum bytes per file (0 means unlimited)")
	return cmd
}

func (s *syncCmd) execute(ctx context.Context, args []string) error {
	if err := s.validate(); err != nil {
		return err
	}
	cfg, err := config.LoadConfig(s.Context, s.Provider)
	if err != nil {
		return err
	}
	client, err := workspacepkg.Get(
		ctx,
		workspacepkg.GetOptions{DevsyConfig: cfg, Args: args, Owner: s.Owner, LocalOnly: true},
	)
	if err != nil {
		return err
	}
	dir, err := provider.GetWorkspaceDir(client.Context(), client.Workspace())
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "sync")
	if s.controlling() {
		return s.control(ctx, dir)
	}
	local, err := s.sourcePaths(client)
	if err != nil {
		return err
	}
	if s.background {
		return s.detach(ctx, client, dir)
	}
	return s.run(ctx, client, local, dir)
}

func (s *syncCmd) validate() error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("workspace sync currently requires a Linux or macOS host")
	}

	if s.initial != "conflict" && s.initial != workspacesync.InitialLocal &&
		s.initial != workspacesync.InitialRemote {
		return fmt.Errorf("--initial must be conflict, local, or remote")
	}
	if s.maxSize < 0 {
		return fmt.Errorf("invalid --max-file-size")
	}
	return s.validateControl()
}

func (s *syncCmd) controlRequested() bool { return s.background || s.status || s.stop }

func (s *syncCmd) controlling() bool { return s.stop || s.status }

func (s *syncCmd) validateControl() error {
	if s.dryRun && s.controlRequested() {
		return fmt.Errorf("--dry-run cannot be combined with daemon control flags")
	}

	if s.stop && s.status || s.background && (s.stop || s.status) {
		return fmt.Errorf("--background, --stop and --status are mutually exclusive")
	}

	return nil
}

func (s *syncCmd) control(ctx context.Context, dir string) error {
	if s.stop {
		if err := workspacesync.Stop(ctx, dir); err != nil {
			return err
		}
		_, err := fmt.Fprintln(os.Stdout, "Workspace synchronization stopped")
		return err
	}
	status, err := workspacesync.Control(ctx, dir, false)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(status)
}

func (s *syncCmd) sourcePaths(client clientpkg.BaseWorkspaceClient) (string, error) {
	local := client.WorkspaceConfig().Source.LocalFolder
	if local == "" {
		return "", fmt.Errorf("sync requires a workspace created from a local folder")
	}
	local, err := filepath.Abs(local)
	if err != nil {
		return "", err
	}
	if s.remotePath == "" {
		s.remotePath = savedSyncMount(client)
	}
	return local, nil
}

func savedSyncMount(client clientpkg.BaseWorkspaceClient) string {
	result, err := provider.LoadWorkspaceResult(client.Context(), client.Workspace())
	if err != nil {
		return ""
	}
	if mount := devconfig.GetWorkspaceMount(result); mount != nil {
		return mount.Target
	}
	return ""
}

func (s *syncCmd) run(
	ctx context.Context,
	client clientpkg.BaseWorkspaceClient,
	local, dir string,
) error {
	ctx, cancel := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer cancel()
	excludes, err := syncExcludes(local, s.excludes)
	if err != nil {
		return err
	}
	tree, err := workspacesync.OpenTree(local, excludes, s.maxSize)
	if err != nil {
		return err
	}
	defer func() { _ = tree.Close() }()
	if err := s.resolveUser(client); err != nil {
		return err
	}
	d, err := workspacesync.NewDaemon(
		dir,
		workspacesync.Status{
			State:   "connecting",
			Local:   local,
			Remote:  s.remotePath,
			Delete:  s.deletions,
			Initial: s.initial,
		},
		cancel,
	)
	if err != nil {
		return err
	}
	defer d.Close()
	journal, err := workspacesync.OpenJournal(filepath.Join(dir, workspacesync.JournalName))
	if err != nil {
		return err
	}
	journal.Record("started", local, nil)
	defer func() { journal.Record("stopped", local, nil); _ = journal.Close() }()
	run := &syncRun{
		options:   s,
		workspace: client,
		tree:      tree,
		excludes:  excludes,
		dir:       dir,
		daemon:    d,
		journal:   journal,
	}
	return run.reconnect(ctx)
}

func (s *syncCmd) resolveUser(client clientpkg.BaseWorkspaceClient) error {
	if s.user != "" {
		return nil
	}
	var err error
	s.user, err = devssh.GetUser(
		client.Workspace(),
		client.Context(),
		client.WorkspaceConfig().SSHConfigPath,
		client.WorkspaceConfig().SSHConfigIncludePath,
	)
	if err != nil {
		return fmt.Errorf("resolve workspace user (or specify --user): %w", err)
	}
	return nil
}

func (r *syncRun) reconnect(ctx context.Context) error {
	for ctx.Err() == nil {
		err := r.connect(ctx)
		if ctx.Err() != nil {
			break
		}
		if r.options.dryRun {
			return err
		}
		message := "connection closed"
		if err != nil {
			message = err.Error()
		}
		r.daemon.Update("reconnecting", message, nil)
		r.journal.Record("reconnecting", "", err)
		log.Warnf("workspace sync disconnected: %s; retrying in 3s", message)
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}

func (r *syncRun) connect(ctx context.Context) error {
	return withSyncSSH(
		ctx,
		syncSSHOptions{client: r.workspace, user: r.options.user, home: r.options.DevsyHome},
		r.session,
	)
}

func (r *syncRun) session(ctx context.Context, client *ssh.Client) error {
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer func() { _ = session.Close() }()
	remote, err := r.startRemote(client, session)
	if err != nil {
		return err
	}
	r.daemon.SetRemoteRoot(remote.Root)
	baselinePath := filepath.Join(r.dir, "baseline.json")
	base, err := workspacesync.LoadBaseline(
		baselinePath,
		r.tree.RootPath(),
		r.workspace.WorkspaceConfig().UID+":"+remote.Root,
	)
	if err != nil {
		return err
	}
	base.RemoteUser = r.options.user
	reconciler := &workspacesync.Reconciler{
		Base:     base,
		Initial:  r.options.initial,
		Delete:   r.options.deletions,
		OnChange: r.recordChange,
	}
	if r.options.dryRun {
		return syncDryRun(r.tree, remote, reconciler)
	}
	return workspacesync.Run(ctx, workspacesync.RunOptions{
		Tree:         r.tree,
		Remote:       remote,
		Reconciler:   reconciler,
		BaselinePath: baselinePath,
		Report:       r.report,
	})
}

func (r *syncRun) startRemote(
	client *ssh.Client,
	session *ssh.Session,
) (*workspacesync.Remote, error) {
	in, err := session.StdoutPipe()
	if err != nil {
		return nil, err
	}
	out, err := session.StdinPipe()
	if err != nil {
		return nil, err
	}
	session.Stderr = os.Stderr
	if err := session.Start(
		shellescape.Quote(config.ContainerDevsyHelperLocation) + " internal sync-server",
	); err != nil {
		return nil, err
	}
	abort := func() { _ = client.Close() }
	hello := workspacesync.Hello{
		Version:     workspacesync.ProtocolVersion,
		Root:        r.options.remotePath,
		Excludes:    r.excludes,
		MaxFileSize: r.options.maxSize,
	}
	remote, err := workspacesync.Connect(in, out, abort, hello)
	if err != nil {
		return nil, fmt.Errorf(
			"start remote sync server (both sides need a Devsy build with sync support): %w",
			err,
		)
	}
	return remote, nil
}

func (r *syncRun) report(conflicts []string) {
	if len(conflicts) == 0 {
		r.daemon.Update("watching", "", nil)
		if r.previous != "watching" {
			r.journal.Record("watching", r.tree.RootPath(), nil)
			log.Infof("workspace sync watching %s", r.tree.RootPath())
		}
		r.previous = "watching"
		return
	}
	r.daemon.Update(
		"conflict",
		"divergent edits or deletion without --delete; resolve files on either side",
		conflicts,
	)
	current := strings.Join(conflicts, "\n")
	if current != r.previous {
		for _, path := range conflicts {
			r.journal.Record("conflict", path, nil)
		}
		log.Warnf("workspace sync conflicts (files preserved): %q", conflicts)
	}
	r.previous = current
}

func (r *syncRun) recordChange(change workspacesync.Change) {
	operation := change.Direction
	if change.Delete {
		operation += "-delete"
	}
	r.journal.Record(operation, change.Path, nil)
}

func syncDryRun(local, remote workspacesync.Endpoint, r *workspacesync.Reconciler) error {
	r.DryRun = true
	conflicts, err := r.Reconcile(local, remote)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		Changes   []workspacesync.Change `json:"changes"`
		Conflicts []string               `json:"conflicts"`
	}{r.Changes, conflicts})
}

func syncExcludes(local string, extra []string) ([]string, error) {
	// #nosec G304 -- local is the selected workspace source folder.
	f, err := os.Open(filepath.Join(local, config.IgnoreFileName))
	if errors.Is(err, os.ErrNotExist) {
		return append([]string(nil), extra...), nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	patterns, err := ignorefile.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return append(patterns, extra...), nil
}
