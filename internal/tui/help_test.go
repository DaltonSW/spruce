package tui

import (
	"strings"
	"testing"

	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/style"
	"bloomfx.dev/petals/feedback"
	tea "charm.land/bubbletea/v2"
)

// pressKey renders the current layout so Bloom's frame holds the active key
// handlers, then routes msg through Model.Update.
func pressKey(m *Model, msg tea.KeyPressMsg) (*Model, tea.Cmd) {
	m.renderCurrentView()
	tm, cmd := m.Update(msg)
	return tm.(*Model), cmd
}

// containsQuit reports whether executing cmd (or any nested tea.BatchMsg)
// produces a tea.QuitMsg.
func containsQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	return msgHasQuit(cmd())
}

func msgHasQuit(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		for _, c := range msg {
			if containsQuit(c) {
				return true
			}
		}
	}
	return false
}

// The footer bar reflects the active screen's Bloom keybindings and ends with
// the overlay's ? help / ? more hint.
func TestHelpBarReflectsActiveBindings(t *testing.T) {
	m := gridModel(map[string]int{"system": 4, "brew": 2})
	m.width, m.height = 140, 30

	sel := stripANSI(m.renderCurrentView())
	for _, want := range []string{"↑↓ move", "←→ panel", "space toggle", "enter review", "q quit", "?"} {
		if !strings.Contains(sel, want) {
			t.Errorf("selecting help bar missing %q:\n%s", want, sel)
		}
	}

	// Opening the review modal updates the bar to show modal bindings instead.
	m.openReview(m.selectionByBackend())
	rev := stripANSI(m.renderCurrentView())
	for _, want := range []string{"apply", "dry-run", "cancel", "quit"} {
		if !strings.Contains(rev, want) {
			t.Errorf("review modal help bar missing %q:\n%s", want, rev)
		}
	}
	if strings.Contains(rev, "space toggle") {
		t.Errorf("review modal should not show selecting-only binding:\n%s", rev)
	}
}

// Pressing ? opens the petals/help Overlay with named scopes and secondary
// bindings; pressing ? or esc closes it again.
func TestHelpOverlayOpenFilterAndClose(t *testing.T) {
	m := gridModel(map[string]int{"system": 4, "brew": 2})
	m.width, m.height = 120, 30
	m.ui.SetTheme(style.New(spruceTheme().Palette(), style.WithMotion(anim.Off)))

	if m.helpOverlay.IsOpen() {
		t.Fatal("help overlay should start closed")
	}

	m, _ = pressKey(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.helpOverlay.IsOpen() {
		t.Fatal("pressing ? should open help overlay")
	}

	body := stripANSI(m.renderCurrentView())
	for _, want := range []string{"Keys", "Panel", "Updates", "page up", "install all here", "manage backends"} {
		if !strings.Contains(body, want) {
			t.Errorf("help overlay missing %q:\n%s", want, body)
		}
	}

	// Esc closes the overlay when the filter is empty.
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.helpOverlay.IsOpen() {
		t.Fatal("pressing esc should close help overlay")
	}
}

// Annotate marks bindings unavailable when preconditions aren't met (e.g.
// review with nothing selected, rescan while checking, toggle on pinned row).
func TestHelpAnnotateReflectsState(t *testing.T) {
	m := gridModel(map[string]int{"system": 2})
	m.setAll(false)
	m.checking["system"] = true
	m.rows[0].update.Pinned = true
	m.renderCurrentView()

	byID := map[string]feedback.Status{}
	for _, h := range m.helpBar.Hints() {
		byID[h.ID] = h.Status
	}
	if byID["select.review"] != feedback.Unavailable {
		t.Errorf("select.review status with nothing selected = %v, want Unavailable", byID["select.review"])
	}
	if byID["select.rescan"] != feedback.Unavailable {
		t.Errorf("select.rescan status while checking = %v, want Unavailable", byID["select.rescan"])
	}
	if byID["panel.toggle"] != feedback.Unavailable {
		t.Errorf("panel.toggle status on pinned row = %v, want Unavailable", byID["panel.toggle"])
	}
}

// Modal keyboard shortcuts (y, d, tab, esc) work through Bloom's key routing
// and focus navigation.
func TestModalKeyRouting(t *testing.T) {
	m := gridModel(map[string]int{"system": 2})
	m.width, m.height = 100, 30
	m.openReview(m.selectionByBackend())

	// d toggles dry-run inside the review modal.
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'd', Text: "d"})
	if !m.dryRun {
		t.Fatal("d in review modal should toggle dry-run on")
	}

	// Tab moves focus from Apply -> Dry-run -> Cancel, then Enter presses Cancel.
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.focusMgr.Is(idBtnDryRun) {
		t.Fatalf("first tab should focus dry-run button, got %q", m.focusMgr.Current())
	}
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if !m.focusMgr.Is(idBtnCancel) {
		t.Fatalf("second tab should focus cancel button, got %q", m.focusMgr.Current())
	}
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.state != stateSelecting {
		t.Fatalf("enter on focused cancel button should return to selecting, got %v", m.state)
	}
}

// Manage-backends modal supports j/k navigation, space toggling, and esc close
// through Bloom's modal key handlers.
func TestManageBackendsKeyRouting(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.allNames = []string{"brew", "npm"}
	m.demo = true
	m.width, m.height = 100, 30

	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if m.state != stateManageBackends {
		t.Fatalf("m should open manage backends modal, got %v", m.state)
	}

	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.manageCursor != 1 {
		t.Fatalf("j should move manageCursor to 1, got %d", m.manageCursor)
	}

	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if !m.cfg.IsIgnored("npm") {
		t.Fatal("space should toggle npm as ignored")
	}

	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.state != stateSelecting {
		t.Fatalf("esc should close manage backends modal, got %v", m.state)
	}
}

// Done screen supports enter (back to updates) and q (quit) via Bloom routing.
func TestDoneKeyRouting(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.width, m.height = 100, 30
	m.applying = m.selectionByBackend()
	m.progress = map[string]*srcState{"brew": {finished: true}}
	m.state = stateDone

	body := stripANSI(m.renderCurrentView())
	for _, want := range []string{"back to updates", "q quit"} {
		if !strings.Contains(body, want) {
			t.Errorf("done help bar missing %q:\n%s", want, body)
		}
	}

	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.state != stateSelecting {
		t.Fatalf("enter on done screen should return to selecting, got %v", m.state)
	}

	// q on done screen quits.
	m.applying = m.selectionByBackend()
	m.state = stateDone
	_, cmd := pressKey(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !containsQuit(cmd) {
		t.Fatal("q on done screen should quit")
	}
}

// Filtering inside the help overlay and pressing Enter closes the overlay and
// runs the matched binding on the next frame via bloom.Root.RunNext.
func TestHelpOverlayRunMatchedBinding(t *testing.T) {
	m := gridModel(map[string]int{"system": 3, "brew": 2})
	m.width, m.height = 120, 30
	m.ui.SetTheme(style.New(spruceTheme().Palette(), style.WithMotion(anim.Off)))

	// Open overlay.
	m, _ = pressKey(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.helpOverlay.IsOpen() {
		t.Fatal("help overlay should be open")
	}

	// Type "dry-run" into the filter, then press Enter.
	for _, r := range "dry-run" {
		m, _ = pressKey(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	var cmd tea.Cmd
	m, cmd = pressKey(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.helpOverlay.IsOpen() {
		t.Fatal("pressing enter on a match should close the overlay")
	}
	if cmd == nil {
		t.Fatal("expected RunNext command from overlay")
	}

	// Bubble Tea renders the frame without the overlay before delivering RunNext.
	m.renderCurrentView()
	deliverBatch(m, cmd)

	if !m.dryRun {
		t.Fatal("running dry-run from help overlay should toggle m.dryRun on")
	}
}

// deliverBatch runs cmd (unwrapping tea.BatchMsg) and feeds its messages to m.Update.
func deliverBatch(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			deliverBatch(m, c)
		}
		return
	}
	m.Update(msg)
}

// Ctrl+C still quits even while the help overlay is open (Priority binding on idApp).
func TestCancelWorksWhileHelpOverlayOpen(t *testing.T) {
	m := gridModel(map[string]int{"system": 2})
	m.width, m.height = 120, 30
	m.ui.SetTheme(style.New(spruceTheme().Palette(), style.WithMotion(anim.Off)))

	m, _ = pressKey(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if !m.helpOverlay.IsOpen() {
		t.Fatal("help overlay should be open")
	}

	_, cmd := pressKey(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !containsQuit(cmd) {
		t.Fatal("ctrl+c should quit even while help overlay is open")
	}
}
