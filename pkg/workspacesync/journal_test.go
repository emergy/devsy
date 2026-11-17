package workspacesync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSyncJournalTailAndRedaction(t *testing.T) {
	t.Setenv("DEVSY_TEST_PASSWORD", "journal-secret-value")
	path := filepath.Join(t.TempDir(), JournalName)
	journal, err := OpenJournal(path)
	require.NoError(t, err)
	defer func() { _ = journal.Close() }()
	journal.Record("started", "", nil)
	journal.Record("apply", "file.yaml", nil)
	journal.Record("failed", "", errors.New("password=journal-secret-value"))
	var output bytes.Buffer
	require.NoError(t, ReadLog(t.Context(), path, LogOptions{Limit: 2, Output: &output}))
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	require.Len(t, lines, 2)
	var event Event
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &event))
	require.Equal(t, "apply", event.Operation)
	require.NotContains(t, output.String(), "journal-secret-value")
	require.Contains(t, output.String(), "password=")
}

type lockedOutput struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *lockedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(p)
}
func (b *lockedOutput) text() string { b.mu.Lock(); defer b.mu.Unlock(); return b.buffer.String() }

func TestSyncJournalFollowRotationAndCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), JournalName)
	journal, err := OpenJournal(path)
	require.NoError(t, err)
	defer func() { _ = journal.Close() }()
	journal.Record("before", "", nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var output lockedOutput
	done := make(chan error, 1)
	go func() { done <- ReadLog(ctx, path, LogOptions{Follow: true, Limit: 10, Output: &output}) }()
	require.Eventually(
		t,
		func() bool { return strings.Contains(output.text(), "before") },
		time.Second,
		10*time.Millisecond,
	)
	// Sparse expansion crosses the rotation threshold without allocating a large payload.
	require.NoError(t, journal.file.Truncate(journalMaxSize))
	journal.Record("after-rotation", "", nil)
	require.Eventually(
		t,
		func() bool { return strings.Contains(output.text(), "after-rotation") },
		3*time.Second,
		20*time.Millisecond,
	)
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	require.FileExists(t, path+".1")
}

func TestSyncJournalMissingReadDoesNotCreateFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent", JournalName)
	var output bytes.Buffer
	require.Error(t, ReadLog(t.Context(), path, LogOptions{Output: &output}))
	require.NoFileExists(t, path)
}

func (s *SyncSuite) TestRemoteJournalRecordsOperationsWithoutContents() {
	remote, closeRemote := connectTestServer(s.T(), s.right.RootPath())
	s.put(s.left, "public-path", "private file body must not be in logs")
	_, err := s.r.Reconcile(s.left, remote)
	s.Require().NoError(err)
	closeRemote()
	path, err := RemoteJournalPath(s.right.RootPath())
	s.Require().NoError(err)
	var output bytes.Buffer
	s.Require().NoError(ReadLog(s.T().Context(), path, LogOptions{Output: &output}))
	s.Contains(output.String(), "connected")
	s.Contains(output.String(), "apply")
	s.Contains(output.String(), "public-path")
	s.Contains(output.String(), "disconnected")
	s.NotContains(output.String(), "private file body")
}

func TestSyncJournalConcurrentRecords(t *testing.T) {
	journal, err := OpenJournal(filepath.Join(t.TempDir(), JournalName))
	require.NoError(t, err)
	defer func() { _ = journal.Close() }()
	var workers sync.WaitGroup
	for index := range 10 {
		workers.Go(func() { journal.Record("apply", fmt.Sprintf("file-%d", index), nil) })
	}
	workers.Wait()
}
