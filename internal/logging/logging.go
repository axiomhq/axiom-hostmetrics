// Package logging writes axiom-hostmetrics log entries to a persistent
// file at $XDG_STATE_HOME/axiom-hostmetrics/log, rotating at 5 MB and
// keeping three prior generations.
//
// The logger is opt-in: failures to open the file are non-fatal and should
// degrade gracefully (the TUI still shows the in-memory log).
//
// Token safety relies on callers never passing raw tokens through
// stats.Log; the config package's MaskedToken is used in every UI surface.
package logging

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/adrg/xdg"

	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// Tunables. Exported for tests; production callers should use the defaults.
const (
	DefaultMaxBytes = 5 * 1024 * 1024 // 5 MB
	DefaultKeep     = 3               // log, log.1, log.2, log.3
	appDir          = "axiom-hostmetrics"
	filename        = "log"
)

// Logger writes LogEntry records to a rotating file. It is safe for
// concurrent use by multiple goroutines.
type Logger struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	keep     int
	f        *os.File
	size     int64
}

// New opens the default log file at $XDG_STATE_HOME/axiom-hostmetrics/log.
// The parent directory is created with mode 0700; the file with mode 0600.
func New() (*Logger, error) {
	return NewAt(DefaultPath(), DefaultMaxBytes, DefaultKeep)
}

// NewAt opens a log file at an explicit path. maxBytes ≤ 0 disables
// rotation; keep ≤ 0 disables historical retention (rotation truncates).
func NewAt(path string, maxBytes int64, keep int) (*Logger, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("logging: create dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("logging: open %s: %w", path, err)
	}
	var size int64
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	return &Logger{
		path:     path,
		maxBytes: maxBytes,
		keep:     keep,
		f:        f,
		size:     size,
	}, nil
}

// DefaultPath returns the canonical log-file path.
func DefaultPath() string {
	return filepath.Join(xdg.StateHome, appDir, filename)
}

// Write appends a log entry.
func (l *Logger) Write(e stats.LogEntry) error {
	line := fmt.Sprintf("%s %s %s\n",
		e.Time.Format(time.RFC3339), e.Level.String(), e.Msg)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil // closed
	}
	n, err := l.f.WriteString(line)
	if err != nil {
		return err
	}
	l.size += int64(n)
	if l.maxBytes > 0 && l.size >= l.maxBytes {
		return l.rotateLocked()
	}
	return nil
}

// Close flushes and closes the underlying file. Subsequent Write calls
// silently no-op.
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// rotateLocked is called with l.mu held. It closes the current file, shifts
// log → log.1 → log.2 → log.3 (dropping the oldest), and reopens an empty
// log file.
func (l *Logger) rotateLocked() error {
	if err := l.f.Close(); err != nil {
		return err
	}
	l.f = nil

	// Shift from oldest to newest so we don't clobber unmoved files.
	// Example with keep=3: log.2 → log.3, log.1 → log.2, log → log.1.
	for i := l.keep; i > 0; i-- {
		src := l.numbered(i - 1)
		dst := l.numbered(i)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, dst); err != nil {
				return err
			}
		}
	}
	// If keep < 1, the base log was not renamed — just truncate.
	if l.keep < 1 {
		_ = os.Remove(l.path)
	}

	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	l.f = f
	l.size = 0
	return nil
}

func (l *Logger) numbered(i int) string {
	if i == 0 {
		return l.path
	}
	return fmt.Sprintf("%s.%d", l.path, i)
}
