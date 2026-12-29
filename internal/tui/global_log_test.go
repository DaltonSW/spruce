package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/core"
)

// Only errors, prompts, and raw tool output reach the activity log; progress
// chatter would be noise.
func TestApplyEventGlobalLogFiltering(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})

	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "npm", Phase: "Installing", Item: "typescript"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventProgress, Source: "npm", Fraction: 0.5, Item: "typescript"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventStatus, Source: "npm", Phase: "resolving…"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventItemDone, Source: "npm"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventLog, Source: "npm", Text: "npm error code E423"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPrompt, Source: "npm", Text: "overwrite existing file?"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventError, Source: "npm", Text: "exit status 1"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventDone, Source: "npm"})

	if got, want := len(m.globalLog), 3; got != want {
		t.Fatalf("globalLog has %d entries, want %d (Phase/Progress/Status/ItemDone/Done should be skipped): %+v", got, want, m.globalLog)
	}
	if m.globalLog[0].text != "npm error code E423" {
		t.Errorf("EventLog entry = %q, want raw text unprefixed", m.globalLog[0].text)
	}
	if m.globalLog[1].text != "⏸ overwrite existing file?" {
		t.Errorf("EventPrompt entry = %q, want ⏸-prefixed", m.globalLog[1].text)
	}
	if m.globalLog[2].text != "✗ exit status 1" {
		t.Errorf("EventError entry = %q, want ✗-prefixed", m.globalLog[2].text)
	}
	for _, e := range m.globalLog {
		if e.source != "npm" {
			t.Errorf("entry source = %q, want npm", e.source)
		}
	}
	if m.globalLog[0].isError || m.globalLog[1].isError {
		t.Errorf("EventLog/EventPrompt entries should not be tagged isError: %+v", m.globalLog[:2])
	}
	if !m.globalLog[2].isError {
		t.Errorf("EventError entry should be tagged isError")
	}
	if got, want := m.logBuf.Len(), 3; got != want {
		t.Errorf("logBuf len = %d, want %d", got, want)
	}
	if got, want := m.logErrBuf.Len(), 1; got != want {
		t.Errorf("logErrBuf len = %d, want %d", got, want)
	}
}

// keys.Log.LogFilter toggles failures-only; logPos re-pins to the tail.
func TestLogFilterTogglesFailuresOnly(t *testing.T) {
	m := gridModel(map[string]int{"npm": 1})
	m.applying = map[string][]core.Update{"npm": {{Name: "typescript", Source: "npm"}}}
	m.discovered = []string{"npm"}
	m.state = stateApplying
	m.applyEvent(core.ProgressEvent{Kind: core.EventLog, Source: "npm", Text: "resolving dependencies"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventError, Source: "npm", Item: "typescript", Text: "exit status 1"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventLog, Source: "brew", Text: "downloading"})

	if got, want := len(m.visibleLog()), 3; got != want {
		t.Fatalf("visibleLog() unfiltered = %d entries, want %d", got, want)
	}

	filter := tea.KeyPressMsg{Code: 'f', Text: "f"}
	m, _ = pressKey(m, filter)
	if !m.logFailuresOnly {
		t.Fatalf("LogFilter should toggle logFailuresOnly on")
	}
	if m.logPos != bloom.ViewportEnd {
		t.Fatalf("logPos should reset to ViewportEnd on filter toggle, got %+v", m.logPos)
	}
	visible := m.visibleLog()
	if len(visible) != 1 || !visible[0].isError {
		t.Fatalf("visibleLog() filtered = %+v, want just the one isError entry", visible)
	}

	m, _ = pressKey(m, filter)
	if m.logFailuresOnly {
		t.Fatalf("second LogFilter press should toggle logFailuresOnly back off")
	}
	if len(m.visibleLog()) != 3 {
		t.Fatalf("visibleLog() after toggling off = %d entries, want 3", len(m.visibleLog()))
	}
}

// The global log and its bloom.Buffer are both capped at maxGlobalLogLines.
func TestGlobalLogBounded(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	for range 1005 {
		m.appendGlobalLog("npm", "line", false)
	}
	if len(m.globalLog) != maxGlobalLogLines {
		t.Fatalf("globalLog len = %d, want %d (bounded)", len(m.globalLog), maxGlobalLogLines)
	}
	if m.logBuf.Len() != maxGlobalLogLines {
		t.Fatalf("logBuf len = %d, want %d (bounded)", m.logBuf.Len(), maxGlobalLogLines)
	}
}

// keyLog scrolls the Bloom viewport cleanly between top and ViewportEnd without
// outrunning the buffer bounds.
func TestLogScrollClamping(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.width, m.height = 100, 30
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	for i := range 40 {
		m.appendGlobalLog("brew", fmt.Sprintf("line %02d", i), false)
	}
	// Render once so m.ui.Frame() has the Activity Log viewport geometry.
	m.renderCurrentView()

	up := tea.KeyPressMsg{Code: 'k', Text: "k"}
	down := tea.KeyPressMsg{Code: 'j', Text: "j"}
	home := tea.KeyPressMsg{Code: 'g', Text: "g"}
	end := tea.KeyPressMsg{Code: 'G', Text: "G"}

	// Starts following at the end.
	if m.logPos != bloom.ViewportEnd {
		t.Fatalf("initial logPos = %+v, want ViewportEnd", m.logPos)
	}

	// Up moves away from ViewportEnd.
	m, _ = pressKey(m, up)
	if m.logPos == bloom.ViewportEnd {
		t.Fatalf("Up from ViewportEnd should scroll up into the buffer")
	}

	// Home jumps to line 0, and Up from there stays at line 0.
	m, _ = pressKey(m, home)
	if m.logPos.Line != 0 || m.logPos.Row != 0 {
		t.Fatalf("Home should scroll to top, got %+v", m.logPos)
	}
	m, _ = pressKey(m, up)
	if m.logPos.Line != 0 || m.logPos.Row != 0 {
		t.Fatalf("Up at top should stay clamped at 0, got %+v", m.logPos)
	}

	// End jumps back to ViewportEnd, and Down from there stays at ViewportEnd.
	m, _ = pressKey(m, end)
	if m.logPos != bloom.ViewportEnd {
		t.Fatalf("End should jump to ViewportEnd, got %+v", m.logPos)
	}
	m, _ = pressKey(m, down)
	if m.logPos != bloom.ViewportEnd {
		t.Fatalf("Down at end should stay at ViewportEnd, got %+v", m.logPos)
	}
}

// An EventError alone (npm's "exit status 1") is too terse to diagnose; the
// log must also show the raw output streamed just before it.
func TestActivityLogShowsRawOutputBeforeError(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateApplying
	m.width, m.height = 100, 30

	u := core.Update{Name: "typescript", CurrentVersion: "5.0.0", NewVersion: "5.4.0", Source: "npm"}
	m.discovered = append(m.discovered, "npm")
	m.rows = append(m.rows, row{source: "npm", update: u})
	m.applying = map[string][]core.Update{"npm": {u}}
	m.syncAllPanels()

	m.applyEvent(core.ProgressEvent{Kind: core.EventLog, Source: "npm", Text: "npm error code E423"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventLog, Source: "npm", Text: "npm error 423 Locked"})
	m.applyEvent(core.ProgressEvent{Kind: core.EventError, Source: "npm", Text: "exit status 1"})

	body := m.renderCurrentView()
	for _, want := range []string{"npm error code E423", "npm error 423 Locked", "exit status 1"} {
		if !strings.Contains(normalize(body), normalize(want)) {
			t.Fatalf("activity log missing %q:\n%s", want, body)
		}
	}
}

// On a wide terminal the log tiles into the short brew/flatpak column beside
// the system list, leaving the system column its full height.
func TestActivityLogTilesIntoShortColumn(t *testing.T) {
	m := gridModel(map[string]int{"system": 60, "brew": 10, "flatpak": 6})
	m.width, m.height = 200, 50
	m.applying = m.selectionByBackend()
	m.state = stateApplying

	cols := m.applyLayout()
	if len(cols) != 2 {
		t.Fatalf("got %d columns, want 2", len(cols))
	}
	last := cols[1].boxes[len(cols[1].boxes)-1]
	if last.src != logSrc {
		t.Fatalf("last box in column 1 is %q, want the activity log", last.src)
	}
	if last.w != cols[1].boxes[0].w {
		t.Errorf("log width %d, want its column's width %d", last.w, cols[1].boxes[0].w)
	}
	for c, h := range m.columnHeights(cols) {
		if h > m.selectAvailHeight() {
			t.Errorf("column %d height %d overflows %d", c, h, m.selectAvailHeight())
		}
	}
	if got := m.columnHeights(cols)[1]; got != m.selectAvailHeight() {
		t.Errorf("log column height %d, want it filled to %d", got, m.selectAvailHeight())
	}
	if got, want := m.logPanelContentHeight(), last.h-panelFrameH; got != want {
		t.Errorf("logPanelContentHeight = %d, want %d", got, want)
	}
	for _, b := range cols[0].boxes {
		if b.src == logSrc {
			t.Error("log should not tile into the system column")
		}
	}
}

// Multi-line errors (e.g. PackageKit listing untrusted packages) must split
// into separate log entries so embedded newlines can't break the log panel.
func TestGlobalLogSplitsMultilineErrors(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.applyEvent(core.ProgressEvent{
		Kind:   core.EventError,
		Source: "system",
		Text:   "The following packages cannot be authenticated:\nfoo-1.0\nbar-2.0\n",
	})

	if got, want := len(m.globalLog), 3; got != want {
		t.Fatalf("globalLog len = %d, want %d: %+v", got, want, m.globalLog)
	}
	for i, e := range m.globalLog {
		if !e.isError {
			t.Errorf("entry %d not marked isError: %+v", i, e)
		}
		if strings.Contains(e.text, "\n") {
			t.Errorf("entry %d still contains newline: %q", i, e.text)
		}
	}
}
