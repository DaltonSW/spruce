package tui

import "bloomfx.dev/bloom/key"

// Scoped keymaps registered with bloom/key so help.Bar, help.Overlay, and user
// keymaps share one source of truth without cross-screen key conflicts.

type appKeyMap struct {
	Quit   key.Binding
	Cancel key.Binding
}

type panelKeyMap struct {
	Up           key.Binding
	Down         key.Binding
	PageUp       key.Binding
	PageDown     key.Binding
	Home         key.Binding
	End          key.Binding
	Toggle       key.Binding
	Install      key.Binding
	InstallPanel key.Binding
}

type selectingKeyMap struct {
	Left       key.Binding
	Right      key.Binding
	Tab        key.Binding
	ShiftTab   key.Binding
	Jump       key.Binding
	All        key.Binding
	AllGlobal  key.Binding
	None       key.Binding
	NoneGlobal key.Binding
	DryRun     key.Binding
	Review     key.Binding
	Rescan     key.Binding
	Manage     key.Binding
}

type modalKeyMap struct {
	Apply  key.Binding
	Always key.Binding
	Back   key.Binding
}

type logKeyMap struct {
	Up        key.Binding
	Down      key.Binding
	PageUp    key.Binding
	PageDown  key.Binding
	Home      key.Binding
	End       key.Binding
	LogFilter key.Binding
}

type doneKeyMap struct {
	More     key.Binding
	QuitDone key.Binding
}

// keyMap bundles every screen's keymap for convenient access on Model.
type keyMap struct {
	appKeyMap
	panelKeyMap
	selectingKeyMap
	modalKeyMap
	Log logKeyMap
	doneKeyMap
}

func defaultAppKeys() appKeyMap {
	return appKeyMap{
		Quit:   key.New("app.quit", "quit", "q").WithOrder(10).WithWeight(6),
		Cancel: key.New("app.cancel", "cancel", "ctrl+c").WithPriority().WithOrder(11).WithWeight(5),
	}
}

func defaultPanelKeys() panelKeyMap {
	return panelKeyMap{
		Up:           key.New("panel.up", "up", "up", "k").WithHelp("↑").WithGroup("move").WithOrder(-30).WithWeight(3),
		Down:         key.New("panel.down", "down", "down", "j").WithHelp("↓").WithGroup("move").WithOrder(-30).WithWeight(3),
		PageUp:       key.New("panel.page-up", "page up", "pgup", "ctrl+u").WithHelp("pgup").WithGroup("page").WithSecondary().WithOrder(-25),
		PageDown:     key.New("panel.page-down", "page down", "pgdown", "ctrl+d").WithHelp("pgdn").WithGroup("page").WithSecondary().WithOrder(-25),
		Home:         key.New("panel.home", "top", "home", "g").WithHelp("g").WithGroup("top/bottom").WithSecondary().WithOrder(-24),
		End:          key.New("panel.end", "bottom", "end", "G").WithHelp("G").WithGroup("top/bottom").WithSecondary().WithOrder(-24),
		Toggle:       key.New("panel.toggle", "toggle", "space").WithOrder(-10).WithWeight(4),
		Install:      key.New("panel.install", "install one", "i").WithOrder(2).WithWeight(1),
		InstallPanel: key.New("panel.install-panel", "install all here", "ctrl+enter").WithSecondary().WithOrder(4).WithWeight(-1),
	}
}

func defaultSelectingKeys() selectingKeyMap {
	return selectingKeyMap{
		Left:       key.New("select.prev-panel", "prev panel", "left", "h").WithHelp("←").WithGroup("panel").WithOrder(-20).WithWeight(2),
		Right:      key.New("select.next-panel", "next panel", "right", "l").WithHelp("→").WithGroup("panel").WithOrder(-20).WithWeight(2),
		Tab:        key.New("select.tab-next", "next panel", "tab").WithSecondary().WithOrder(-19),
		ShiftTab:   key.New("select.tab-prev", "prev panel", "shift+tab").WithSecondary().WithOrder(-19),
		Jump:       key.New("select.jump", "jump to panel", "1", "2", "3", "4", "5", "6", "7", "8", "9").WithHelp("1–9").WithSecondary().WithOrder(-18),
		All:        key.New("select.all-here", "all here", "a").WithGroup("all").WithOrder(-8).WithWeight(1),
		AllGlobal:  key.New("select.all", "all", "A").WithGroup("all").WithOrder(-8).WithWeight(1),
		None:       key.New("select.none-here", "none here", "n").WithGroup("none").WithOrder(-7).WithWeight(0),
		NoneGlobal: key.New("select.none", "none", "N").WithGroup("none").WithOrder(-7).WithWeight(0),
		Review:     key.New("select.review", "review", "enter").WithOrder(0).WithWeight(5),
		DryRun:     key.New("select.dry-run", "dry-run", "d").WithOrder(3).WithWeight(0),
		Rescan:     key.New("select.rescan", "rescan", "ctrl+r").WithOrder(5).WithWeight(-1),
		Manage:     key.New("select.manage", "manage backends", "m").WithOrder(6).WithWeight(1),
	}
}

func defaultModalKeys() modalKeyMap {
	return modalKeyMap{
		Apply:  key.New("modal.apply", "apply", "y", "enter").WithHelp("enter/y").WithOrder(0).WithWeight(5),
		Always: key.New("modal.always", "don't ask again", "a").WithOrder(1).WithWeight(3),
		Back:   key.New("modal.back", "cancel", "esc", "b", "n").WithHelp("esc").WithOrder(4).WithWeight(4),
	}
}

func defaultLogKeys() logKeyMap {
	return logKeyMap{
		Up:        key.New("log.up", "scroll up", "up", "k").WithHelp("↑").WithGroup("scroll").WithOrder(-30).WithWeight(2),
		Down:      key.New("log.down", "scroll down", "down", "j").WithHelp("↓").WithGroup("scroll").WithOrder(-30).WithWeight(2),
		PageUp:    key.New("log.page-up", "page up", "pgup", "ctrl+u").WithHelp("pgup").WithGroup("page").WithOrder(-20).WithWeight(0),
		PageDown:  key.New("log.page-down", "page down", "pgdown", "ctrl+d").WithHelp("pgdn").WithGroup("page").WithOrder(-20).WithWeight(0),
		Home:      key.New("log.home", "top", "home", "g").WithHelp("g").WithGroup("top/bottom").WithOrder(-15).WithWeight(0),
		End:       key.New("log.end", "bottom", "end", "G").WithHelp("G").WithGroup("top/bottom").WithOrder(-15).WithWeight(0),
		LogFilter: key.New("log.filter", "filter log", "f").WithOrder(0).WithWeight(2),
	}
}

func defaultDoneKeys() doneKeyMap {
	return doneKeyMap{
		More:     key.New("done.back", "back to updates", "enter", "r").WithHelp("enter").WithOrder(5).WithWeight(4),
		QuitDone: key.New("done.quit", "quit", "q", "esc").WithHelp("q").WithOrder(10).WithWeight(5),
	}
}

func defaultKeys() keyMap {
	return keyMap{
		appKeyMap:       defaultAppKeys(),
		panelKeyMap:     defaultPanelKeys(),
		selectingKeyMap: defaultSelectingKeys(),
		modalKeyMap:     defaultModalKeys(),
		Log:             defaultLogKeys(),
		doneKeyMap:      defaultDoneKeys(),
	}
}

// Register each scope independently so key.Map knows every ID without treating
// keys reused across different screens (e.g. "a" or "enter") as conflicts.
var (
	_ = key.Register(defaultAppKeys())
	_ = key.Register(defaultPanelKeys())
	_ = key.Register(defaultSelectingKeys())
	_ = key.Register(defaultModalKeys())
	_ = key.Register(defaultLogKeys())
	_ = key.Register(defaultDoneKeys())
)
