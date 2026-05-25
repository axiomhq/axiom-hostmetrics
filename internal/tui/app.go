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
	validationDoneMsg   struct{ err error }
	pipelineStartedMsg  struct{}
	pipelineStartErrMsg struct{ err error }
	renderTickMsg       time.Time
	rateTickMsg         time.Time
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

// Options controls AppModel construction.
type Options struct {
	// ForceWizard starts at the wizard even if a config file is present.
	// Backed by the --reconfigure CLI flag.
	ForceWizard bool
}

// New builds the root model with default options.
func New() (*AppModel, error) {
	return NewWithOptions(Options{})
}

// NewWithOptions builds the root model.
func NewWithOptions(opts Options) (*AppModel, error) {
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
	if opts.ForceWizard {
		return &AppModel{
			state:  stateWizard,
			cfg:    cfg,
			agg:    agg,
			keys:   defaultKeys(),
			wizard: config.NewWizard(cfg),
			spark:  sparkline.New(40, 3),
		}, nil
	}
	return &AppModel{
		state: stateValidating,
		cfg:   cfg,
		agg:   agg,
		keys:  defaultKeys(),
		spark: sparkline.New(40, 3),
	}, nil
}

// Agg exposes the stats aggregator so main can wire it to a persistent
// logger before the TUI starts.
func (m *AppModel) Agg() *stats.Aggregator { return m.agg }

// FinalSnapshot returns the last snapshot the dashboard rendered. main
// prints this to stderr after the program exits.
func (m *AppModel) FinalSnapshot() stats.Snapshot { return m.snapshot }

// Init satisfies tea.Model.
func (m *AppModel) Init() tea.Cmd {
	switch m.state {
	case stateWizard:
		return m.wizard.Init()
	case stateValidating:
		return validateCmd(m.cfg)
	case stateValidationFailed, stateDashboard, stateShuttingDown:
		return nil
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
		switch m.state { //nolint:exhaustive // remaining states accept no key input here
		case stateValidationFailed:
			if msg.String() == "r" {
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
	case stateShuttingDown:
		return m, nil
	}
	return m, nil
}

// View satisfies tea.Model.
func (m *AppModel) View() string {
	var raw string
	switch m.state {
	case stateWizard:
		raw = m.wizard.View()
	case stateValidating:
		raw = validatingView(m.cfg)
	case stateValidationFailed:
		raw = validationFailedView(m.validationErr)
	case stateDashboard:
		raw = m.dashboardView()
		if m.showHelp {
			raw = overlayHelp(raw, m.width, m.height, m.keys)
		}
	case stateShuttingDown:
		raw = shuttingDownView()
	default:
		return ""
	}
	return m.paint(raw)
}

// paint fills the full terminal viewport with the dashboard's black
// background and stamps `raw` on top. Without this, lines shorter than the
// terminal width would let the terminal's own background color bleed
// through after the last styled character on each row.
func (m *AppModel) paint(raw string) string {
	if m.width == 0 || m.height == 0 {
		return raw
	}
	return screenStyle.Width(m.width).Height(m.height).Render(raw)
}

func shuttingDownView() string {
	return "\n  " + titleStyle.Render("axiom-hostmetrics") + "\n\n" +
		"  Flushing pending exports…\n"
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
		m.spark.PushAll(m.snapshot.LatencySeriesMs())
		m.spark.Draw()
		return m, renderTick()
	case rateTickMsg:
		m.agg.Tick(time.Now())
		return m, rateTick()
	}
	return m, nil
}

func (m *AppModel) handleDashboardKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Esc closes the help overlay; otherwise it's ignored on the dashboard.
	if m.showHelp && msg.String() == "esc" {
		m.showHelp = false
		return m, nil
	}
	switch {
	case key.Matches(msg, m.keys.Help):
		m.showHelp = !m.showHelp
		return m, nil
	case key.Matches(msg, m.keys.IntervalUp):
		return m, m.adjustInterval(time.Second)
	case key.Matches(msg, m.keys.IntervalDown):
		return m, m.adjustInterval(-time.Second)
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
	cfg := m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := pl.SetInterval(ctx, target); err != nil {
			m.agg.Log(stats.LevelError, "set interval: "+err.Error())
			return nil
		}
		m.agg.Log(stats.LevelInfo, "interval → "+target.String())
		if cfg != nil {
			cfg.Interval = target.String()
			if err := config.Save(cfg); err != nil {
				m.agg.Log(stats.LevelWarn, "save interval: "+err.Error())
			}
		}
		return nil
	}
}

// reconfigureCmd flips the model to the wizard synchronously so the user
// gets immediate feedback, then shuts down the prior pipeline in a
// fire-and-forget Cmd. Without the synchronous flip, the screen stays on
// the dashboard for as long as scraper.Shutdown takes to drain (often
// seconds) and the keypress looks ignored.
func (m *AppModel) reconfigureCmd() tea.Cmd {
	pl := m.pl
	m.pl = nil
	m.reconfigure = true
	m.beginWizard()
	return tea.Batch(
		m.wizard.Init(),
		func() tea.Msg {
			if pl != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = pl.Shutdown(ctx)
			}
			return nil
		},
	)
}

func (m *AppModel) beginWizard() {
	m.state = stateWizard
	m.wizard = config.NewWizard(m.cfg)
}

func (m *AppModel) resizeSparkline() {
	// Sparkline sits on its own row beneath the header line, so it can
	// claim the full dashboard width minus a small indent margin.
	w := max(20, m.dashboardWidth()-2)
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

	status := statusStyle(s.State)
	title := titleStyle.Render("axiom-hostmetrics")
	statusText := "● " + s.State.String()
	gap := max(1, m.dashboardWidth()-lipgloss.Width(title)-lipgloss.Width(statusText))
	header := title + valueStyle.Render(strings.Repeat(" ", gap)) + status.Render(statusText)

	intervalStr := m.interval.String()
	if m.interval == 0 {
		intervalStr = cfg.Interval
	}

	// Pad left-column values to the width of the longer of dataset/token,
	// plus a 2-col gap. That keeps the right-column labels (Endpoint,
	// Interval) aligned across both rows while giving the variable-width
	// endpoint string the maximum remaining room.
	masked := cfg.MaskedToken()
	leftValueWidth := max(lipgloss.Width(cfg.Dataset), lipgloss.Width(masked)) + 2
	leftLabelW := lipgloss.Width("Dataset:  ")  // "Token:    " has the same width
	rightLabelW := lipgloss.Width("Endpoint: ") // "Interval: " has the same width
	endpointMax := max(8, m.dashboardWidth()-leftLabelW-leftValueWidth-rightLabelW)

	configLine1 := dimLabelStyle.Render("Dataset:  ") + valueStyle.Render(padRight(cfg.Dataset, leftValueWidth)) +
		dimLabelStyle.Render("Endpoint: ") + valueStyle.Render(short(cfg.Endpoint, endpointMax))
	configLine2 := dimLabelStyle.Render("Token:    ") + valueStyle.Render(padRight(masked, leftValueWidth)) +
		dimLabelStyle.Render("Interval: ") + valueStyle.Render(intervalStr)

	sparkLine := strings.Split(m.spark.View(), "\n")
	if len(sparkLine) == 0 {
		sparkLine = []string{""}
	}
	latencyHeader := labelStyle.Render("Export latency") + valueStyle.Render("   ") + hintStyle.Render(fmt.Sprintf(
		"p50: %s   p95: %s",
		s.P50().Round(100*time.Microsecond),
		s.P95().Round(100*time.Microsecond),
	))
	chartBlock := latencyHeader + "\n" + sparkStyle.Render(strings.Join(sparkLine, "\n"))

	statsLine := strings.Join([]string{
		dimLabelStyle.Render("Rate:") + valueStyle.Render(" "+humanFloat(s.PointsPerSec())+"/s"),
		dimLabelStyle.Render("Total:") + valueStyle.Render(" "+humanUint(s.PointsScraped)),
		dimLabelStyle.Render("Bytes:") + valueStyle.Render(" "+humanBytes(s.BytesSent)),
		dimLabelStyle.Render("Exports:") + valueStyle.Render(fmt.Sprintf(" %d", s.Exports)),
		dimLabelStyle.Render("Errors:") + valueStyle.Render(fmt.Sprintf(" %d", s.Errors)),
	}, valueStyle.Render("   "))

	logsBlock := labelStyle.Render("Log") + "\n" + renderLogs(s.LogEntries, m.logHeight(), m.dashboardWidth())

	footerLeft := hintStyle.Render(strings.Join([]string{
		"q quit", "j/k rate", "r reconfigure", "? help",
	}, " · "))
	footerRight := hintStyle.Render("axiom.co · " + buildVersion())
	footerGap := max(1, m.dashboardWidth()-lipgloss.Width(footerLeft)-lipgloss.Width(footerRight))
	footer := footerLeft + valueStyle.Render(strings.Repeat(" ", footerGap)) + footerRight

	sep := hintStyle.Render(strings.Repeat("─", m.dashboardWidth()))

	return strings.Join([]string{
		header,
		sep,
		configLine1,
		configLine2,
		sep,
		chartBlock,
		statsLine,
		sep,
		logsBlock,
		sep,
		footer,
	}, "\n")
}

// statusStyle returns the lipgloss style for the given pipeline state.
// Used for both the leading "●" dot and the state name beside it so they
// read as one signal.
func statusStyle(s stats.State) lipgloss.Style {
	switch s {
	case stats.StateHealthy:
		return healthyStyle
	case stats.StateRetrying:
		return retryingStyle
	case stats.StateFailed:
		return failedStyle
	case stats.StateConnecting:
		return connectingStyle
	}
	return connectingStyle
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

// renderLogs builds a fixed-height log pane of exactly n rows. Each log
// entry expands to as many visual rows as needed: embedded `\n`s become
// continuation rows, and any chunk wider than the pane wraps to additional
// continuation rows. Continuation rows are indented to align under the
// message column. If the rendered content exceeds n rows, the oldest
// visual rows fall off the top so the chart and footer below the pane
// never shift.
func renderLogs(entries []stats.LogEntry, n, width int) string {
	const indent = "                " // 16 spaces; aligns under the message column ("HH:MM:SS LEVEL  ")
	clip := max(8, width)

	var visual []string
	if len(entries) == 0 {
		visual = []string{hintStyle.Render("(no log entries yet)")}
	} else {
		for _, e := range entries {
			chunks := strings.Split(e.Msg, "\n")
			for i, c := range chunks {
				c = strings.ReplaceAll(c, "\r", "")
				c = strings.ReplaceAll(c, "\t", "  ")
				prefix := indent
				if i == 0 {
					// Pad level to 5 chars ("ERROR" is widest) so the
					// message column lines up across levels.
					prefix = fmt.Sprintf("%s %-5s  ", e.Time.Format("15:04:05"), e.Level.String())
				}
				visual = append(visual, wrapLogChunk(prefix, indent, c, clip)...)
			}
		}
	}

	// Clip oldest visual lines if we overflow; pad to n so layout below
	// the pane (chart, footer, separators) stays put.
	if len(visual) > n {
		visual = visual[len(visual)-n:]
	}
	for len(visual) < n {
		visual = append([]string{""}, visual...)
	}
	return strings.Join(visual, "\n")
}

// wrapLogChunk renders one logical line of a log entry into as many
// visual rows as needed, hard-wrapping at clip and prefixing the first
// row with prefix and subsequent rows with cont. Each row is wrapped in
// valueStyle so the bg stays black. Body slicing is byte-wise — log
// messages are ASCII in practice; non-ASCII causes only minor column
// drift.
func wrapLogChunk(prefix, cont, body string, clip int) []string {
	var out []string
	rem := body
	first := true
	for {
		curPrefix := cont
		if first {
			curPrefix = prefix
			first = false
		}
		avail := max(1, clip-len(curPrefix))
		if len(rem) <= avail {
			out = append(out, valueStyle.Render(curPrefix+rem))
			return out
		}
		out = append(out, valueStyle.Render(curPrefix+rem[:avail]))
		rem = rem[avail:]
		if rem == "" {
			return out
		}
	}
}

func overlayHelp(behind string, width, height int, _ keyMap) string {
	lines := []string{
		labelStyle.Render("Keybinds"),
		"",
		"q  / ctrl+c   quit (flushes pending exports)",
		"k  / ↑        slower (interval +1s)",
		"j  / ↓        faster (interval −1s)",
		"r             reconfigure (re-enter wizard)",
		"?             toggle this help",
	}
	box := helpBox.Render(strings.Join(lines, "\n"))
	if width == 0 || height == 0 {
		return box + "\n\n" + behind
	}
	return lipgloss.Place(width, height, lipgloss.Center, lipgloss.Center, box,
		lipgloss.WithWhitespaceChars(" "),
		lipgloss.WithWhitespaceBackground(axiomBlack))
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

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n < 4 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

// padRight extends s with trailing spaces so its display width matches w.
// Values longer than w are truncated with an ellipsis so the column stays
// in place. Uses lipgloss.Width so any embedded ANSI sequences don't
// double-count.
func padRight(s string, w int) string {
	cur := lipgloss.Width(s)
	if cur >= w {
		return short(s, w)
	}
	return s + strings.Repeat(" ", w-cur)
}
