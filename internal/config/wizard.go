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

const (
	fieldDataset  = 0
	fieldToken    = 1
	fieldEndpoint = 2
	fieldConfirm  = 3
	numFields     = 4
)

type endpointOpt struct {
	// label is what we render in the radio list.
	label string
	// url is the resolved endpoint when this option is selected. Empty for
	// the "Custom" option, in which case endpointCustom carries the value.
	url string
}

// endpointOptions is the fixed list of selectable endpoints in the wizard.
// The "Custom" entry must be last and have an empty url; customEndpointIdx
// points at it.
var endpointOptions = []endpointOpt{
	{"https://us-east-1.aws.edge.axiom.co", "https://us-east-1.aws.edge.axiom.co"},
	{"https://eu-central-1.aws.edge.axiom.co", "https://eu-central-1.aws.edge.axiom.co"},
	{"Custom", ""},
}

const customEndpointIdx = 2

// wizardDoneMsg is sent internally when validation succeeds and the wizard
// should exit with a populated config.
type wizardDoneMsg struct{ cfg *Config }

// wizardModel is a self-contained Bubble Tea model that walks the user
// through providing dataset, token, and endpoint, with a final confirm step.
// It owns no IO — the caller decides whether to persist the result.
type wizardModel struct {
	dataset        textinput.Model
	token          textinput.Model
	endpointIdx    int
	endpointCustom textinput.Model

	focus    int
	interval string // preserved from initial; not edited in the wizard
	err      string
	done     *Config
	canceled bool

	width, height int
}

// newWizardModel builds a wizard pre-filled from initial (if non-nil).
func newWizardModel(initial *Config) wizardModel {
	if initial == nil {
		initial = Default()
	}

	ds := textinput.New()
	ds.Placeholder = "my-dataset"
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

	return wizardModel{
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
func (m wizardModel) Init() tea.Cmd {
	return textinput.Blink
}

// Update satisfies tea.Model.
func (m wizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case wizardDoneMsg:
		m.done = msg.cfg
		return m, tea.Quit

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			m.canceled = true
			return m, tea.Quit

		case "q":
			// On the confirm step no input is focused, so `q` quits.
			// While editing a field, `q` is a normal character.
			if m.focus == fieldConfirm {
				m.canceled = true
				return m, tea.Quit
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
				return m, func() tea.Msg { return wizardDoneMsg{cfg: cfg} }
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

	// Forward everything else to whatever input owns the current focus.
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

func (m *wizardModel) setFocus(idx int) {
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

func (m *wizardModel) setEndpointIdx(idx int) {
	m.endpointIdx = idx
	if idx == customEndpointIdx {
		m.endpointCustom.Focus()
	} else {
		m.endpointCustom.Blur()
	}
}

// endpointValue returns the resolved endpoint based on the current selection.
func (m wizardModel) endpointValue() string {
	if m.endpointIdx == customEndpointIdx {
		return strings.TrimSpace(m.endpointCustom.Value())
	}
	return endpointOptions[m.endpointIdx].url
}

func (m wizardModel) buildConfig() *Config {
	return &Config{
		Version:  CurrentVersion,
		Dataset:  strings.TrimSpace(m.dataset.Value()),
		Token:    strings.TrimSpace(m.token.Value()),
		Endpoint: m.endpointValue(),
		Interval: m.interval,
	}
}

var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("205"))
	labelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("99"))
	labelFocused = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("212"))
	hintStyle = lipgloss.NewStyle().
			Faint(true)
	errorStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("196")).
			Bold(true)
	summaryStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("99")).
			Padding(0, 1)
)

// View satisfies tea.Model.
func (m wizardModel) View() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render("axiom-hostmetrics · first-run setup"))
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
	summaryLines := []string{
		fmt.Sprintf("Dataset:  %s", nonEmpty(strings.TrimSpace(m.dataset.Value()), "(empty)")),
		fmt.Sprintf("Token:    %s", nonEmpty(MaskToken(strings.TrimSpace(m.token.Value())), "(empty)")),
		fmt.Sprintf("Endpoint: %s", nonEmpty(m.endpointValue(), "(empty)")),
	}
	if m.interval != "" && m.interval != DefaultInterval {
		summaryLines = append(summaryLines, fmt.Sprintf("Interval: %s", m.interval))
	}
	b.WriteString(summaryStyle.Render(strings.Join(summaryLines, "\n")))
	b.WriteString("\n")

	if m.err != "" {
		b.WriteString("\n")
		b.WriteString(errorStyle.Render("✗ " + m.err))
		b.WriteString("\n")
	}

	hint := "tab/shift-tab cycle · enter advance · esc cancel"
	if m.focus == fieldEndpoint {
		hint = "↑/↓ choose · tab cycle · enter advance · esc cancel"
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

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// Run starts the wizard as its own Bubble Tea program. It returns the
// populated Config or ErrWizardCanceled if the user aborted.
func Run(initial *Config) (*Config, error) {
	fm, err := tea.NewProgram(newWizardModel(initial)).Run()
	if err != nil {
		return nil, fmt.Errorf("config: wizard: %w", err)
	}
	w, ok := fm.(wizardModel)
	if !ok {
		return nil, errors.New("config: wizard returned unexpected model")
	}
	if w.canceled {
		return nil, ErrWizardCanceled
	}
	if w.done == nil {
		return nil, errors.New("config: wizard returned no config")
	}
	return w.done, nil
}
