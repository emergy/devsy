//go:build !windows

package agentfilter

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestNativeOpenSSHUnrestrictedAndSelectedForwarding(t *testing.T) {
	binary, err := exec.LookPath("ssh")
	if err != nil {
		t.Skip("OpenSSH is not installed")
	}
	fixture := proxyTestSource(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	require.NoError(t, fixture.source.Add(agent.AddedKey{PrivateKey: private}))
	hidden, err := ssh.NewPublicKey(public)
	require.NoError(t, err)
	socket := filepath.Join(fixture.dir, "selected.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan error, 1)
	go func() { ready <- Serve(ctx, socket, fixture.upstream, fixture.keys) }()
	require.Eventually(
		t,
		func() bool { _, err := os.Stat(socket + ".json"); return err == nil },
		3*time.Second,
		10*time.Millisecond,
	)
	lease, err := Acquire(t.Context(), socket, fixture.upstream, fixture.keys)
	require.NoError(t, err)
	defer func() { _ = lease.Close(); cancel(); <-ready }()
	for _, selected := range []bool{false, true} {
		t.Run(fmt.Sprintf("filtered=%t", selected), func(t *testing.T) {
			forwarding := "yes"
			if selected {
				forwarding = socket
			}
			result, command := nativeAgentConnection(
				t,
				nativeAgentCase{
					binary:     binary,
					forwarding: forwarding,
					upstream:   fixture.upstream,
					hidden:     hidden,
				},
			)
			expected := 2
			if selected {
				expected = 1
			}
			require.Equal(t, expected, result.count)
			require.Equal(t, selected, result.denied)
			require.NoError(t, command)
		})
	}
}

type nativeAgentCase struct {
	binary, forwarding, upstream string
	hidden                       ssh.PublicKey
}
type nativeAgentResult struct {
	count  int
	denied bool
	err    error
}

func nativeAgentConnection(t *testing.T, params nativeAgentCase) (nativeAgentResult, error) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(private)
	require.NoError(t, err)
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	done := make(chan nativeAgentResult, 1)
	go func() { done <- serveNativeAgent(listener, config, params.hidden) }()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "config")
	text := fmt.Sprintf(
		"Host target\n HostName %s\n Port %s\n User dev\n StrictHostKeyChecking no\n"+
			" UserKnownHostsFile /dev/null\n ForwardAgent %s\n",
		host,
		port,
		params.forwarding,
	)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(
		ctx,
		params.binary,
		"-q",
		"-F",
		path,
		"target",
		"true",
	) // #nosec G204 -- test SSH client and generated config.
	command.Env = append(os.Environ(), "SSH_AUTH_SOCK="+params.upstream)
	output, runErr := command.CombinedOutput()
	select {
	case result := <-done:
		require.NoError(t, result.err, string(output))
		return result, runErr
	case <-ctx.Done():
		t.Fatal("OpenSSH forwarding did not finish")
		return nativeAgentResult{}, ctx.Err()
	}
}

func serveNativeAgent(
	listener net.Listener,
	config *ssh.ServerConfig,
	hidden ssh.PublicKey,
) nativeAgentResult {
	conn, err := listener.Accept()
	if err != nil {
		return nativeAgentResult{err: err}
	}
	defer func() { _ = conn.Close() }()
	client, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return nativeAgentResult{err: err}
	}
	defer func() { _ = client.Close() }()
	go ssh.DiscardRequests(requests)
	for incoming := range channels {
		if incoming.ChannelType() != "session" {
			_ = incoming.Reject(ssh.UnknownChannelType, "session required")
			continue
		}
		channel, requests, err := incoming.Accept()
		if err != nil {
			return nativeAgentResult{err: err}
		}
		defer func() { _ = channel.Close() }()
		for request := range requests {
			_ = request.Reply(true, nil)
			if request.Type != "exec" {
				continue
			}
			result := inspectForwardedAgent(client, hidden)
			_, _ = channel.SendRequest(
				"exit-status",
				false,
				ssh.Marshal(struct{ Status uint32 }{0}),
			)
			// Let OpenSSH acknowledge session closure before closing the transport.
			_ = channel.Close()
			for range requests {
			}
			return result
		}
	}
	return nativeAgentResult{err: fmt.Errorf("no exec session")}
}

func inspectForwardedAgent(client *ssh.ServerConn, hidden ssh.PublicKey) nativeAgentResult {
	channel, requests, err := client.OpenChannel("auth-agent@openssh.com", nil)
	if err != nil {
		return nativeAgentResult{err: err}
	}
	defer func() { _ = channel.Close() }()
	go ssh.DiscardRequests(requests)
	forwarded := agent.NewClient(channel)
	keys, err := forwarded.List()
	if err != nil {
		return nativeAgentResult{err: err}
	}
	_, signErr := forwarded.Sign(hidden, []byte("known but unlisted key"))
	result := nativeAgentResult{count: len(keys), denied: signErr != nil}
	if len(keys) > 0 {
		key, err := ssh.ParsePublicKey(keys[0].Blob)
		if err != nil {
			return nativeAgentResult{err: err}
		}
		signature, err := forwarded.Sign(key, []byte("allowed"))
		if err != nil {
			return nativeAgentResult{err: err}
		}
		result.err = key.Verify([]byte("allowed"), signature)
	}
	return result
}
