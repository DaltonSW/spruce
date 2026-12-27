package tui

import (
	"testing"
	"time"

	"go.dalton.dog/spruce/internal/core"
)

func BenchmarkViewSelectingIdle(b *testing.B) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})
	m.version = "v1.6.0"
	m.width, m.height = 160, 40
	m.syncAllPanels()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = m.renderCurrentView()
	}
}

func BenchmarkViewSelectingChecking(b *testing.B) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 0, "snap": 0})
	m.version = "v1.6.0"
	m.width, m.height = 160, 40
	m.checking["flatpak"] = true
	m.checking["snap"] = true
	m.syncAllPanels()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		m.tick = i
		_ = m.renderCurrentView()
	}
}

func BenchmarkViewApplying(b *testing.B) {
	m := gridModel(map[string]int{"system": 42, "brew": 6, "flatpak": 3, "snap": 2})
	m.version = "v1.6.0"
	for i := range m.rows {
		m.rows[i].update.SizeBytes = 10_000_000
	}
	m.width, m.height = 160, 40
	m.applying = m.selectionByBackend()
	m.state = stateApplying

	sysPkgs := m.applying["system"]
	st := &srcState{
		started:    time.Now().Add(-15 * time.Second),
		phase:      "Downloading",
		status:     "downloading…",
		item:       sysPkgs[10].Name,
		anchor:     sysPkgs[10].Name,
		stage:      core.StageDownload,
		dlFrac:     map[string]float64{sysPkgs[10].Name: 0.5},
		overall:    0.35,
		hasOverall: true,
		remaining:  20 * time.Second,
	}
	m.progress["system"] = st
	m.progress["brew"] = &srcState{
		started:  time.Now().Add(-10 * time.Second),
		phase:    "Installing",
		item:     m.applying["brew"][2].Name,
		done:     2,
		fraction: 0.6,
		pkgFrac:  map[string]float64{m.applying["brew"][2].Name: 0.6},
	}
	for range 40 {
		m.appendGlobalLog("brew", "==> Pouring ripgrep--14.1.0.x86_64_linux.bottle.tar.gz", false)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		m.tick = i
		_ = m.renderCurrentView()
	}
}
