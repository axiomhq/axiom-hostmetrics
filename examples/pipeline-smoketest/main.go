// Command pipeline-smoketest runs the receiver → tap → exporter pipeline
// for a fixed duration and prints the final stats snapshot.
//
// Defaults match production: zstd, the AWS US East edge, 10s interval. Pass
// --dry-run to swap the real endpoint for a local capture server (good for
// CI / no-creds verification — data won't reach Axiom, but you'll see that
// scrape → tap → wire path is exercised).
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/pipeline"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

func main() {
	endpoint := flag.String("endpoint", config.DefaultEndpoint, "OTLP endpoint base URL")
	token := flag.String("token", os.Getenv("AXIOM_TOKEN"), "Axiom token (xaat-...); $AXIOM_TOKEN if unset")
	dataset := flag.String("dataset", os.Getenv("AXIOM_DATASET"), "Axiom dataset; $AXIOM_DATASET if unset")
	interval := flag.Duration("interval", 10*time.Second, "scrape interval")
	duration := flag.Duration("duration", 30*time.Second, "how long to run before shutting down")
	dryRun := flag.Bool("dry-run", false, "ignore endpoint/token/dataset and use a local capture server")
	flag.Parse()

	if err := run(*endpoint, *token, *dataset, *interval, *duration, *dryRun); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(endpoint, token, dataset string, interval, duration time.Duration, dryRun bool) error {
	var captureRequests atomic.Uint64
	if dryRun {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			captureRequests.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			_ = r.Body.Close()
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		endpoint = srv.URL
		token = "xaat-dryrun-not-a-real-token" // #nosec G101 -- placeholder used only against the local dry-run capture server
		dataset = "dryrun"
		fmt.Printf("Dry-run capture server: %s\n", srv.URL)
	}

	if token == "" || dataset == "" {
		return fmt.Errorf("token and dataset are required (set --token/--dataset or AXIOM_TOKEN/AXIOM_DATASET, or use --dry-run)")
	}

	cfg := &config.Config{
		Version:  config.CurrentVersion,
		Dataset:  dataset,
		Endpoint: endpoint,
		Token:    token,
		Interval: interval.String(),
	}
	// Skip Validate in dry-run: the local capture server is http and the
	// fake token won't match the xaat- prefix.
	if !dryRun {
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("config: %w", err)
		}
	}

	agg := stats.New()
	pl, err := pipeline.New(cfg, agg)
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	fmt.Printf("Starting pipeline (dataset=%s endpoint=%s interval=%s)\n", dataset, endpoint, interval)
	fmt.Printf("Token: %s\n", config.MaskToken(token))

	startCtx, startCancel := context.WithTimeout(ctx, 10*time.Second)
	defer startCancel()
	if err := pl.Start(startCtx); err != nil {
		return err
	}

	// Tick the stats aggregator at 1 Hz so PointsPerSecSeries has samples.
	tickerStop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-tickerStop:
				return
			case now := <-ticker.C:
				agg.Tick(now)
			}
		}
	}()

	deadline := time.NewTimer(duration)
	progress := time.NewTicker(5 * time.Second)
	defer progress.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nInterrupted")
			break loop
		case <-deadline.C:
			break loop
		case <-progress.C:
			s := agg.Snapshot()
			fmt.Printf("  t=%s scraped=%d sent=%d bytes=%d errors=%d p95=%s\n",
				time.Now().Format("15:04:05"),
				s.PointsScraped, s.PointsSent, s.BytesSent, s.Errors, s.P95())
		}
	}
	close(tickerStop)

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := pl.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}

	s := agg.Snapshot()
	fmt.Println("\nFinal stats:")
	fmt.Printf("  pointsScraped = %d\n", s.PointsScraped)
	fmt.Printf("  pointsSent    = %d\n", s.PointsSent)
	fmt.Printf("  bytesSent     = %d\n", s.BytesSent)
	fmt.Printf("  exports       = %d\n", s.Exports)
	fmt.Printf("  errors        = %d\n", s.Errors)
	fmt.Printf("  p50 / p95     = %s / %s\n", s.P50(), s.P95())
	series := s.PointsPerSecSeries()
	if len(series) > 0 {
		fmt.Printf("  pps samples   = %d\n", len(series))
	}
	if dryRun {
		fmt.Printf("  capture hits  = %d\n", captureRequests.Load())
	}

	if s.PointsScraped == 0 {
		return fmt.Errorf("no points scraped — receiver may not be working on this host")
	}
	if s.Errors > 0 && s.PointsSent == 0 {
		return fmt.Errorf("all %d export(s) failed", s.Exports)
	}
	return nil
}
