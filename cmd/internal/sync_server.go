package cmdinternal

import (
	"os"

	"github.com/devsy-org/devsy/pkg/workspacesync"
	"github.com/spf13/cobra"
)

func NewSyncServerCmd() *cobra.Command {
	return &cobra.Command{
		Use: "sync-server", Hidden: true, Args: cobra.NoArgs,
		Short: "Serve workspace file synchronization over an authenticated stream",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return workspacesync.Serve(cmd.Context(), os.Stdin, os.Stdout)
		},
	}
}
