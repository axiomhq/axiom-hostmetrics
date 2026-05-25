package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ErrWizardCanceled is returned by Run when the user aborted the wizard.
var ErrWizardCanceled = errors.New("config: wizard canceled")

// WizardDoneMsg is emitted when the user confirms a valid configuration.
// Embedders must watch for this in their outer Update handler.
type WizardDoneMsg struct{ Config *Config }

// WizardCanceledMsg is emitted when the user aborts (Esc / Ctrl+C / `q`
// on the confirm step). Embedders decide whether to quit, prompt, or
// fall back to a previous config.
type WizardCanceledMsg struct{}

const (
	fieldDataset  = 0
	fieldToken    = 1
	fieldEndpoint = 2
	fieldConfirm  = 3
	numFields     = 4
)

const (
	endpointEUCentral1 = "https://eu-central-1.aws.edge.axiom.co"
	placeholderDataset = "my-dataset"
)

type endpointOpt struct {
	label string
	url   string
}

// endpointOptions is the fixed list of selectable endpoints in the wizard.
// The "Custom" entry must be last and have an empty url; customEndpointIdx
// points at it.
var endpointOptions = []endpointOpt{
	{DefaultEndpoint, DefaultEndpoint},
	{endpointEUCentral1, endpointEUCentral1},
	{"Custom", ""},
}

const customEndpointIdx = 2

// WizardModel walks the user through providing dataset, token, and endpoint,
// with a final confirm step. It owns no IO — the caller decides whether to
// persist the result. The model never returns tea.Quit so it composes
// safely inside a larger program; it emits WizardDoneMsg or
// WizardCanceledMsg instead.
type WizardModel struct {
	dataset        textinput.Model
	token          textinput.Model
	endpointIdx    int
	endpointCustom textinput.Model

	focus    int
	interval string // preserved from initial; not edited in the wizard
	err      string

	width, height int
}

// NewWizard builds a wizard pre-filled from initial. Pass nil for an
// empty-state wizard.
func NewWizard(initial *Config) WizardModel {
	if initial == nil {
		initial = Default()
	}

	ds := textinput.New()
	ds.Placeholder = placeholderDataset
	ds.CharLimit = 64
	ds.Prompt = ""
	ds.SetValue(initial.Dataset)
	ds.Focus()

	tok := textinput.New()
	tok.Placeholder = "xaat-..."
	tok.CharLimit = 200
	tok.EchoMode = textinput.EchoPassword
	tok.EchoCharacter = '•'
	tok.Prompt = ""
	tok.SetValue(initial.Token)

	epIdx := endpointIdxFor(initial.Endpoint)

	custom := textinput.New()
	custom.Placeholder = "https://example.com"
	custom.CharLimit = 200
	custom.Prompt = ""
	if epIdx == customEndpointIdx {
		custom.SetValue(initial.Endpoint)
	}

	return WizardModel{
		dataset:        ds,
		token:          tok,
		endpointIdx:    epIdx,
		endpointCustom: custom,
		focus:          fieldDataset,
		interval:       initial.Interval,
	}
}

// endpointIdxFor maps a stored endpoint URL to its option index. An empty
// URL maps to the first preset; an unknown URL maps to Custom.
func endpointIdxFor(url string) int {
	if url == "" {
		return 0
	}
	for i, opt := range endpointOptions {
		if opt.url != "" && opt.url == url {
			return i
		}
	}
	return customEndpointIdx
}

// Init satisfies tea.Model.
func (m WizardModel) Init() tea.Cmd {
	return textinput.Blink
}

// Update advances the wizard. When the user confirms a valid config it
// returns a WizardDoneMsg cmd; when the user aborts, a WizardCanceledMsg.
// It never returns tea.Quit — composability with outer models is the whole
// reason this is a sub-model.
func (m WizardModel) Update(msg tea.Msg) (WizardModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			return m, emitCanceled

		case "q":
			if m.focus == fieldConfirm {
				return m, emitCanceled
			}

		case "tab":
			m.setFocus((m.focus + 1) % numFields)
			return m, nil

		case "shift+tab":
			m.setFocus((m.focus - 1 + numFields) % numFields)
			return m, nil

		case "enter":
			if m.focus == fieldConfirm {
				cfg := m.buildConfig()
				if err := cfg.Validate(); err != nil {
					m.err = err.Error()
					return m, nil
				}
				return m, emitDone(cfg)
			}
			m.setFocus(m.focus + 1)
			return m, nil

		case "up":
			if m.focus == fieldEndpoint {
				m.setEndpointIdx((m.endpointIdx - 1 + len(endpointOptions)) % len(endpointOptions))
				return m, nil
			}

		case "down":
			if m.focus == fieldEndpoint {
				m.setEndpointIdx((m.endpointIdx + 1) % len(endpointOptions))
				return m, nil
			}
		}
	}

	var cmd tea.Cmd
	switch m.focus {
	case fieldDataset:
		m.dataset, cmd = m.dataset.Update(msg)
	case fieldToken:
		m.token, cmd = m.token.Update(msg)
	case fieldEndpoint:
		if m.endpointIdx == customEndpointIdx {
			m.endpointCustom, cmd = m.endpointCustom.Update(msg)
		}
	}
	return m, cmd
}

func emitDone(cfg *Config) tea.Cmd {
	return func() tea.Msg { return WizardDoneMsg{Config: cfg} }
}

func emitCanceled() tea.Msg { return WizardCanceledMsg{} }

func (m *WizardModel) setFocus(idx int) {
	m.err = ""
	m.dataset.Blur()
	m.token.Blur()
	m.endpointCustom.Blur()
	m.focus = idx
	switch idx {
	case fieldDataset:
		m.dataset.Focus()
	case fieldToken:
		m.token.Focus()
	case fieldEndpoint:
		if m.endpointIdx == customEndpointIdx {
			m.endpointCustom.Focus()
		}
	}
}

func (m *WizardModel) setEndpointIdx(idx int) {
	m.endpointIdx = idx
	if idx == customEndpointIdx {
		m.endpointCustom.Focus()
	} else {
		m.endpointCustom.Blur()
	}
}

// endpointValue returns the resolved endpoint based on the current selection.
func (m WizardModel) endpointValue() string {
	if m.endpointIdx == customEndpointIdx {
		return strings.TrimSpace(m.endpointCustom.Value())
	}
	return endpointOptions[m.endpointIdx].url
}

func (m WizardModel) buildConfig() *Config {
	return &Config{
		Version:  CurrentVersion,
		Dataset:  strings.TrimSpace(m.dataset.Value()),
		Token:    strings.TrimSpace(m.token.Value()),
		Endpoint: m.endpointValue(),
		Interval: m.interval,
	}
}

// Axiom brand palette — mirrored from internal/tui so wizard and dashboard
// share a look. Orange is the accent, white the value text, grey the
// chrome/labels, red for errors. The wizard paints on pure black.
var (
	axiomOrange = lipgloss.Color("#FF5C00")
	axiomGrey   = lipgloss.Color("#808080")
	axiomRed    = lipgloss.Color("#E5484D")
	axiomBlack  = lipgloss.Color("#000000")

	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomOrange)
	labelStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomGrey)
	labelFocused = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomOrange)
	hintStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomGrey)
	errorStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomRed).
			Bold(true)
	bannerStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			Background(axiomBlack).
			BorderForeground(axiomGrey).
			BorderBackground(axiomBlack).
			Padding(0, 1)
	bannerURLStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomOrange)
)

func (m WizardModel) renderBanner() string {
	body := "Axiom provides a dedicated high-cardinality metrics database.\n" +
		"Create a metrics dataset at " +
		bannerURLStyle.Render("https://app.axiom.co") +
		" to get started."
	w := m.width
	if w == 0 {
		w = 80
	}
	// Subtract the 2 border cols + 2 padding cols so the inner text width
	// fits the chosen frame without lipgloss clipping the right edge.
	inner := max(20, w-4)
	return bannerStyle.Width(inner).Render(body)
}

// View satisfies tea.Model.
func (m WizardModel) View() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render("axiom-hostmetrics · first-run setup"))
	b.WriteString("\n\n")

	b.WriteString(m.renderBanner())
	b.WriteString("\n\n")

	b.WriteString(renderLabel("Dataset", m.focus == fieldDataset))
	b.WriteString("\n  ")
	b.WriteString(m.dataset.View())
	b.WriteString("\n\n")

	b.WriteString(renderLabel("Token", m.focus == fieldToken))
	b.WriteString("\n  ")
	b.WriteString(m.token.View())
	b.WriteString("\n\n")

	b.WriteString(renderLabel("Endpoint", m.focus == fieldEndpoint))
	b.WriteString("\n")
	for i, opt := range endpointOptions {
		sel := "( )"
		if i == m.endpointIdx {
			sel = "(•)"
		}
		line := fmt.Sprintf("  %s %s", sel, opt.label)
		if i == m.endpointIdx && m.focus == fieldEndpoint {
			line = labelFocused.Render(line)
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	if m.endpointIdx == customEndpointIdx {
		b.WriteString("      ")
		b.WriteString(m.endpointCustom.View())
		b.WriteString("\n")
	}
	b.WriteString("\n")

	b.WriteString(renderLabel("Confirm", m.focus == fieldConfirm))
	b.WriteString("\n")

	if m.err != "" {
		b.WriteString("\n")
		b.WriteString(errorStyle.Render("✗ " + m.err))
		b.WriteString("\n")
	}

	hint := "tab cycle · enter advance · ctrl+u clear field · esc cancel"
	if m.focus == fieldEndpoint {
		hint = "↑/↓ choose · tab cycle · enter advance · ctrl+u clear field · esc cancel"
	}
	b.WriteString("\n")
	b.WriteString(hintStyle.Render(hint))
	b.WriteString("\n")

	return b.String()
}

func renderLabel(name string, focused bool) string {
	style := labelStyle
	marker := "  "
	if focused {
		style = labelFocused
		marker = "▸ "
	}
	return marker + style.Render(name)
}

// wizardProgram wraps WizardModel with the bits Run needs to translate
// Done/Canceled messages into tea.Quit. Embedders never use this — they
// embed WizardModel directly.
type wizardProgram struct {
	inner    WizardModel
	result   *Config
	canceled bool
}

func (p wizardProgram) Init() tea.Cmd { return p.inner.Init() }

func (p wizardProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case WizardDoneMsg:
		p.result = m.Config
		return p, tea.Quit
	case WizardCanceledMsg:
		p.canceled = true
		return p, tea.Quit
	}
	var cmd tea.Cmd
	p.inner, cmd = p.inner.Update(msg)
	return p, cmd
}

func (p wizardProgram) View() string { return p.inner.View() }

// Run starts the wizard as its own Bubble Tea program. Returns the user's
// chosen config, or ErrWizardCanceled if they aborted.
func Run(initial *Config) (*Config, error) {
	fm, err := tea.NewProgram(wizardProgram{inner: NewWizard(initial)}).Run()
	if err != nil {
		return nil, fmt.Errorf("config: wizard: %w", err)
	}
	final, ok := fm.(wizardProgram)
	if !ok {
		return nil, errors.New("config: wizard returned unexpected model")
	}
	if final.canceled {
		return nil, ErrWizardCanceled
	}
	if final.result == nil {
		return nil, errors.New("config: wizard returned no config")
	}
	return final.result, nil
}
