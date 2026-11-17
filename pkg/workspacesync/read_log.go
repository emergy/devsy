package workspacesync

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

const DefaultLogLimit = 200

type LogOptions struct {
	Limit  int
	Follow bool
	Output io.Writer
}

// ReadLog reads existing files only. Follow tracks append, truncation and rotation.
func ReadLog(ctx context.Context, path string, options LogOptions) error {
	if options.Limit == 0 {
		options.Limit = DefaultLogLimit
	}
	if options.Limit < 1 || options.Limit > 10000 {
		return fmt.Errorf("sync log limit must be between 1 and 10000")
	}
	// #nosec G304 -- callers select an application-managed local or remote journal.
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf(
			"sync journal is unavailable (start a sync session with this build first): %w",
			err,
		)
	}
	reader := &logReader{file: f, path: path, out: options.Output}
	defer func() { _ = reader.file.Close() }()
	if err := logTail(f, options); err != nil {
		return err
	}
	if !options.Follow {
		return nil
	}
	return reader.follow(ctx)
}

func logTail(file *os.File, options LogOptions) error {
	lines := make([]string, options.Limit)
	count := 0
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	for scanner.Scan() {
		lines[count%len(lines)] = scanner.Text()
		count++
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	for index := max(0, count-len(lines)); index < count; index++ {
		if _, err := fmt.Fprintln(options.Output, lines[index%len(lines)]); err != nil {
			return err
		}
	}
	return nil
}

type logReader struct {
	file *os.File
	path string
	out  io.Writer
}

func (r *logReader) follow(ctx context.Context) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := io.Copy(r.out, r.file); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := r.refresh(); err != nil {
				return err
			}
		}
	}
}

func (r *logReader) refresh() error {
	current, err := os.Stat(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	opened, err := r.file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(current, opened) {
		return r.reopen()
	}
	offset, err := r.file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if current.Size() < offset {
		_, err = r.file.Seek(0, io.SeekStart)
	}
	return err
}

func (r *logReader) reopen() error {
	// #nosec G304 -- path is the same application journal selected before following.
	next, err := os.Open(r.path)
	if err != nil {
		return err
	}
	_ = r.file.Close()
	r.file = next
	return nil
}
