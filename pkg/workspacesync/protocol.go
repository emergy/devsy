package workspacesync

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

const (
	ProtocolVersion = 2
	maxFrameSize    = 8 << 20
	opChanged       = "changed"
	opApply         = "apply"
	opRead          = "read"
	opScan          = "scan"
)

// Hello is sent only over the workspace's authenticated SSH session.
type Hello struct {
	Version     int      `json:"version"`
	Root        string   `json:"root"`
	Excludes    []string `json:"excludes"`
	MaxFileSize int64    `json:"maxFileSize"`
}

type request struct {
	Op       string `json:"op"`
	Path     string `json:"path,omitempty"`
	Expected Entry  `json:"expected,omitzero"`
	File     File   `json:"file,omitzero"`
}

type response struct {
	Root     string   `json:"root,omitempty"`
	Error    string   `json:"error,omitempty"`
	Changed  bool     `json:"changed,omitempty"`
	Retry    bool     `json:"retry,omitempty"`
	Snapshot Snapshot `json:"snapshot,omitempty"`
	File     File     `json:"file,omitzero"`
}

func writeFrame(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if int64(len(data)) > maxFrameSize {
		return fmt.Errorf("sync message exceeds size limit")
	}
	// #nosec G115 -- len(data) is bounded by maxFrameSize, below uint32 maximum.
	if err := binary.Write(w, binary.BigEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err = io.Copy(w, bytes.NewReader(data))
	return err
}

func readFrame(r io.Reader, value any) error {
	var size uint32
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return err
	}
	if size == 0 || int64(size) > maxFrameSize {
		return fmt.Errorf("invalid sync message size %d", size)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// Serve watches and serves one root until the SSH session closes. It never
// follows symlinks to transfer their targets and never opens a network listener.
func Serve(ctx context.Context, in io.Reader, out io.Writer) (result error) {
	var hello Hello
	if err := readFrame(in, &hello); err != nil {
		return err
	}
	tree, err := serverTree(hello)
	if err != nil {
		_ = writeFrame(out, response{Error: err.Error()})
		return err
	}
	defer func() { _ = tree.Close() }()
	lock, err := lockRemoteRoot(tree)
	if err != nil {
		_ = writeFrame(out, response{Error: err.Error()})
		return err
	}
	defer func() { _ = lock.Unlock() }()
	journal, err := openRemoteJournal(tree)
	if err != nil {
		_ = writeFrame(out, response{Error: err.Error()})
		return err
	}
	journal.Record("connected", tree.RootPath(), nil)
	defer func() { journal.Record("disconnected", tree.RootPath(), result); _ = journal.Close() }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed, failures, err := tree.Watch(ctx)
	if err != nil {
		_ = writeFrame(out, response{Error: err.Error()})
		return err
	}
	if err := writeFrame(out, response{Root: tree.RootPath()}); err != nil {
		return err
	}
	server := &syncServer{tree: tree, changed: changed, failures: failures, journal: journal}
	return server.serve(in, out)
}

type syncServer struct {
	tree     *Tree
	changed  <-chan struct{}
	failures <-chan error
	journal  *Journal
}

func serverTree(hello Hello) (*Tree, error) {
	if hello.Version != ProtocolVersion {
		return nil, fmt.Errorf("unsupported sync protocol version %d", hello.Version)
	}
	root, err := serverRoot(hello.Root)
	if err != nil {
		return nil, err
	}
	return OpenTree(root, hello.Excludes, hello.MaxFileSize)
}

func serverRoot(root string) (string, error) {
	if root != "" {
		if !filepath.IsAbs(root) {
			return "", fmt.Errorf("remote sync root must be absolute")
		}
		return root, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	current, err := user.Current()
	if err != nil {
		return "", err
	}
	if cwd == current.HomeDir || cwd == "/" {
		return "", fmt.Errorf("SSH session has no project working directory; specify --remote-path")
	}
	return cwd, nil
}

func (s *syncServer) serve(in io.Reader, out io.Writer) error {
	for {
		var req request
		if err := readFrame(in, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if err := s.watcherFailure(); err != nil {
			_ = writeFrame(out, response{Error: err.Error()})
			return err
		}
		if req.Op == opRead {
			if err := s.sendFile(out, req); err != nil {
				return err
			}
			continue
		}
		if req.Op == opApply && req.File.Entry.Kind == fileKind {
			if err := s.receiveFile(in, out, req); err != nil {
				return err
			}
			continue
		}
		res, err := s.dispatch(req)
		s.recordRequest(req, err)
		if err != nil {
			res.Error, res.Retry = err.Error(), errors.Is(err, ErrChanged)
		}
		if err := writeFrame(out, res); err != nil {
			return err
		}
	}
}

func openRemoteJournal(tree *Tree) (*Journal, error) {
	path, err := RemoteJournalPath(tree.RootPath())
	if err != nil {
		return nil, err
	}
	return OpenJournal(path)
}

func (s *syncServer) recordRequest(req request, err error) {
	if req.Op != opRead && req.Op != opApply && err == nil {
		return
	}
	s.journal.Record(journalOperation(req), req.Path, err)
}

func journalOperation(req request) string {
	switch req.Op {
	case opApply:
		if req.File.Entry.Kind == "" {
			return "delete"
		}
		return opApply
	case opRead, opScan, opChanged:
		return req.Op
	default:
		return "protocol-error"
	}
}

func (s *syncServer) watcherFailure() error {
	select {
	case err := <-s.failures:
		if err == nil {
			return fmt.Errorf("file watcher stopped")
		}
		return err
	default:
		return nil
	}
}

func (s *syncServer) dispatch(req request) (response, error) {
	res := response{}
	var err error
	switch req.Op {
	case opChanged:
		select {
		case <-s.changed:
			res.Changed = true
		default:
		}
	case opScan:
		res.Snapshot, err = s.tree.Scan()
	case opRead:
		res.File, err = s.tree.Read(req.Path, req.Expected)
	case opApply:
		err = s.tree.Apply(req.Path, req.Expected, req.File)
	default:
		err = fmt.Errorf("unknown sync operation")
	}
	return res, err
}

// Remote serializes requests on a dedicated SSH session. Abort must unblock all
// stream operations; each request has a deadline even on a stalled connection.
type Remote struct {
	Root  string
	in    io.Reader
	out   io.Writer
	abort func()
}

func Connect(in io.Reader, out io.Writer, abort func(), hello Hello) (*Remote, error) {
	r := &Remote{in: in, out: out, abort: abort}
	timer := time.AfterFunc(30*time.Second, abort)
	defer timer.Stop()
	if err := writeFrame(out, hello); err != nil {
		return nil, err
	}
	var res response
	if err := readFrame(in, &res); err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	r.Root = res.Root
	return r, nil
}

func (r *Remote) Changed() (bool, error) {
	res, err := r.call(request{Op: opChanged})
	return res.Changed, err
}

func (r *Remote) Scan() (Snapshot, error) {
	res, err := r.call(request{Op: opScan})
	return res.Snapshot, err
}

func (r *Remote) Read(name string, expected Entry) (File, error) {
	res, err := r.call(request{Op: opRead, Path: name, Expected: expected})
	if err != nil || res.File.Entry.Kind != fileKind {
		return res.File, err
	}
	res.File.Reader = newChunkReader(r.in, r.abort)
	return res.File, nil
}

func (r *Remote) Apply(name string, expected Entry, file File) error {
	if file.Entry.Kind != fileKind {
		_, err := r.call(request{Op: opApply, Path: name, Expected: expected, File: file})
		return err
	}
	return r.sendFile(name, expected, file)
}

func (r *Remote) call(req request) (response, error) {
	timeout := 30 * time.Second
	if req.Op != opChanged {
		timeout = 2 * time.Minute
	}
	timer := time.AfterFunc(timeout, r.abort)
	defer timer.Stop()
	if err := writeFrame(r.out, req); err != nil {
		return response{}, err
	}
	var res response
	if err := readFrame(r.in, &res); err != nil {
		return res, err
	}
	if res.Error != "" {
		if res.Retry {
			return res, fmt.Errorf("%s: %w", res.Error, ErrChanged)
		}
		return res, errors.New(res.Error)
	}
	return res, nil
}
