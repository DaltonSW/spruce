package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.dalton.dog/spruce/internal/config"
	"go.dalton.dog/spruce/internal/core"
)

// A backend ignored in config should never get a panel or a Check, but should
// still show up in allNames for the manage-backends screen.
func TestOnAvailableSkipsIgnoredBackend(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{
		Config: config.Config{IgnoredBackends: map[string]bool{"npm": true}},
	})
	m.width, m.height = 100, 30

	backends := []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}
	tm, _ := m.onAvailable(availableMsg{backends: backends})
	m = tm.(*Model)

	if len(m.discovered) != 1 || m.discovered[0] != "brew" {
		t.Errorf("discovered = %v, want just [brew]", m.discovered)
	}
	if m.checking["npm"] {
		t.Error("ignored backend should not be marked checking")
	}
	if len(m.allNames) != 2 {
		t.Errorf("allNames = %v, want both backends listed", m.allNames)
	}
}

// Ignoring a visible backend drops its panel and rows immediately and
// persists the choice; un-ignoring restores the panel and re-checks it.
func TestToggleIgnoredRoundTrip(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{})
	m.width, m.height = 100, 30

	backends := []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}
	tm, _ := m.onAvailable(availableMsg{backends: backends})
	m = tm.(*Model)
	m.rows = append(m.rows, row{source: "npm", update: core.Update{Name: "left-pad", Source: "npm"}})
	m.selected["npm/left-pad"] = true

	m.toggleIgnored("npm")

	if !m.cfg.IsIgnored("npm") {
		t.Error("npm should be marked ignored in config")
	}
	for _, s := range m.discovered {
		if s == "npm" {
			t.Error("npm should be removed from discovered once ignored")
		}
	}
	if len(m.rows) != 0 {
		t.Errorf("npm's rows should be dropped once ignored, got %v", m.rows)
	}
	if m.selected["npm/left-pad"] {
		t.Error("npm's selection should be cleared once ignored")
	}

	m.toggleIgnored("npm")

	if m.cfg.IsIgnored("npm") {
		t.Error("npm should no longer be ignored after toggling back")
	}
	found := false
	for _, s := range m.discovered {
		if s == "npm" {
			found = true
		}
	}
	if !found {
		t.Error("npm should be back in discovered after un-ignoring")
	}
	if !m.checking["npm"] {
		t.Error("un-ignoring should re-trigger a Check for npm")
	}
}

// saveConfigCmd must snapshot IgnoredBackends before returning its background
// command so subsequent toggles on the UI goroutine never race with JSON
// encoding.
func TestSaveConfigCmdDoesNotRaceWithToggle(t *testing.T) {
	t.Setenv("SPRUCE_CONFIG_FILE", filepath.Join(t.TempDir(), "config.json"))

	m := New(context.TODO(), func() {}, Options{})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}})
	m = tm.(*Model)

	var wg sync.WaitGroup
	for range 20 {
		m.toggleIgnored("npm")
		cmd := saveConfigCmd(m.cfg)
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd()
		}()
	}
	wg.Wait()
}

// Ignoring a backend while its initial Check is still in flight must drop the
// late result rather than inserting ghost rows or selections.
func TestIgnoredBackendInFlightCheckDropped(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{Demo: true})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}})
	m = tm.(*Model)

	m.toggleIgnored("npm")

	// Late arrival of the pre-ignore check (gen 0).
	tm, _ = m.onChecked(checkedMsg{
		gen: 0,
		result: checkResult{
			Backend: fakeBackend{"npm"},
			Updates: []core.Update{{Name: "typescript", Source: "npm"}},
		},
	})
	m = tm.(*Model)

	if len(m.rows) != 0 {
		t.Errorf("ignored backend's late check added rows: %+v", m.rows)
	}
	if len(m.selectionByBackend()) != 0 {
		t.Errorf("ignored backend's late check added selection: %+v", m.selectionByBackend())
	}
}

// Concurrent check streams (e.g. startup stream + un-ignoring another backend)
// must each keep draining their own channel without overwriting or blocking.
func TestConcurrentCheckStreamsDrainIndependently(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{
		Demo:   true,
		Config: config.Config{IgnoredBackends: map[string]bool{"npm": true}},
	})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}})
	m = tm.(*Model)

	ch1 := make(chan checkItem, 1)
	ch2 := make(chan checkItem, 1)

	// Startup stream registers ch1; un-ignoring npm starts a second stream ch2.
	tm, cmd1 := m.Update(checkStreamMsg{ch: ch1})
	m = tm.(*Model)
	m.toggleIgnored("npm")
	tm, cmd2 := m.Update(checkStreamMsg{ch: ch2})
	m = tm.(*Model)

	ch1 <- checkItem{result: checkResult{Backend: fakeBackend{"brew"}, Updates: []core.Update{{Name: "ripgrep", Source: "brew"}}}, gen: m.checkGen["brew"]}
	close(ch1)
	ch2 <- checkItem{result: checkResult{Backend: fakeBackend{"npm"}, Updates: []core.Update{{Name: "eslint", Source: "npm"}}}, gen: m.checkGen["npm"]}
	close(ch2)

	// Drain both streams to completion; neither may lose its channel or block.
	for _, cmd := range []func() any{func() any { return cmd1() }, func() any { return cmd2() }} {
		msg := cmd()
		tm, next := m.Update(msg)
		m = tm.(*Model)
		if next == nil {
			t.Fatal("expected follow-up waitForCheck command after checkedMsg")
		}
		if !containsCheckDone(next()) {
			t.Fatalf("expected checkDoneMsg after stream close")
		}
	}

	if len(m.sourceRows("brew")) != 1 || len(m.sourceRows("npm")) != 1 {
		t.Fatalf("expected updates from both streams, got rows: %+v", m.rows)
	}
}

// A successful re-check after a prior failure must clear the cached error.
func TestOnCheckedClearsPreviousError(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{Demo: true})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"npm"}}})
	m = tm.(*Model)

	tm, _ = m.onChecked(checkedMsg{
		gen:    m.checkGen["npm"],
		result: checkResult{Backend: fakeBackend{"npm"}, Err: errors.New("offline")},
	})
	m = tm.(*Model)
	if m.errs["npm"] == "" {
		t.Fatal("expected error to be recorded")
	}

	tm, _ = m.onChecked(checkedMsg{
		gen:    m.checkGen["npm"],
		result: checkResult{Backend: fakeBackend{"npm"}},
	})
	m = tm.(*Model)
	if _, has := m.errs["npm"]; has {
		t.Errorf("successful re-check should clear m.errs[npm], got %q", m.errs["npm"])
	}
}

// If an earlier saveConfigCmd goroutine executes after a newer one, it must
// not overwrite the newer config on disk.
func TestSaveConfigCmdDropsOutOfOrderSave(t *testing.T) {
	t.Setenv("SPRUCE_CONFIG_FILE", filepath.Join(t.TempDir(), "config.json"))

	older := saveConfigCmd(config.Config{IgnoredBackends: map[string]bool{"npm": true}})
	newer := saveConfigCmd(config.Config{IgnoredBackends: map[string]bool{"npm": false}})

	// Execute out of order: newer first, then older.
	newer()
	older()

	got, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if got.IsIgnored("npm") {
		t.Fatal("stale saveConfigCmd overwrote newer snapshot on disk")
	}
}

// -y is a one-shot startup trigger: if initial checks finish with nothing to
// apply, later un-ignoring a backend must not yank the user into stateApplying.
func TestAutoYesIsOneShotAfterInitialChecks(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{
		Demo:    true,
		AutoYes: true,
		Config:  config.Config{IgnoredBackends: map[string]bool{"npm": true}},
	})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}, fakeBackend{"npm"}}})
	m = tm.(*Model)

	// Startup check finishes with 0 updates for brew.
	tm, _ = m.onChecked(checkedMsg{gen: m.checkGen["brew"], result: checkResult{Backend: fakeBackend{"brew"}}})
	m = tm.(*Model)
	tm, _ = m.onCheckDone()
	m = tm.(*Model)
	if m.state != stateSelecting {
		t.Fatalf("state after empty -y check = %v, want stateSelecting", m.state)
	}

	// User opens Manage Backends, un-ignores npm, and npm returns an update.
	m.state = stateManageBackends
	m.toggleIgnored("npm")
	tm, _ = m.onChecked(checkedMsg{
		gen: m.checkGen["npm"],
		result: checkResult{
			Backend: fakeBackend{"npm"},
			Updates: []core.Update{{Name: "typescript", Source: "npm"}},
		},
	})
	m = tm.(*Model)
	tm, cmd := m.onCheckDone()
	m = tm.(*Model)
	if m.state != stateManageBackends || cmd != nil {
		t.Fatalf("later un-ignore check should not auto-apply: state=%v cmd=%v", m.state, cmd != nil)
	}
}

// When every detected backend is ignored, viewSelecting should distinguish that
// from "no supported package managers found" and surface the manage-backends key.
func TestAllBackendsIgnoredShowsManageHint(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{
		Demo:   true,
		Config: config.Config{IgnoredBackends: map[string]bool{"brew": true}},
	})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{fakeBackend{"brew"}}})
	m = tm.(*Model)

	body := stripANSI(m.viewSelecting())
	if !strings.Contains(body, "ignored") || !strings.Contains(body, "manage backends") {
		t.Fatalf("expected ignored message with manage hint, got:\n%s", body)
	}
}
