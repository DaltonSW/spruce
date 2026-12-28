package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/core"
)

// While Applying, background messages reuse the last frame and schedule one
// catch-up draw; input and leaving Applying redraw immediately.
func TestApplyingFrameLimit(t *testing.T) {
	m := gridModel(map[string]int{"system": 3})
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	m.View()

	drawn := func(msg tea.Msg) bool {
		t.Helper()
		m.Update(msg)
		before := m.lastDraw
		m.View()
		return m.lastDraw != before
	}
	ev := applyEventMsg{ev: core.ProgressEvent{Kind: core.EventStatus, Source: "system", Phase: "working"}}

	m.nextDraw = time.Now().Add(time.Hour)
	if drawn(ev) {
		t.Error("progress event right after a draw should reuse the last frame")
	}
	if !m.drawPending {
		t.Error("a skipped draw must schedule a catch-up draw")
	}
	m.nextDraw = time.Time{} // the gap has passed
	if !drawn(drawMsg{}) || m.drawPending {
		t.Error("catch-up draw should redraw and clear the pending flag")
	}
	m.nextDraw = time.Now().Add(time.Hour)
	if drawn(drawMsg{}) || !m.drawPending {
		t.Error("an early catch-up draw should wait its turn")
	}
	if !drawn(tea.KeyPressMsg{Code: 'f', Text: "f"}) {
		t.Error("key press should redraw immediately")
	}
	if !drawn(tea.WindowSizeMsg{Width: 120, Height: 40}) {
		t.Error("resize should redraw immediately")
	}
	if !drawn(applyDoneMsg{}) {
		t.Error("finishing should redraw immediately")
	}
}
