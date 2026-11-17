package workspacesync

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/devsy-org/devsy/pkg/log"
	"github.com/devsy-org/devsy/pkg/secrets"
)

const (
	JournalName    = "events.log"
	journalMaxSize = 8 << 20
)

// Event never contains file contents or protocol payloads.
type Event struct {
	Time      time.Time `json:"time"`
	Operation string    `json:"operation"`
	Path      string    `json:"path,omitempty"`
	Error     string    `json:"error,omitempty"`
}

type Journal struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	redactor *secrets.Redactor
}

func OpenJournal(path string) (*Journal, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := openJournalFile(path)
	if err != nil {
		return nil, err
	}
	return &Journal{
		file:     file,
		path:     path,
		redactor: secrets.NewEnvironmentRedactor(os.Environ()),
	}, nil
}

func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.file.Close()
}

func (j *Journal) Record(operation, path string, err error) {
	if j == nil {
		return
	}
	event := Event{
		Time:      time.Now().UTC(),
		Operation: clipEventField(operation),
		Path:      clipEventField(j.redactor.Redact(path)),
	}
	if err != nil {
		event.Error = clipEventField(j.redactor.Redact(err.Error()))
	}
	if err := j.append(event); err != nil {
		log.Warnf("cannot write sync journal: %v", err)
	}
}

func (j *Journal) append(event Event) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.rotate(); err != nil {
		return err
	}
	return json.NewEncoder(j.file).Encode(event)
}

func (j *Journal) rotate() error {
	info, err := j.file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < journalMaxSize {
		return nil
	}
	if err := os.Rename(j.path, j.path+".1"); err != nil && !os.IsNotExist(err) {
		return err
	}
	next, err := openJournalFile(j.path)
	if err != nil {
		return err
	}
	previous := j.file
	j.file = next
	return previous.Close()
}

func openJournalFile(path string) (*os.File, error) {
	// #nosec G304 -- path is a private, application-managed sync journal.
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

func RemoteJournalPath(root string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	identity := sha256.Sum256([]byte(root))
	return filepath.Join(
		"/tmp",
		fmt.Sprintf("devsy-sync-%d", os.Getuid()),
		fmt.Sprintf("%x", identity),
		JournalName,
	), nil
}

func clipEventField(value string) string {
	if len(value) > 8192 {
		return value[:8192] + "..."
	}
	return value
}
