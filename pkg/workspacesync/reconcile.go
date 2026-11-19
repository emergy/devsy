package workspacesync

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const (
	pushDirection = "push"
	pullDirection = "pull"
)

type Baseline struct {
	Version     int      `json:"version"`
	Local       string   `json:"local"`
	Remote      string   `json:"remote"`
	RemoteUser  string   `json:"remoteUser,omitempty"`
	Initialized bool     `json:"initialized"`
	Entries     Snapshot `json:"entries"`
}

type Change struct {
	Path      string `json:"path"`
	Direction string `json:"direction"`
	Delete    bool   `json:"delete,omitempty"`
}

type Reconciler struct {
	Base          *Baseline
	Initial       string
	Delete        bool
	DryRun        bool
	InitialMirror bool
	Changes       []Change
	OnChange      func(Change)
}

// Reconcile advances a path's baseline only after both endpoints agree.
// Detected conflicts leave both files untouched until the user resolves them.
func (r *Reconciler) Reconcile(local, remote Endpoint) ([]string, error) {
	r.Changes = nil
	left, err := local.Scan()
	if err != nil {
		return nil, err
	}
	right, err := remote.Scan()
	if err != nil {
		return nil, err
	}
	var conflicts []string
	for _, name := range orderedPaths(left, right, r.Base.Entries) {
		conflict, err := r.reconcilePath(
			name,
			endpointPair{local, remote},
			entryPair{left[name], right[name]},
		)
		if err != nil {
			return conflicts, fmt.Errorf("sync %q: %w", name, err)
		}
		if conflict {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) == 0 && !r.DryRun {
		r.Base.Initialized = true
	}
	return conflicts, nil
}

type (
	endpointPair struct{ local, remote Endpoint }
	entryPair    struct{ local, remote Entry }
)

func (r *Reconciler) reconcilePath(
	name string,
	ends endpointPair,
	entries entryPair,
) (bool, error) {
	if entries.local == entries.remote {
		r.record(name, entries.local)
		return false, nil
	}
	direction := r.direction(entries.local, entries.remote, r.Base.Entries[name])
	if direction == "" {
		return true, nil
	}
	source, dest, from, to := ends.local, ends.remote, entries.local, entries.remote
	if direction == pullDirection {
		source, dest, from, to = ends.remote, ends.local, entries.remote, entries.local
	}
	if from.Kind == "" && !r.Delete {
		return true, nil
	}
	r.Changes = append(r.Changes, Change{Path: name, Direction: direction, Delete: from.Kind == ""})
	if r.DryRun {
		return false, nil
	}
	if err := transferFile(name, endpointPair{source, dest}, entryPair{from, to}); err != nil {
		return false, err
	}
	r.record(name, from)
	if r.OnChange != nil {
		r.OnChange(Change{Path: name, Direction: direction, Delete: from.Kind == ""})
	}
	return false, nil
}

func orderedPaths(snapshots ...Snapshot) []string {
	names := map[string]bool{}
	for _, snapshot := range snapshots {
		for name := range snapshot {
			names[name] = true
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}
	slices.Sort(ordered)
	return ordered
}

func (r *Reconciler) direction(left, right, base Entry) string {
	if !r.Base.Initialized && base.Kind == "" {
		if r.InitialMirror {
			return pushDirection
		}
		return initialDirection(left, right, r.Initial)
	}
	if left == base {
		return pullDirection
	}
	if right == base {
		return pushDirection
	}
	return ""
}

func initialDirection(left, right Entry, preference string) string {
	if right.Kind == "" {
		return pushDirection
	}
	if left.Kind == "" {
		return pullDirection
	}
	switch preference {
	case InitialLocal:
		return pushDirection
	case InitialRemote:
		return pullDirection
	}
	return ""
}

func (r *Reconciler) record(name string, entry Entry) {
	if entry.Kind == "" {
		delete(r.Base.Entries, name)
	} else {
		r.Base.Entries[name] = entry
	}
}

func LoadBaseline(file, local, remote string) (*Baseline, error) {
	base := &Baseline{Version: 1, Local: local, Remote: remote, Entries: Snapshot{}}
	// #nosec G304 -- file is the private workspace sync state path.
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return base, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, base); err != nil {
		return nil, fmt.Errorf("read sync baseline: %w", err)
	}
	if base.Version != 1 || base.Local != local || base.Remote != remote || base.Entries == nil {
		return nil, fmt.Errorf(
			"sync baseline belongs to different roots or has an unsupported format",
		)
	}
	return base, nil
}

func SaveBaseline(file string, base *Baseline) error {
	data, err := json.Marshal(base)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".baseline-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), file)
}

func transferFile(name string, endpoints endpointPair, entries entryPair) error {
	file, err := endpoints.local.Read(name, entries.local)
	if err != nil {
		return err
	}
	if file.Reader != nil {
		defer func() { _ = file.Reader.Close() }()
	}
	return endpoints.remote.Apply(name, entries.remote, file)
}
