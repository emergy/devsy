package nvim

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"time"

	"github.com/devsy-org/devsy/pkg/config"
	"github.com/devsy-org/devsy/pkg/terminal"
	"golang.org/x/crypto/ssh"
)

// CheckLocal verifies the terminal UI without reading local configuration.
func CheckLocal(ctx context.Context, values map[string]config.OptionValue) error {
	if terminal.Attached(os.Stdin, os.Stdout) != nil {
		return fmt.Errorf(
			"neovim requires an interactive terminal; run devsy workspace up <workspace> --ide nvim " +
				"from a terminal, or use --ide-launch=headless",
		)
	}
	binary := Options.GetValue(values, LocalBinaryOption)
	// #nosec G204 -- The local editor executable is explicitly selected by the user.
	output, err := exec.CommandContext(ctx, binary, "--version").CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"local Neovim %q is unavailable; install Neovim 0.10 or newer: %w",
			binary,
			err,
		)
	}
	return checkVersion(output)
}

type OpenParams struct {
	Client *ssh.Client
	Folder string
	Values map[string]config.OptionValue
	Stderr io.Writer
	Env    map[string]*string
}

// Open bridges the local remote-ui client to nvim --embed over an SSH session.
// Only the local UI needs a PTY. RPC never listens on a container TCP port.
func Open(ctx context.Context, p OpenParams) error {
	return openUI(ctx, p, uiStreams{os.Stdin, os.Stdout, os.Stderr})
}

type uiStreams struct {
	stdin  *os.File
	stdout *os.File
	stderr io.Writer
}

func openUI(ctx context.Context, p OpenParams, streams uiStreams) error {
	if p.Stderr != nil {
		streams.stderr = p.Stderr
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	session, err := p.Client.NewSession()
	if err != nil {
		return err
	}
	defer func() {
		_ = session.Signal(ssh.SIGTERM)
		_ = session.Close()
	}()
	// Register the restore with Devsy so forced CLI shutdown restores the TUI too.
	restore, err := terminal.EnterRaw(streams.stdin, streams.stdout)
	if err != nil {
		return err
	}
	defer restore()
	ui, err := startLocalUI(ctx, listener.Addr().String(), p.Values, streams)
	if err != nil {
		return err
	}
	defer func() { cancel(); <-ui.done }()
	conn, err := acceptUI(ctx, listener, ui.done)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = listener.Close()
	session.Stdin, session.Stdout, session.Stderr = conn, conn, p.Stderr
	if err = session.Start(serverCommand(p)); err != nil {
		return fmt.Errorf("start container Neovim: %w", err)
	}
	remoteDone := make(chan error, 1)
	go func() { remoteDone <- session.Wait() }()
	return waitEditor(ctx, conn, editorResult{ui.done, &ui.err, remoteDone})
}

type editorResult struct {
	uiDone     <-chan struct{}
	uiErr      *error
	remoteDone <-chan error
}

func waitEditor(ctx context.Context, conn net.Conn, result editorResult) error {
	select {
	case <-result.uiDone:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return *result.uiErr
	case err := <-result.remoteDone:
		_ = conn.Close()
		if err != nil {
			return fmt.Errorf("container Neovim: %w", err)
		}
		return waitLocalUI(ctx, result)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func acceptUI(
	ctx context.Context,
	listener net.Listener,
	uiDone <-chan struct{},
) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	accepted := make(chan result)
	go func() {
		conn, err := listener.Accept()
		select {
		case accepted <- result{conn, err}:
		case <-ctx.Done():
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case r := <-accepted:
		return r.conn, r.err
	case <-uiDone:
		return nil, fmt.Errorf("local Neovim exited before connecting")
	case <-timer.C:
		return nil, fmt.Errorf("local Neovim did not connect within 10 seconds")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func waitLocalUI(ctx context.Context, result editorResult) error {
	select {
	case <-result.uiDone:
		return *result.uiErr
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(2 * time.Second):
		return nil
	}
}

type localUI struct {
	done chan struct{}
	err  error
}

func startLocalUI(
	ctx context.Context,
	endpoint string,
	values map[string]config.OptionValue,
	streams uiStreams,
) (*localUI, error) {
	// #nosec G204 -- LOCAL_BINARY is selected by the user and arguments are separate.
	cmd := exec.CommandContext(
		ctx,
		Options.GetValue(values, LocalBinaryOption),
		"--server",
		endpoint,
		"--remote-ui",
	)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams.stdin, streams.stdout, streams.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start local Neovim UI: %w", err)
	}
	ui := &localUI{done: make(chan struct{})}
	go func() { ui.err = cmd.Wait(); close(ui.done) }()
	return ui, nil
}
