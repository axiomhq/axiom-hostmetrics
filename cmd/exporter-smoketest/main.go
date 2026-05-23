// Command exporter-smoketest sends a single synthetic gauge through the
// Axiom OTLP exporter and reports what landed at the destination.
//
// By default it spins up a local HTTP capture server so the wire format can
// be verified offline. Pass --endpoint to target a real URL (httpbin or a
// real Axiom endpoint). This binary is throwaway — delete or move under
// examples/ once Stage 3 is verified.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/pipeline"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

func main() {
	endpoint := flag.String("endpoint", "", "OTLP endpoint base URL; empty = local capture server")
	token := flag.String("token", "xaat-smoketest-not-a-real-token", "Axiom token (xaat-...)")
	dataset := flag.String("dataset", "smoketest", "Axiom dataset")
	flag.Parse()

	if err := run(*endpoint, *token, *dataset); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(endpoint, token, dataset string) error {
	var captured *capturedRequest
	if endpoint == "" {
		srv, cap := startCaptureServer()
		defer srv.Close()
		endpoint = srv.URL
		captured = cap
		fmt.Printf("Local capture server at %s\n", srv.URL)
	}

	agg := stats.New()
	exp, err := pipeline.BuildExporter(pipeline.ExporterConfig{
		Endpoint: endpoint,
		Token:    token,
		Dataset:  dataset,
	}, agg)
	if err != nil {
		return fmt.Errorf("build exporter: %w", err)
	}

	ctx := context.Background()
	if err := exp.Start(ctx, pipeline.NopHost{}); err != nil {
		return fmt.Errorf("start exporter: %w", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := exp.Shutdown(sctx); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	md := synthesizeGauge()
	sendErr := exp.Consumer().ConsumeMetrics(ctx, md)

	fmt.Printf("\nConfigured token: %s\n", config.MaskToken(token))
	fmt.Printf("Configured dataset: %s\n", dataset)

	if captured != nil {
		captured.dump(os.Stdout)
	}

	s := agg.Snapshot()
	fmt.Printf("\nStats:\n")
	fmt.Printf("  exports    = %d\n", s.Exports)
	fmt.Printf("  errors     = %d\n", s.Errors)
	fmt.Printf("  pointsSent = %d\n", s.PointsSent)
	fmt.Printf("  bytesSent  = %d (pre-compression protobuf)\n", s.BytesSent)
	fmt.Printf("  p50        = %s\n", s.P50())

	if sendErr != nil {
		fmt.Printf("\nConsumeMetrics returned: %v\n", sendErr)
		// A 200 from our capture server should mean nil. If pointing at a
		// real endpoint, a non-200 here is informative, not a hard failure.
		if captured != nil {
			return fmt.Errorf("local sink reported a transport error: %w", sendErr)
		}
	} else {
		fmt.Println("\nConsumeMetrics returned: ok")
	}
	return nil
}

// synthesizeGauge builds a pmetric.Metrics with one resource, one scope, one
// gauge data point.
func synthesizeGauge() pmetric.Metrics {
	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	rm.Resource().Attributes().PutStr("host.name", "smoketest")
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("github.com/axiomhq/axiom-hostmetrics/cmd/exporter-smoketest")
	m := sm.Metrics().AppendEmpty()
	m.SetName("smoketest.value")
	g := m.SetEmptyGauge()
	dp := g.DataPoints().AppendEmpty()
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	dp.SetDoubleValue(42.0)
	return md
}

type capturedRequest struct {
	method   string
	path     string
	headers  http.Header
	bodyLen  int
	bodyHead []byte
	err      error
}

// dump prints a redacted view of the captured request.
func (c *capturedRequest) dump(w io.Writer) {
	if c == nil {
		return
	}
	fmt.Fprintf(w, "\nCaptured request:\n")
	if c.err != nil {
		fmt.Fprintf(w, "  read error: %v\n", c.err)
		return
	}
	fmt.Fprintf(w, "  %s %s\n", c.method, c.path)
	keys := make([]string, 0, len(c.headers))
	for k := range c.headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vals := c.headers.Values(k)
		switch strings.ToLower(k) {
		case "authorization":
			// Redact: print "Bearer <masked>" if it parses.
			masked := redactAuth(strings.Join(vals, ", "))
			fmt.Fprintf(w, "  %s: %s\n", k, masked)
		default:
			fmt.Fprintf(w, "  %s: %s\n", k, strings.Join(vals, ", "))
		}
	}
	fmt.Fprintf(w, "  body: %d bytes\n", c.bodyLen)
	if len(c.bodyHead) > 0 {
		// zstd frames start with magic 0x28 0xB5 0x2F 0xFD
		isZstd := len(c.bodyHead) >= 4 &&
			c.bodyHead[0] == 0x28 && c.bodyHead[1] == 0xB5 &&
			c.bodyHead[2] == 0x2F && c.bodyHead[3] == 0xFD
		fmt.Fprintf(w, "  body[0:4]: % x (zstd magic = 28 B5 2F FD: %v)\n",
			c.bodyHead[:min(4, len(c.bodyHead))], isZstd)
	}
}

func redactAuth(v string) string {
	if !strings.HasPrefix(v, "Bearer ") {
		return "Bearer ••••"
	}
	tok := strings.TrimPrefix(v, "Bearer ")
	return "Bearer " + config.MaskToken(tok)
}

// startCaptureServer returns an HTTP server that captures the first request
// it receives and responds 200. The returned capturedRequest is populated by
// the time the otlphttpexporter's ConsumeMetrics call returns.
func startCaptureServer() (*httptest.Server, *capturedRequest) {
	cap := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cap.method = r.Method
		cap.path = r.URL.Path
		cap.headers = r.Header.Clone()
		body, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			cap.err = err
		}
		cap.bodyLen = len(body)
		if len(body) > 4 {
			cap.bodyHead = body[:4]
		} else {
			cap.bodyHead = body
		}
		// Respond with an empty OK; the otlphttpexporter accepts a 200.
		w.WriteHeader(http.StatusOK)
	}))
	return srv, cap
}
