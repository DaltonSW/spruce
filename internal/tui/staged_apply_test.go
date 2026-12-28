package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.dalton.dog/spruce/internal/core"
)

// Downloading a package mustn't mark it done: a staged backend fetches
// everything first, so that would show every row ✓ before anything installs.
func TestStagedDownloadIsNotDone(t *testing.T) {
	m := &Model{progress: map[string]*srcState{}}
	for _, n := range []string{"a", "b", "c"} {
		m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: n, Phase: "Downloading", Stage: core.StageDownload})
	}
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Stage: core.StageInstall})
	st := m.progress["system"]
	pkgs := []core.Update{{Name: "a"}, {Name: "b"}, {Name: "c"}}
	for i, u := range pkgs {
		if got := pkgRowStatus(i, u.Name, st); got != statFetched {
			t.Errorf("%s after download = %v, want statFetched", u.Name, got)
		}
	}
	if f := applyOverallFraction(pkgs, st); f != 0.5 {
		t.Errorf("overall after downloads = %v, want 0.5", f)
	}

	// Install order differs from selection order; completion is by name.
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "c", Phase: "Updating", Stage: core.StageInstall})
	m.applyEvent(core.ProgressEvent{Kind: core.EventItemDone, Source: "system", Item: "c", OK: true})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "a", Phase: "Updating", Stage: core.StageInstall})
	want := []pkgStat{statActive, statFetched, statDone}
	for i, u := range pkgs {
		if got := pkgRowStatus(i, u.Name, st); got != want[i] {
			t.Errorf("%s = %v, want %v", u.Name, got, want[i])
		}
	}

	// The backend's own whole-transaction figure wins over the row average.
	m.applyEvent(core.ProgressEvent{Kind: core.EventOverall, Source: "system", Fraction: 0.7})
	if f := applyOverallFraction(pkgs, st); f != 0.7 {
		t.Errorf("overall = %v, want 0.7", f)
	}
}

// A fetched row's bar reflects how much actually downloaded, not a flat half,
// until the install stage starts and every fetch is known complete.
func TestFetchedRowShowsRealDownload(t *testing.T) {
	m := &Model{progress: map[string]*srcState{}}
	dl := func(n string, f float64) {
		m.applyEvent(core.ProgressEvent{Kind: core.EventProgress, Source: "system", Item: n, Fraction: f, Stage: core.StageDownload})
	}
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "a", Phase: "Downloading", Stage: core.StageDownload})
	dl("b", 0.4)
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "c", Phase: "Downloading", Stage: core.StageDownload})
	st := m.progress["system"]
	for _, tc := range []struct {
		name string
		want float64
	}{{"a", 0}, {"b", 0.2}} {
		if got := rowFraction(pkgRowStatus(0, tc.name, st), tc.name, st); got != tc.want {
			t.Errorf("%s fraction during download = %v, want %v", tc.name, got, tc.want)
		}
	}

	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Stage: core.StageInstall})
	for _, n := range []string{"a", "b"} {
		if got := rowFraction(pkgRowStatus(0, n, st), n, st); got != 0.5 {
			t.Errorf("%s fraction after downloads = %v, want 0.5", n, got)
		}
	}
}

// During indeterminate phases (e.g. PackageKit RUN_HOOK with Percentage=101),
// the footer must animate across time and display the active hook + phase age.
func TestIndeterminateHookFooterAnimatesAndShowsPhaseTime(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.applyEvent(core.ProgressEvent{Kind: core.EventOverall, Source: "system", Fraction: -1})
	m.applyEvent(core.ProgressEvent{Kind: core.EventStatus, Source: "system", Phase: "building initramfs (dracut)…"})

	st := m.progress["system"]
	if !st.indeterminate {
		t.Fatal("negative EventOverall fraction should mark srcState indeterminate")
	}
	st.statusSince = time.Now().Add(-65 * time.Second)

	pkgs := []core.Update{{Name: "kernel-core"}}
	line0 := m.ui.Render(72, 1, m.applyBottomNode(pkgs, st, 1, 1.0, 0))
	time.Sleep(120 * time.Millisecond)
	line1 := m.ui.Render(72, 1, m.applyBottomNode(pkgs, st, 1, 1.0, 0))

	if line0 == line1 {
		t.Errorf("indeterminate footer did not animate over time:\n  t0=%q\n  t1=%q", line0, line1)
	}
	plain := ansiRE.ReplaceAllString(line0, "")
	if !strings.Contains(plain, "building initramfs (dracut)…") {
		t.Errorf("footer missing active hook label: %q", plain)
	}
	if !strings.Contains(plain, "1:05") {
		t.Errorf("footer missing phase elapsed duration: %q", plain)
	}

	// EventDone clears indeterminate cleanly.
	m.applyEvent(core.ProgressEvent{Kind: core.EventDone, Source: "system", OK: true})
	if st.indeterminate {
		t.Error("EventDone should clear indeterminate")
	}
}

// A condensed multi-member group that has partially installed while another
// package installs in between must not prematurely render as statDone, and
// must preserve its partial install progress bar.
func TestStagedPartialGroupInstallNotPrematurelyDone(t *testing.T) {
	m := &Model{progress: map[string]*srcState{}}
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "sssd", Phase: "Downloading", Stage: core.StageDownload})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "dotnet-host", Phase: "Downloading", Stage: core.StageDownload})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Stage: core.StageInstall})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "sssd", Phase: "Updating", Stage: core.StageInstall})
	m.applyEvent(core.ProgressEvent{Kind: core.EventProgress, Source: "system", Item: "sssd", Fraction: 0.5, Stage: core.StageInstall})
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "system", Item: "dotnet-host", Phase: "Updating", Stage: core.StageInstall})

	st := m.progress["system"]
	if got := pkgRowStatus(0, "sssd", st); got != statFetched {
		t.Errorf("partially installed group status = %v, want statFetched (not statDone)", got)
	}
	if got := rowFraction(statFetched, "sssd", st); got != 0.75 {
		t.Errorf("partially installed group fraction = %v, want 0.75", got)
	}

	m.applyEvent(core.ProgressEvent{Kind: core.EventItemDone, Source: "system", Item: "sssd", OK: true})
	if got := pkgRowStatus(0, "sssd", st); got != statDone {
		t.Errorf("completed group status = %v, want statDone", got)
	}
}

// Condensed updates display "(+N)" in Selecting, Review, and Applying, and
// count every underlying package in the review modal summary.
func TestCondensedGroupDisplayAndModalCount(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.state = stateSelecting
	m.width, m.height = 100, 30
	m.discovered = []string{"system"}
	grouped := core.Update{
		Name:           "sssd",
		CurrentVersion: "2.13.2",
		NewVersion:     "2.13.3",
		Source:         "system",
		SizeBytes:      2_000_000,
		Members: []core.Update{
			{Name: "libsss_certmap", Ref: "libsss_certmap;2.13.3;x86_64;updates"},
			{Name: "sssd-common", Ref: "sssd-common;2.13.3;x86_64;updates"},
			{Name: "sssd-kcm", Ref: "sssd-kcm;2.13.3;x86_64;updates"},
		},
	}
	m.rows = []row{{source: "system", update: grouped}}
	m.selected[grouped.ID()] = true
	m.syncAllPanels()

	sel := stripANSI(m.renderCurrentView())
	if !strings.Contains(sel, "sssd (+2)") {
		t.Errorf("selecting view missing condensed display name:\n%s", sel)
	}

	m.state = stateReviewing
	rev := stripANSI(m.renderCurrentView())
	if !strings.Contains(rev, "3 packages") {
		t.Errorf("review modal should count all 3 underlying member packages:\n%s", rev)
	}

	mApp := New(context.TODO(), func() {}, Options{})
	mApp.state = stateApplying
	mApp.width, mApp.height = 100, 30
	mApp.discovered = []string{"system"}
	mApp.applying = map[string][]core.Update{"system": {grouped}}
	app := stripANSI(mApp.renderCurrentView())
	if !strings.Contains(app, "sssd (+2)") {
		t.Errorf("applying view missing condensed display name:\n%s", app)
	}
}

// Parallel downloads (e.g. dnf5 max_parallel_downloads) must all stay active
// simultaneously with independent progress notes, stay pinned in first-started
// order at the top of the panel without jumping when interleaved ItemProgress
// events arrive, settle cleanly to fetched at 100%, and return to original
// order once finished.
func TestParallelDownloadsStayActiveAndStable(t *testing.T) {
	m := gridModel(map[string]int{"system": 40})
	m.width, m.height = 120, 30
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	pkgs := m.applying["system"]
	for i := range pkgs {
		pkgs[i].SizeBytes = 10_000_000
	}

	dl := func(idx int, frac float64) {
		m.applyEvent(core.ProgressEvent{
			Kind: core.EventProgress, Source: "system",
			Item: pkgs[idx].Name, Fraction: frac, Stage: core.StageDownload,
		})
	}

	// Start 3 scattered downloads in order: 35, 2, 25.
	dl(35, 0.2)
	dl(2, 0.5)
	dl(25, 0.1)

	st := m.progress["system"]
	for _, idx := range []int{35, 2, 25} {
		if got := pkgRowStatus(idx, pkgs[idx].Name, st); got != statActive {
			t.Errorf("pkg %d status = %v, want statActive while downloading in parallel", idx, got)
		}
	}

	// Each active row reads its own fraction, not the last event's st.fraction.
	if got := applyActiveNote(pkgs[35], st); !strings.Contains(got, "20%") {
		t.Errorf("pkg 35 note = %q, want 20%%", got)
	}
	if got := applyActiveNote(pkgs[2], st); !strings.Contains(got, "50%") {
		t.Errorf("pkg 2 note = %q, want 50%%", got)
	}
	if got := applyActiveNote(pkgs[25], st); !strings.Contains(got, "10%") {
		t.Errorf("pkg 25 note = %q, want 10%%", got)
	}

	// Active band stays in first-started order [35, 2, 25] regardless of which
	// package fires the next interleaved progress chunk.
	lineOf := func(view, needle string) int {
		for i, ln := range strings.Split(stripANSI(view), "\n") {
			if strings.Contains(ln, needle) {
				return i
			}
		}
		return -1
	}

	v1 := m.renderCurrentView()
	l35, l2, l25 := lineOf(v1, pkgs[35].Name), lineOf(v1, pkgs[2].Name), lineOf(v1, pkgs[25].Name)
	if l35 < 0 || l2 != l35+1 || l25 != l2+1 {
		t.Fatalf("expected consecutive pinned active rows [35,2,25], got lines %d, %d, %d:\n%s",
			l35, l2, l25, stripANSI(v1))
	}

	// Interleaved chunks must not shift any row's line number.
	dl(2, 0.6)
	dl(35, 0.4)
	dl(25, 0.8)
	dl(2, 0.7)
	v2 := m.renderCurrentView()
	if lineOf(v2, pkgs[35].Name) != l35 || lineOf(v2, pkgs[2].Name) != l2 || lineOf(v2, pkgs[25].Name) != l25 {
		t.Errorf("active rows jumped on interleaved progress:\nbefore:\n%s\nafter:\n%s",
			stripANSI(v1), stripANSI(v2))
	}

	// Finishing pkg 2 (100%) moves it cleanly from statActive to statFetched
	// right below the remaining active downloads [35, 25].
	dl(2, 1.0)
	if got := pkgRowStatus(2, pkgs[2].Name, st); got != statFetched {
		t.Errorf("pkg 2 at 100%% status = %v, want statFetched", got)
	}
	ord := applyDisplayOrder(pkgs, st)
	if ord[0] != 35 || ord[1] != 25 || ord[2] != 2 {
		t.Errorf("display order after pkg 2 fetched = %v, want prefix [35 25 2]", ord[:5])
	}

	// Once the transaction finishes, rows settle back into original order.
	m.applyEvent(core.ProgressEvent{Kind: core.EventDone, Source: "system", OK: true})
	ord = applyDisplayOrder(pkgs, st)
	for i := range pkgs {
		if ord[i] != i {
			t.Fatalf("post-done order[%d] = %d, want %d", i, ord[i], i)
		}
	}
}

// An unstaged sequential apply panel must preserve its settled scroll offset
// across frames so Keep() never snaps back to 0 when the active item is
// already visible.
func TestUnstagedApplyPreservesScrollOffset(t *testing.T) {
	m := gridModel(map[string]int{"brew": 30})
	m.width, m.height = 100, 22
	m.applying = m.selectionByBackend()
	m.state = stateApplying
	pkgs := m.applying["brew"]

	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "brew", Item: pkgs[20].Name, Phase: "Upgrading"})
	m.View()
	lv1, ok := m.ui.Frame().List(applyListID("brew"))
	if !ok || lv1.First == 0 {
		t.Fatalf("expected scrolled list at pkg 20, got lv=%+v ok=%v", lv1, ok)
	}

	// Move active to an earlier item that is still inside the current window:
	// First must stay at lv1.First rather than snapping back to 0.
	inWindow := lv1.First + 1
	m.applyEvent(core.ProgressEvent{Kind: core.EventPhase, Source: "brew", Item: pkgs[inWindow].Name, Phase: "Upgrading"})
	m.View()
	lv2, ok := m.ui.Frame().List(applyListID("brew"))
	if !ok || lv2.First != lv1.First {
		t.Errorf("scroll offset snapped from %d to %d for already-visible item %d", lv1.First, lv2.First, inWindow)
	}
}
