// Package stats collects in-memory counters, ring-buffered histories, and
// latency samples for the axiom-hostmetrics pipeline. The Aggregator is
// mutex-protected; callers drive concurrency themselves. Snapshot returns an
// immutable, fully-copied view safe for use by the TUI without further
// locking.
package stats

import (
	"math"
	"slices"
	"sync"
	"time"
)

// Buffer sizes — exported so tests and the TUI can reason about them.
const (
	LatencyBufferSize = 1024 // recent export durations for p50/p95
	PpsBufferSize     = 120  // 2 minutes of 1-Hz points/sec samples
	LogBufferSize     = 200  // in-memory log lines
)

// State summarizes the pipeline's health.
type State int

const (
	// StateConnecting is the initial state, before the first export.
	StateConnecting State = iota
	// StateHealthy means recent exports have succeeded.
	StateHealthy
	// StateRetrying means recent exports are failing but we expect recovery.
	StateRetrying
	// StateFailed means too many consecutive failures.
	StateFailed
)

// String returns the lowercase name of the state.
func (s State) String() string {
	switch s {
	case StateConnecting:
		return "connecting"
	case StateHealthy:
		return "healthy"
	case StateRetrying:
		return "retrying"
	case StateFailed:
		return "failed"
	}
	return "unknown"
}

// Level categorizes a LogEntry.
type Level int

const (
	// LevelInfo is the default level.
	LevelInfo Level = iota
	// LevelWarn marks recoverable problems.
	LevelWarn
	// LevelError marks failures.
	LevelError
)

// String returns the uppercase name of the level.
func (l Level) String() string {
	switch l {
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	}
	return "?"
}

// LogEntry is a single in-memory log line.
type LogEntry struct {
	Time  time.Time
	Level Level
	Msg   string
}

// ppsSample is one points-per-second observation.
type ppsSample struct {
	Time time.Time
	Rate float64
}

// Aggregator collects metrics about pipeline operation. The zero value is
// not usable; call New.
type Aggregator struct {
	mu sync.Mutex

	pointsScraped uint64
	pointsSent    uint64
	bytesSent     uint64
	exports       uint64
	errors        uint64
	retries       uint64

	latencies *ring[time.Duration]
	pps       *ring[ppsSample]
	logs      *ring[LogEntry]

	state      State
	lastError  string
	lastExport time.Time

	// Baseline for Tick's rate computation.
	lastTick       time.Time
	lastTickPoints uint64

	// onLog, if set, is invoked outside the aggregator's mutex after each
	// Log call. Use this to fan a log entry out to a persistent sink (the
	// logging package). The callback must be safe for concurrent calls.
	onLog func(LogEntry)
}

// New returns a fresh Aggregator in StateConnecting.
func New() *Aggregator {
	return &Aggregator{
		latencies: newRing[time.Duration](LatencyBufferSize),
		pps:       newRing[ppsSample](PpsBufferSize),
		logs:      newRing[LogEntry](LogBufferSize),
		state:     StateConnecting,
	}
}

// RecordScrape records that n data points were observed at the receiver.
func (a *Aggregator) RecordScrape(n int) {
	if n <= 0 {
		return
	}
	a.mu.Lock()
	a.pointsScraped += uint64(n)
	a.mu.Unlock()
}

// RecordExport records the outcome of one export attempt. On success,
// pointsSent and bytesSent climb by the values supplied; on failure, errors
// climbs and lastError is set. Latency is recorded either way.
//
// The plan listed a (bytes, dur, err) signature; we add points so callers
// can track pointsSent, which Stage 4 expects to climb as ingest succeeds.
func (a *Aggregator) RecordExport(points int, bytes int, dur time.Duration, err error) {
	a.mu.Lock()
	a.exports++
	a.latencies.push(dur)
	if err != nil {
		a.errors++
		a.lastError = err.Error()
	} else {
		if points > 0 {
			a.pointsSent += uint64(points)
		}
		if bytes > 0 {
			a.bytesSent += uint64(bytes)
		}
		a.lastExport = time.Now()
		a.lastError = ""
	}
	a.mu.Unlock()
}

// RecordRetry records a single retry by the exporter.
func (a *Aggregator) RecordRetry() {
	a.mu.Lock()
	a.retries++
	a.mu.Unlock()
}

// Log appends an in-memory log entry. The buffer wraps at LogBufferSize.
// If an OnLog hook is registered, it is invoked with the entry after the
// internal lock is released — log lines therefore never carry the
// aggregator mutex into IO.
func (a *Aggregator) Log(level Level, msg string) {
	e := LogEntry{Time: time.Now(), Level: level, Msg: msg}
	a.mu.Lock()
	a.logs.push(e)
	fn := a.onLog
	a.mu.Unlock()
	if fn != nil {
		fn(e)
	}
}

// SetOnLog registers a callback invoked after every Log call. The callback
// must be safe for concurrent invocations and should return promptly; it
// runs on the caller's goroutine without the aggregator mutex held.
func (a *Aggregator) SetOnLog(fn func(LogEntry)) {
	a.mu.Lock()
	a.onLog = fn
	a.mu.Unlock()
}

// SetState updates the pipeline state. errMsg, when non-empty, is recorded
// as lastError.
func (a *Aggregator) SetState(state State, errMsg string) {
	a.mu.Lock()
	a.state = state
	if errMsg != "" {
		a.lastError = errMsg
	}
	a.mu.Unlock()
}

// Tick appends a points-per-second sample, computing the rate as
// (points scraped since last tick) / (elapsed seconds). Callers are expected
// to drive Tick at 1 Hz; off-cadence calls still produce a correct rate.
// The first Tick records 0 — there's no baseline yet.
func (a *Aggregator) Tick(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var rate float64
	if !a.lastTick.IsZero() {
		dt := now.Sub(a.lastTick).Seconds()
		if dt > 0 {
			rate = float64(a.pointsScraped-a.lastTickPoints) / dt
		}
	}
	a.pps.push(ppsSample{Time: now, Rate: rate})
	a.lastTick = now
	a.lastTickPoints = a.pointsScraped
}

// Reset zeroes counters and clears ring buffers. State is left untouched.
func (a *Aggregator) Reset() {
	a.mu.Lock()
	a.pointsScraped = 0
	a.pointsSent = 0
	a.bytesSent = 0
	a.exports = 0
	a.errors = 0
	a.retries = 0
	a.lastError = ""
	a.lastExport = time.Time{}
	a.latencies = newRing[time.Duration](LatencyBufferSize)
	a.pps = newRing[ppsSample](PpsBufferSize)
	a.logs = newRing[LogEntry](LogBufferSize)
	a.lastTick = time.Time{}
	a.lastTickPoints = 0
	a.mu.Unlock()
}

// Snapshot is an immutable, fully-copied view of the Aggregator at a moment
// in time. The TUI calls Aggregator.Snapshot each tick and reads the result
// without further locking; no slices are shared with the Aggregator.
type Snapshot struct {
	PointsScraped uint64
	PointsSent    uint64
	BytesSent     uint64
	Exports       uint64
	Errors        uint64
	Retries       uint64

	State      State
	LastError  string
	LastExport time.Time

	LogEntries []LogEntry

	latencies []time.Duration
	pps       []ppsSample
}

// Snapshot returns a fully-copied view of the aggregator.
func (a *Aggregator) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return Snapshot{
		PointsScraped: a.pointsScraped,
		PointsSent:    a.pointsSent,
		BytesSent:     a.bytesSent,
		Exports:       a.exports,
		Errors:        a.errors,
		Retries:       a.retries,
		State:         a.state,
		LastError:     a.lastError,
		LastExport:    a.lastExport,
		LogEntries:    a.logs.snapshot(),
		latencies:     a.latencies.snapshot(),
		pps:           a.pps.snapshot(),
	}
}

// P50 returns the 50th-percentile export latency, or 0 with no samples.
func (s Snapshot) P50() time.Duration { return percentile(s.latencies, 0.50) }

// P95 returns the 95th-percentile export latency, or 0 with no samples.
func (s Snapshot) P95() time.Duration { return percentile(s.latencies, 0.95) }

// PointsPerSecSeries returns the points-per-second rate samples for sparkline
// display, oldest first. The returned slice is owned by the caller.
func (s Snapshot) PointsPerSecSeries() []float64 {
	out := make([]float64, len(s.pps))
	for i, p := range s.pps {
		out[i] = p.Rate
	}
	return out
}

// LatencySeriesMs returns recent export-latency samples in milliseconds,
// oldest first. Drives the dashboard sparkline.
func (s Snapshot) LatencySeriesMs() []float64 {
	out := make([]float64, len(s.latencies))
	for i, d := range s.latencies {
		out[i] = float64(d) / float64(time.Millisecond)
	}
	return out
}

// PointsPerSec returns the mean points-per-second rate across the populated
// portion of the rolling window (up to PpsBufferSize samples at 1 Hz). The
// single-sample reading was 0 for most of every scrape interval — averaging
// produces a steady number the dashboard can display without flicker.
func (s Snapshot) PointsPerSec() float64 {
	if len(s.pps) == 0 {
		return 0
	}
	var sum float64
	for _, p := range s.pps {
		sum += p.Rate
	}
	return sum / float64(len(s.pps))
}

// percentile returns the nearest-rank percentile of durations.
func percentile(durations []time.Duration, p float64) time.Duration {
	n := len(durations)
	if n == 0 {
		return 0
	}
	sorted := slices.Clone(durations)
	slices.Sort(sorted)
	rank := int(math.Ceil(p*float64(n))) - 1
	rank = max(0, min(rank, n-1))
	return sorted[rank]
}

// ring is a fixed-capacity circular buffer.
type ring[T any] struct {
	buf []T
	n   int // count of valid items (<= len(buf))
	w   int // write index
}

func newRing[T any](size int) *ring[T] {
	return &ring[T]{buf: make([]T, size)}
}

func (r *ring[T]) push(v T) {
	r.buf[r.w] = v
	r.w = (r.w + 1) % len(r.buf)
	if r.n < len(r.buf) {
		r.n++
	}
}

// snapshot returns the buffered items oldest-first as a freshly allocated
// slice.
func (r *ring[T]) snapshot() []T {
	if r.n == 0 {
		return nil
	}
	out := make([]T, r.n)
	if r.n < len(r.buf) {
		copy(out, r.buf[:r.n])
		return out
	}
	copy(out, r.buf[r.w:])
	copy(out[len(r.buf)-r.w:], r.buf[:r.w])
	return out
}
