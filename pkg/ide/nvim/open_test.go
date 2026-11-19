//go:build !windows

package nvim

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/creack/pty"
	"github.com/devsy-org/devsy/pkg/config"
	sshserver "github.com/devsy-org/ssh"
	"golang.org/x/crypto/ssh"
)

func testSSHClient(t *testing.T) *ssh.Client {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &sshserver.Server{Handler: func(s sshserver.Session) {
		// #nosec G204 -- Executes the integration command in an ephemeral loopback test server.
		cmd := exec.CommandContext(s.Context(), "sh", "-c", s.RawCommand())
		stdin, err := cmd.StdinPipe()
		if err != nil {
			_ = s.Exit(1)
			return
		}
		cmd.Stdout, cmd.Stderr = s, s.Stderr()
		if err = cmd.Start(); err != nil {
			_ = s.Exit(1)
			return
		}
		go func() { _, _ = io.Copy(stdin, s); _ = stdin.Close() }()
		err = cmd.Wait()
		if err != nil {
			_ = s.Exit(1)
			return
		}
		_ = s.Exit(0)
	}}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // #nosec G106 -- Ephemeral loopback test server.
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

//nolint:cyclop,funlen // Integration scenario verifies configuration, RPC, terminal and cleanup together.
func TestRemoteUIUsesContainerConfiguration(t *testing.T) {
	binary, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("requires local Neovim")
	}
	// #nosec G204 -- Uses the local Neovim found on PATH with a fixed --version argument.
	output, err := exec.Command(binary, "--version").Output()
	if err != nil || checkVersion(output) != nil {
		t.Skip("requires Neovim 0.10+")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	folder := t.TempDir()
	marker := filepath.Join(folder, "remote-ui.txt")
	init := filepath.Join(folder, "remote-init.lua")
	// --embed must wait for UI attachment before loading this remote config.
	script := `vim.api.nvim_create_autocmd('UIEnter', {once=true, callback=function()
  vim.defer_fn(function()
    local state = {vim.fn.getcwd(), tostring(#vim.api.nvim_list_uis()), vim.env.DEVSY_NVIM_TEST}
    vim.fn.writefile(state, ` + luaQuote(marker) + `)
    vim.cmd('qa!')
  end, 150)
end})`
	if err = os.WriteFile(init, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(folder, "remote-nvim")
	// #nosec G306 -- Private executable test wrapper.
	if err = os.WriteFile(
		wrapper,
		[]byte(
			"#!/bin/sh\nexec "+shellescape.QuoteCommand(
				[]string{binary, "-u", init, "-i", "NONE"},
			)+" \"$@\"\n",
		),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	localConfig := t.TempDir()
	if err = os.MkdirAll(filepath.Join(localConfig, "nvim"), 0o700); err != nil {
		t.Fatal(err)
	}
	localMarker := filepath.Join(folder, "local-config-loaded")
	if err = os.WriteFile(
		filepath.Join(localConfig, "nvim/init.lua"),
		[]byte("vim.fn.writefile({'unexpected'}, "+luaQuote(localMarker)+")"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", localConfig)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("TERM", "xterm-256color")
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close(); _ = terminal.Close() }()
	_ = pty.Setsize(master, &pty.Winsize{Rows: 24, Cols: 80})
	go func() { _, _ = io.Copy(io.Discard, master) }()
	err = openUI(ctx, OpenParams{
		Client: testSSHClient(t),
		Folder: folder,
		Stderr: io.Discard,
		Env:    map[string]*string{"DEVSY_NVIM_TEST": new("remote environment")},
		Values: map[string]config.OptionValue{
			BinaryOption:      {Value: wrapper},
			LocalBinaryOption: {Value: binary},
		},
	}, uiStreams{terminal, terminal, terminal})
	if err != nil {
		t.Fatal(err)
	}
	// #nosec G304 -- Marker is created inside t.TempDir.
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("remote config did not run after UI attach: %v", err)
	}
	if string(data) != folder+"\n1\nremote environment\n" {
		t.Fatalf("unexpected remote state: %q", data)
	}
	if _, err = os.Stat(localMarker); !os.IsNotExist(err) {
		t.Fatal("local UI loaded local editing configuration")
	}
}

func luaQuote(value string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), "'", `\'`) + "'"
}

func TestUIConnectionCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if conn, err := acceptUI(ctx, listener, make(chan struct{})); err == nil || conn != nil {
		t.Fatal("expected cancellation before connection")
	}
}

func testTerminal(t *testing.T) *os.File {
	t.Helper()
	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = terminal.Close() })
	_ = pty.Setsize(master, &pty.Winsize{Rows: 24, Cols: 80})
	go func() { _, _ = io.Copy(io.Discard, master) }()
	return terminal
}

func localNvim(t *testing.T) string {
	t.Helper()
	binary, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("requires local Neovim")
	}
	t.Setenv("TERM", "xterm-256color")
	return binary
}

func runTestUI(ctx context.Context, t *testing.T, values map[string]config.OptionValue) error {
	t.Helper()
	terminal := testTerminal(t)
	return openUI(ctx, OpenParams{
		Client: testSSHClient(t), Folder: t.TempDir(), Values: values, Stderr: io.Discard,
	}, uiStreams{terminal, terminal, terminal})
}

func TestRemoteUIStartupFailure(t *testing.T) {
	binary := localNvim(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := runTestUI(ctx, t, map[string]config.OptionValue{
		LocalBinaryOption: {Value: binary}, BinaryOption: {Value: "/missing-devsy-test-nvim"},
	})
	if _, ok := errors.AsType[*ssh.ExitError](err); !ok {
		t.Fatalf("expected container startup error, got %v", err)
	}
}

func TestRemoteUICancellation(t *testing.T) {
	binary := localNvim(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	timer := time.AfterFunc(300*time.Millisecond, cancel)
	defer timer.Stop()
	err := runTestUI(ctx, t, map[string]config.OptionValue{LocalBinaryOption: {Value: binary}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancelled session, got %v", err)
	}
}

func TestLocalUIDiagnosticsUseSessionWriter(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "local-ui")
	// #nosec G306 -- Private executable test fixture.
	if err := os.WriteFile(
		binary,
		[]byte("#!/bin/sh\nprintf 'local UI diagnostic\\n' >&2\nexit 1\n"),
		0o700,
	); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	terminal := testTerminal(t)
	var session, console strings.Builder
	err := openUI(ctx, OpenParams{
		Client: testSSHClient(t), Folder: t.TempDir(),
		Values: map[string]config.OptionValue{LocalBinaryOption: {Value: binary}},
		Stderr: &session,
	}, uiStreams{terminal, terminal, &console})
	if err == nil {
		t.Fatal("expected UI startup failure")
	}
	if !strings.Contains(session.String(), "local UI diagnostic") {
		t.Fatalf("session log missing local UI stderr: %q", session.String())
	}
	if console.Len() != 0 {
		t.Fatalf("local UI diagnostics reached terminal: %q", console.String())
	}
}
