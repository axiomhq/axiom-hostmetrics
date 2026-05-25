package stats

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestNew_InitialState(t *testing.T) {
	a := New()
	s := a.Snapshot()
	if s.State != StateConnecting {
		t.Errorf("initial state = %s, want connecting", s.State)
	}
	if s.PointsScraped != 0 || s.PointsSent != 0 || s.BytesSent != 0 {
		t.Errorf("counters non-zero: %+v", s)
	}
	if len(s.LogEntries) != 0 {
		t.Errorf("LogEntries = %v, want empty", s.LogEntries)
	}
	if s.P50() != 0 || s.P95() != 0 {
		t.Errorf("percentiles non-zero with no samples")
	}
}

func TestRecordScrape_Increments(t *testing.T) {
	a := New()
	a.RecordScrape(5)
	a.RecordScrape(3)
	a.RecordScrape(0)  // ignored
	a.RecordScrape(-1) // ignored
	s := a.Snapshot()
	if s.PointsScraped != 8 {
		t.Errorf("PointsScraped = %d, want 8", s.PointsScraped)
	}
}

func TestRecordExport_Success(t *testing.T) {
	a := New()
	a.RecordExport(10, 100, 50*time.Millisecond, nil)
	s := a.Snapshot()
	if s.Exports != 1 {
		t.Errorf("Exports = %d, want 1", s.Exports)
	}
	if s.Errors != 0 {
		t.Errorf("Errors = %d, want 0", s.Errors)
	}
	if s.PointsSent != 10 {
		t.Errorf("PointsSent = %d, want 10", s.PointsSent)
	}
	if s.BytesSent != 100 {
		t.Errorf("BytesSent = %d, want 100", s.BytesSent)
	}
	if s.P50() != 50*time.Millisecond {
		t.Errorf("P50 = %s, want 50ms", s.P50())
	}
	if s.LastExport.IsZero() {
		t.Error("LastExport not set")
	}
}

func TestRecordExport_Error(t *testing.T) {
	a := New()
	a.RecordExport(10, 100, 50*time.Millisecond, errors.New("boom"))
	s := a.Snapshot()
	if s.Exports != 1 {
		t.Errorf("Exports = %d, want 1 (export was attempted)", s.Exports)
	}
	if s.Errors != 1 {
		t.Errorf("Errors = %d, want 1", s.Errors)
	}
	if s.PointsSent != 0 {
		t.Errorf("PointsSent = %d, want 0 (export failed)", s.PointsSent)
	}
	if s.BytesSent != 0 {
		t.Errorf("BytesSent = %d, want 0 (export failed)", s.BytesSent)
	}
	if s.LastError == "" {
		t.Error("LastError empty after failed export")
	}
	if !s.LastExport.IsZero() {
		t.Error("LastExport set after failed export")
	}
}

func TestRecordExport_LatencyBufferWraparound(t *testing.T) {
	a := New()
	for i := range LatencyBufferSize + 50 {
		a.RecordExport(0, 0, time.Duration(i)*time.Microsecond, nil)
	}
	s := a.Snapshot()
	if len(s.latencies) != LatencyBufferSize {
		t.Errorf("latencies len = %d, want %d", len(s.latencies), LatencyBufferSize)
	}
	// The oldest 50 should have been evicted: smallest preserved is 50µs.
	smallest := s.latencies[0]
	for _, d := range s.latencies {
		if d < smallest {
			smallest = d
		}
	}
	if smallest < 50*time.Microsecond {
		t.Errorf("evicted samples leaked: min = %s, want >= 50µs", smallest)
	}
}

func TestPercentile_KnownInputs(t *testing.T) {
	a := New()
	for i := 1; i <= 100; i++ { // 1-indexed: ms values 1..100
		a.RecordExport(0, 0, time.Duration(i)*time.Millisecond, nil)
	}
	s := a.Snapshot()
	if got := s.P50(); got != 50*time.Millisecond {
		t.Errorf("P50 = %s, want 50ms", got)
	}
	if got := s.P95(); got != 95*time.Millisecond {
		t.Errorf("P95 = %s, want 95ms", got)
	}
}

func TestPercentile_SingleSample(t *testing.T) {
	a := New()
	a.RecordExport(0, 0, 42*time.Millisecond, nil)
	s := a.Snapshot()
	if s.P50() != 42*time.Millisecond {
		t.Errorf("P50 = %s, want 42ms", s.P50())
	}
	if s.P95() != 42*time.Millisecond {
		t.Errorf("P95 = %s, want 42ms", s.P95())
	}
}

func TestLogBuffer_Wraparound(t *testing.T) {
	a := New()
	for i := range LogBufferSize + 5 {
		a.Log(LevelInfo, fmt.Sprintf("msg-%d", i))
	}
	s := a.Snapshot()
	if len(s.LogEntries) != LogBufferSize {
		t.Fatalf("LogEntries len = %d, want %d", len(s.LogEntries), LogBufferSize)
	}
	wantOldest := "msg-5"
	if s.LogEntries[0].Msg != wantOldest {
		t.Errorf("oldest msg = %q, want %q", s.LogEntries[0].Msg, wantOldest)
	}
	wantNewest := fmt.Sprintf("msg-%d", LogBufferSize+4)
	if last := s.LogEntries[len(s.LogEntries)-1].Msg; last != wantNewest {
		t.Errorf("newest msg = %q, want %q", last, wantNewest)
	}
}

func TestTick_FirstTickIsBaseline(t *testing.T) {
	a := New()
	a.RecordScrape(50) // these points happened before the first Tick
	a.Tick(time.Unix(0, 0))
	s := a.Snapshot()
	series := s.PointsPerSecSeries()
	if len(series) != 1 || series[0] != 0 {
		t.Errorf("first Tick: series = %v, want [0]", series)
	}
}

func TestTick_ComputesRate(t *testing.T) {
	a := New()
	base := time.Unix(0, 0)
	a.Tick(base)
	a.RecordScrape(10)
	a.Tick(base.Add(time.Second))
	a.RecordScrape(20)
	a.Tick(base.Add(3 * time.Second)) // 2-second delta with 20 points
	s := a.Snapshot()
	series := s.PointsPerSecSeries()
	if len(series) != 3 {
		t.Fatalf("series len = %d, want 3", len(series))
	}
	if series[0] != 0 {
		t.Errorf("series[0] = %v, want 0 (baseline)", series[0])
	}
	if series[1] != 10 {
		t.Errorf("series[1] = %v, want 10 (1s delta)", series[1])
	}
	if series[2] != 10 {
		t.Errorf("series[2] = %v, want 10 (20pts / 2s)", series[2])
	}
}

func TestPointsPerSec_AveragesRollingWindow(t *testing.T) {
	a := New()
	base := time.Unix(0, 0)
	// Simulate a 10s scrape: spikes of 40/s once every 10 ticks. The latest
	// sample alone would be 0 most of the time; the average over 8 ticks
	// here is (40+40)/8 = 10.
	rates := []int{0, 0, 0, 40, 0, 0, 0, 40}
	for i, r := range rates {
		a.RecordScrape(r)
		a.Tick(base.Add(time.Duration(i+1) * time.Second))
	}
	got := a.Snapshot().PointsPerSec()
	if got < 9.9 || got > 10.1 {
		t.Errorf("PointsPerSec = %v, want ~10", got)
	}
}

func TestPpsBuffer_Wraparound(t *testing.T) {
	a := New()
	base := time.Unix(0, 0)
	for i := range PpsBufferSize + 5 {
		a.RecordScrape(1)
		a.Tick(base.Add(time.Duration(i) * time.Second))
	}
	s := a.Snapshot()
	if got := len(s.PointsPerSecSeries()); got != PpsBufferSize {
		t.Errorf("series len = %d, want %d", got, PpsBufferSize)
	}
}

func TestSetState_AndLastError(t *testing.T) {
	a := New()
	a.SetState(StateHealthy, "")
	if s := a.Snapshot(); s.State != StateHealthy {
		t.Errorf("State = %s, want healthy", s.State)
	}
	a.SetState(StateFailed, "auth refused")
	s := a.Snapshot()
	if s.State != StateFailed {
		t.Errorf("State = %s, want failed", s.State)
	}
	if s.LastError != "auth refused" {
		t.Errorf("LastError = %q, want %q", s.LastError, "auth refused")
	}
	// Empty errMsg must not overwrite an existing lastError.
	a.SetState(StateRetrying, "")
	if got := a.Snapshot().LastError; got != "auth refused" {
		t.Errorf("LastError clobbered to %q, want preserved", got)
	}
}

func TestRecordRetry(t *testing.T) {
	a := New()
	a.RecordRetry()
	a.RecordRetry()
	if got := a.Snapshot().Retries; got != 2 {
		t.Errorf("Retries = %d, want 2", got)
	}
}

func TestReset(t *testing.T) {
	a := New()
	a.RecordScrape(10)
	a.RecordExport(10, 100, time.Millisecond, nil)
	a.Log(LevelInfo, "before reset")
	a.SetState(StateHealthy, "boom")
	a.Reset()
	s := a.Snapshot()
	if s.PointsScraped != 0 || s.PointsSent != 0 || s.BytesSent != 0 || s.Exports != 0 {
		t.Errorf("counters not cleared: %+v", s)
	}
	if len(s.LogEntries) != 0 {
		t.Errorf("LogEntries not cleared: %v", s.LogEntries)
	}
	if s.LastError != "" {
		t.Errorf("LastError = %q, want empty", s.LastError)
	}
	if s.State != StateHealthy {
		t.Errorf("State changed by Reset: %s, want left alone", s.State)
	}
}

// TestRecordExport_Concurrent fires RecordExport from many goroutines and
// asserts the totals add up exactly — verifies the mutex protects all the
// fields RecordExport touches.
func TestRecordExport_Concurrent(t *testing.T) {
	a := New()
	const goroutines = 10
	const perGoroutine = 100
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range perGoroutine {
				a.RecordExport(1, 2, time.Millisecond, nil)
			}
		})
	}
	wg.Wait()
	s := a.Snapshot()
	total := uint64(goroutines * perGoroutine)
	if s.Exports != total {
		t.Errorf("Exports = %d, want %d", s.Exports, total)
	}
	if s.PointsSent != total {
		t.Errorf("PointsSent = %d, want %d", s.PointsSent, total)
	}
	if s.BytesSent != total*2 {
		t.Errorf("BytesSent = %d, want %d", s.BytesSent, total*2)
	}
}

// TestSnapshot_NoSharedSlices verifies the contract that the Aggregator
// internals are not aliased by the returned Snapshot.
func TestSnapshot_NoSharedSlices(t *testing.T) {
	a := New()
	a.Log(LevelInfo, "first")
	s1 := a.Snapshot()
	s1.LogEntries[0].Msg = "tampered"

	s2 := a.Snapshot()
	if s2.LogEntries[0].Msg != "first" {
		t.Errorf("LogEntries shares storage: %q", s2.LogEntries[0].Msg)
	}

	a.RecordScrape(5)
	a.Tick(time.Now())
	s := a.Snapshot()
	series := s.PointsPerSecSeries()
	if len(series) > 0 {
		series[0] = 9999
	}
	series2 := s.PointsPerSecSeries()
	if len(series2) > 0 && series2[0] == 9999 {
		t.Error("PointsPerSecSeries shares storage between calls")
	}
}

// TestSnapshot_ConcurrentReaders ensures multiple goroutines can call
// Snapshot while writes are in flight.
func TestSnapshot_ConcurrentReaders(_ *testing.T) {
	a := New()
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				a.RecordExport(1, 1, time.Microsecond, nil)
			}
		}
	})

	for range 5 {
		wg.Go(func() {
			for range 1000 {
				_ = a.Snapshot()
			}
		})
	}

	// Readers run for a fixed number of iterations; stop the writer when
	// they're done.
	time.Sleep(20 * time.Millisecond)
	close(stop)
	wg.Wait()
}
