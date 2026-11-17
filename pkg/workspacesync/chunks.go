package workspacesync

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	chunkSize           = 256 << 10
	transferIdleTimeout = 2 * time.Minute
)

// File bodies use bounded binary chunks, followed by a source completion status.
// A source error must reach the receiver before it can publish the staged file.
func sendChunks(out io.Writer, file File, progress func()) (response, error) {
	source := io.Reader(bytes.NewReader(file.Data))
	if file.Reader != nil {
		source = file.Reader
	}
	buffer := make([]byte, chunkSize)
	for {
		n, err := source.Read(buffer)
		if n > 0 {
			if writeErr := writeChunk(out, buffer[:n]); writeErr != nil {
				return response{}, writeErr
			}
			if progress != nil {
				progress()
			}
		}
		if err != nil {
			return finishChunks(out, err)
		}
	}
}

type chunkReader struct {
	in        io.Reader
	abort     func()
	remaining uint32
	done      bool
	timer     *time.Timer
}

func newChunkReader(in io.Reader, abort func()) *chunkReader {
	r := &chunkReader{in: in, abort: abort}
	if abort != nil {
		r.timer = time.AfterFunc(transferIdleTimeout, abort)
	}
	return r
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.done {
		return 0, io.EOF
	}
	if r.remaining == 0 {
		if err := r.nextChunk(); err != nil {
			return 0, err
		}
	}
	n, err := r.in.Read(p[:min(len(p), int(r.remaining))])
	// #nosec G115 -- n is bounded by the remaining chunk bytes (at most chunkSize).
	r.remaining -= uint32(n)
	if r.timer != nil && n > 0 {
		r.timer.Reset(transferIdleTimeout)
	}
	return n, streamError(err)
}

func (r *chunkReader) Close() error {
	if r.timer != nil {
		r.timer.Stop()
	}
	if !r.done && r.abort != nil {
		r.abort()
	}
	return nil
}

func responseError(res response) error {
	if res.Error == "" {
		return nil
	}
	if res.Retry {
		return fmt.Errorf("%s: %w", res.Error, ErrChanged)
	}
	return errors.New(res.Error)
}

func (s *syncServer) sendFile(out io.Writer, req request) error {
	file, err := s.tree.Read(req.Path, req.Expected)
	if err != nil {
		s.recordRequest(req, err)
		return writeFrame(out, response{Error: err.Error(), Retry: errors.Is(err, ErrChanged)})
	}
	if file.Reader != nil {
		defer func() { _ = file.Reader.Close() }()
	}
	if err := writeFrame(out, response{File: file}); err != nil {
		return err
	}
	if file.Entry.Kind == fileKind {
		var status response
		status, err = sendChunks(out, file, nil)
		if err == nil {
			s.recordRequest(req, responseError(status))
			return nil
		}
	}
	s.recordRequest(req, err)
	return err
}

func (s *syncServer) receiveFile(in io.Reader, out io.Writer, req request) error {
	reader := newChunkReader(in, nil)
	req.File.Reader = reader
	err := s.tree.Apply(req.Path, req.Expected, req.File)
	s.recordRequest(req, err)
	// An early rejection leaves body bytes unread. End the session rather than
	// interpreting them as the next request or draining an unbounded body.
	if !reader.done {
		return fmt.Errorf("incomplete sync upload: %w", err)
	}
	status := response{}
	if err != nil {
		status.Error, status.Retry = err.Error(), errors.Is(err, ErrChanged)
	}
	return writeFrame(out, status)
}

func (r *Remote) sendFile(name string, expected Entry, file File) error {
	timer := time.AfterFunc(transferIdleTimeout, r.abort)
	defer timer.Stop()
	metadata := File{Entry: file.Entry}
	if err := writeFrame(
		r.out,
		request{Op: opApply, Path: name, Expected: expected, File: metadata},
	); err != nil {
		r.abort()
		return err
	}
	if _, err := sendChunks(r.out, file, func() { timer.Reset(transferIdleTimeout) }); err != nil {
		r.abort()
		return err
	}
	var status response
	if err := readFrame(r.in, &status); err != nil {
		r.abort()
		return err
	}
	return responseError(status)
}

func streamError(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func writeChunk(out io.Writer, data []byte) error {
	if len(data) > chunkSize {
		return fmt.Errorf("sync chunk exceeds size limit")
	}
	// #nosec G115 -- data is bounded by chunkSize, below the uint32 maximum.
	if err := binary.Write(out, binary.BigEndian, uint32(len(data))); err != nil {
		return err
	}
	_, err := io.Copy(out, bytes.NewReader(data))
	return err
}

func finishChunks(out io.Writer, sourceError error) (response, error) {
	if err := binary.Write(out, binary.BigEndian, uint32(0)); err != nil {
		return response{}, err
	}
	status := response{}
	if sourceError != io.EOF {
		status.Error, status.Retry = sourceError.Error(), errors.Is(sourceError, ErrChanged)
	}
	return status, writeFrame(out, status)
}

func (r *chunkReader) nextChunk() error {
	if err := binary.Read(r.in, binary.BigEndian, &r.remaining); err != nil {
		return streamError(err)
	}
	if r.remaining > chunkSize {
		return fmt.Errorf("invalid sync chunk size %d", r.remaining)
	}
	if r.remaining != 0 {
		return nil
	}
	var status response
	if err := readFrame(r.in, &status); err != nil {
		return streamError(err)
	}
	r.done = true
	if r.timer != nil {
		r.timer.Stop()
	}
	if err := responseError(status); err != nil {
		return err
	}
	return io.EOF
}
