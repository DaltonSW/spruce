package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/dustin/go-humanize"
	colorful "github.com/lucasb-eyer/go-colorful"

	"go.dalton.dog/spruce/internal/core"
)

// gradientText renders s with a per-rune left-to-right gradient from
// gradientPrimary to gradientSecondary, matching the banner's stops.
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

// sep joins segments of a top-level status line (" 3 selected · 12 MB · …");
// sepTight is the compact form for dense apply rows where width is scarce.
const (
	sep      = "  ·  "
	sepTight = " · "
)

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

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

// wrapLines word-wraps s to width w for height estimation during layout.
func wrapLines(s string, w int) []string {
	if w < 1 {
		w = 1
	}
	wrapped := lipgloss.NewStyle().Width(w).Render(s)
	return strings.Split(wrapped, "\n")
}

// memberSummary formats the underlying member packages of a condensed update
// for tooltips and confirmation modals (e.g. "Includes 10 packages: a, b, ...").
func memberSummary(u core.Update, maxShown int) string {
	if len(u.Members) <= 1 {
		return ""
	}
	// Label duplicate multilib names with their arch from Ref when available.
	nameCounts := make(map[string]int, len(u.Members))
	for _, m := range u.Members {
		nameCounts[m.Name]++
	}
	labels := make([]string, 0, len(u.Members))
	for _, m := range u.Members {
		lbl := m.Name
		if nameCounts[m.Name] > 1 {
			if parts := strings.Split(m.Ref, ";"); len(parts) > 2 && parts[2] != "" {
				lbl += " (" + parts[2] + ")"
			}
		}
		labels = append(labels, lbl)
	}
	shown := labels
	extra := 0
	if maxShown > 0 && len(labels) > maxShown {
		shown = labels[:maxShown]
		extra = len(labels) - maxShown
	}
	text := fmt.Sprintf("Includes %d packages: %s", len(u.Members), strings.Join(shown, ", "))
	if extra > 0 {
		text += fmt.Sprintf(", +%d more", extra)
	}
	return text
}
