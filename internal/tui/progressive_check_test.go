package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/core"
)

type progressiveFakeBackend struct {
	fakeBackend
	snapshots [][]core.Update
	final     []core.Update
}

func (p progressiveFakeBackend) CheckProgressive(_ context.Context, emit func([]core.Update)) ([]core.Update, error) {
	for _, snap := range p.snapshots {
		if emit != nil {
			emit(snap)
		}
	}
	return p.final, nil
}

// extractCheckedMsg pulls a checkedMsg out of a single tea.Msg or tea.BatchMsg.
func extractCheckedMsg(msg tea.Msg) (checkedMsg, bool) {
	if c, ok := msg.(checkedMsg); ok {
		return c, true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			if cmd == nil {
				continue
			}
			if c, ok := extractCheckedMsg(cmd()); ok {
				return c, true
			}
		}
	}
	return checkedMsg{}, false
}

// containsCheckDone reports whether msg (or any command inside a BatchMsg)
// produces a checkDoneMsg.
func containsCheckDone(msg tea.Msg) bool {
	if _, ok := msg.(checkDoneMsg); ok {
		return true
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, cmd := range batch {
			if cmd == nil {
				continue
			}
			if containsCheckDone(cmd()) {
				return true
			}
		}
	}
	return false
}

// A ProgressiveChecker streams rows into the panel immediately while keeping
// m.checking active until the final enriched snapshot lands, and preserves any
// checkbox toggles the user makes in between.
func TestProgressiveCheckStreamsAndPreservesSelection(t *testing.T) {
	b := progressiveFakeBackend{
		fakeBackend: fakeBackend{name: "system"},
		snapshots: [][]core.Update{
			{
				{Name: "bash", NewVersion: "5.2.2", Source: "system"},
				{Name: "curl", NewVersion: "8.9.0", Source: "system"},
			},
		},
		final: []core.Update{
			{Name: "bash", CurrentVersion: "5.2.1", NewVersion: "5.2.2", Source: "system", SizeBytes: 2_000_000},
			{Name: "curl", CurrentVersion: "8.8.0", NewVersion: "8.9.0", Source: "system", SizeBytes: 1_000_000},
		},
	}

	m := New(context.Background(), func() {}, Options{})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{b}})
	m = tm.(*Model)

	streamMsg := startCheckCmd(context.Background(), []core.Backend{b}, m.checkGen)().(checkStreamMsg)
	tm, next := m.Update(streamMsg)
	m = tm.(*Model)

	msg1, ok := extractCheckedMsg(next())
	if !ok {
		t.Fatal("expected checkedMsg from stream")
	}
	if !msg1.partial {
		t.Fatal("expected first checkedMsg to be partial")
	}
	tm, next = m.Update(msg1)
	m = tm.(*Model)

	if !m.checking["system"] {
		t.Error("partial check should keep system marked checking")
	}
	body := stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "bash") || !strings.Contains(body, "curl") {
		t.Fatalf("partial check should already render rows:\n%s", body)
	}

	m.selected["system/bash"] = false

	msg2, ok := extractCheckedMsg(next())
	if !ok {
		t.Fatal("expected final checkedMsg")
	}
	if msg2.partial {
		t.Fatal("expected final checkedMsg to have partial=false")
	}
	tm, next = m.Update(msg2)
	m = tm.(*Model)

	if m.checking["system"] {
		t.Error("final check should clear checking[system]")
	}
	if m.selected["system/bash"] {
		t.Error("final enrichment overwrote user's deselection of bash")
	}
	if !m.selected["system/curl"] {
		t.Error("curl should remain selected after enrichment")
	}
	body = stripANSI(m.renderCurrentView())
	if !strings.Contains(body, "5.2.1") || !strings.Contains(body, "2.0 MB") {
		t.Errorf("final check should display enriched version and size:\n%s", body)
	}

	if !containsCheckDone(next()) {
		t.Fatal("expected checkDoneMsg after final result")
	}
}

type refreshFakeBackend struct {
	fakeBackend
	refreshed *int
	order     *[]string
}

func (r refreshFakeBackend) Refresh(_ context.Context) error {
	*r.refreshed++
	*r.order = append(*r.order, "refresh")
	return nil
}

func (r refreshFakeBackend) Check(_ context.Context) ([]core.Update, error) {
	*r.order = append(*r.order, "check")
	return nil, nil
}

// Explicit rescan must invoke core.Refresher before Check; initial check must not.
func TestRescanCallsRefresher(t *testing.T) {
	refreshed := 0
	var order []string
	b := refreshFakeBackend{
		fakeBackend: fakeBackend{name: "system"},
		refreshed:   &refreshed,
		order:       &order,
	}

	stream := startCheckCmd(context.Background(), []core.Backend{b}, map[string]int{"system": 1})().(checkStreamMsg)
	for range stream.ch {
	}
	if refreshed != 0 {
		t.Fatalf("initial startCheckCmd called Refresh %d times, want 0", refreshed)
	}

	order = nil
	stream = startRescanCmd(context.Background(), []core.Backend{b}, map[string]int{"system": 2})().(checkStreamMsg)
	for range stream.ch {
	}
	if refreshed != 1 {
		t.Fatalf("startRescanCmd called Refresh %d times, want 1", refreshed)
	}
	if len(order) != 2 || order[0] != "refresh" || order[1] != "check" {
		t.Errorf("call order = %v, want [refresh check]", order)
	}
}

// Review and install must wait for a progressive check to finish, so plans are
// never built from partial rows that lack sizes and installed versions.
func TestReviewBlockedWhileProgressiveCheckRuns(t *testing.T) {
	b := progressiveFakeBackend{
		fakeBackend: fakeBackend{name: "system"},
		snapshots:   [][]core.Update{{{Name: "bash", NewVersion: "5.2.2", Source: "system"}}},
		final:       []core.Update{{Name: "bash", CurrentVersion: "5.2.1", NewVersion: "5.2.2", Source: "system", SizeBytes: 2_000_000}},
	}

	m := New(context.Background(), func() {}, Options{})
	m.width, m.height = 100, 30
	tm, _ := m.onAvailable(availableMsg{backends: []core.Backend{b}})
	m = tm.(*Model)
	streamMsg := startCheckCmd(context.Background(), []core.Backend{b}, m.checkGen)().(checkStreamMsg)
	tm, next := m.Update(streamMsg)
	m = tm.(*Model)
	msg1, _ := extractCheckedMsg(next())
	tm, next = m.Update(msg1) // partial
	m = tm.(*Model)

	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	install := tea.KeyPressMsg{Code: 'i', Text: "i"}
	for _, k := range []tea.KeyPressMsg{enter, install} {
		tm, _ = m.keySelecting(k)
		got := tm.(*Model)
		if got.state != stateSelecting {
			t.Fatalf("%q during partial check moved to state %v, want selecting", k.String(), got.state)
		}
		if got.checkWait != "system" {
			t.Errorf("%q: checkWait = %q, want system", k.String(), got.checkWait)
		}
		if body := stripANSI(got.renderCurrentView()); !strings.Contains(body, "wait for system to finish checking") {
			t.Errorf("%q: status line missing wait hint:\n%s", k.String(), body)
		}
	}

	msg2, _ := extractCheckedMsg(next())
	tm, _ = m.Update(msg2) // final
	m = tm.(*Model)
	tm, _ = m.keySelecting(enter)
	m = tm.(*Model)
	if m.state != stateReviewing {
		t.Fatalf("review after final check: state = %v, want reviewing", m.state)
	}
	if p := m.plans["system"]; len(p.Selected) == 1 && p.Selected[0].SizeBytes != 2_000_000 {
		t.Errorf("plan built from partial row: %+v", p.Selected[0])
	}
}
