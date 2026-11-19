package opener

import (
	"context"
	"io"
	"path/filepath"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/credentials"
	"github.com/devsy-org/devsy/pkg/flags/names"
	"github.com/devsy-org/devsy/pkg/gpg"
	"github.com/devsy-org/devsy/pkg/ide/nvim"
	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/provider"
	"github.com/devsy-org/devsy/pkg/tunnel"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sync/errgroup"
)

func openNvim(ctx context.Context, values map[string]config.OptionValue, p IDEParams) error {
	if err := nvim.CheckLocal(ctx, values); err != nil {
		return err
	}
	workspaceDir, err := provider.GetWorkspaceDir(p.Client.Context(), p.Client.WorkspaceConfig().ID)
	if err != nil {
		return err
	}
	return log.WithSessionLog(filepath.Join(workspaceDir, "nvim.log"), func() error {
		return openNvimSession(ctx, values, p)
	})
}

func openNvimSession(ctx context.Context, values map[string]config.OptionValue, p IDEParams) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if p.SSHAuthSockID != "" {
		go func() {
			if err := tunnel.SetupBackhaul(
				ctx,
				p.Client,
				p.SSHAuthSockID,
			); err != nil &&
				ctx.Err() == nil {
				log.Errorf("Neovim SSH agent backhaul: %v", err)
			}
		}()
	}
	if p.GPGAgentForwarding {
		if err := gpg.ForwardAgent(ctx, p.Client); err != nil {
			return err
		}
	}
	return tunnel.NewManagedSSHTunnel(ctx,
		func(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
			cmd, err := tunnel.CreateSSHCommand(ctx, p.Client, p.User, []string{
				names.Flag(names.Stdio),
				names.FlagValue(names.LogOutput, "raw"),
				names.FlagValue(names.ReuseSSHAuthSock, p.SSHAuthSockID),
			})
			if err != nil {
				return err
			}
			writer := log.Writer(log.LevelInfo)
			defer func() { _ = writer.Close() }()
			cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, writer
			return cmd.Run()
		},
		func(ctx context.Context, client *ssh.Client) error {
			return runNvim(ctx, client, values, p)
		},
	)
}

func runNvim(
	ctx context.Context,
	client *ssh.Client,
	values map[string]config.OptionValue,
	p IDEParams,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, ctx := errgroup.WithContext(ctx)
	prepared := make(chan struct{})
	group.Go(func() error {
		err := tunnel.RunPreparedServices(
			ctx,
			nvimServiceOptions(client, p),
			func(credentials.Readiness) { close(prepared) },
		)
		if ctx.Err() != nil {
			return nil
		}
		return err
	})
	writer := log.Writer(log.LevelInfo)
	defer func() { _ = writer.Close() }()
	group.Go(func() error {
		defer cancel()
		select {
		case <-prepared:
		case <-ctx.Done():
			return ctx.Err()
		}
		env := map[string]*string(nil)
		if p.Result.MergedConfig != nil {
			env = p.Result.MergedConfig.RemoteEnv
		}
		return nvim.Open(ctx, nvim.OpenParams{
			Client: client,
			Folder: p.Result.SubstitutionContext.ContainerWorkspaceFolder,
			Values: values,
			Stderr: writer,
			Env:    env,
		})
	})
	return group.Wait()
}

func nvimServiceOptions(client *ssh.Client, p IDEParams) tunnel.RunServicesOptions {
	return tunnel.RunServicesOptions{
		DevsyConfig:     p.DevsyConfig,
		ContainerClient: client,
		User:            p.User,
		Workspace:       p.Client.WorkspaceConfig(),
		ConfigureDockerCredentials: p.DevsyConfig.ContextOptionBool(
			config.ContextOptionSSHInjectDockerCredentials,
		),
		ConfigureGitCredentials: p.DevsyConfig.ContextOptionBool(
			config.ContextOptionSSHInjectGitCredentials,
		),
		ConfigureGitHubCredentials: p.DevsyConfig.ContextOptionBool(
			config.ContextOptionGitHubCLIForwarding,
		),
		ConfigureGitSSHSignatureHelper: p.DevsyConfig.ContextOptionBool(
			config.ContextOptionGitSSHSignatureForwarding,
		),
		GitSSHSigningKey: p.GitSSHSigningKey,
	}
}
