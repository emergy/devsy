package workspace

import (
	"context"
	"io"
	"os"

	clientpkg "github.com/devsy-org/devsy/pkg/client"
	"github.com/devsy-org/devsy/pkg/tunnel"
)

type syncSSHOptions struct {
	client clientpkg.BaseWorkspaceClient
	user   string
	home   string
}

func withSyncSSH(ctx context.Context, options syncSSHOptions, handler tunnel.Handler) error {
	return tunnel.NewManagedSSHTunnel(
		ctx,
		func(ctx context.Context, in io.Reader, out io.Writer) error {
			cmd, err := tunnel.CreateSSHCommand(
				ctx,
				options.client,
				options.user,
				[]string{"--stdio", "--log-output=raw"},
			)
			if err != nil {
				return err
			}
			if options.home != "" {
				cmd.Args = append(cmd.Args, "--home", options.home)
			}
			cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, os.Stderr
			return cmd.Run()
		},
		handler,
	)
}
