package tui

import "charm.land/bubbles/v2/key"

// keyMap is the single source of truth for keybindings: handlers match against
// these and the footer renders from them, so the two can't drift. Bindings
// without WithHelp exist only for matching.
type keyMap struct {
	Up           key.Binding
	Down         key.Binding
	PageUp       key.Binding
	PageDown     key.Binding
	Home         key.Binding
	End          key.Binding
	Left         key.Binding
	Right        key.Binding
	Tab          key.Binding
	ShiftTab     key.Binding
	Jump         key.Binding
	Toggle       key.Binding
	All          key.Binding
	AllGlobal    key.Binding
	InstallPanel key.Binding
	None         key.Binding
	NoneGlobal   key.Binding
	DryRun       key.Binding
	Install      key.Binding
	Review       key.Binding
	Apply        key.Binding
	Always       key.Binding
	Back         key.Binding
	Quit         key.Binding
	Cancel       key.Binding
	QuitDone     key.Binding
	More         key.Binding
	Rescan       key.Binding
	LogFilter    key.Binding
	Manage       key.Binding
}

func defaultKeys() keyMap {
	return keyMap{
		// Up carries the "move" label for the footer; Down is match-only.
		Up:   key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/↓", "move")),
		Down: key.NewBinding(key.WithKeys("down", "j")),
		// PageUp/Home carry the paired footer label; their partners are
		// match-only.
		PageUp:   key.NewBinding(key.WithKeys("pgup", "ctrl+u"), key.WithHelp("pgup/pgdn", "page")),
		PageDown: key.NewBinding(key.WithKeys("pgdown", "ctrl+d")),
		Home:     key.NewBinding(key.WithKeys("home", "g"), key.WithHelp("g/G", "top/bottom")),
		End:      key.NewBinding(key.WithKeys("end", "G")),
		Left:     key.NewBinding(key.WithKeys("left", "h")),
		// Right carries the "panel" label for the footer; Left/Tab/ShiftTab match-only.
		Right:    key.NewBinding(key.WithKeys("right", "l"), key.WithHelp("←/→/tab", "panel")),
		Tab:      key.NewBinding(key.WithKeys("tab")),
		ShiftTab: key.NewBinding(key.WithKeys("shift+tab")),
		Jump: key.NewBinding(
			key.WithKeys("1", "2", "3", "4", "5", "6", "7", "8", "9"),
			key.WithHelp("1–9", "jump"),
		),
		Toggle:    key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "toggle")),
		All:       key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "all here")),
		AllGlobal: key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "all")),
		InstallPanel: key.NewBinding(
			key.WithKeys("ctrl+enter"),
			key.WithHelp("ctrl+enter", "install all here"),
		),
		None:       key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "none here")),
		NoneGlobal: key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "none")),
		DryRun:     key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "dry-run")),
		Install:    key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "install one")),
		Review:     key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "review")),
		Apply:      key.NewBinding(key.WithKeys("y", "enter"), key.WithHelp("enter/y", "apply")),
		Always:     key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "don't ask again")),
		Back:       key.NewBinding(key.WithKeys("esc", "b", "n"), key.WithHelp("esc", "cancel")),
		Quit:       key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit")),
		Cancel:     key.NewBinding(key.WithKeys("ctrl+c"), key.WithHelp("ctrl+c", "cancel")),
		QuitDone:   key.NewBinding(key.WithKeys("q", "esc"), key.WithHelp("q", "quit")),
		More:       key.NewBinding(key.WithKeys("enter", "r"), key.WithHelp("enter", "back to updates")),
		Rescan:     key.NewBinding(key.WithKeys("ctrl+r"), key.WithHelp("ctrl+r", "rescan")),
		LogFilter:  key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "filter log")),
		Manage:     key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "manage backends")),
	}
}

// helpGroup is one labeled cluster of bindings in a multi-row footer.
type helpGroup struct {
	label    string
	bindings []key.Binding
}

// selectingHelp spans three labeled rows so every binding stays visible
// without overflowing an ~100-col terminal.
func (k keyMap) selectingHelp() []helpGroup {
	return []helpGroup{
		{"Move", []key.Binding{k.Up, k.Right, k.Jump, k.PageUp, k.Home}},
		{"Select", []key.Binding{k.Toggle, k.All, k.AllGlobal, k.None, k.NoneGlobal}},
		{"Do", []key.Binding{k.DryRun, k.Install, k.Review, k.InstallPanel, k.Rescan, k.Manage, k.Quit}},
	}
}

func (k keyMap) reviewingHelp() []key.Binding {
	return []key.Binding{k.Apply, k.DryRun, k.Back, k.Quit}
}

func (k keyMap) confirmInstallHelp() []key.Binding {
	return []key.Binding{k.Apply, k.DryRun, k.Back, k.Quit}
}

func (k keyMap) brewAskHelp() []key.Binding {
	return []key.Binding{k.Apply, k.Always, k.Back, k.Quit}
}

func (k keyMap) manageHelp() []key.Binding {
	return []key.Binding{k.Up, k.Toggle, k.Back, k.Quit}
}

func (k keyMap) applyingHelp() []key.Binding {
	return []key.Binding{k.Up, k.PageUp, k.Home, k.LogFilter, k.Cancel}
}

func (k keyMap) doneHelp() []key.Binding {
	return []key.Binding{k.Up, k.PageUp, k.Home, k.LogFilter, k.More, k.QuitDone}
}
