package cmdinternal

import (
	"github.com/devsy-org/devsy/pkg/ssh/agentfilter"
	"github.com/spf13/cobra"
)

func NewSSHAgentFilterCmd() *cobra.Command {
	var socket, upstream string
	var keys []string
	cmd := &cobra.Command{
		Use: "ssh-agent-filter", Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return agentfilter.Serve(cmd.Context(), socket, upstream, keys)
		},
	}
	cmd.Flags().StringVar(&socket, "socket", "", "Local filtered agent socket")
	cmd.Flags().StringVar(&upstream, "upstream", "", "Original SSH agent socket")
	cmd.Flags().StringArrayVar(&keys, "key", nil, "Allowed SHA256 key fingerprint")
	return cmd
}
