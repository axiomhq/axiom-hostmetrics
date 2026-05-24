package tui

import "github.com/charmbracelet/lipgloss"

// Axiom brand palette. Orange is the accent; white is value text; grey is
// chrome/labels; red stays for hard failures (orange would collide with
// the healthy dot). The dashboard paints on pure black.
var (
	axiomOrange = lipgloss.Color("#FF5C00")
	axiomWhite  = lipgloss.Color("#FFFFFF")
	axiomGrey   = lipgloss.Color("#808080")
	axiomRed    = lipgloss.Color("#E5484D")
	axiomBlack  = lipgloss.Color("#000000")

	// Health colors: the original ANSI palette so the status indicator
	// reads the same as before this refactor. Used only for the status
	// dot and state label.
	healthGreen  = lipgloss.Color("82")
	healthYellow = lipgloss.Color("214")
	healthRed    = lipgloss.Color("196")
	healthGrey   = lipgloss.Color("244")
)

// Shared lipgloss styles for the dashboard. The wizard mirrors the same
// palette so the two screens feel like one app. Every style sets Background
// so that gaps between styled chunks still render black, not the terminal
// default.
var (
	screenStyle = lipgloss.NewStyle().Background(axiomBlack).Foreground(axiomWhite)

	titleStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomOrange)

	labelStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomOrange)

	// dimLabelStyle is for secondary, repeated labels (Dataset/Token/
	// Endpoint/Interval and the rate/total/bytes stats row). Keeps the
	// chrome to grey so orange stays a scarce accent.
	dimLabelStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomGrey)

	valueStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomWhite)

	hintStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomGrey)

	errorStyle = lipgloss.NewStyle().
			Bold(true).
			Background(axiomBlack).
			Foreground(axiomRed)

	sparkStyle = lipgloss.NewStyle().
			Background(axiomBlack).
			Foreground(axiomOrange)

	healthyStyle    = lipgloss.NewStyle().Background(axiomBlack).Foreground(healthGreen)
	retryingStyle   = lipgloss.NewStyle().Background(axiomBlack).Foreground(healthYellow)
	failedStyle     = lipgloss.NewStyle().Background(axiomBlack).Foreground(healthRed)
	connectingStyle = lipgloss.NewStyle().Background(axiomBlack).Foreground(healthGrey)

	helpBox = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Background(axiomBlack).
		BorderForeground(axiomGrey).
		BorderBackground(axiomBlack).
		Padding(1, 2)
)
