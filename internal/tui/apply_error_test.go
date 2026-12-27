package tui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"go.dalton.dog/spruce/internal/core"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// normalize strips ANSI styling and all whitespace/box-drawing so wrapped text
// can be matched regardless of where the line breaks fell.
func normalize(s string) string {
	s = ansiRE.ReplaceAllString(s, "")
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\n', '\t', '│', '╭', '╮', '╰', '╯', '─':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// A failed apply must render the backend's whole error wrapped, not truncated.
func TestFailedApplyShowsFullError(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateApplying
	m.width, m.height = 80, 30

	u := core.Update{Name: "amd-gpu-firmware", CurrentVersion: "1", NewVersion: "2", Source: "system"}
	m.discovered = append(m.discovered, "system")
	m.rows = append(m.rows, row{source: "system", update: u})
	m.applying = map[string][]core.Update{"system": {u}}
	m.syncAllPanels()

	longErr := "could not depsolve transaction: nothing provides libfoo.so.6 " +
		"needed by amd-gpu-firmware from updates, and the package id was rejected outright"
	m.applyEvent(core.ProgressEvent{Kind: core.EventError, Source: "system", Text: longErr})

	body := m.viewApplying()

	if !strings.Contains(normalize(body), normalize(longErr)) {
		t.Fatalf("full error not present in panel (was truncated):\n%s", body)
	}
	// And it must still fit the terminal width.
	for _, line := range strings.Split(body, "\n") {
		if w := lipgloss.Width(line); w > m.width {
			t.Fatalf("line exceeds width %d (%d): %q", m.width, w, line)
		}
	}
}

// A failed apply with far more packages than fit on screen must still reserve
// room at the bottom of the panel for the full wrapped error.
func TestFailedApplyShowsFullErrorWithLargePackageList(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateApplying
	m.width, m.height = 80, 24

	m.discovered = append(m.discovered, "system")
	pkgs := make([]core.Update, 80)
	for i := range pkgs {
		u := core.Update{
			Name:           "pkg-" + string(rune('a'+i%26)) + "-" + string(rune('0'+i/26)),
			CurrentVersion: "1.0",
			NewVersion:     "2.0",
			Source:         "system",
		}
		pkgs[i] = u
		m.rows = append(m.rows, row{source: "system", update: u})
	}
	m.applying = map[string][]core.Update{"system": pkgs}
	m.syncAllPanels()

	errMsg := "Failed to download packages (repository metadata may be stale — press enter then ctrl+r to rescan)"
	m.applyEvent(core.ProgressEvent{Kind: core.EventError, Source: "system", Text: errMsg})

	body := m.viewApplying()
	if !strings.Contains(normalize(body), normalize(errMsg)) {
		t.Fatalf("full error was clipped out of large failed panel:\n%s", body)
	}
	for _, line := range strings.Split(body, "\n") {
		if w := lipgloss.Width(line); w > m.width {
			t.Fatalf("line exceeds width %d (%d): %q", m.width, w, line)
		}
	}
}

// A single-package panel has no room for the bottom line, so the transaction
// status (dnf5's silent depsolve) must surface on the package row itself.
func TestPrepStatusShowsOnRow(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateApplying
	m.width, m.height = 80, 24

	u := core.Update{Name: "amd-gpu-firmware", CurrentVersion: "1", NewVersion: "2", Source: "system"}
	m.discovered = append(m.discovered, "system")
	m.rows = append(m.rows, row{source: "system", update: u})
	m.applying = map[string][]core.Update{"system": {u}}
	m.syncAllPanels()

	// Transaction is resolving deps; no package has gone active yet (item == "").
	m.applyEvent(core.ProgressEvent{Kind: core.EventStatus, Source: "system", Phase: "resolving dependencies…"})

	body := m.viewApplying()
	if !strings.Contains(normalize(body), normalize("resolving dependencies…")) {
		t.Fatalf("prep status not shown on the package row:\n%s", body)
	}
}

// Pressing Ctrl+C during an active apply cancels the context and waits for
// applyDoneMsg (so backends can clean up) before quitting; a second Ctrl+C
// quits immediately.
func TestCancelDuringApplyWaitsForCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := New(ctx, cancel, Options{})
	m.state = stateApplying
	m.applyCh = make(chan core.ProgressEvent)

	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	tm, cmd := m.handleKey(ctrlC)
	m = tm.(*Model)
	if ctx.Err() == nil {
		t.Fatal("Ctrl+C must cancel ctx")
	}
	if !m.cancelling {
		t.Fatal("first Ctrl+C during apply should enter cancelling state")
	}
	if cmd == nil {
		t.Fatal("expected failsafe timeout command")
	}

	// Status line should clearly tell the user cancellation is underway.
	m.width, m.height = 100, 24
	u := core.Update{Name: "ripgrep", CurrentVersion: "14.0", NewVersion: "14.1", Source: "brew"}
	m.discovered = []string{"brew"}
	m.applying = map[string][]core.Update{"brew": {u}}
	body := normalize(m.viewApplying())
	if !strings.Contains(body, normalize("cancelling…")) || !strings.Contains(body, normalize("force quit")) {
		t.Fatalf("expected cancelling indicator in apply view:\n%s", m.viewApplying())
	}

	// Once apply finishes draining, Update returns tea.Quit.
	_, quitCmd := m.Update(applyDoneMsg{})
	if quitCmd == nil {
		t.Fatal("applyDoneMsg while cancelling should return tea.Quit")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg after applyDoneMsg, got %T", quitCmd())
	}

	// A second Ctrl+C while cancelling quits immediately.
	_, forceCmd := m.handleKey(ctrlC)
	if forceCmd == nil {
		t.Fatal("second Ctrl+C should return tea.Quit")
	}
	if _, ok := forceCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on second Ctrl+C, got %T", forceCmd())
	}
}
