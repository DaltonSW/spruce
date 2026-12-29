package tui

import (
	"context"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// The Selecting status bar renders selection counts, download totals, focused
// panel indicator, and clickable DRY RUN badge via nav.StatusBar.
func TestStatusBarSelectingAndDryRunClick(t *testing.T) {
	m := gridModel(map[string]int{"system": 3, "brew": 2})
	for i := range m.rows {
		m.rows[i].update.SizeBytes = 5_000_000
	}
	m.width, m.height = 120, 30
	m.dryRun = true

	m.View()
	body := stripANSI(m.renderCurrentView())
	for _, want := range []string{"5 of 5 selected", "25 MB to download", "1/2 system", "DRY RUN"} {
		if !strings.Contains(body, want) {
			t.Errorf("selecting status bar missing %q:\n%s", want, body)
		}
	}

	if _, ok := m.ui.Click(idStatusDryRun); !ok {
		t.Fatal("DRY RUN status segment not clickable in frame")
	}
	if m.dryRun {
		t.Fatal("clicking DRY RUN status segment should disable dry-run")
	}

	// Status bar text and help bar text must share the same left indent.
	lines := strings.Split(body, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 lines, got %d", len(lines))
	}
	statusIndent := len(lines[len(lines)-2]) - len(strings.TrimLeft(lines[len(lines)-2], " "))
	helpIndent := len(lines[len(lines)-1]) - len(strings.TrimLeft(lines[len(lines)-1], " "))
	if statusIndent != helpIndent {
		t.Errorf("status bar left indent (%d) != help bar left indent (%d):\n%q\n%q",
			statusIndent, helpIndent, lines[len(lines)-2], lines[len(lines)-1])
	}
}

// Narrow terminals shorten status bar segments gracefully without overflowing.
func TestStatusBarNarrowShortening(t *testing.T) {
	m := gridModel(map[string]int{"system": 4, "brew": 2})
	for i := range m.rows {
		m.rows[i].update.SizeBytes = 10_000_000
	}
	m.dryRun = true
	m.width, m.height = 42, 24

	out := m.renderCurrentView()
	for i, ln := range strings.Split(out, "\n") {
		if w := lipgloss.Width(ln); w > m.width {
			t.Errorf("line %d width %d exceeds %d: %q", i, w, m.width, ln)
		}
	}
	plain := stripANSI(out)
	// Lower-weight segments shorten first ("60 MB to download" -> "60 MB",
	// "1/2 system" -> "1/2") while higher-weight "6 of 6 selected" and
	// "DRY RUN" stay full.
	if strings.Contains(plain, "60 MB to download") || !strings.Contains(plain, "60 MB") {
		t.Errorf("expected download segment shortened to 60 MB on narrow terminal:\n%s", plain)
	}
	if !strings.Contains(plain, "6 of 6 selected") || !strings.Contains(plain, "DRY RUN") {
		t.Errorf("expected high-weight segments to stay intact on narrow terminal:\n%s", plain)
	}
}

// Applying and Done status bars show progress, DONE/failed state, and a
// clickable log-filter segment.
func TestStatusBarApplyingAndDone(t *testing.T) {
	m := gridModel(map[string]int{"system": 2, "brew": 1})
	m.width, m.height = 120, 30
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	m.progress = map[string]*srcState{
		"system": {finished: true},
		"brew":   {finished: false},
	}

	m.View()
	body := stripANSI(m.renderCurrentView())
	for _, want := range []string{"applying", "1 of 2 package managers finished", "log: all"} {
		if !strings.Contains(body, want) {
			t.Errorf("applying status bar missing %q:\n%s", want, body)
		}
	}

	// Clicking the log filter segment flips failures-only mode.
	if _, ok := m.ui.Click(idStatusLogFilter); !ok {
		t.Fatal("log filter status segment not clickable in frame")
	}
	if !m.logFailuresOnly {
		t.Fatal("clicking log filter status segment should enable failures-only filter")
	}
	if !strings.Contains(stripANSI(m.renderCurrentView()), "log: failures") {
		t.Errorf("status bar should reflect active failures-only filter")
	}

	// Done state with a failure surfaces DONE badge and failure count.
	m.progress["brew"] = &srcState{finished: true, failed: true, errText: "boom"}
	m.state = stateDone
	doneBody := stripANSI(m.renderCurrentView())
	for _, want := range []string{"DONE", "2 of 2 package managers finished", "1 failed"} {
		if !strings.Contains(doneBody, want) {
			t.Errorf("done status bar missing %q:\n%s", want, doneBody)
		}
	}
}

// Discovering screen renders its status bar badge cleanly.
func TestStatusBarDiscovering(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.width, m.height = 100, 24

	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "DISCOVERING") {
		t.Errorf("discovering screen missing DISCOVERING status badge:\n%s", body)
	}
}
