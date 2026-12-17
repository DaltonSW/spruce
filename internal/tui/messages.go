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

// tickCmd runs at 30fps so the gradient border sweeps smoothly; spin() slows
// the braille spinner back down.
func tickCmd() tea.Cmd {
	return tea.Tick(time.Second/30, func(time.Time) tea.Msg { return tickMsg{} })
}

// --- message types ---------------------------------------------------------

// checkResult is one backend's Check outcome, streamed in as it completes.
type checkResult = backend.CheckResult

type availableMsg struct{ backends []core.Backend }
type checkStreamMsg struct{ ch <-chan checkResult }
type checkedMsg struct{ result checkResult }
type checkDoneMsg struct{}
type applyReadyMsg struct{ ch <-chan core.ProgressEvent }
type applyEventMsg struct{ ev core.ProgressEvent }
type applyDoneMsg struct{}
type plansResolvedMsg struct{ plans map[string]core.Plan }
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
// result as it finishes.
func startCheckCmd(ctx context.Context, backends []core.Backend) tea.Cmd {
	return func() tea.Msg {
		ch := make(chan checkResult, len(backends))
		var wg sync.WaitGroup
		for _, b := range backends {
			wg.Add(1)
			go func(b core.Backend) {
				defer wg.Done()
				ups, err := b.Check(ctx)
				ch <- checkResult{Backend: b, Updates: ups, Err: err}
			}(b)
		}
		go func() { wg.Wait(); close(ch) }()
		return checkStreamMsg{ch: ch}
	}
}

// waitForCheck pulls the next Check result; re-issued after each one.
func waitForCheck(ch <-chan checkResult) tea.Cmd {
	return func() tea.Msg {
		r, ok := <-ch
		if !ok {
			return checkDoneMsg{}
		}
		return checkedMsg{result: r}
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
func resolvePlansCmd(ctx context.Context, sel map[string][]core.Update, byName map[string]core.Backend) tea.Cmd {
	return func() tea.Msg {
		plans := map[string]core.Plan{}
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
				if err != nil {
					// Keep the selection so Apply can still proceed.
					p = core.Plan{Backend: name, Selected: ups,
						Notes: []string{"could not preview: " + err.Error()}}
				}
				mu.Lock()
				plans[name] = p
				mu.Unlock()
			}(name, b, ups)
		}
		wg.Wait()
		return plansResolvedMsg{plans: plans}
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
					agg <- ev
				}
			}(ch)
		}

		go func() { wg.Wait(); close(agg) }()
		return applyReadyMsg{ch: agg}
	}
}
