// Command axiom-hostmetrics is a terminal UI that scrapes host metrics and
// ships them to Axiom via OTLP.
//
// Stage 1 wiring: always runs the wizard, saves the resulting config, and
// prints a redacted summary. This entry point is replaced in Stage 6 with the
// full TUI flow (load existing config → validate → dashboard).
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	initial, err := config.Load()
	if err != nil && !errors.Is(err, config.ErrNoConfig) {
		return err
	}

	cfg, err := config.Run(initial)
	if err != nil {
		if errors.Is(err, config.ErrWizardCanceled) {
			fmt.Fprintln(os.Stderr, "config required — wizard canceled")
			os.Exit(2)
		}
		return err
	}

	if err := config.Save(cfg); err != nil {
		return err
	}

	fmt.Printf("Saved %s\n", config.Path())
	fmt.Printf("  Dataset:  %s\n", cfg.Dataset)
	fmt.Printf("  Endpoint: %s\n", cfg.Endpoint)
	fmt.Printf("  Token:    %s\n", cfg.MaskedToken())
	fmt.Printf("  Interval: %s\n", cfg.Interval)
	return nil
}
