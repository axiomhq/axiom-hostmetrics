package pipeline

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
)

// Validate sends a one-shot empty OTLP payload to confirm the endpoint,
// dataset, and token are accepted by Axiom before the dashboard starts. The
// exporter is built without retries and with a short timeout so failures
// surface in seconds.
//
// Per the Stage 5 plan: an empty `pmetric.Metrics` may be rejected by
// Axiom. We surface the error verbatim with endpoint and dataset context;
// the caller decides whether to fall back to a synthetic 1-point payload.
// Do not silently downgrade.
func Validate(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("validate: nil config")
	}

	exp, err := newOTLPMetricsExporter(ExporterConfig{
		Endpoint: cfg.Endpoint,
		Token:    cfg.Token,
		Dataset:  cfg.Dataset,
	}, otlpOptions{
		disableRetries: true,
		timeout:        10 * time.Second,
	})
	if err != nil {
		return fmt.Errorf("validate: build exporter: %w", err)
	}

	if err := exp.Start(ctx, NopHost{}); err != nil {
		return fmt.Errorf("validate: start exporter: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exp.Shutdown(shutdownCtx)
	}()

	if err := exp.ConsumeMetrics(ctx, pmetric.NewMetrics()); err != nil {
		return fmt.Errorf("validate %s (dataset %q, token %s): %w",
			cfg.Endpoint, cfg.Dataset, config.MaskToken(cfg.Token), err)
	}
	return nil
}
