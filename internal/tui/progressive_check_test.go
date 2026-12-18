package tui

import (
	"context"
	"strings"
	"testing"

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
	m = tm.(Model)

	streamMsg := startCheckCmd(context.Background(), []core.Backend{b}, m.checkGen)().(checkStreamMsg)
	tm, next := m.Update(streamMsg)
	m = tm.(Model)

	// First message: partial snapshot with names + new versions.
	msg1 := next().(checkedMsg)
	if !msg1.partial {
		t.Fatal("expected first checkedMsg to be partial")
	}
	tm, next = m.Update(msg1)
	m = tm.(Model)

	if !m.checking["system"] {
		t.Error("partial check should keep system marked checking")
	}
	body := m.viewSelecting()
	if !strings.Contains(body, "bash") || !strings.Contains(body, "curl") {
		t.Fatalf("partial check should already render rows:\n%s", body)
	}

	// User deselects bash while enrichment is still running.
	m.selected["system/bash"] = false

	// Second message: final enriched snapshot with installed versions and sizes.
	msg2 := next().(checkedMsg)
	if msg2.partial {
		t.Fatal("expected final checkedMsg to have partial=false")
	}
	tm, next = m.Update(msg2)
	m = tm.(Model)

	if m.checking["system"] {
		t.Error("final check should clear checking[system]")
	}
	if m.selected["system/bash"] {
		t.Error("final enrichment overwrote user's deselection of bash")
	}
	if !m.selected["system/curl"] {
		t.Error("curl should remain selected after enrichment")
	}
	body = m.viewSelecting()
	if !strings.Contains(body, "5.2.1") || !strings.Contains(body, "2.0 MB") {
		t.Errorf("final check should display enriched version and size:\n%s", body)
	}

	if _, ok := next().(checkDoneMsg); !ok {
		t.Fatal("expected checkDoneMsg after final result")
	}
}
