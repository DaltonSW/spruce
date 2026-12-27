package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/core"
)

// The review modal must surface a backend's Plan notes (e.g. brew's pulled-in
// dependents) so the user sees them before committing.
func TestReviewModalShowsPlanNotes(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.state = stateReviewing
	m.plans = map[string]core.Plan{
		"brew": {Backend: "brew", Notes: []string{
			"brew will also upgrade 1 dependent package:",
			"vim 9.2.0700 -> 9.2.0750 (15.2MB)",
		}},
	}

	body := m.viewReviewing()
	for _, want := range []string{"also upgrade 1 dependent", "vim 9.2.0700 -> 9.2.0750"} {
		if !strings.Contains(body, want) {
			t.Errorf("review modal missing %q:\n%s", want, body)
		}
	}
}

// While plans are still resolving, the modal shows a busy line instead of notes.
func TestModalShowsResolvingWhilePlanning(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	m.state = stateReviewing
	m.planning = true

	if body := m.viewReviewing(); !strings.Contains(body, "resolving") {
		t.Errorf("expected a resolving indicator while planning:\n%s", body)
	}
}

// onPlansResolved derives the apply selection from each resolved plan's Selected
// set, and (when already parked in Applying) hands those plans to the apply run.
func TestPlansResolvedDerivesApplying(t *testing.T) {
	m := gridModel(map[string]int{"brew": 1})
	u := core.Update{Name: "acl", Source: "brew", Kind: "formula"}
	m.planning = true
	m.state = stateReviewing

	tm, _ := m.onPlansResolved(plansResolvedMsg{plans: map[string]core.Plan{
		"brew": {Backend: "brew", Selected: []core.Update{u}},
	}})
	m = tm.(*Model)

	if m.planning {
		t.Error("planning should be cleared after plans resolve")
	}
	if got := m.applying["brew"]; len(got) != 1 || got[0].Name != "acl" {
		t.Errorf("applying not derived from plan.Selected: %+v", m.applying)
	}
}

// Backing out of review/confirm invalidates the in-flight plan so a late
// plansResolvedMsg from selection A can never overwrite or launch apply for
// selection B.
func TestStalePlansResolvedIgnored(t *testing.T) {
	m := gridModel(map[string]int{"brew": 2})
	pkgA := core.Update{Name: "acl", Source: "brew", Kind: "formula"}
	pkgB := core.Update{Name: "vim", Source: "brew", Kind: "formula"}

	// Start planning A in review.
	m.state = stateReviewing
	tm, _ := m.startPlanning(map[string][]core.Update{"brew": {pkgA}})
	m = tm.(*Model)
	seqA := m.planSeq

	// Back out of review; planning must stop and cancel.
	tm, _ = m.keyReviewing(tea.KeyPressMsg{Code: tea.KeyEsc})
	m = tm.(*Model)
	if m.planning {
		t.Fatal("leaving review should clear planning")
	}

	// Start planning B, then commit immediately (parks in stateApplying).
	m.state = stateReviewing
	tm, _ = m.startPlanning(map[string][]core.Update{"brew": {pkgB}})
	m = tm.(*Model)
	seqB := m.planSeq
	m.state = stateApplying
	m.applying = map[string][]core.Update{"brew": {pkgB}}

	// Late arrival of A's plan must be ignored.
	tm, cmd := m.onPlansResolved(plansResolvedMsg{
		seq:   seqA,
		plans: map[string]core.Plan{"brew": {Backend: "brew", Selected: []core.Update{pkgA}}},
	})
	m = tm.(*Model)
	if cmd != nil {
		t.Fatal("stale plansResolvedMsg must not launch Apply")
	}
	if !m.planning {
		t.Error("stale plansResolvedMsg should leave planning active for B")
	}
	if got := m.applying["brew"]; len(got) != 1 || got[0].Name != "vim" {
		t.Errorf("stale plansResolvedMsg overwrote applying: %+v", m.applying)
	}

	// Arrival of B's plan proceeds normally.
	tm, cmd = m.onPlansResolved(plansResolvedMsg{
		seq:   seqB,
		plans: map[string]core.Plan{"brew": {Backend: "brew", Selected: []core.Update{pkgB}}},
	})
	m = tm.(*Model)
	if m.planning || cmd == nil {
		t.Errorf("current plansResolvedMsg should finish planning and launch apply: planning=%v cmd=%v", m.planning, cmd != nil)
	}
	if got := m.applying["brew"]; len(got) != 1 || got[0].Name != "vim" {
		t.Errorf("applying = %+v, want [vim]", got)
	}
}
