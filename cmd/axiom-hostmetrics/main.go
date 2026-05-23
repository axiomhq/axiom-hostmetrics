// Command axiom-hostmetrics is a terminal UI that scrapes host metrics and
// ships them to Axiom via OTLP.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/axiomhq/axiom-hostmetrics/internal/tui"
)

func main() {
	app, err := tui.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if _, err := tea.NewProgram(app, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
