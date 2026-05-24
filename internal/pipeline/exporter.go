// Package pipeline assembles the host-metrics receiver, in-process tap, and
// OTLP HTTP exporter that ships data to Axiom.
package pipeline

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configcompression"
	"go.opentelemetry.io/collector/config/configopaque"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/otlphttpexporter"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// Thresholds for the connection-health state machine in meteredConsumer.
// Tuned for default 10s scrape interval: Retrying flips after ~30s of
// failures, Failed after ~100s.
const (
	retryingAfter = 3
	failedAfter   = 10
)

// ExporterConfig captures the bits of user configuration the exporter needs.
type ExporterConfig struct {
	// Endpoint is the base URL; otlphttpexporter auto-appends /v1/metrics.
	Endpoint string
	// Token is the Axiom Advanced API Token (xaat-...).
	Token string
	// Dataset is the destination Axiom dataset.
	Dataset string
}

// Exporter is an OTLP HTTP metrics exporter wired for Axiom.
//
// Wire format (confirmed with the project owner against current Axiom docs,
// 2026-05-23):
//   - POST <endpoint>/v1/metrics
//   - Authorization: Bearer <token>
//   - X-Axiom-Dataset: <dataset>
//   - Body: OTLP protobuf, compressed with zstd
type Exporter struct {
	inner    exporter.Metrics
	consumer consumer.Metrics
}

// BuildExporter constructs an OTLP HTTP metrics exporter wrapped with stats
// instrumentation. Start the returned Exporter before pushing metrics
// through Consumer.
func BuildExporter(cfg ExporterConfig, agg *stats.Aggregator) (*Exporter, error) {
	inner, err := newOTLPMetricsExporter(cfg, otlpOptions{})
	if err != nil {
		return nil, err
	}
	return &Exporter{
		inner:    inner,
		consumer: &meteredConsumer{inner: inner, stats: agg},
	}, nil
}

// otlpOptions tweaks the underlying otlphttpexporter for special-purpose
// callers (e.g. Validate, which wants no retries and a tight timeout so the
// failure surfaces in seconds rather than minutes).
type otlpOptions struct {
	disableRetries bool
	timeout        time.Duration
}

func newOTLPMetricsExporter(cfg ExporterConfig, opts otlpOptions) (exporter.Metrics, error) {
	factory := otlphttpexporter.NewFactory()
	ocfg := factory.CreateDefaultConfig().(*otlphttpexporter.Config)
	ocfg.ClientConfig.Endpoint = cfg.Endpoint
	ocfg.ClientConfig.Compression = configcompression.TypeZstd
	ocfg.ClientConfig.Headers.Set("Authorization", configopaque.String("Bearer "+cfg.Token))
	ocfg.ClientConfig.Headers.Set("X-Axiom-Dataset", configopaque.String(cfg.Dataset))
	// Disable the sending queue so ConsumeMetrics blocks until the request
	// completes — lets us record per-call latency and surface errors
	// synchronously to the TUI.
	ocfg.QueueConfig = configoptional.None[exporterhelper.QueueBatchConfig]()
	if opts.disableRetries {
		ocfg.RetryConfig.Enabled = false
	}
	if opts.timeout > 0 {
		ocfg.ClientConfig.Timeout = opts.timeout
	}

	settings := exporter.Settings{
		ID: component.NewID(factory.Type()),
		TelemetrySettings: component.TelemetrySettings{
			Logger:         zap.NewNop(),
			TracerProvider: tracenoop.NewTracerProvider(),
			MeterProvider:  metricnoop.NewMeterProvider(),
			Resource:       pcommon.NewResource(),
		},
		BuildInfo: component.NewDefaultBuildInfo(),
	}

	inner, err := factory.CreateMetrics(context.Background(), settings, ocfg)
	if err != nil {
		return nil, fmt.Errorf("pipeline: create exporter: %w", err)
	}
	return inner, nil
}

// Start delegates to the underlying exporter component.
func (e *Exporter) Start(ctx context.Context, host component.Host) error {
	return e.inner.Start(ctx, host)
}

// Shutdown delegates to the underlying exporter component.
func (e *Exporter) Shutdown(ctx context.Context) error {
	return e.inner.Shutdown(ctx)
}

// Consumer returns the stats-instrumented consumer used to push metrics
// through to the OTLP exporter.
func (e *Exporter) Consumer() consumer.Metrics {
	return e.consumer
}

// meteredConsumer wraps the underlying exporter consumer to record duration
// and protobuf size per call, and to drive the connection-health state
// machine. The plan flagged that the exporter doesn't natively expose
// per-call latency/bytes — this is the smallest hook that gets both. Bytes
// are pre-compression: close enough for an in-TUI counter and avoids
// buffering the body twice.
type meteredConsumer struct {
	inner consumer.Metrics
	stats *stats.Aggregator

	mu          sync.Mutex
	consecFails int
	lastState   stats.State
}

func (m *meteredConsumer) Capabilities() consumer.Capabilities {
	return m.inner.Capabilities()
}

func (m *meteredConsumer) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	start := time.Now()
	points := md.DataPointCount()
	bytes := (&pmetric.ProtoMarshaler{}).MetricsSize(md)
	err := m.inner.ConsumeMetrics(ctx, md)
	dur := time.Since(start)
	m.stats.RecordExport(points, bytes, dur, err)
	if err != nil {
		m.stats.Log(stats.LevelError, fmt.Sprintf("export failed: %v", err))
	} else {
		m.stats.Log(stats.LevelInfo, fmt.Sprintf(
			"export ok (%d points, %s, %s)",
			points, humanBytes(bytes), dur.Round(time.Millisecond),
		))
	}
	m.updateHealth(err)
	return err
}

// humanBytes renders a byte count in the smallest unit that fits.
func humanBytes(n int) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.1fGB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.1fMB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.1fKB", float64(n)/k)
	}
	return fmt.Sprintf("%dB", n)
}

// updateHealth advances or resets the consecutive-failure counter and
// emits SetState transitions only when the bucket changes.
func (m *meteredConsumer) updateHealth(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var next stats.State
	var errMsg string
	if err == nil {
		m.consecFails = 0
		next = stats.StateHealthy
	} else {
		m.consecFails++
		errMsg = err.Error()
		switch {
		case m.consecFails >= failedAfter:
			next = stats.StateFailed
		case m.consecFails >= retryingAfter:
			next = stats.StateRetrying
		default:
			// First couple of failures don't change state — they're noise
			// the OTLP retry logic should swallow.
			return
		}
	}
	if next == m.lastState {
		return
	}
	m.lastState = next
	m.stats.SetState(next, errMsg)
}

// NopHost is a minimal component.Host suitable for running an exporter
// outside a real collector service.
type NopHost struct{}

// GetExtensions returns nil — we don't load extensions.
func (NopHost) GetExtensions() map[component.ID]component.Component { return nil }
