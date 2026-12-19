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
// the footer must animate across ticks and display the active hook + phase age.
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
	m.tick = 0
	line0 := m.applyBottomLine(pkgs, st, 1, 1.0, 0, 72)
	m.tick = 8
	line1 := m.applyBottomLine(pkgs, st, 1, 1.0, 0, 72)

	if line0 == line1 {
		t.Errorf("indeterminate footer did not animate between ticks:\n  t0=%q\n  t1=%q", line0, line1)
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
