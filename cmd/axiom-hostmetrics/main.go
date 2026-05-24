// Command axiom-hostmetrics is a terminal UI that scrapes host metrics and
// ships them to Axiom via OTLP.
package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/axiomhq/axiom-hostmetrics/internal/logging"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
	"github.com/axiomhq/axiom-hostmetrics/internal/tui"
)

func main() {
	reconfigure := flag.Bool("reconfigure", false, "force the first-run wizard even if a config file exists")
	flag.Parse()

	if err := run(*reconfigure); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(forceWizard bool) error {
	app, err := tui.NewWithOptions(tui.Options{ForceWizard: forceWizard})
	if err != nil {
		return err
	}

	// Wire the persistent logger if we can. Failure here is non-fatal —
	// the in-memory log buffer still works.
	if logger, lerr := logging.New(); lerr == nil {
		defer func() { _ = logger.Close() }()
		app.Agg().SetOnLog(func(e stats.LogEntry) { _ = logger.Write(e) })
	} else {
		fmt.Fprintf(os.Stderr, "warning: persistent log disabled: %v\n", lerr)
	}

	if _, err := tea.NewProgram(app, tea.WithAltScreen()).Run(); err != nil {
		return err
	}

	// Bubble Tea has restored the terminal by here; print the final
	// summary to stderr per the plan.
	s := app.FinalSnapshot()
	fmt.Fprintf(os.Stderr,
		"axiom-hostmetrics exited: exports=%d errors=%d pointsSent=%d bytesSent=%d\n",
		s.Exports, s.Errors, s.PointsSent, s.BytesSent)
	return nil
}
