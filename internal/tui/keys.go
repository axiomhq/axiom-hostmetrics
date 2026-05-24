package tui

import "github.com/charmbracelet/bubbles/key"

type keyMap struct {
	Quit         key.Binding
	IntervalUp   key.Binding
	IntervalDown key.Binding
	Reconfigure  key.Binding
	Help         key.Binding
}

func defaultKeys() keyMap {
	return keyMap{
		Quit: key.NewBinding(
			key.WithKeys("q", "ctrl+c"),
			key.WithHelp("q", "quit"),
		),
		IntervalUp: key.NewBinding(
			// k and ArrowUp raise the interval (slower scraping).
			key.WithKeys("k", "up"),
			key.WithHelp("k/↑", "slower"),
		),
		IntervalDown: key.NewBinding(
			// j and ArrowDown lower the interval (faster scraping).
			key.WithKeys("j", "down"),
			key.WithHelp("j/↓", "faster"),
		),
		Reconfigure: key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "reconfigure"),
		),
		Help: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "help"),
		),
	}
}
