package tui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"bloomfx.dev/bloom"
)

// stripANSI removes ANSI escape sequences so tests can check the visible text
// of styled output (e.g. the gradient-rendered version string).
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}

func TestHeaderVersionNoticeStates(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{Version: "v1.0.0"})
	m.updateVer = &versionResult{Available: true, Latest: "v1.2.3"}
	hdr := stripANSI(bloom.Render(100, 0, m.headerNode()))
	if !strings.Contains(hdr, "v1.2.3") {
		t.Errorf("header should mention the latest version, got:\n%s", hdr)
	}
	if !strings.Contains(hdr, "available") {
		t.Errorf("header should say 'available', got:\n%s", hdr)
	}
	if !strings.Contains(hdr, "v1.0.0") {
		t.Errorf("header should mention the current version, got:\n%s", hdr)
	}

	m2 := New(context.TODO(), func() {}, Options{Version: "v1.0.0"})
	hdr2 := stripANSI(bloom.Render(100, 0, m2.headerNode()))
	if strings.Contains(hdr2, "available") {
		t.Errorf("header should not mention 'available' when no update, got:\n%s", hdr2)
	}
	if !strings.Contains(hdr2, "v1.0.0") {
		t.Errorf("header should mention the current version, got:\n%s", hdr2)
	}

	m3 := New(context.TODO(), func() {}, Options{})
	hdr3 := stripANSI(bloom.Render(100, 0, m3.headerNode()))
	if strings.Contains(hdr3, "available") {
		t.Errorf("header should not mention 'available' with no version or update, got:\n%s", hdr3)
	}
	if got := m3.headerNoticeCount(); got != 0 {
		t.Errorf("headerNoticeCount() = %d, want 0 with no version and no update", got)
	}
}

func TestHeaderContainsVersionNotice(t *testing.T) {
	m := New(context.TODO(), func() {}, Options{Version: "v1.0.0"})
	m.width, m.height = 100, 30
	m.updateVer = &versionResult{Available: true, Latest: "v1.2.3"}

	hdr := stripANSI(bloom.Render(100, 0, m.headerNode()))
	if !strings.Contains(hdr, "v1.0.0") {
		t.Errorf("header should contain the build version, got:\n%s", hdr)
	}
	if !strings.Contains(hdr, "available") {
		t.Errorf("header should contain the update notice, got:\n%s", hdr)
	}

	renderedLines := len(strings.Split(strings.TrimRight(hdr, "\n"), "\n"))
	if got := m.headerHeight(100); got != renderedLines {
		t.Errorf("headerHeight(100) = %d, want rendered height %d", got, renderedLines)
	}
}

func TestViewFitsTerminalWithVersionNotice(t *testing.T) {
	m := gridModel(map[string]int{"system": 220, "brew": 6, "flatpak": 3, "snap": 2})
	m.updateVer = &versionResult{Available: true, Latest: "v9.9.9"}

	view := m.View()
	out := stripANSI(view.Content)
	if !strings.Contains(out, "v9.9.9") {
		t.Errorf("View() should contain the update notice text:\n%s", out)
	}
	lines := strings.Split(strings.TrimRight(view.Content, "\n"), "\n")
	if len(lines) > m.height {
		t.Errorf("View() is %d lines, exceeds height %d", len(lines), m.height)
	}
}
