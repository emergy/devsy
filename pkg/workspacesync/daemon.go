package workspacesync

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gofrs/flock"
)

type Status struct {
	ProtocolVersion int       `json:"protocolVersion"`
	Delete          bool      `json:"delete"`
	Initial         string    `json:"initial,omitempty"`
	PID             int       `json:"pid"`
	State           string    `json:"state"`
	Local           string    `json:"local"`
	Remote          string    `json:"remote"`
	LastSync        time.Time `json:"lastSync,omitzero"`
	Error           string    `json:"error,omitempty"`
	Conflicts       []string  `json:"conflicts,omitempty"`
}

type controlAddress struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

// Daemon owns a per-workspace process lock and a token-protected local control
// endpoint. Stop never signals a PID read from a potentially stale state file.
type Daemon struct {
	mu       sync.Mutex
	status   Status
	server   *http.Server
	listener net.Listener
	lock     *flock.Flock
	file     string
}

func NewDaemon(dir string, status Status, cancel context.CancelFunc) (*Daemon, error) {
	lock, err := daemonLock(dir)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	d := &Daemon{status: status, listener: ln, lock: lock, file: filepath.Join(dir, "control.json")}
	d.status.PID = os.Getpid()
	d.status.ProtocolVersion = ProtocolVersion
	control := controlAddress{Address: ln.Addr().String(), Token: fmt.Sprintf("%x", randomBytes())}
	if err := writeControl(d.file, control); err != nil {
		_ = ln.Close()
		_ = lock.Unlock()
		return nil, err
	}
	d.server = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler:           d.handler(control.Token, cancel),
	}
	go func() { _ = d.server.Serve(ln) }()
	return d, nil
}

func daemonLock(dir string) (*flock.Flock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "daemon.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !locked {
		_ = lock.Close()
		return nil, fmt.Errorf("workspace synchronization is already running")
	}
	return lock, nil
}

func writeControl(file string, address controlAddress) error {
	data, err := json.Marshal(address)
	if err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o600)
}

func (d *Daemon) Update(state, message string, conflicts []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.State, d.status.Error, d.status.Conflicts = state, message, append(
		[]string(nil),
		conflicts...)
	if state == "watching" || state == "conflict" {
		d.status.LastSync = time.Now()
	}
}

func (d *Daemon) Close() {
	_ = d.server.Close()
	_ = os.Remove(d.file)
	_ = d.lock.Unlock()
}

func (d *Daemon) SetRemoteRoot(root string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status.Remote = root
}

func (d *Daemon) handler(token string, cancel context.CancelFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare(
			[]byte(r.Header.Get("Authorization")),
			[]byte("Bearer "+token),
		) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			d.mu.Lock()
			status := d.status
			d.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(status)
		case r.Method == http.MethodPost && r.URL.Path == "/stop":
			w.WriteHeader(http.StatusAccepted)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			cancel()
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func Control(ctx context.Context, dir string, stop bool) (Status, error) {
	address, err := readControl(dir)
	if err != nil {
		return Status{}, err
	}
	method, endpoint := http.MethodGet, "/status"
	if stop {
		method, endpoint = http.MethodPost, "/stop"
	}
	req, err := http.NewRequestWithContext(
		ctx,
		method,
		"http://"+address.Address+endpoint,
		bytes.NewReader(nil),
	)
	if err != nil {
		return Status{}, err
	}
	req.Header.Set("Authorization", "Bearer "+address.Token)
	return requestControl(req, stop)
}

func readControl(dir string) (controlAddress, error) {
	// #nosec G304 -- dir is the private workspace sync state directory.
	data, err := os.ReadFile(filepath.Join(dir, "control.json"))
	if err != nil {
		return controlAddress{}, fmt.Errorf("no running workspace sync: %w", err)
	}
	var address controlAddress
	if err := json.Unmarshal(data, &address); err != nil {
		return address, err
	}
	host, _, err := net.SplitHostPort(address.Address)
	if err != nil || host != "127.0.0.1" {
		return address, fmt.Errorf("invalid sync control address")
	}
	return address, nil
}

func requestControl(req *http.Request, stop bool) (Status, error) {
	client := &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		return Status{}, fmt.Errorf("workspace sync is not reachable: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusAccepted {
		return Status{}, fmt.Errorf("sync control returned %s", res.Status)
	}
	var status Status
	if !stop {
		err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&status)
	}
	return status, err
}

// Stop waits for the daemon's lock to be released before allowing teardown.
// Missing directories and stale control files do not require a running process.
func Stop(ctx context.Context, dir string) error {
	exists, err := syncDirectoryExists(dir)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return waitForDaemonStop(ctx, dir)
}

func waitForDaemonStop(ctx context.Context, dir string) error {
	lock := flock.New(filepath.Join(dir, "daemon.lock"))
	defer func() { _ = lock.Close() }()
	for {
		locked, err := lock.TryLock()
		if err != nil {
			return err
		}
		if locked {
			return lock.Unlock()
		}
		if _, err := Control(ctx, dir, true); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for workspace sync shutdown: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func syncDirectoryExists(dir string) (bool, error) {
	_, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
