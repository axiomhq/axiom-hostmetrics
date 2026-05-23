package pipeline

import (
	"context"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// Tap sits between the host-metrics receiver and the exporter. It counts
// data points and forwards the unmodified payload downstream.
type Tap struct {
	downstream consumer.Metrics
	stats      *stats.Aggregator
}

// NewTap wraps a downstream consumer with point-counting instrumentation.
func NewTap(downstream consumer.Metrics, agg *stats.Aggregator) *Tap {
	return &Tap{downstream: downstream, stats: agg}
}

// Capabilities reports that the tap does not mutate data — required so the
// hostmetrics receiver can hand us its internal representation without
// defensive cloning.
func (t *Tap) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

// ConsumeMetrics records the data-point count and forwards the metrics
// downstream unchanged.
func (t *Tap) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	t.stats.RecordScrape(md.DataPointCount())
	return t.downstream.ConsumeMetrics(ctx, md)
}
