package tui

import "testing"

// The header card's comet runs only while checking or applying, and never
// changes the header's text or size.
func TestHeaderCometOnlyWhileBusy(t *testing.T) {
	m := gridModel(map[string]int{"system": 3})
	idle := m.ui.Render(100, 0, m.headerNode())

	m.state = stateApplying
	busy := m.ui.Render(100, 0, m.headerNode())
	if busy == idle {
		t.Error("header should show the comet while applying")
	}
	if stripANSI(busy) != stripANSI(idle) {
		t.Error("comet must not change the header's text or size")
	}

	m.state = stateDone
	if m.ui.Render(100, 0, m.headerNode()) != idle {
		t.Error("header should return to its idle border when done")
	}
}
