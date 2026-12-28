package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/style"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"go.dalton.dog/spruce/internal/core"
)

// Restarting checks pushes a Loading toast that updates in place to a Success
// toast once the rescan finishes cleanly, or a Warning toast if any backend
// failed.
func TestToastRescanLifecycle(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.byName["brew"] = fakeBackend{"brew"}
	// Disable enter/leave motion in the test theme so toasts settle immediately
	// without waiting on wall-clock animation frames.
	m.ui.SetTheme(style.New(spruceTheme().Palette(), style.WithMotion(anim.Off)))

	tm, _ := m.restartChecks()
	m = tm.(*Model)
	if !m.rescanning {
		t.Fatal("restartChecks should set rescanning")
	}
	if m.toasts.Len() != 1 {
		t.Fatalf("expected 1 loading toast, got %d", m.toasts.Len())
	}
	if view := stripANSI(m.renderCurrentView()); !strings.Contains(view, "Rescanning package managers") {
		t.Errorf("view missing loading toast text:\n%s", view)
	}

	tm, _ = m.onChecked(checkedMsg{
		gen:    m.checkGen["brew"],
		result: checkResult{Backend: fakeBackend{"brew"}},
	})
	m = tm.(*Model)
	tm, _ = m.onCheckDone()
	m = tm.(*Model)

	if m.rescanning {
		t.Error("onCheckDone should clear rescanning")
	}
	if m.toasts.Len() != 1 {
		t.Fatalf("rescan completion toast should replace loading toast in place, got %d toasts", m.toasts.Len())
	}
	if view := stripANSI(m.renderCurrentView()); !strings.Contains(view, "Rescan complete") {
		t.Errorf("view missing rescan-complete toast text:\n%s", view)
	}

	// Rescan with an error replaces the loading toast with a warning instead of success.
	tm, _ = m.restartChecks()
	m = tm.(*Model)
	tm, _ = m.onChecked(checkedMsg{
		gen:    m.checkGen["brew"],
		result: checkResult{Backend: fakeBackend{"brew"}, Err: errors.New("offline")},
	})
	m = tm.(*Model)
	tm, _ = m.onCheckDone()
	m = tm.(*Model)
	if m.toasts.Len() != 1 {
		t.Fatalf("expected 1 warning toast replacing loading toast, got %d", m.toasts.Len())
	}
	if view := stripANSI(m.renderCurrentView()); !strings.Contains(view, "Rescan finished with errors") {
		t.Errorf("view missing rescan-warning toast text:\n%s", view)
	}
}

// Feedback spinners start and finish across discovery and checking so the
// shared metronome goes completely idle once no work is running.
func TestFeedbackSpinnersStopWhenIdle(t *testing.T) {
	m := New(context.Background(), func() {}, Options{})
	m.width, m.height = 100, 30
	_ = m.Init()

	if !m.discoverSpin.Spinning() {
		t.Fatal("discoverSpin should spin during Init")
	}

	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}}})
	m = tm.(*Model)

	if m.discoverSpin.Spinning() {
		t.Error("discoverSpin should stop once backends are available")
	}
	if !m.checkingSpin.Spinning() || !m.badgeSpin.Spinning() {
		t.Error("checkingSpin and badgeSpin should spin while checking")
	}
	if sp, ok := m.panelCheckSpins["brew"]; !ok || !sp.Spinning() {
		t.Error("per-panel checking spinner should spin for brew")
	}
	if !m.borderAnimating() {
		t.Error("borderAnimating should be true while checking")
	}

	tm, _ = m.onChecked(checkedMsg{
		gen:    m.checkGen["brew"],
		result: checkResult{Backend: fakeBackend{"brew"}},
	})
	m = tm.(*Model)

	if _, ok := m.panelCheckSpins["brew"]; ok {
		t.Error("per-panel checking spinner should be removed once check finishes")
	}
	if m.checkingSpin.Spinning() || m.badgeSpin.Spinning() {
		t.Error("checkingSpin and badgeSpin should stop once all checks finish")
	}
	if m.borderAnimating() {
		t.Error("borderAnimating should be false once idle")
	}
}

// Overall and per-row feedback.Progress bars track determinate progress,
// switch to indeterminate sweep on negative EventOverall, and settle on Done.
func TestFeedbackProgressLifecycle(t *testing.T) {
	m := gridModel(map[string]int{"system": 2})
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	pkgs := m.applying["system"]

	m.applyEvent(core.ProgressEvent{
		Kind: core.EventProgress, Source: "system",
		Item: pkgs[0].Name, Fraction: 0.5, Stage: core.StageNone,
	})
	st := m.progress["system"]
	if st.bar == nil || !st.bar.Known() {
		t.Fatal("overall bar should be determinate during numeric progress")
	}
	if got := st.bar.Value(); got <= 0 || got >= 1 {
		t.Errorf("overall bar value = %v, want (0, 1)", got)
	}
	if st.rowBars[pkgs[0].Name] == nil {
		t.Error("expected per-row progress bar for active package")
	}

	m.applyEvent(core.ProgressEvent{Kind: core.EventOverall, Source: "system", Fraction: -1})
	if st.bar.Known() {
		t.Error("overall bar should switch to indeterminate (Known=false) on negative EventOverall")
	}
	if !st.statusSpin.Spinning() {
		t.Error("statusSpin should spin during indeterminate phase")
	}

	m.applyEvent(core.ProgressEvent{Kind: core.EventDone, Source: "system", OK: true})
	if !st.bar.Done() {
		t.Error("overall bar should be Done after EventDone")
	}
	if st.statusSpin.Spinning() {
		t.Error("statusSpin should stop after EventDone")
	}
}

// ColorProfileMsg adapts the Bloom theme depth so petals degrade gracefully on
// 256-color, 16-color, and ASCII terminals.
func TestColorProfileAdaptsThemeDepth(t *testing.T) {
	m := New(context.Background(), func() {}, Options{})
	if got := m.ui.Theme().Depth(); got != style.DepthTrue {
		t.Fatalf("initial theme depth = %v, want DepthTrue", got)
	}
	tm, _ := m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI})
	m = tm.(*Model)
	if got := m.ui.Theme().Depth(); got != style.Depth16 {
		t.Fatalf("theme depth after ANSI profile = %v, want Depth16", got)
	}
}
