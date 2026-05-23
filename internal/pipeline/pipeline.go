package pipeline

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/collector/receiver"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// Pipeline owns the host-metrics receiver, the in-process tap, and the OTLP
// exporter, and supervises their lifecycle. Methods are safe for concurrent
// callers.
type Pipeline struct {
	mu       sync.Mutex
	agg      *stats.Aggregator
	exporter *Exporter
	tap      *Tap
	scraper  receiver.Metrics
	host     NopHost
	interval time.Duration
	started  bool
	paused   bool
}

// New builds a pipeline from cfg. The pipeline is not started until Start
// is called.
func New(cfg *config.Config, agg *stats.Aggregator) (*Pipeline, error) {
	if cfg == nil {
		return nil, errors.New("pipeline: nil config")
	}
	if agg == nil {
		return nil, errors.New("pipeline: nil stats aggregator")
	}

	interval, err := cfg.IntervalDuration()
	if err != nil {
		return nil, fmt.Errorf("pipeline: parse interval: %w", err)
	}

	exp, err := BuildExporter(ExporterConfig{
		Endpoint: cfg.Endpoint,
		Token:    cfg.Token,
		Dataset:  cfg.Dataset,
	}, agg)
	if err != nil {
		return nil, err
	}

	tap := NewTap(exp.Consumer(), agg)
	scraper, err := BuildScraper(interval, tap)
	if err != nil {
		return nil, err
	}

	return &Pipeline{
		agg:      agg,
		exporter: exp,
		tap:      tap,
		scraper:  scraper,
		interval: interval,
	}, nil
}

// Start brings up the exporter first (so the tap has a live downstream),
// then the scraper.
func (p *Pipeline) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started {
		return errors.New("pipeline: already started")
	}
	if err := p.exporter.Start(ctx, p.host); err != nil {
		return fmt.Errorf("pipeline: start exporter: %w", err)
	}
	if err := p.scraper.Start(ctx, p.host); err != nil {
		_ = p.exporter.Shutdown(ctx)
		return fmt.Errorf("pipeline: start scraper: %w", err)
	}
	p.started = true
	return nil
}

// Shutdown stops the scraper first to drain in-flight scrapes, then stops
// the exporter.
func (p *Pipeline) Shutdown(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started {
		return nil
	}
	var errs []error
	if err := p.scraper.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("scraper: %w", err))
	}
	if err := p.exporter.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("exporter: %w", err))
	}
	p.started = false
	if len(errs) > 0 {
		return fmt.Errorf("pipeline: shutdown: %w", errors.Join(errs...))
	}
	return nil
}

// SetInterval reconfigures the scraper's collection interval. The current
// scraper is shut down, a new one is built, and started — there will be a
// brief gap (single-digit milliseconds locally) while the swap happens. The
// exporter is untouched.
func (p *Pipeline) SetInterval(ctx context.Context, d time.Duration) error {
	if d < config.MinInterval || d > config.MaxInterval {
		return fmt.Errorf("pipeline: interval %s out of range [%s, %s]",
			d, config.MinInterval, config.MaxInterval)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started {
		p.interval = d
		// Pre-start: just rebuild without starting.
		scraper, err := BuildScraper(d, p.tap)
		if err != nil {
			return err
		}
		p.scraper = scraper
		return nil
	}
	if err := p.scraper.Shutdown(ctx); err != nil {
		return fmt.Errorf("pipeline: shutdown old scraper: %w", err)
	}
	scraper, err := BuildScraper(d, p.tap)
	if err != nil {
		return fmt.Errorf("pipeline: rebuild scraper: %w", err)
	}
	if err := scraper.Start(ctx, p.host); err != nil {
		return fmt.Errorf("pipeline: start new scraper: %w", err)
	}
	p.scraper = scraper
	p.interval = d
	return nil
}

// Interval returns the current collection interval.
func (p *Pipeline) Interval() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.interval
}

// SetPaused toggles whether the scraper is running. Pausing shuts the
// scraper down; unpausing rebuilds and starts it.
func (p *Pipeline) SetPaused(ctx context.Context, paused bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if paused == p.paused {
		return nil
	}
	if paused {
		if p.started {
			if err := p.scraper.Shutdown(ctx); err != nil {
				return fmt.Errorf("pipeline: pause: shutdown scraper: %w", err)
			}
		}
		p.paused = true
		return nil
	}
	// Unpausing — build a fresh scraper (the old one is shut down and
	// can't be restarted) and start it.
	scraper, err := BuildScraper(p.interval, p.tap)
	if err != nil {
		return fmt.Errorf("pipeline: unpause: build scraper: %w", err)
	}
	if p.started {
		if err := scraper.Start(ctx, p.host); err != nil {
			return fmt.Errorf("pipeline: unpause: start scraper: %w", err)
		}
	}
	p.scraper = scraper
	p.paused = false
	return nil
}

// Paused reports whether the scraper is currently paused.
func (p *Pipeline) Paused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}
