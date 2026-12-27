package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"bloomfx.dev/bloom"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"go.dalton.dog/spruce/internal/core"
)

// gridModel builds a Selecting model with a large System backend plus a few
// small ones. Height derives from the banner so panels always get the same
// room below the header.
func gridModel(counts map[string]int) *Model {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateSelecting
	m.width = 100
	m.height = m.headerHeight(m.width) + 23
	for _, src := range []string{"system", "brew", "flatpak", "snap"} {
		n, ok := counts[src]
		if !ok {
			continue
		}
		m.discovered = append(m.discovered, src)
		for i := range n {
			u := core.Update{
				Name:           fmt.Sprintf("%s-pkg-%03d", src, i),
				CurrentVersion: "1.2.3",
				NewVersion:     "1.2.4",
				Source:         src,
			}
			m.rows = append(m.rows, row{source: src, update: u})
			m.selected[u.ID()] = true
		}
	}
	m.syncAllPanels()
	return m
}

// Every backend panel must stay visible no matter where the cursor is in the
// big System list.
func TestPanelsAlwaysVisible(t *testing.T) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})

	m.setCursor("system", 219)
	body := stripANSI(m.renderCurrentView())

	for _, want := range []string{"SYSTEM", "BREW", "FLATPAK", "SNAP"} {
		if !strings.Contains(body, want) {
			t.Errorf("panel %q not visible:\n%s", want, body)
		}
	}
}

// The full render must fit inside the terminal: no line wider than width, no
// more lines than height.
func TestSelectingFitsTerminal(t *testing.T) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})

	for _, cur := range []int{0, 100, 219} {
		m.setCursor("system", cur)
		full := m.renderCurrentView()

		lines := strings.Split(full, "\n")
		if len(lines) > m.height {
			t.Errorf("cur=%d: %d lines exceeds height %d", cur, len(lines), m.height)
		}
		for i, ln := range lines {
			if w := lipgloss.Width(ln); w > m.width {
				t.Errorf("cur=%d line %d width %d exceeds %d: %q", cur, i, w, m.width, ln)
			}
		}
	}
}

// panelLayout sizes each panel to its content; only when the naturals overflow
// does the tallest (the big system list) shrink, leaving the small panels whole.
func TestPanelLayoutContentSized(t *testing.T) {
	// Everything fits: each panel is exactly border(2)+content (title sits on top edge).
	if got := panelLayout([]int{8, 1, 3}, 40, minStackPanelH); !equalInts(got, []int{10, 3, 5}) {
		t.Errorf("fitting layout = %v, want [10 3 5]", got)
	}

	// Overflow: small panels stay at their natural height, the big one absorbs
	// the shrink, and the heights sum to exactly availH.
	got := panelLayout([]int{200, 1, 4}, 30, minStackPanelH)
	if sum(got) != 30 {
		t.Errorf("overflow layout %v sums to %d, want 30", got, sum(got))
	}
	if got[1] != 3 || got[2] != 6 {
		t.Errorf("small panels shrank: got %v, want brew=3 flatpak=6", got)
	}
	if got[0] <= got[2] {
		t.Errorf("system panel %d should still be the tallest in %v", got[0], got)
	}

	// Tight fit: system drains to the floor first, so an 8-update backend keeps
	// its full 10 lines even when system shrinks below it.
	tight := panelLayout([]int{100, 8}, 18, minStackPanelH)
	if sum(tight) != 18 {
		t.Errorf("tight layout %v sums to %d, want 18", tight, sum(tight))
	}
	if tight[1] != 10 {
		t.Errorf("small panel should stay whole at 10, got %v", tight)
	}
	if tight[0] >= tight[1] {
		t.Errorf("system should shrink below the whole small panel, got %v", tight)
	}
}

func sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t += x
	}
	return t
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Panels stack vertically at full width: the render fits the terminal, keeps
// every panel visible, and navigation stays panel-local.
func TestStackedLayout(t *testing.T) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 50, Height: 40})
	m = updated.(*Model)

	full := m.renderCurrentView()
	lines := strings.Split(full, "\n")
	if len(lines) > m.height {
		t.Errorf("%d lines exceeds height %d", len(lines), m.height)
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > m.width {
			t.Errorf("line %d width %d exceeds %d: %q", i, w, m.width, ln)
		}
	}
	plain := stripANSI(full)
	for _, want := range []string{"SYSTEM", "BREW", "FLATPAK", "SNAP"} {
		if !strings.Contains(plain, want) {
			t.Errorf("panel %q not visible in stacked layout:\n%s", want, plain)
		}
	}

	// Navigation is panel-local: moving down past the end of the system list must
	// NOT leave the system panel — the cursor sticks and Tab is how you switch.
	m.setFocus(0)
	m.setCursor("system", 219)
	m.moveCursor(1)
	if m.focus != 0 {
		t.Errorf("focus should stay on the system panel; navigation is panel-local")
	}
	if m.cursors["system"] != 219 {
		t.Errorf("cursor should stick at the last row, got %d want 219", m.cursors["system"])
	}

	// Tab advances focus to the next panel.
	tm2, _ := m.keySelecting(tea.KeyPressMsg{Code: tea.KeyTab})
	m = tm2.(*Model)
	if m.focus != 1 {
		t.Errorf("Tab should move focus to the next panel, got focus=%d", m.focus)
	}
}

// A backend that was detected but has no updates still gets a panel, showing
// the up-to-date note.
func TestEmptyBackendShowsPanel(t *testing.T) {
	m := gridModel(map[string]int{"system": 30, "brew": 4, "snap": 0})

	if got := len(m.panels()); got != 3 {
		t.Fatalf("expected 3 panels (incl. empty snap), got %d", got)
	}
	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "SNAP") {
		t.Errorf("empty backend panel missing:\n%s", body)
	}
	if !strings.Contains(body, "Everything up-to-date!") {
		t.Errorf("empty backend should show up-to-date note:\n%s", body)
	}
}

// fakeBackend is a minimal core.Backend; only Name() matters for the view.
type fakeBackend struct{ name string }

func (f fakeBackend) Name() string    { return f.name }
func (f fakeBackend) Icon() string    { return "" }
func (f fakeBackend) Color() string   { return "" }
func (f fakeBackend) Available() bool { return true }
func (f fakeBackend) Check(context.Context) ([]core.Update, error) {
	return nil, nil
}
func (f fakeBackend) Plan(context.Context, []core.Update) (core.Plan, error) {
	return core.Plan{}, nil
}
func (f fakeBackend) Apply(context.Context, core.Plan) (<-chan core.ProgressEvent, error) {
	return nil, nil
}

// Streaming discovery: panels appear (as spinners) on availableMsg, then a
// backend's panel fills in only once its checkedMsg arrives.
func TestStreamingDiscovery(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.width, m.height = 100, 30

	backends := []core.Backend{fakeBackend{"system"}, fakeBackend{"brew"}}
	tm, _ := m.onAvailable(availableMsg{backends: backends})
	m = tm.(*Model)

	if m.state != stateSelecting {
		t.Fatalf("expected stateSelecting after availableMsg, got %v", m.state)
	}
	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "SYSTEM") || !strings.Contains(body, "BREW") {
		t.Fatalf("both panels should show immediately:\n%s", body)
	}
	if !strings.Contains(body, "checking for updates") {
		t.Errorf("panels should show a checking spinner while pending:\n%s", body)
	}

	res := checkResult{
		Backend: fakeBackend{"brew"},
		Updates: []core.Update{
			{Name: "ripgrep", CurrentVersion: "14.0", NewVersion: "14.1", Source: "brew"},
			{Name: "fd", CurrentVersion: "9", NewVersion: "10", Source: "brew"},
		},
	}
	tm, _ = m.onChecked(checkedMsg{result: res})
	m = tm.(*Model)

	if m.checking["brew"] {
		t.Error("brew should no longer be checking")
	}
	if !m.checking["system"] {
		t.Error("system should still be checking")
	}
	body = stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "ripgrep") {
		t.Errorf("brew's updates should have popped in:\n%s", body)
	}
}

// Regression: a panel synced while it had zero rows must show every row once
// its check arrives.
func TestStreamingFillShowsAllRows(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = updated.(*Model)

	backends := []core.Backend{
		fakeBackend{"system"}, fakeBackend{"brew"}, fakeBackend{"flatpak"}, fakeBackend{"snap"},
	}
	tm, _ := m.onAvailable(availableMsg{backends: backends})
	m = tm.(*Model)

	stream := []struct {
		name string
		n    int
	}{{"snap", 0}, {"system", 12}, {"brew", 6}, {"flatpak", 3}}
	for _, s := range stream {
		ups := make([]core.Update, s.n)
		for i := range ups {
			ups[i] = core.Update{
				Name:           fmt.Sprintf("%s-pkg-%03d", s.name, i),
				CurrentVersion: "1.0.0", NewVersion: "1.0.1", Source: s.name,
			}
		}
		tm, _ = m.onChecked(checkedMsg{result: checkResult{Backend: fakeBackend{s.name}, Updates: ups}})
		m = tm.(*Model)
	}

	body := stripANSI(m.renderCurrentView())
	for _, p := range []struct {
		name string
		n    int
	}{{"brew", 6}, {"flatpak", 3}} {
		for i := 0; i < p.n; i++ {
			want := fmt.Sprintf("%s-pkg-%03d", p.name, i)
			if !strings.Contains(body, want) {
				t.Errorf("%s row %q missing — last rows clipped after streaming fill:\n%s", p.name, want, body)
			}
		}
	}
}

// Review is a floating modal summarizing counts per backend; backends with
// nothing selected are omitted, and the composited view still fits the terminal.
func TestReviewModal(t *testing.T) {
	m := gridModel(map[string]int{"system": 50, "brew": 4, "snap": 0})
	m.state = stateReviewing
	for _, r := range m.sourceRows("brew") {
		m.selected[r.update.ID()] = false
	}

	modal := stripANSI(bloom.Render(80, 24, bloom.Overlay(bloom.Text(""), m.reviewModalLayer())))
	if !strings.Contains(modal, "Apply updates?") {
		t.Errorf("modal missing title:\n%s", modal)
	}
	if !strings.Contains(modal, "SYSTEM") {
		t.Errorf("modal missing system count:\n%s", modal)
	}
	if strings.Contains(modal, "BREW") {
		t.Errorf("brew has no selections and should be absent from the modal:\n%s", modal)
	}
	if !strings.Contains(modal, "across") {
		t.Errorf("modal should summarize the total across managers:\n%s", modal)
	}

	full := m.renderCurrentView()
	lines := strings.Split(full, "\n")
	if len(lines) > m.height {
		t.Errorf("composited review is %d lines, exceeds height %d", len(lines), m.height)
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > m.width {
			t.Errorf("review line %d width %d exceeds %d", i, w, m.width)
		}
	}
}

// Clicking buttons inside the review modal triggers their handlers via Bloom.
func TestReviewModalMouseButtons(t *testing.T) {
	m := gridModel(map[string]int{"system": 3})
	m.openReview(m.selectionByBackend())
	m.View() // draw frame so m.ui.Click has geometry

	// Click Dry-run button inside modal.
	if _, ok := m.ui.Click(idBtnDryRun); !ok {
		t.Fatal("dry-run button not found in modal frame")
	}
	if !m.dryRun {
		t.Fatal("clicking dry-run button should enable dry-run")
	}

	// Click Cancel button inside modal.
	if _, ok := m.ui.Click(idBtnCancel); !ok {
		t.Fatal("cancel button not found in modal frame")
	}
	if m.state != stateSelecting {
		t.Fatalf("clicking cancel should return to stateSelecting, got %v", m.state)
	}
}

// Clicking a panel box focuses that backend panel via Bloom's mouse + Focus.
func TestPanelClickFocusesBackend(t *testing.T) {
	m := gridModel(map[string]int{"system": 5, "brew": 3, "flatpak": 2})
	m.View()

	if _, ok := m.ui.Click(panelID("flatpak")); !ok {
		t.Fatal("flatpak panel not found in frame")
	}
	if got := m.focusedSource(); got != "flatpak" {
		t.Fatalf("focusedSource after clicking flatpak panel = %q, want flatpak", got)
	}
}

// Dry run is toggleable from the UI and reflected with a badge.
func TestDryRunToggle(t *testing.T) {
	m := gridModel(map[string]int{"system": 5, "brew": 2})
	if m.dryRun {
		t.Fatal("dry run should default off")
	}
	d := tea.KeyPressMsg{Code: 'd', Text: "d"}

	tm, _ := m.keySelecting(d)
	m = tm.(*Model)
	if !m.dryRun {
		t.Fatal("d should enable dry run")
	}
	if !strings.Contains(stripANSI(m.renderCurrentView()), "DRY RUN") {
		t.Errorf("badge should appear when dry run is on:\n%s", m.renderCurrentView())
	}

	tm, _ = m.keySelecting(d)
	m = tm.(*Model)
	if m.dryRun {
		t.Fatal("d should toggle dry run back off")
	}
}

// In Bubble Tea v2 a space keypress stringifies to "space" (not " "), so the
// binding must register "space".
func TestSpaceToggle(t *testing.T) {
	m := gridModel(map[string]int{"system": 3})
	r, ok := m.currentRow()
	if !ok {
		t.Fatal("expected a focused row")
	}
	id := r.update.ID()
	if !m.selected[id] {
		t.Fatal("row should start selected in gridModel")
	}

	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	if got := space.String(); got != "space" {
		t.Fatalf("space keypress stringifies to %q, want %q", got, "space")
	}

	tm, _ := m.keySelecting(space)
	m = tm.(*Model)
	if m.selected[id] {
		t.Fatal("space should deselect the focused row")
	}

	tm, _ = m.keySelecting(space)
	m = tm.(*Model)
	if !m.selected[id] {
		t.Fatal("space should re-select the focused row")
	}
}

// The Applying view lists each selected package with a live status icon, scrolls
// to keep the active item in view, and still fits the terminal.
func TestApplyPanelListsPackages(t *testing.T) {
	m := gridModel(map[string]int{"system": 40, "brew": 3})
	m.height += 2 + minLogBandH
	m.applying = m.selectionByBackend()
	m.state = stateApplying

	sysPkgs := m.applying["system"]
	m.progress["system"] = &srcState{
		done:     5,
		item:     sysPkgs[7].Name,
		phase:    "Updating",
		fraction: 0.5,
		seen:     map[string]bool{sysPkgs[7].Name: true},
	}

	body := m.renderCurrentView()
	plain := stripANSI(body)

	if !strings.Contains(plain, sysPkgs[7].Name) {
		t.Errorf("active package %q not shown:\n%s", sysPkgs[7].Name, plain)
	}
	if !strings.Contains(plain, "✓") {
		t.Errorf("expected a done check mark:\n%s", plain)
	}
	if !strings.Contains(plain, "○") {
		t.Errorf("expected a pending marker:\n%s", plain)
	}

	for i, ln := range strings.Split(body, "\n") {
		if w := lipgloss.Width(ln); w > m.width {
			t.Errorf("apply line %d width %d exceeds %d: %q", i, w, m.width, ln)
		}
	}
}

// pkgRowStatus classifies packages from whatever a backend reported, including
// the PackageKit case (no per-item Done, only named active item + seen-set).
func TestPkgRowStatus(t *testing.T) {
	st := &srcState{done: 2, item: "c", seen: map[string]bool{"a": true, "b": true, "c": true}}
	cases := []struct {
		i    int
		name string
		want pkgStat
	}{
		{0, "a", statDone},
		{1, "b", statDone},
		{2, "c", statActive},
		{3, "d", statPending},
	}
	for _, c := range cases {
		if got := pkgRowStatus(c.i, c.name, st); got != c.want {
			t.Errorf("pkgRowStatus(%d,%q)=%v, want %v", c.i, c.name, got, c.want)
		}
	}

	pk := &srcState{done: 0, item: "c", seen: map[string]bool{"a": true, "b": true, "c": true}}
	if got := pkgRowStatus(0, "a", pk); got != statDone {
		t.Errorf("seen package should be done, got %v", got)
	}
	if got := pkgRowStatus(2, "c", pk); got != statActive {
		t.Errorf("active package should be active, got %v", got)
	}
	if got := pkgRowStatus(3, "d", pk); got != statPending {
		t.Errorf("unseen package should be pending, got %v", got)
	}

	f := &srcState{done: 1, item: "b", failed: true, finished: true, seen: map[string]bool{"a": true, "b": true}}
	if got := pkgRowStatus(0, "a", f); got != statDone {
		t.Errorf("pre-failure package should stay done, got %v", got)
	}
	if got := pkgRowStatus(1, "b", f); got != statFailed {
		t.Errorf("active-at-failure package should be failed, got %v", got)
	}
}

// Download sizes flow through to the selecting status line, review modal,
// apply rows and footer; the apply header carries an elapsed timer.
func TestSizeAndTimingDisplay(t *testing.T) {
	m := gridModel(map[string]int{"system": 6, "brew": 2})
	for i := range m.rows {
		m.rows[i].update.SizeBytes = 10_000_000 // 10 MB each → 80 MB total
	}
	m.width, m.height = 100, 30

	sel := stripANSI(m.renderCurrentView())
	if !strings.Contains(sel, "10 MB") {
		t.Errorf("selecting rows should show per-package size:\n%s", sel)
	}
	if !strings.Contains(sel, "80 MB to download") {
		t.Errorf("selecting status should show the selection total:\n%s", sel)
	}

	m.state = stateReviewing
	if mod := stripANSI(m.renderCurrentView()); !strings.Contains(mod, "80 MB to download") {
		t.Errorf("review modal should summarize total download size:\n%s", mod)
	}

	m.width = 160
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	sysPkgs := m.applying["system"]
	st := &srcState{done: 3, fraction: 0.5, phase: "Downloading", item: sysPkgs[3].Name}
	st.started = time.Now().Add(-10 * time.Second)
	st.markSeen(sysPkgs[3].Name)
	m.progress["system"] = st
	app := stripANSI(m.renderCurrentView())
	if !strings.Contains(app, "10 MB") {
		t.Errorf("apply rows should show per-package size:\n%s", app)
	}
	if !strings.Contains(app, "5.0 MB/10 MB") {
		t.Errorf("active row should show live downloaded/size:\n%s", app)
	}
	if !strings.Contains(app, "ETA") {
		t.Errorf("apply footer should show an ETA when sizes are known:\n%s", app)
	}
	if !strings.Contains(app, "/s") {
		t.Errorf("apply footer should show a download rate:\n%s", app)
	}
	for _, w := range []int{160, 74} {
		m.width = w
		for i, ln := range strings.Split(m.renderCurrentView(), "\n") {
			if lw := lipgloss.Width(ln); lw > m.width {
				t.Errorf("w=%d apply line %d width %d exceeds %d: %q", w, i, lw, m.width, ln)
			}
		}
	}
}

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, ""},
		{-5, ""},
		{512, "512 B"},
		{50_300, "50 kB"},
		{138_900_000, "139 MB"},
		{1_500_000_000, "1.5 GB"},
	}
	for _, c := range cases {
		if got := formatBytes(c.n); got != c.want {
			t.Errorf("formatBytes(%d)=%q, want %q", c.n, got, c.want)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0:00"},
		{42 * time.Second, "0:42"},
		{83 * time.Second, "1:23"},
		{3661 * time.Second, "1:01:01"},
	}
	for _, c := range cases {
		if got := formatDuration(c.d); got != c.want {
			t.Errorf("formatDuration(%v)=%q, want %q", c.d, got, c.want)
		}
	}
}

// A single backend should render as one full-width panel without panicking.
func TestSelectingSinglePanel(t *testing.T) {
	m := gridModel(map[string]int{"brew": 5})
	if got := len(m.panels()); got != 1 {
		t.Fatalf("expected 1 panel, got %d", got)
	}
	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "BREW") {
		t.Errorf("single panel missing title:\n%s", body)
	}
}

// Pressing a panel's number focuses it directly; a digit past the panel count is
// a no-op (focus doesn't move, no panic).
func TestNumberJump(t *testing.T) {
	m := gridModel(map[string]int{"system": 8, "brew": 3, "flatpak": 2, "snap": 1})
	if len(m.panels()) != 4 {
		t.Fatalf("expected 4 panels, got %d", len(m.panels()))
	}
	if m.focus != 0 {
		t.Fatalf("focus should start at 0, got %d", m.focus)
	}

	tm, _ := m.keySelecting(tea.KeyPressMsg{Code: '3', Text: "3"})
	m = tm.(*Model)
	if m.focus != 2 {
		t.Errorf("pressing 3 should focus panel index 2, got %d", m.focus)
	}

	tm, _ = m.keySelecting(tea.KeyPressMsg{Code: '9', Text: "9"})
	m = tm.(*Model)
	if m.focus != 2 {
		t.Errorf("out-of-range digit should be a no-op, focus moved to %d", m.focus)
	}
}

// Each panel header carries its 1-based number badge on the border edge.
func TestPanelHeaderNumberBadge(t *testing.T) {
	h := stripANSI(bloom.Render(40, 1, panelTitleEdge(3, "brew", "", "")))
	if !strings.Contains(h, "3") {
		t.Errorf("header should show the panel number badge:\n%q", h)
	}
	if !strings.Contains(h, "BREW") {
		t.Errorf("header should show the backend name:\n%q", h)
	}
}

// On a wide terminal the system panel takes a left column while the small
// backends stack in a column to its right, still fitting the terminal.
func TestColumnLayout(t *testing.T) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})
	m.width, m.height = 200, 40
	m.syncAllPanels()

	full := m.renderCurrentView()
	lines := strings.Split(full, "\n")
	if len(lines) > m.height {
		t.Errorf("%d lines exceeds height %d", len(lines), m.height)
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > m.width {
			t.Errorf("line %d width %d exceeds %d", i, w, m.width)
		}
	}
	plain := stripANSI(full)
	for _, want := range []string{"SYSTEM", "BREW", "FLATPAK", "SNAP"} {
		if !strings.Contains(plain, want) {
			t.Errorf("panel %q not visible:\n%s", want, plain)
		}
	}

	sysLine, brewLine := -1, -1
	for i, ln := range strings.Split(plain, "\n") {
		if sysLine < 0 && strings.Contains(ln, "SYSTEM") {
			sysLine = i
		}
		if brewLine < 0 && strings.Contains(ln, "BREW") {
			brewLine = i
		}
		if strings.Contains(ln, "BREW") && strings.Contains(ln, "FLATPAK") {
			t.Errorf("small backends should stack, not share a line:\n%s", ln)
		}
	}
	if sysLine < 0 || brewLine < 0 {
		t.Fatalf("expected both SYSTEM and BREW header lines, got sysLine=%d brewLine=%d", sysLine, brewLine)
	}
	if brewLine >= sysLine {
		t.Errorf("brew should tile up above system's header line, got brewLine=%d sysLine=%d", brewLine, sysLine)
	}

	if w := m.panelWidth("system"); w >= m.width-2 {
		t.Errorf("system panel width %d should be a column, not near-full %d", w, m.width)
	}
}

// flowColumns fills each column to availH before wrapping; a too-tall panel
// takes an empty column alone, and a capped flow piles leftovers into the last.
func TestFlowColumns(t *testing.T) {
	cases := []struct {
		name     string
		naturals []int
		headerH  int
		maxCols  int
		want     [][]int
	}{
		{"wraps when full", []int{43, 11, 8, 9}, 10, 0, [][]int{{0, 1}, {2, 3}}},
		{"tall panel takes empty column", []int{5, 90, 5}, 0, 0, [][]int{{0}, {1}, {2}}},
		{"header counts against column 0", []int{60, 5}, 10, 0, [][]int{{0}, {1}}},
		{"capped flow piles into last", []int{40, 40, 40}, 0, 2, [][]int{{0}, {1, 2}}},
	}
	for _, c := range cases {
		got := flowColumns(c.naturals, c.headerH, 69, c.maxCols)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// A dependency outside the selection going active must not move the System
// list: the scroll holds on the last selected package and the dep is named
// on the spacer line instead.
func TestDependencyHoldsScroll(t *testing.T) {
	m := gridModel(map[string]int{"system": 40, "brew": 3})
	m.height += 2 + minLogBandH
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	sysPkgs := m.applying["system"]

	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system",
		Item: sysPkgs[30].Name, Phase: "Downloading", Stage: core.StageDownload})
	before := stripANSI(m.renderCurrentView())

	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system",
		Item: "some-dep", Phase: "Downloading", Stage: core.StageDownload})
	st := m.progress["system"]
	if got := activeRow(sysPkgs, st); got != 30 {
		t.Errorf("activeRow with dependency active = %d, want 30", got)
	}
	after := stripANSI(m.renderCurrentView())
	if !strings.Contains(after, sysPkgs[30].Name) {
		t.Errorf("anchored package %q scrolled out of view:\n%s", sysPkgs[30].Name, after)
	}
	if strings.Contains(after, sysPkgs[0].Name) != strings.Contains(before, sysPkgs[0].Name) {
		t.Errorf("visible window changed when a dependency went active")
	}
	if !strings.Contains(after, "↳ Downloading some-dep") {
		t.Errorf("dependency not named on the spacer line:\n%s", after)
	}
}

// Installing a single hovered package (`i`) when nothing is checked in
// m.selected must still size the apply panel's columns from m.applying so the
// package name and version are visible.
func TestSingleInstallWithEmptySelectionShowsNameAndVersion(t *testing.T) {
	m := gridModel(map[string]int{"brew": 3})
	m.setAll(false)

	target := m.sourceRows("brew")[0].update
	m.applying = map[string][]core.Update{"brew": {target}}
	m.state = stateApplying

	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, target.Name) {
		t.Errorf("single-install apply view missing package name %q:\n%s", target.Name, body)
	}
	if !strings.Contains(body, target.NewVersion) {
		t.Errorf("single-install apply view missing target version %q:\n%s", target.NewVersion, body)
	}
}
