package workspace

import (
	"context"
	"path/filepath"
	"testing"

	"al.essio.dev/pkg/shellescape"
	"github.com/devsy-org/devsy/cmd/flags"
	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/stretchr/testify/require"
)

func TestSyncLogsSelectors(t *testing.T) {
	runValidateCases(t, []validateCase{
		{
			name:  "local follow",
			flags: setupLogsFlags{Source: sourceSyncLocal, Follow: true, Limit: 25},
		},
		{name: "remote tail", flags: setupLogsFlags{Source: sourceSyncRemote, Limit: 25}},
		{
			name:    "no run selector",
			flags:   setupLogsFlags{Source: sourceSyncLocal, RunID: "latest"},
			wantErr: "--source setup",
		},
		{
			name:    "limit bound",
			flags:   setupLogsFlags{Source: sourceSyncRemote, Limit: 10001},
			wantErr: "--limit",
		},
		{
			name:    "one workspace",
			flags:   setupLogsFlags{Source: sourceSyncLocal},
			args:    []string{"a", "b"},
			wantErr: "at most one",
		},
	})
	cmd := &LogsCmd{SyncUser: "emergy"}
	require.ErrorContains(t, cmd.validateSource(nil), "require --source sync-remote")
}

func TestSyncRemoteLogCommandQuotesRoot(t *testing.T) {
	root := "/project with spaces/';echo hostile;#"
	cmd := &LogsCmd{setupLogsFlags: setupLogsFlags{Follow: true, Limit: 17}}
	command := cmd.remoteSyncLogsCommand(root)
	require.Contains(t, command, "--root "+shellescape.Quote(root))
	require.Contains(t, command, "--follow")
	require.Contains(t, command, "--limit 17")
}

func TestSyncLogTargetUsesSessionUserAndRoot(t *testing.T) {
	dir := t.TempDir()
	base := &workspacesync.Baseline{
		Version:    1,
		Local:      "/local",
		Remote:     "generation:/custom source",
		RemoteUser: "custom-user",
		Entries:    workspacesync.Snapshot{},
	}
	require.NoError(t, workspacesync.SaveBaseline(filepath.Join(dir, "baseline.json"), base))
	client := &syncTestClient{workspace: &provider.Workspace{UID: "generation"}}
	cmd := &LogsCmd{GlobalFlags: &flags.GlobalFlags{}}
	root, user, err := cmd.syncLogTarget(client, dir)
	require.NoError(t, err)
	require.Equal(t, "/custom source", root)
	require.Equal(t, "custom-user", user)
	cmd.SyncRemotePath, cmd.SyncUser = "/explicit source", "explicit-user"
	root, user, err = cmd.syncLogTarget(client, dir)
	require.NoError(t, err)
	require.Equal(t, "/explicit source", root)
	require.Equal(t, "explicit-user", user)
	_, err = syncLogBaseline(dir, "another-generation")
	require.ErrorContains(t, err, "different workspace generation")
}

type stoppedSyncLogClient struct{ clientpkg.BaseWorkspaceClient }

func (stoppedSyncLogClient) Status(
	context.Context,
	clientpkg.StatusOptions,
) (clientpkg.Status, error) {
	return clientpkg.StatusStopped, nil
}

func TestSyncRemoteLogsRefuseStoppedWorkspace(t *testing.T) {
	require.ErrorContains(
		t,
		requireSyncLogContainer(t.Context(), stoppedSyncLogClient{}),
		"requires a running workspace",
	)
}
