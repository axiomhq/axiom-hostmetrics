package tui

import "github.com/charmbracelet/bubbles/key"

type keyMap struct {
	Quit        key.Binding
	Pause       key.Binding
	RateUp      key.Binding
	RateDown    key.Binding
	Reconfigure key.Binding
	Clear       key.Binding
	Help        key.Binding
}

func defaultKeys() keyMap {
	return keyMap{
		Quit: key.NewBinding(
			key.WithKeys("q", "ctrl+c"),
			key.WithHelp("q", "quit"),
		),
		Pause: key.NewBinding(
			key.WithKeys("p"),
			key.WithHelp("p", "pause"),
		),
		RateDown: key.NewBinding(
			// j and ArrowDown both raise the interval (slower scraping).
			key.WithKeys("j", "down"),
			key.WithHelp("j/↓", "slower"),
		),
		RateUp: key.NewBinding(
			// k and ArrowUp lower the interval (faster scraping).
			key.WithKeys("k", "up"),
			key.WithHelp("k/↑", "faster"),
		),
		Reconfigure: key.NewBinding(
			key.WithKeys("r"),
			key.WithHelp("r", "reconfigure"),
		),
		Clear: key.NewBinding(
			key.WithKeys("c"),
			key.WithHelp("c", "clear stats"),
		),
		Help: key.NewBinding(
			key.WithKeys("?"),
			key.WithHelp("?", "help"),
		),
	}
}
