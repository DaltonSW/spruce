package tui

import (
	"context"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/backend"
	"go.dalton.dog/spruce/internal/config"
	"go.dalton.dog/spruce/internal/core"
	"go.dalton.dog/spruce/internal/version"
)

// animFPS is the single animation clock driving the rotating gradient border,
// braille spinner, and indeterminate progress bar in lockstep.
const animFPS = 12

func tickCmd() tea.Cmd {
	return tea.Tick(time.Second/animFPS, func(time.Time) tea.Msg { return tickMsg{} })
}

// --- message types ---------------------------------------------------------

// checkResult is one backend's Check outcome, streamed in as it completes.
type checkResult = backend.CheckResult

// checkItem pairs a backend's Check outcome with the per-backend generation
// active when the check started, so stale results are ignored. partial is true
// for intermediate snapshots from a core.ProgressiveChecker.
type checkItem struct {
	result  checkResult
	gen     int
	partial bool
}

type availableMsg struct{ backends []core.Backend }
type checkStreamMsg struct{ ch <-chan checkItem }
type checkedMsg struct {
	ch      <-chan checkItem
	result  checkResult
	gen     int
	partial bool
}
type checkDoneMsg struct{}
type applyReadyMsg struct{ ch <-chan core.ProgressEvent }
type applyEventMsg struct{ ev core.ProgressEvent }
type applyDoneMsg struct{}
type cancelTimeoutMsg struct{}
type plansResolvedMsg struct {
	seq      int
	plans    map[string]core.Plan
	planErrs map[string]bool // backends whose Plan() returned an error (skip planCache)
}
type tickMsg struct{}

type versionResult = version.Result

// versionCheckedMsg carries the result of the background release check.
type versionCheckedMsg struct{ result versionResult }

// --- commands --------------------------------------------------------------

// availableCmd detects which backends exist. It's fast, so every panel can
// appear before the slower Checks run.
func availableCmd(demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			return availableMsg{backends: backend.DemoBackends()}
		}
		return availableMsg{backends: backend.Available()}
	}
}

// checkVersionCmd runs version.Check off the UI loop so a slow network never
// delays the app. Failures are silent.
func checkVersionCmd(ctx context.Context, current string) tea.Cmd {
	return func() tea.Msg {
		return versionCheckedMsg{result: version.Check(ctx, current)}
	}
}

// startCheckCmd runs Check on every backend concurrently, streaming each
// result as it finishes along with the backend's check generation snapshot.
func startCheckCmd(ctx context.Context, backends []core.Backend, gens map[string]int) tea.Cmd {
	return startCheckCmdWith(ctx, backends, gens, false)
}

// startRescanCmd is startCheckCmd for an explicit user rescan (ctrl+r): any
// backend implementing core.Refresher forces its metadata cache fresh first.
func startRescanCmd(ctx context.Context, backends []core.Backend, gens map[string]int) tea.Cmd {
	return startCheckCmdWith(ctx, backends, gens, true)
}

func startCheckCmdWith(ctx context.Context, backends []core.Backend, gens map[string]int, forceRefresh bool) tea.Cmd {
	type target struct {
		b   core.Backend
		gen int
	}
	targets := make([]target, len(backends))
	for i, b := range backends {
		targets[i] = target{b: b, gen: gens[b.Name()]}
	}
	return func() tea.Msg {
		ch := make(chan checkItem, max(len(targets)*4, 4))
		var wg sync.WaitGroup
		for _, t := range targets {
			wg.Add(1)
			go func(t target) {
				defer wg.Done()
				if forceRefresh {
					if r, ok := t.b.(core.Refresher); ok {
						// Best-effort: a refresh failure shouldn't hide Check output,
						// unless the user cancelled.
						_ = r.Refresh(ctx)
						if err := ctx.Err(); err != nil {
							ch <- checkItem{
								result: checkResult{Backend: t.b, Err: err},
								gen:    t.gen,
							}
							return
						}
					}
				}
				var (
					ups []core.Update
					err error
				)
				if pc, ok := t.b.(core.ProgressiveChecker); ok {
					ups, err = pc.CheckProgressive(ctx, func(partial []core.Update) {
						item := checkItem{
							result:  checkResult{Backend: t.b, Updates: partial},
							gen:     t.gen,
							partial: true,
						}
						select {
						case ch <- item:
						case <-ctx.Done():
						}
					})
				} else {
					ups, err = t.b.Check(ctx)
				}
				ch <- checkItem{
					result: checkResult{Backend: t.b, Updates: ups, Err: err},
					gen:    t.gen,
				}
			}(t)
		}
		go func() { wg.Wait(); close(ch) }()
		return checkStreamMsg{ch: ch}
	}
}

// waitForCheck pulls the next Check result from ch; re-issued after each one.
func waitForCheck(ch <-chan checkItem) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		item, ok := <-ch
		if !ok {
			return checkDoneMsg{}
		}
		return checkedMsg{ch: ch, result: item.result, gen: item.gen, partial: item.partial}
	}
}

// waitForEvent blocks for the next aggregated progress event; re-issued after
// each one.
func waitForEvent(ch <-chan core.ProgressEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return applyDoneMsg{}
		}
		return applyEventMsg{ev: ev}
	}
}

var (
	configSaveMu  sync.Mutex
	configSaveSeq uint64
)

// saveConfigCmd persists a snapshot of cfg in the background, serialized by
// sequence number so an older goroutine running late can never overwrite a
// newer snapshot. Best-effort: a failed write just means spruce asks again
// next run.
func saveConfigCmd(cfg config.Config) tea.Cmd {
	snapshot := cfg.Clone()
	configSaveMu.Lock()
	configSaveSeq++
	seq := configSaveSeq
	configSaveMu.Unlock()
	return func() tea.Msg {
		configSaveMu.Lock()
		defer configSaveMu.Unlock()
		if seq < configSaveSeq {
			return nil
		}
		_ = config.Save(snapshot)
		return nil
	}
}

// resolvePlansCmd resolves every selected backend's Plan concurrently, off the
// UI loop since Plan can be slow (`brew upgrade --dry-run`). The result is
// reused as Apply's input, so each backend is planned once per run.
func resolvePlansCmd(ctx context.Context, seq int, sel map[string][]core.Update, byName map[string]core.Backend) tea.Cmd {
	return func() tea.Msg {
		plans := map[string]core.Plan{}
		planErrs := map[string]bool{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for name, ups := range sel {
			b := byName[name]
			if b == nil || len(ups) == 0 {
				continue
			}
			wg.Add(1)
			go func(name string, b core.Backend, ups []core.Update) {
				defer wg.Done()
				p, err := b.Plan(ctx, ups)
				failed := err != nil
				if failed {
					// Keep the selection so Apply can still proceed.
					p = core.Plan{Backend: name, Selected: ups,
						Notes: []string{"could not preview: " + err.Error()}}
				}
				mu.Lock()
				plans[name] = p
				if failed {
					planErrs[name] = true
				}
				mu.Unlock()
			}(name, b, ups)
		}
		wg.Wait()
		return plansResolvedMsg{seq: seq, plans: plans, planErrs: planErrs}
	}
}

// startApplyCmd starts Apply on each pre-resolved plan and fans their event
// channels into one. Apply may block, so it runs in the command goroutine.
func startApplyCmd(ctx context.Context, plans map[string]core.Plan, byName map[string]core.Backend, dryRun bool) tea.Cmd {
	return func() tea.Msg {
		agg := make(chan core.ProgressEvent, 128)
		var wg sync.WaitGroup

		for name, plan := range plans {
			b := byName[name]
			if b == nil || len(plan.Selected) == 0 {
				continue
			}
			plan.DryRun = dryRun
			ch, err := b.Apply(ctx, plan)
			if err != nil {
				agg <- core.ProgressEvent{Kind: core.EventError, Source: name, Text: err.Error()}
				continue
			}
			wg.Add(1)
			go func(ch <-chan core.ProgressEvent) {
				defer wg.Done()
				for ev := range ch {
					select {
					case agg <- ev:
					case <-ctx.Done():
					}
				}
			}(ch)
		}

		go func() { wg.Wait(); close(agg) }()
		return applyReadyMsg{ch: agg}
	}
}
