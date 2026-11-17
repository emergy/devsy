package workspacesync

import (
	"context"
	"errors"
	"time"
)

type RunOptions struct {
	Tree         *Tree
	Remote       *Remote
	Reconciler   *Reconciler
	BaselinePath string
	Report       func([]string)
}

type syncLoop struct {
	options  RunOptions
	changed  <-chan struct{}
	failures <-chan error
	pending  bool
	lastScan time.Time
}

// Run reconciles event bursts at most four times per second and performs a
// full verification every 30 seconds to recover from lost/coalesced events.
func Run(ctx context.Context, options RunOptions) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed, failures, err := options.Tree.Watch(ctx)
	if err != nil {
		return err
	}
	loop := &syncLoop{options: options, changed: changed, failures: failures, pending: true}
	return loop.run(ctx)
}

func (s *syncLoop) run(ctx context.Context) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-s.failures:
			if err != nil {
				return err
			}
			return ctx.Err()
		case <-ticker.C:
			if err := s.tick(); err != nil {
				return err
			}
		}
	}
}

func (s *syncLoop) tick() error {
	remoteChanged, err := s.options.Remote.Changed()
	if err != nil {
		return err
	}
	select {
	case <-s.changed:
		s.pending = true
	default:
	}
	if !s.pending && !remoteChanged && time.Since(s.lastScan) < 30*time.Second {
		return nil
	}
	s.pending, err = s.options.reconcile()
	s.lastScan = time.Now()
	return err
}

func (o *RunOptions) reconcile() (bool, error) {
	conflicts, err := o.Reconciler.Reconcile(o.Tree, o.Remote)
	// Persist partial passes: already completed transfers are common history.
	if saveErr := SaveBaseline(o.BaselinePath, o.Reconciler.Base); saveErr != nil {
		return false, saveErr
	}
	if err != nil && !errors.Is(err, ErrChanged) {
		return false, err
	}
	if err == nil {
		o.Report(conflicts)
	}
	return err != nil, nil
}
