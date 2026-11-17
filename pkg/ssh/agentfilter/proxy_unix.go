//go:build !windows

package agentfilter

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"golang.org/x/crypto/ssh/agent"
)

const idleGrace = 5 * time.Second

type proxyInfo struct {
	Upstream string   `json:"upstream"`
	Keys     []string `json:"keys"`
}

func SocketPath(scope string, keys []string) (string, error) {
	normalized, err := Normalize(keys)
	if err != nil {
		return "", err
	}
	if len(normalized) == 0 {
		return "", nil
	}
	hash := sha256.Sum256([]byte(scope + "\x00" + strings.Join(normalized, "\x00")))
	dir := filepath.Join("/tmp", "devsy-agent-filter-"+strconv.Itoa(os.Getuid()))
	socket := filepath.Join(dir, hex.EncodeToString(hash[:16])+".sock")
	if len(socket) >= 104 {
		return "", errors.New("SSH agent filter socket path is too long")
	}
	return socket, nil
}

// Acquire keeps an otherwise idle proxy alive for this SSH/IDE connection.
func Acquire(ctx context.Context, socket, upstream string, keys []string) (io.Closer, error) {
	if upstream == "" {
		return nil, errors.New(
			"SSH agent key policy requires a running local agent (SSH_AUTH_SOCK)",
		)
	}
	if err := privateDirectory(filepath.Dir(socket)); err != nil {
		return nil, err
	}
	startup := flock.New(socket + ".start.lock")
	ok, err := startup.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("could not lock SSH agent filter startup")
	}
	defer func() { _ = startup.Unlock() }()
	if lease, err := connectProxy(socket, upstream, keys); err == nil {
		return lease, nil
	}
	if err := startAvailableProxy(socket, upstream, keys); err != nil {
		return nil, err
	}
	return waitForProxy(ctx, socket, upstream, keys)
}

func Serve(ctx context.Context, socket, upstream string, keys []string) error {
	normalized, err := Normalize(keys)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return errors.New("empty SSH agent filter policy")
	}
	if err := privateDirectory(filepath.Dir(socket)); err != nil {
		return err
	}
	owner := flock.New(socket + ".owner.lock")
	acquired, err := owner.TryLock()
	if err != nil {
		return err
	}
	if !acquired {
		return errors.New("SSH agent filter is already running")
	}
	defer func() { _ = owner.Unlock() }()
	listener, err := listenProxy(socket, upstream, normalized)
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close(); _ = os.Remove(socket + ".json") }()
	server := &proxyServer{
		listener: listener,
		upstream: upstream,
		keys:     normalized,
		lastIdle: time.Now(),
	}
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	return server.run(ctx)
}

func startAvailableProxy(socket, upstream string, keys []string) error {
	owner := flock.New(socket + ".owner.lock")
	available, err := owner.TryLock()
	if err != nil {
		return err
	}
	if !available {
		return errors.New(
			"SSH agent filter is using another local agent; close existing connections and retry",
		)
	}
	_ = owner.Unlock()
	return launchProxy(socket, upstream, keys)
}

func waitForProxy(ctx context.Context, socket, upstream string, keys []string) (io.Closer, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	for {
		if lease, err := connectProxy(socket, upstream, keys); err == nil {
			return lease, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			return nil, errors.New("SSH agent filter failed to start")
		case <-ticker.C:
		}
	}
}

func listenProxy(socket, upstream string, keys []string) (listener net.Listener, resultErr error) {
	if err := removeStaleSocket(socket); err != nil {
		return nil, err
	}
	probe, err := net.DialTimeout("unix", upstream, time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to original SSH agent: %w", err)
	}
	_ = probe.Close()
	listener, err = net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			_ = listener.Close()
			_ = os.Remove(socket + ".json")
		}
	}()
	if err := os.Chmod(socket, 0o600); err != nil {
		return nil, err
	}
	data, err := json.Marshal(proxyInfo{Upstream: upstream, Keys: keys})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(socket+".json", data, 0o600); err != nil {
		return nil, err
	}
	return listener, nil
}

type proxyServer struct {
	mu       sync.Mutex
	active   int
	lastIdle time.Time
	listener net.Listener
	ctx      context.Context
	upstream string
	keys     []string
}

func (s *proxyServer) handle(conn net.Conn) {
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		s.active--
		if s.active == 0 {
			s.lastIdle = time.Now()
		}
		s.mu.Unlock()
	}()
	source, err := net.DialTimeout("unix", s.upstream, time.Second)
	if err != nil {
		return
	}
	defer func() { _ = source.Close() }()
	stop := context.AfterFunc(s.ctx, func() { _ = conn.Close(); _ = source.Close() })
	defer stop()
	filtered, err := New(agent.NewClient(source), s.keys)
	if err != nil {
		return
	}
	_ = agent.ServeAgent(filtered, conn)
}

func (s *proxyServer) run(ctx context.Context) error {
	s.ctx = ctx
	for {
		unix := s.listener.(*net.UnixListener)
		_ = unix.SetDeadline(time.Now().Add(100 * time.Millisecond))
		conn, err := unix.Accept()
		if err != nil {
			if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
				return nil
			}
			s.mu.Lock()
			idle := s.active == 0 && time.Since(s.lastIdle) >= idleGrace
			s.mu.Unlock()
			if idle {
				return nil
			}
			continue
		}
		s.mu.Lock()
		s.active++
		s.mu.Unlock()
		go s.handle(conn)
	}
}

func privateDirectory(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode().Perm() != 0o700 ||
		int64(stat.Uid) != int64(os.Getuid()) {
		return errors.New(
			"SSH agent filter directory must be owned by the current user with mode 0700",
		)
	}
	return nil
}

func removeStaleSocket(socket string) error {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("SSH agent filter path is not a socket")
	}
	return os.Remove(socket)
}

func connectProxy(socket, upstream string, keys []string) (net.Conn, error) {
	// #nosec G304 -- socket is derived from the private workspace policy scope.
	data, err := os.ReadFile(socket + ".json")
	if err != nil {
		return nil, err
	}
	var info proxyInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, err
	}
	expected, err := Normalize(keys)
	if err != nil {
		return nil, err
	}
	if info.Upstream != upstream ||
		strings.Join(info.Keys, "\x00") != strings.Join(expected, "\x00") {
		return nil, errors.New("SSH agent filter policy or upstream differs")
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := agent.NewClient(conn).List(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func launchProxy(socket, upstream string, keys []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"internal", "ssh-agent-filter", "--socket", socket, "--upstream", upstream}
	for _, key := range keys {
		args = append(args, "--key", key)
	}
	//nolint:gosec // Re-execute this CLI with validated fingerprints and local socket paths.
	cmd := exec.Command(executable, args...)
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer func() { _ = null.Close() }()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = null, null, null
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// SourceSocket unwraps a local provider child that inherited the filtered socket.
func SourceSocket(socket string) string {
	if socket == "" || socket != os.Getenv(SocketEnvironment) {
		return socket
	}
	// #nosec G304 -- the caller's SSH_AUTH_SOCK already selects this local agent.
	data, err := os.ReadFile(socket + ".json")
	if err != nil {
		return socket
	}
	var info proxyInfo
	if json.Unmarshal(data, &info) != nil || info.Upstream == "" {
		return socket
	}
	return info.Upstream
}
