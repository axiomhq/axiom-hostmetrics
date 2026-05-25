package pipeline

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// Tap sits between the host-metrics receiver and the exporter. It counts
// data points and tags every batch with a `host.name` resource attribute
// before forwarding downstream.
type Tap struct {
	downstream consumer.Metrics
	stats      *stats.Aggregator
	hostname   string
}

// NewTap wraps a downstream consumer with point-counting instrumentation.
// The hostname is resolved once via os.Hostname; on failure the Tap logs a
// warning and leaves payloads untagged rather than emit a misleading value.
func NewTap(downstream consumer.Metrics, agg *stats.Aggregator) *Tap {
	hostname, err := os.Hostname()
	if err != nil {
		agg.Log(stats.LevelWarn, fmt.Sprintf("host.name unavailable: %v", err))
		hostname = ""
	}
	return &Tap{downstream: downstream, stats: agg, hostname: hostname}
}

// Capabilities reports that the tap mutates data — it adds a `host.name`
// resource attribute, so the upstream receiver must clone before handing
// the payload over.
func (t *Tap) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: true}
}

// ConsumeMetrics records the data-point count, tags every ResourceMetrics
// with the detected hostname, and forwards the batch downstream.
func (t *Tap) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	t.stats.RecordScrape(md.DataPointCount())
	if t.hostname != "" {
		rms := md.ResourceMetrics()
		for i := 0; i < rms.Len(); i++ {
			rms.At(i).Resource().Attributes().PutStr("host.name", t.hostname)
		}
	}
	return t.downstream.ConsumeMetrics(ctx, md)
}
