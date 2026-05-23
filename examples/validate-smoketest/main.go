// Command validate-smoketest exercises pipeline.Validate against an
// endpoint/dataset/token combination supplied via flags or env vars. Useful
// for confirming the Stage 5 error paths: good config, bad token, bad
// dataset, unreachable endpoint.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/pipeline"
)

func main() {
	endpoint := flag.String("endpoint", config.DefaultEndpoint, "OTLP endpoint base URL")
	token := flag.String("token", os.Getenv("AXIOM_TOKEN"), "Axiom token (xaat-...); $AXIOM_TOKEN if unset")
	dataset := flag.String("dataset", os.Getenv("AXIOM_DATASET"), "Axiom dataset; $AXIOM_DATASET if unset")
	skipConfigValidate := flag.Bool("skip-config-validate", false, "skip config.Validate (lets you test bad-token error paths)")
	flag.Parse()

	cfg := &config.Config{
		Version:  config.CurrentVersion,
		Dataset:  *dataset,
		Endpoint: *endpoint,
		Token:    *token,
		Interval: config.DefaultInterval,
	}

	if !*skipConfigValidate {
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(os.Stderr, "config invalid: %v\n", err)
			os.Exit(2)
		}
	}

	fmt.Printf("Validating endpoint=%s dataset=%s token=%s\n",
		cfg.Endpoint, cfg.Dataset, config.MaskToken(cfg.Token))

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	start := time.Now()
	if err := pipeline.Validate(ctx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "FAIL (%s): %v\n", time.Since(start).Round(time.Millisecond), err)
		os.Exit(1)
	}
	fmt.Printf("OK (%s)\n", time.Since(start).Round(time.Millisecond))
}
