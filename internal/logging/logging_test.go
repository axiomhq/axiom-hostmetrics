package logging

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

func TestWrite_BasicLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	lg, err := NewAt(path, DefaultMaxBytes, DefaultKeep)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	defer lg.Close()

	entry := stats.LogEntry{Time: time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC), Level: stats.LevelInfo, Msg: "hello"}
	if werr := lg.Write(entry); werr != nil {
		t.Fatalf("Write: %v", werr)
	}
	if cerr := lg.Close(); cerr != nil {
		t.Fatalf("Close: %v", cerr)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	want := "2026-05-23T12:00:00Z INFO hello\n"
	if string(data) != want {
		t.Errorf("file = %q, want %q", data, want)
	}
}

func TestWrite_FileMode0600(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("posix mode bits not enforced on windows")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "log")
	lg, err := NewAt(path, DefaultMaxBytes, DefaultKeep)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	defer lg.Close()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := fi.Mode().Perm(); mode != 0o600 {
		t.Errorf("file mode = %#o, want 0600", mode)
	}
	di, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("Stat dir: %v", err)
	}
	if mode := di.Mode().Perm(); mode != 0o700 {
		t.Errorf("dir mode = %#o, want 0700", mode)
	}
}

func TestRotation_KeepsThreeGenerations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	// 50-byte rotation budget — each line below is ~30 bytes, so the second
	// write rotates.
	lg, err := NewAt(path, 50, 3)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	defer lg.Close()

	for i := range 5 {
		werr := lg.Write(stats.LogEntry{
			Time:  time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC),
			Level: stats.LevelInfo,
			Msg:   "rotate me " + strings.Repeat("x", 10),
		})
		if werr != nil {
			t.Fatalf("Write %d: %v", i, werr)
		}
	}
	_ = lg.Close()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// We expect: log, log.1, log.2, log.3 — at most 4 files. log.4+ must
	// not exist.
	for _, n := range names {
		if n == "log.4" || n == "log.5" {
			t.Errorf("unexpected rotation file %q (keep=3 should cap)", n)
		}
	}
}

func TestWrite_OnClosedLoggerNoops(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	lg, err := NewAt(path, DefaultMaxBytes, DefaultKeep)
	if err != nil {
		t.Fatalf("NewAt: %v", err)
	}
	_ = lg.Close()
	// Should not panic, should not error.
	if err := lg.Write(stats.LogEntry{Time: time.Now(), Level: stats.LevelInfo, Msg: "after close"}); err != nil {
		t.Errorf("Write after Close returned error: %v", err)
	}
}
