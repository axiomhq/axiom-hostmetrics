package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/NimbleMarkets/ntcharts/sparkline"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// TestDashboardView_RenderShape verifies the dashboard view renders without
// panicking with a representative snapshot, and contains the key labels
// the user expects to see.
func TestDashboardView_RenderShape(t *testing.T) {
	agg := stats.New()
	for i := range 200 {
		agg.RecordScrape(40 + i%10)
		agg.RecordExport(40, 1024, time.Duration(i%30)*time.Millisecond, nil)
	}
	for range 5 {
		agg.Tick(time.Now())
		time.Sleep(time.Microsecond)
	}
	agg.SetState(stats.StateHealthy, "")
	agg.Log(stats.LevelInfo, "scrape ok (40 points)")
	agg.Log(stats.LevelInfo, "export ok")

	m := &AppModel{
		state: stateDashboard,
		cfg: &config.Config{
			Version:  config.CurrentVersion,
			Dataset:  "my-dataset",
			Endpoint: "https://us-east-1.aws.edge.axiom.co",
			Token:    "xaat-supersecret1234",
			Interval: "10s",
		},
		agg:      agg,
		snapshot: agg.Snapshot(),
		keys:     defaultKeys(),
		spark:    sparkline.New(40, 3),
		width:    100,
		height:   30,
		interval: 10 * time.Second,
	}
	m.spark.PushAll(m.snapshot.LatencySeriesMs())
	m.spark.Draw()

	view := m.View()
	wants := []string{
		"axiom-hostmetrics",
		"Dataset:",
		"my-dataset",
		"Endpoint:",
		"Token:",
		"xaat-",
		"Interval:",
		"Export latency",
		"p50:",
		"p95:",
		"Exports:",
		"Errors:",
		"Log",
		"scrape ok",
		"q quit",
	}
	for _, w := range wants {
		if !strings.Contains(view, w) {
			t.Errorf("view missing %q", w)
		}
	}

	// Token must never appear in plaintext.
	if strings.Contains(view, "supersecret1234") {
		t.Error("view leaked the raw token")
	}

	// Useful for eyeballing: run `go test -run RenderShape -v ./internal/tui/...`
	t.Logf("rendered dashboard (100×30):\n%s", view)
}

func TestValidationFailedView_OffersReconfigureAndQuit(t *testing.T) {
	view := validationFailedView(errExample("connection refused"))
	for _, w := range []string{"Validation failed", "connection refused", "reconfigure", "quit"} {
		if !strings.Contains(view, w) {
			t.Errorf("view missing %q in:\n%s", w, view)
		}
	}
}

type errExample string

func (e errExample) Error() string { return string(e) }
