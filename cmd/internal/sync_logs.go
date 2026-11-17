package cmdinternal

import (
	"os"

	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/spf13/cobra"
)

func NewSyncLogsCmd() *cobra.Command {
	var root string
	var follow bool
	var limit int
	cmd := &cobra.Command{
		Use: "sync-logs", Hidden: true, Args: cobra.NoArgs,
		Short: "Read an existing remote synchronization journal",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if root == "" {
				var err error
				root, err = os.Getwd()
				if err != nil {
					return err
				}
			}
			path, err := workspacesync.RemoteJournalPath(root)
			if err != nil {
				return err
			}
			return workspacesync.ReadLog(cmd.Context(), path, workspacesync.LogOptions{
				Limit: limit, Follow: follow, Output: os.Stdout,
			})
		},
	}
	cmd.Flags().StringVar(&root, "root", "", "Project root identifying the remote journal")
	cmd.Flags().BoolVar(&follow, "follow", false, "Follow appended journal events")
	cmd.Flags().
		IntVar(&limit, "limit", workspacesync.DefaultLogLimit, "Last journal lines to print")
	return cmd
}
