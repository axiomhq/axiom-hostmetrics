package tui

import "github.com/charmbracelet/lipgloss"

// Shared lipgloss styles for the dashboard. The wizard reuses its own
// styles from the config package.
var (
	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("205"))

	labelStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("99"))

	valueStyle = lipgloss.NewStyle()

	hintStyle = lipgloss.NewStyle().
			Faint(true)

	errorStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("196"))

	sparkStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("82"))

	healthyDot   = lipgloss.NewStyle().Foreground(lipgloss.Color("82")).Render("●")
	retryingDot  = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render("●")
	failedDot    = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Render("●")
	connectingDot = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("●")

	helpBox = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("99")).
		Padding(1, 2)
)
