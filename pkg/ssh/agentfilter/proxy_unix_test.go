//go:build !windows

package agentfilter

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func TestProxyLeaseAndOriginalAgentIsolation(t *testing.T) {
	fixture := proxyTestSource(t)
	dir, upstream, source, keys := fixture.dir, fixture.upstream, fixture.source, fixture.keys
	socket := filepath.Join(dir, "filtered.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, socket, upstream, keys) }()
	require.Eventually(
		t,
		func() bool { _, err := os.Stat(socket + ".json"); return err == nil },
		3*time.Second,
		10*time.Millisecond,
	)
	t.Setenv(SocketEnvironment, socket)
	require.Equal(t, upstream, SourceSocket(socket))
	lease, err := Acquire(t.Context(), socket, upstream, keys)
	require.NoError(t, err)
	second, err := Acquire(t.Context(), socket, upstream, keys)
	require.NoError(t, err)
	_ = lease.Close()
	time.Sleep(idleGrace + 200*time.Millisecond)
	conn, err := net.Dial("unix", socket)
	require.NoError(t, err, "the second connection must keep the filter alive")
	filtered := agent.NewClient(conn)
	listed, err := filtered.List()
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Error(t, filtered.RemoveAll())
	original, err := source.List()
	require.NoError(t, err)
	require.Len(t, original, 1)
	_ = conn.Close()
	_ = second.Close()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(idleGrace + 3*time.Second):
		t.Fatal("idle proxy did not exit")
	}
	require.NoFileExists(t, socket)
	require.NoFileExists(t, socket+".json")
}

type proxySourceFixture struct {
	dir, upstream string
	source        agent.Agent
	keys          []string
}

func proxyTestSource(t *testing.T) proxySourceFixture {
	t.Helper()
	dir, err := os.MkdirTemp("", "agent-filter-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	upstream := filepath.Join(dir, "source.sock")
	source := agent.NewKeyring()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	require.NoError(t, source.Add(agent.AddedKey{PrivateKey: private}))
	key, err := ssh.NewPublicKey(public)
	require.NoError(t, err)
	keys := []string{ssh.FingerprintSHA256(key)}
	listener, err := net.Listen("unix", upstream)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() { defer func() { _ = conn.Close() }(); _ = agent.ServeAgent(source, conn) }()
		}
	}()

	return proxySourceFixture{dir, upstream, source, keys}
}

func TestSocketScopeAndNoFilterDefaults(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	key, err := ssh.NewPublicKey(public)
	require.NoError(t, err)
	selected := []string{ssh.FingerprintSHA256(key)}
	a, err := SocketPath("/home/a/default/nginx", selected)
	require.NoError(t, err)
	b, err := SocketPath("/home/a/k3s/nginx", selected)
	require.NoError(t, err)
	require.NotEqual(t, a, b)
	c, err := SocketPath("/home/b/default/nginx", selected)
	require.NoError(t, err)
	require.NotEqual(t, a, c)
	empty, err := SocketPath("scope", nil)
	require.NoError(t, err)
	require.Empty(t, empty)
}
