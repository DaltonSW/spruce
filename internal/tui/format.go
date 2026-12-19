package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/dustin/go-humanize"
	colorful "github.com/lucasb-eyer/go-colorful"
)

// gradientText renders s with a per-rune left-to-right gradient from
// gradientPrimary to gradientSecondary, the banner's stops.
func gradientText(s string) string {
	if s == "" {
		return s
	}
	start, _ := colorful.Hex(gradientPrimary)
	end, _ := colorful.Hex(gradientSecondary)
	sr, sg, sb := start.RGB255()
	er, eg, eb := end.RGB255()
	runes := []rune(s)
	n := len(runes)
	var b strings.Builder
	for i, r := range runes {
		factor := 0.0
		if n > 1 {
			factor = float64(i) / float64(n-1)
		}
		cr := int(float64(sr) + factor*float64(int(er)-int(sr)))
		cg := int(float64(sg) + factor*float64(int(eg)-int(sg)))
		cb := int(float64(sb) + factor*float64(int(eb)-int(sb)))
		b.WriteString(lipgloss.NewStyle().
			Foreground(lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", cr, cg, cb))).
			Render(string(r)))
	}
	return b.String()
}

// centerLine pads ln to width w, centered.
func centerLine(ln string, w int) string {
	pad := max(w-lipgloss.Width(ln), 0)
	left := pad / 2
	return strings.Repeat(" ", left) + ln + strings.Repeat(" ", pad-left)
}

// sep joins segments of a top-level status line (" 3 selected · 12 MB · …");
// sepTight is the compact form for dense apply rows where width is scarce.
const (
	sep      = "  ·  "
	sepTight = " · "
)

// indent prefixes the panel's left gutter to a content-width line.
func indent(line string) string {
	return strings.Repeat(" ", panelGutter) + line
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// clampInt constrains v to [lo, hi]; if the range is empty, lo wins.
func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	return min(max(v, lo), hi)
}

// formatBytes renders a byte count in SI units, matching how the package
// managers print sizes. Zero or negative renders empty so callers can omit
// unknown sizes.
func formatBytes(n int64) string {
	if n <= 0 {
		return ""
	}
	return humanize.Bytes(uint64(n))
}

// formatDuration renders a duration as m:ss (or h:mm:ss past an hour).
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int(d.Seconds() + 0.5)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, (s%3600)/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// plainWidth returns the display width of s, fast-pathing printable ASCII
// (nearly all package names, versions, and sizes) to avoid grapheme scanning.
func plainWidth(s string) int {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return lipgloss.Width(s)
		}
	}
	return len(s)
}

// padLeft right-aligns s to a display width of w.
func padLeft(s string, w int) string {
	if d := w - plainWidth(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// stripCR drops carriage returns and collapses embedded newlines so PTY
// progress lines or multi-line messages don't smear single-line rows.
func stripCR(s string) string {
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.TrimRight(s, "\r\n")
	return strings.ReplaceAll(s, "\n", " ")
}

func displayVersion(v string) string {
	if v == "" {
		return "?"
	}
	return v
}

// padRight pads s to a display width of w, so styled or wide-rune strings
// still align.
func padRight(s string, w int) string {
	if d := w - plainWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

// fillCentered appends h lines of width w, with msg centered on the middle one.
func fillCentered(lines *[]string, h, w int, msg string) {
	mid := h / 2
	for k := range h {
		if k == mid {
			*lines = append(*lines, padCenter(msg, w))
		} else {
			*lines = append(*lines, padRight("", w))
		}
	}
}

// padCenter pads s with spaces on both sides to a display width of w.
func padCenter(s string, w int) string {
	d := w - lipgloss.Width(s)
	if d <= 0 {
		return s
	}
	left := d / 2
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", d-left)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

// wrapLines word-wraps s to width w. Layout sizing and rendering share it so
// their line counts agree.
func wrapLines(s string, w int) []string {
	if w < 1 {
		w = 1
	}
	wrapped := lipgloss.NewStyle().Width(w).Render(s)
	return strings.Split(wrapped, "\n")
}
