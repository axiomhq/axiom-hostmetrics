package pipeline

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/receiver"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/open-telemetry/opentelemetry-collector-contrib/receiver/hostmetricsreceiver"
)

// EnabledScrapers is the set of host-metrics scrapers we always enable.
// Subsetting is intentionally not a v1 feature — see PLAN.md "Non-goals".
var EnabledScrapers = []string{
	"cpu", "load", "memory", "disk", "filesystem",
	"network", "paging", "processes", "process", "system",
}

// BuildScraper constructs the host-metrics receiver, configured to scrape at
// interval and to forward into downstream. Caller is responsible for Start
// and Shutdown.
func BuildScraper(interval time.Duration, downstream consumer.Metrics) (receiver.Metrics, error) {
	if downstream == nil {
		return nil, fmt.Errorf("pipeline: BuildScraper requires a non-nil downstream")
	}
	if interval <= 0 {
		return nil, fmt.Errorf("pipeline: BuildScraper requires a positive interval, got %s", interval)
	}

	factory := hostmetricsreceiver.NewFactory()
	cfg := factory.CreateDefaultConfig()

	// The receiver's Config registers scrapers dynamically from a YAML
	// `scrapers:` subkey via its Unmarshal hook — the individual scraper
	// factories live under internal/ in the contrib module, so we can't
	// reach them directly. Building a confmap from a map and round-
	// tripping through Config.Unmarshal is the supported path.
	scrapers := make(map[string]any, len(EnabledScrapers))
	for _, name := range EnabledScrapers {
		scrapers[name] = map[string]any{}
	}
	conf := confmap.NewFromStringMap(map[string]any{
		"collection_interval": interval.String(),
		"scrapers":            scrapers,
	})
	if err := conf.Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("pipeline: unmarshal hostmetrics config: %w", err)
	}

	settings := receiver.Settings{
		ID: component.NewID(factory.Type()),
		TelemetrySettings: component.TelemetrySettings{
			Logger:         zap.NewNop(),
			TracerProvider: tracenoop.NewTracerProvider(),
			MeterProvider:  metricnoop.NewMeterProvider(),
			Resource:       pcommon.NewResource(),
		},
		BuildInfo: component.NewDefaultBuildInfo(),
	}

	recv, err := factory.CreateMetrics(context.Background(), settings, cfg, downstream)
	if err != nil {
		return nil, fmt.Errorf("pipeline: create hostmetrics receiver: %w", err)
	}
	return recv, nil
}
