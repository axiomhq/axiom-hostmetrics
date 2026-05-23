// Package tui implements the terminal dashboard for axiom-hostmetrics. The
// AppModel owns lifecycle: load config → first-run wizard if missing →
// startup validation ping → live dashboard. It composes the wizard from
// internal/config as a sub-model.
package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NimbleMarkets/ntcharts/sparkline"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/axiomhq/axiom-hostmetrics/internal/config"
	"github.com/axiomhq/axiom-hostmetrics/internal/pipeline"
	"github.com/axiomhq/axiom-hostmetrics/internal/stats"
)

// State drives the AppModel's screen.
type state int

const (
	stateWizard state = iota
	stateValidating
	stateValidationFailed
	stateDashboard
	stateShuttingDown
)

// Messages.
type (
	validationDoneMsg     struct{ err error }
	pipelineStartedMsg    struct{}
	pipelineStartErrMsg   struct{ err error }
	reconfigureReadyMsg   struct{}
	renderTickMsg         time.Time
	rateTickMsg           time.Time
)

// AppModel is the root TUI model.
type AppModel struct {
	state state

	cfg *config.Config
	agg *stats.Aggregator
	pl  *pipeline.Pipeline

	keys     keyMap
	wizard   config.WizardModel
	spark    sparkline.Model
	snapshot stats.Snapshot

	validationErr error
	showHelp      bool
	interval      time.Duration

	width, height int

	// reconfigure indicates we're returning to the wizard from the dashboard;
	// the existing pipeline (if any) needs to be shut down first.
	reconfigure bool
}

// New builds the root model. If a config file exists and loads successfully,
// the app starts at the validation screen; otherwise the wizard runs first.
func New() (*AppModel, error) {
	agg := stats.New()

	cfg, err := config.Load()
	switch {
	case errors.Is(err, config.ErrNoConfig):
		return &AppModel{
			state:  stateWizard,
			agg:    agg,
			keys:   defaultKeys(),
			wizard: config.NewWizard(nil),
			spark:  sparkline.New(40, 3),
		}, nil
	case err != nil:
		return nil, err
	}
	return &AppModel{
		state: stateValidating,
		cfg:   cfg,
		agg:   agg,
		keys:  defaultKeys(),
		spark: sparkline.New(40, 3),
	}, nil
}

// Init satisfies tea.Model.
func (m *AppModel) Init() tea.Cmd {
	switch m.state {
	case stateWizard:
		return m.wizard.Init()
	case stateValidating:
		return validateCmd(m.cfg)
	}
	return nil
}

// Update satisfies tea.Model.
func (m *AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.resizeSparkline()
		// also let the wizard reflow
		if m.state == stateWizard {
			var cmd tea.Cmd
			m.wizard, cmd = m.wizard.Update(msg)
			return m, cmd
		}
		return m, nil

	case tea.KeyMsg:
		// Global keys handled here. Per-state keys handled below.
		if key.Matches(msg, m.keys.Quit) {
			// `q` is also a valid character inside the wizard's text inputs,
			// so we only treat it as quit in non-wizard states.
			if m.state == stateWizard {
				break
			}
			return m, m.shutdownAndQuit()
		}
		switch m.state {
		case stateValidationFailed:
			switch msg.String() {
			case "r":
				m.beginWizard()
				return m, m.wizard.Init()
			}
		case stateDashboard:
			return m.handleDashboardKey(msg)
		}
	}

	switch m.state {
	case stateWizard:
		return m.updateWizard(msg)
	case stateValidating, stateValidationFailed:
		return m.updateValidation(msg)
	case stateDashboard:
		return m.updateDashboard(msg)
	}

	if _, ok := msg.(reconfigureReadyMsg); ok {
		m.pl = nil
		m.beginWizard()
		return m, m.wizard.Init()
	}
	return m, nil
}

// View satisfies tea.Model.
func (m *AppModel) View() string {
	switch m.state {
	case stateWizard:
		return m.wizard.View()
	case stateValidating:
		return validatingView(m.cfg)
	case stateValidationFailed:
		return validationFailedView(m.validationErr)
	case stateDashboard:
		view := m.dashboardView()
		if m.showHelp {
			return overlayHelp(view, m.width, m.height, m.keys)
		}
		return view
	case stateShuttingDown:
		return "shutting down…\n"
	}
	return ""
}

// --- state-specific update handlers ---

func (m *AppModel) updateWizard(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case config.WizardDoneMsg:
		cfg := msg.Config
		if err := config.Save(cfg); err != nil {
			m.state = stateValidationFailed
			m.validationErr = fmt.Errorf("save config: %w", err)
			return m, nil
		}
		m.cfg = cfg
		m.state = stateValidating
		return m, validateCmd(cfg)
	case config.WizardCanceledMsg:
		// If we have no prior config, abort the whole app — the user said
		// no. If we were reconfiguring from the dashboard, return there.
		if !m.reconfigure || m.cfg == nil {
			return m, tea.Quit
		}
		m.reconfigure = false
		// Re-validate the prior config to bring the dashboard back up.
		m.state = stateValidating
		return m, validateCmd(m.cfg)
	}
	var cmd tea.Cmd
	m.wizard, cmd = m.wizard.Update(msg)
	return m, cmd
}

func (m *AppModel) updateValidation(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case validationDoneMsg:
		if msg.err != nil {
			m.state = stateValidationFailed
			m.validationErr = msg.err
			return m, nil
		}
		// Build and start the pipeline.
		pl, err := pipeline.New(m.cfg, m.agg)
		if err != nil {
			m.state = stateValidationFailed
			m.validationErr = err
			return m, nil
		}
		m.pl = pl
		return m, startPipelineCmd(pl)
	case pipelineStartedMsg:
		m.state = stateDashboard
		if d, err := m.cfg.IntervalDuration(); err == nil {
			m.interval = d
		}
		m.agg.SetState(stats.StateHealthy, "")
		m.agg.Log(stats.LevelInfo, "pipeline started")
		return m, tea.Batch(renderTick(), rateTick())
	case pipelineStartErrMsg:
		m.state = stateValidationFailed
		m.validationErr = msg.err
		return m, nil
	}
	return m, nil
}

func (m *AppModel) updateDashboard(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg.(type) {
	case renderTickMsg:
		m.snapshot = m.agg.Snapshot()
		m.spark.Clear()
		m.spark.PushAll(m.snapshot.PointsPerSecSeries())
		m.spark.Draw()
		return m, renderTick()
	case rateTickMsg:
		m.agg.Tick(time.Now())
		return m, rateTick()
	}
	return m, nil
}

func (m *AppModel) handleDashboardKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, m.keys.Help):
		m.showHelp = !m.showHelp
		return m, nil
	case key.Matches(msg, m.keys.Pause):
		return m, m.togglePause()
	case key.Matches(msg, m.keys.RateUp):
		return m, m.adjustInterval(-time.Second)
	case key.Matches(msg, m.keys.RateDown):
		return m, m.adjustInterval(time.Second)
	case key.Matches(msg, m.keys.Clear):
		m.agg.Reset()
		m.agg.SetState(stats.StateHealthy, "")
		m.agg.Log(stats.LevelInfo, "stats cleared")
		return m, nil
	case key.Matches(msg, m.keys.Reconfigure):
		return m, m.reconfigureCmd()
	}
	return m, nil
}

// --- commands and helpers ---

func validateCmd(cfg *config.Config) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return validationDoneMsg{err: pipeline.Validate(ctx, cfg)}
	}
}

func startPipelineCmd(pl *pipeline.Pipeline) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := pl.Start(ctx); err != nil {
			return pipelineStartErrMsg{err: err}
		}
		return pipelineStartedMsg{}
	}
}

func renderTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return renderTickMsg(t) })
}

func rateTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return rateTickMsg(t) })
}

func (m *AppModel) shutdownAndQuit() tea.Cmd {
	m.state = stateShuttingDown
	pl := m.pl
	return tea.Sequence(
		func() tea.Msg {
			if pl != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = pl.Shutdown(ctx)
			}
			return nil
		},
		tea.Quit,
	)
}

func (m *AppModel) togglePause() tea.Cmd {
	pl := m.pl
	if pl == nil {
		return nil
	}
	target := !pl.Paused()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pl.SetPaused(ctx, target); err != nil {
			m.agg.Log(stats.LevelError, "pause: "+err.Error())
		} else if target {
			m.agg.Log(stats.LevelInfo, "paused")
		} else {
			m.agg.Log(stats.LevelInfo, "resumed")
		}
		return nil
	}
}

func (m *AppModel) adjustInterval(delta time.Duration) tea.Cmd {
	pl := m.pl
	if pl == nil {
		return nil
	}
	target := pl.Interval() + delta
	target = max(config.MinInterval, min(config.MaxInterval, target))
	if target == pl.Interval() {
		return nil
	}
	m.interval = target
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pl.SetInterval(ctx, target); err != nil {
			m.agg.Log(stats.LevelError, "set interval: "+err.Error())
		} else {
			m.agg.Log(stats.LevelInfo, "interval → "+target.String())
		}
		return nil
	}
}

// reconfigureCmd shuts the pipeline down and queues a reconfigureReadyMsg
// that Update handles on the main goroutine — model mutation belongs there,
// not inside a Cmd.
func (m *AppModel) reconfigureCmd() tea.Cmd {
	pl := m.pl
	m.reconfigure = true
	return func() tea.Msg {
		if pl != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = pl.Shutdown(ctx)
		}
		return reconfigureReadyMsg{}
	}
}

func (m *AppModel) beginWizard() *AppModel {
	m.state = stateWizard
	m.wizard = config.NewWizard(m.cfg)
	return m
}

func (m *AppModel) resizeSparkline() {
	// Reserve room for side text in the points-per-sec row. The sparkline
	// occupies most of the width.
	w := max(20, m.width-35)
	m.spark.Resize(w, 3)
}

// --- views ---

func validatingView(cfg *config.Config) string {
	endpoint := "?"
	dataset := "?"
	if cfg != nil {
		endpoint = cfg.Endpoint
		dataset = cfg.Dataset
	}
	return titleStyle.Render("axiom-hostmetrics") + "\n\n" +
		"Validating connection…\n" +
		"  endpoint: " + endpoint + "\n" +
		"  dataset:  " + dataset + "\n"
}

func validationFailedView(err error) string {
	msg := "(no error)"
	if err != nil {
		msg = err.Error()
	}
	return titleStyle.Render("axiom-hostmetrics") + "\n\n" +
		errorStyle.Render("Validation failed") + "\n\n" +
		msg + "\n\n" +
		hintStyle.Render("r — reconfigure · q — quit") + "\n"
}

func (m *AppModel) dashboardView() string {
	s := m.snapshot
	cfg := m.cfg
	if cfg == nil {
		cfg = &config.Config{}
	}

	dot := statusDot(s.State)
	header := titleStyle.Render("axiom-hostmetrics") + "   " + dot + " " + s.State.String()

	paused := ""
	if m.pl != nil && m.pl.Paused() {
		paused = "   " + errorStyle.Render("[PAUSED]")
	}
	intervalStr := m.interval.String()
	if m.interval == 0 {
		intervalStr = cfg.Interval
	}

	configLine1 := labelStyle.Render("Dataset:   ") + valueStyle.Render(cfg.Dataset) +
		"   " + labelStyle.Render("Endpoint: ") + valueStyle.Render(short(cfg.Endpoint, 40))
	configLine2 := labelStyle.Render("Token:     ") + valueStyle.Render(cfg.MaskedToken()) +
		"   " + labelStyle.Render("Interval: ") + valueStyle.Render(intervalStr) + paused

	current := fmt.Sprintf("current: %s/s", humanFloat(s.PointsPerSec()))
	total := fmt.Sprintf("total: %s", humanUint(s.PointsScraped))
	sparkLine := strings.Split(m.spark.View(), "\n")
	if len(sparkLine) == 0 {
		sparkLine = []string{""}
	}
	ppsHeader := labelStyle.Render("Points/sec (2m)") + "   " + hintStyle.Render(current+"   "+total)
	ppsBlock := ppsHeader + "\n" + sparkStyle.Render(strings.Join(sparkLine, "\n"))

	statsLine := fmt.Sprintf(
		"%s %s   %s %s   %s %s   %s %d   %s %d",
		labelStyle.Render("p50:"), s.P50().Round(100*time.Microsecond),
		labelStyle.Render("p95:"), s.P95().Round(100*time.Microsecond),
		labelStyle.Render("bytes:"), humanBytes(s.BytesSent),
		labelStyle.Render("exports:"), s.Exports,
		labelStyle.Render("errors:"), s.Errors,
	)

	logsBlock := labelStyle.Render("Log") + "\n" + renderLogs(s.LogEntries, m.logHeight())

	footer := hintStyle.Render(strings.Join([]string{
		"q quit", "p pause", "j/k rate", "r reconfigure", "c clear", "? help",
	}, " · "))

	sep := hintStyle.Render(strings.Repeat("─", m.dashboardWidth()))

	return strings.Join([]string{
		header,
		sep,
		configLine1,
		configLine2,
		sep,
		ppsBlock,
		statsLine,
		sep,
		logsBlock,
		sep,
		footer,
	}, "\n")
}

// statusDot returns the colored status indicator for the given pipeline state.
func statusDot(s stats.State) string {
	switch s {
	case stats.StateHealthy:
		return healthyDot
	case stats.StateRetrying:
		return retryingDot
	case stats.StateFailed:
		return failedDot
	}
	return connectingDot
}

// dashboardWidth returns the rendered width budget; falls back to 80 if the
// terminal hasn't reported a size yet.
func (m *AppModel) dashboardWidth() int {
	if m.width > 0 {
		return m.width
	}
	return 80
}

// logHeight returns how many log lines we have room for. Targets a 24-row
// minimum terminal: header (1) + sep (1) + cfg (2) + sep (1) + pps (4) +
// stats (1) + sep (1) + log header (1) + sep (1) + footer (1) ≈ 14, leaving
// 10 for the log itself. We clamp to at least 5.
func (m *AppModel) logHeight() int {
	if m.height == 0 {
		return 8
	}
	return max(5, m.height-16)
}

func renderLogs(entries []stats.LogEntry, max int) string {
	if len(entries) == 0 {
		return hintStyle.Render("  (no log entries yet)")
	}
	start := 0
	if len(entries) > max {
		start = len(entries) - max
	}
	var b strings.Builder
	for _, e := range entries[start:] {
		b.WriteString("  ")
		b.WriteString(e.Time.Format("15:04:05"))
		b.WriteString(" ")
		b.WriteString(e.Level.String())
		b.WriteString("  ")
		b.WriteString(e.Msg)
		b.WriteString("\n")
	}
	return b.String()
}

func overlayHelp(behind string, width, height int, _ keyMap) string {
	lines := []string{
		labelStyle.Render("Keybinds"),
		"",
		"q  / ctrl+c   quit (flushes pending exports)",
		"p             pause / resume scraping",
		"j  / ↓        slower (interval +1s)",
		"k  / ↑        faster (interval −1s)",
		"r             reconfigure (re-enter wizard)",
		"c             clear stats and log buffer",
		"?             toggle this help",
	}
	box := helpBox.Render(strings.Join(lines, "\n"))
	if width == 0 || height == 0 {
		return box + "\n\n" + behind
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box,
		lipgloss.WithWhitespaceChars(" "))
}

// --- formatting helpers ---

func humanUint(n uint64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.1fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprintf("%d", n)
}

func humanFloat(f float64) string {
	switch {
	case f >= 1e6:
		return fmt.Sprintf("%.1fM", f/1e6)
	case f >= 1e3:
		return fmt.Sprintf("%.1fK", f/1e3)
	}
	return fmt.Sprintf("%.1f", f)
}

func humanBytes(n uint64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.1fGB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.1fMB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.1fKB", float64(n)/k)
	}
	return fmt.Sprintf("%dB", n)
}

func short(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if max < 4 {
		return s[:max]
	}
	return s[:max-1] + "…"
}
