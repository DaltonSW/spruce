package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"

	"go.dalton.dog/spruce/internal/core"
)

// viewApplying mirrors the Selecting layout: one panel per applied backend,
// each with its own status, progress bar, and output.
func (m Model) viewApplying() string {
	srcs := m.appliedSources()
	if len(srcs) == 0 {
		return dimStyle.Render("Nothing to apply.") + "\n\n" + helpRow(m.width, []key.Binding{m.keys.QuitDone})
	}

	cols := m.applyLayout()
	header := m.headerBoxFor(firstColW(cols, m.width))
	grid := m.renderColumns(cols, header, func(box panelBox) string {
		if box.src == logSrc {
			return m.renderGlobalLogPanel(box.w, box.h)
		}
		return m.renderApplyPanel(box.src, box.w, box.h, box.index)
	})

	var b strings.Builder
	b.WriteString(grid + "\n")

	done, total := 0, len(srcs)
	for _, s := range srcs {
		if st := m.progress[s]; st != nil && (st.finished || st.failed) {
			done++
		}
	}
	status := dimStyle.Render(fmt.Sprintf("%d of %d package managers finished", done, total))
	switch {
	case m.cancelling:
		status = pinStyle.Render(fmt.Sprintf("%s cancelling…%spress ctrl+c again to force quit", m.spinner.View(), sep))
	case m.state != stateDone:
		status = dimStyle.Render(fmt.Sprintf("%s applying%s%s", m.spinner.View(), sep,
			fmt.Sprintf("%d of %d package managers finished", done, total)))
	}
	status += m.dryRunBadge()
	b.WriteString(status + "\n")

	if m.state == stateDone {
		b.WriteString(helpRow(m.width, m.keys.doneHelp()))
	} else {
		b.WriteString(helpRow(m.width, m.keys.applyingHelp()))
	}
	return b.String()
}

// appliedSources is the backends in this apply run, in display order.
func (m Model) appliedSources() []string {
	sel := m.applying
	var out []string
	for _, s := range m.panelSources() {
		if len(sel[s]) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// pkgStat is the lifecycle of one package during an apply.
type pkgStat int

const (
	statPending pkgStat = iota
	statActive
	statDone
	statFailed
	statFetched // downloaded, waiting for a staged backend's install stage
)

// pkgRowStatus classifies the package at index i in the selection. Check order
// matters: completion wins over the live active item so a just-finished
// package doesn't flicker back to active. The seen-set covers PackageKit,
// which never emits EventItemDone.
func pkgRowStatus(i int, name string, st *srcState) pkgStat {
	if st == nil {
		return statPending
	}
	switch {
	// Checked first: st.done is a counter, not an index, so later successes
	// can overtake an earlier failure — failedItems must win or a package that
	// errored reads back as done.
	case st.failedItems[name]:
		return statFailed
	case st.finished && !st.failed:
		return statDone
	case st.doneItems[name]:
		return statDone
	case st.doneItems == nil && i < st.done: // backend counts without naming items
		return statDone
	case st.failed && name == st.item:
		return statFailed
	case st.item != "" && name == st.item:
		return statActive
	case st.seen[name]:
		return statDone
	}
	if _, ok := st.dlFrac[name]; ok {
		return statFetched
	}
	return statPending
}

// activeRow is the index the panel keeps in view: the active package by name
// if known, else the last selected one (so a dependency doesn't yank the
// scroll), else the next one by completed count.
func activeRow(pkgs []core.Update, st *srcState) int {
	if st == nil {
		return 0
	}
	for _, name := range []string{st.item, st.anchor} {
		if name == "" {
			continue
		}
		if i := indexOfPkg(pkgs, name); i >= 0 {
			return i
		}
	}
	if st.done < len(pkgs) {
		return st.done
	}
	return max(len(pkgs)-1, 0)
}

// renderApplyPanel draws one backend's live apply box: every selected package
// with a status icon and an overall progress bar pinned to the bottom.
func (m Model) renderApplyPanel(src string, totalW, totalH, index int) string {
	innerW := max(totalW-2, 8)
	innerH := max(totalH-2, 1)
	contentW := max(innerW-panelGutter, 4)
	st := m.progress[src]
	pkgs := m.applying[src]
	total := len(pkgs)

	done := 0
	if st != nil {
		done = st.done
		if st.finished && !st.failed && len(st.failedItems) == 0 {
			done = total // PackageKit never counts items; its final Done means all
		}
	}
	right := fmt.Sprintf(" %d/%d", done, total)
	if st != nil {
		if d := st.elapsed(); d > 0 {
			right += "  " + formatDuration(d)
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, panelHeader(index, src, right, contentW, m.sourceIcon(src), m.sourceColor(src)))
	contentH := max(innerH-1, 1)

	body := make([]string, 0, contentH)

	// Failed apply: the package list (scrolled to the active item), then the
	// full wrapped error reserved at the bottom so large package lists never
	// clip the error out of view.
	if st != nil && st.failed && st.errText != "" {
		errLines := wrapLines("✗ "+st.errText, contentW)
		errH := min(len(errLines), contentH)
		spacerH := 0
		if contentH-errH >= 2 && total > 0 {
			spacerH = 1
		}
		listH := contentH - errH - spacerH

		barW := applyBarWidth(contentW)
		nameW, newW := m.applyColWidthsForWidth(src, totalW)
		offset := 0
		if total > listH {
			offset = clampInt(activeRow(pkgs, st)-listH/2, 0, total-listH)
		}
		end := min(offset+listH, total)
		for i := offset; i < end; i++ {
			body = append(body, padRight(m.renderApplyRow(i, pkgs[i], st, nameW, newW, barW, contentW), contentW))
		}
		if spacerH == 1 {
			body = append(body, padRight("", contentW))
		}
		for _, l := range errLines[:errH] {
			body = append(body, padRight(errStyle.Render(l), contentW))
		}
		for len(body) < contentH {
			body = append(body, padRight("", contentW))
		}
		lines = append(lines, body[:contentH]...)
		for i := range lines {
			lines[i] = indent(lines[i])
		}
		return solidBoxColor(lines, innerW, colErr)
	}

	// Reserve the last line for the progress bar, plus a spacer above it.
	barH := 0
	if contentH >= 2 {
		barH = 1
	}
	spacerH := 0
	if contentH >= 3 {
		spacerH = 1
	}
	listH := contentH - barH - spacerH

	// The package list, scrolled so the active item stays in view.
	barW := applyBarWidth(contentW)
	nameW, newW := m.applyColWidthsForWidth(src, totalW)
	offset := 0
	if total > listH {
		offset = clampInt(activeRow(pkgs, st)-listH/2, 0, total-listH)
	}
	end := min(offset+listH, total)
	for i := offset; i < end; i++ {
		body = append(body, padRight(m.renderApplyRow(i, pkgs[i], st, nameW, newW, barW, contentW), contentW))
	}

	// Short list: fill the gap above the bar with the backend's output tail.
	if gap := listH - (end - offset); gap > 0 {
		var logs []string
		if st != nil {
			logs = st.logs
		}
		if len(logs) > gap {
			logs = logs[len(logs)-gap:]
		}
		for _, l := range logs {
			body = append(body, padRight(dimStyle.Render(truncate(stripCR(l), contentW)), contentW))
		}
		for len(body) < listH {
			body = append(body, padRight("", contentW))
		}
	}

	if spacerH == 1 {
		// A dependency outside the selection is active: name it here rather
		// than moving the list.
		spacer := ""
		if st != nil && !st.finished && !st.failed && st.item != "" && indexOfPkg(pkgs, st.item) < 0 {
			spacer = dimStyle.Render(truncate("↳ "+strings.TrimSpace(st.phase+" "+st.item), contentW))
		}
		body = append(body, padRight(spacer, contentW))
	}
	if barH == 1 {
		var totalBytes int64
		for _, u := range pkgs {
			totalBytes += u.SizeBytes
		}
		frac := applyOverallFraction(pkgs, st)
		body = append(body, padRight(m.applyBottomLine(pkgs, st, done, frac, totalBytes, contentW), contentW))
	}
	for len(body) < contentH {
		body = append(body, padRight("", contentW))
	}
	lines = append(lines, body[:contentH]...)

	for i := range lines {
		lines[i] = indent(lines[i])
	}

	switch {
	case st != nil && st.failed:
		return solidBoxColor(lines, innerW, colErr)
	case st != nil && st.finished:
		return solidBoxColor(lines, innerW, colOk)
	case m.state == stateDone:
		return solidBoxColor(lines, innerW, colHelp)
	default:
		return gradientBox(lines, innerW, innerH, float64(m.tick)*0.03)
	}
}

// renderGlobalLogPanel draws the activity log: a chronological feed of every
// backend's EventError/EventPrompt/EventLog, tagged by source, or only errors
// with logFailuresOnly.
func (m Model) renderGlobalLogPanel(totalW, totalH int) string {
	innerW := max(totalW-2, 8)
	innerH := max(totalH-2, 1)
	contentW := max(innerW-panelGutter, 4)
	contentH := max(innerH-1, 1)

	right := ""
	if m.logFailuresOnly {
		right = " failures only"
	}
	if m.logScroll > 0 {
		right += fmt.Sprintf(" ↑ %d", m.logScroll)
	}
	lines := make([]string, 0, innerH)
	lines = append(lines, panelHeader(0, "Activity Log", right, contentW, "", ""))

	entries := m.visibleLog()
	end := clampInt(len(entries)-m.logScroll, 0, len(entries))
	start := max(end-contentH, 0)
	body := make([]string, 0, contentH)
	for _, e := range entries[start:end] {
		label := m.sourceLabel(e.source)
		textW := max(contentW-lipgloss.Width(label)-1, 1)
		line := label + " " + dimStyle.Render(truncate(stripCR(e.text), textW))
		body = append(body, padRight(line, contentW))
	}
	for len(body) < contentH {
		body = append(body, padRight("", contentW))
	}
	lines = append(lines, body...)
	for i := range lines {
		lines[i] = indent(lines[i])
	}
	return solidBoxColor(lines, innerW, colHelp)
}

// renderApplyRow draws one package line in an apply panel. The active row
// carries a spinner and a live note, bounded to innerW.
func (m Model) renderApplyRow(i int, u core.Update, st *srcState, nameW, newW, barW, innerW int) string {
	status := pkgRowStatus(i, u.Name, st)
	// Before any package goes active, the transaction may already be working
	// (dnf5's silent depsolve); show that on the next row so a one-row panel
	// isn't a bare ○ for tens of seconds.
	prepActive := st != nil && !st.finished && !st.failed && st.status != "" &&
		st.item == "" && i == st.done && st.stage == core.StageNone

	var icon string
	switch {
	case status == statDone:
		icon = okStyle.Render("✓")
	case status == statActive || prepActive:
		icon = cursorStyle.Render(m.spinner.View())
	case status == statFailed:
		icon = errStyle.Render("✗")
	case status == statFetched:
		icon = dimStyle.Render("↓")
	default:
		icon = dimStyle.Render("○")
	}

	// Only the target version: the review screen already showed cur → new,
	// and the extra column would starve the progress bar and live note.
	name := padRight(truncate(u.Name, nameW), nameW)
	// Pad nv so the per-row bar doesn't shift on shorter versions.
	nv := padRight(truncate(displayVersion(u.NewVersion), newW), newW)
	line := fmt.Sprintf("%s %s  %s", icon, name, dimStyle.Render(nv))

	if barW > 0 {
		line += "  " + rowProgressBar(rowFraction(status, u.Name, st), barW, status)
	}

	note := ""
	switch {
	case status == statActive && st != nil:
		note = applyActiveNote(u, st)
	case prepActive:
		note = st.status
	}
	if note != "" {
		// 4 = "  · "
		if avail := innerW - lipgloss.Width(line) - 4; avail > 0 {
			line += "  " + dimStyle.Render("· "+truncate(note, avail))
		}
	}
	return line
}

// applyActiveNote is the active package's phase plus, when the backend reports
// numeric progress, downloaded/size and percent. Without numeric progress
// (brew/flatpak) it's just the phase, never a misleading 0%.
func applyActiveNote(u core.Update, st *srcState) string {
	note := st.phase
	frac := clamp01(stFraction(st))
	if frac <= 0 {
		return note
	}
	pct := fmt.Sprintf("%d%%", int(frac*100))
	if u.SizeBytes > 0 && st.stage != core.StageInstall {
		downloaded := int64(frac * float64(u.SizeBytes))
		return strings.TrimSpace(fmt.Sprintf("%s %s/%s %s",
			note, formatBytes(downloaded), formatBytes(u.SizeBytes), pct))
	}
	return strings.TrimSpace(note + " " + pct)
}

// applyBottomLine is the panel's footer: an error, a done note, or the overall
// progress bar with a size/rate/ETA cluster when sizes are known.
func (m Model) applyBottomLine(pkgs []core.Update, st *srcState, done int, frac float64, totalBytes int64, w int) string {
	switch {
	case st != nil && st.failed:
		return errStyle.Render(truncate("✗ "+st.errText, max(w, 1)))
	case st != nil && st.finished:
		summary := fmt.Sprintf("%d upgraded", done)
		note := okStyle.Render("✓ done (" + summary + ")")
		if n := len(st.failedItems); n > 0 {
			// done already excludes failedItems, so the counts are disjoint.
			note = okStyle.Render("done ("+summary+", ") +
				errStyle.Render(fmt.Sprintf("%d failed", n)) + okStyle.Render(")")
		}
		if d := st.elapsed(); d > 0 {
			note += dimStyle.Render(sepTight + formatDuration(d))
		}
		return note
	default:
		// Indeterminate phase (e.g. PackageKit post-install hooks where
		// Percentage=101): sweep an animated bar with a live spinner, active
		// hook label, and phase timer instead of freezing at 100%.
		if st != nil && !st.finished && st.indeterminate {
			label := st.status
			if label == "" {
				label = "working…"
			}
			if d := st.statusElapsed(); d >= 5*time.Second {
				label += sepTight + formatDuration(d)
			}
			right := m.spinner.View() + " " + label
			const minBar = 8
			if rightW := lipgloss.Width(right); rightW+2+minBar <= w {
				barW := max(w-rightW-2, minBar)
				return indeterminateBar(barW, m.tick) + "  " + dimStyle.Render(right)
			}
			return dimStyle.Render(truncate(right, max(w, 1)))
		}
		// Silent prep phase (dnf5 spends seconds on metadata/depsolve before its
		// first signal): show a spinner rather than a frozen 0% bar.
		if st != nil && !st.finished && st.item == "" && done == 0 && frac == 0 {
			label := st.status
			if label == "" {
				label = "preparing…"
			}
			if d := st.statusElapsed(); d >= 5*time.Second {
				label += sepTight + formatDuration(d)
			}
			return dimStyle.Render(truncate(m.spinner.View()+" "+label, max(w, 1)))
		}
		frac = clamp01(frac)
		right := rateETA(st, frac, totalBytes)
		if st != nil && (st.dlFrac != nil || st.hasOverall) {
			right = stagedCluster(pkgs, st, totalBytes)
		}
		// In a narrow panel, drop the cluster; the header still has the timer.
		const minBar = 8
		if right != "" && lipgloss.Width(right)+2+minBar > w {
			right = ""
		}
		barW := w
		if right != "" {
			barW = max(w-lipgloss.Width(right)-2, minBar)
		}
		bar := progressBar(frac, barW, st)
		if right == "" {
			return bar
		}
		return bar + "  " + dimStyle.Render(right)
	}
}

// rateETA renders a "64.0 MB/142 MB · 1.2 MB/s · ETA 0:15" cluster, or "" when
// no size is known. The rate is an estimate: most backends' progress is
// item-weighted, not byte-exact.
func rateETA(st *srcState, frac float64, totalBytes int64) string {
	if st == nil || totalBytes <= 0 {
		return ""
	}
	downloaded := int64(clamp01(frac) * float64(totalBytes))
	parts := []string{formatBytes(downloaded) + "/" + formatBytes(totalBytes)}
	if el := st.elapsed().Seconds(); el > 0 && downloaded > 0 {
		rate := float64(downloaded) / el
		parts = append(parts, formatBytes(int64(rate))+"/s")
		if remain := float64(totalBytes-downloaded) / rate; remain > 0 {
			parts = append(parts, "ETA "+formatDuration(time.Duration(remain*float64(time.Second))))
		}
	}
	return strings.Join(parts, sepTight)
}

// stagedCluster is the footer's right side for a staged backend: bytes fetched
// and rate while downloading, then the transaction phase. A byte-based ETA would
// ignore the install stage, so only the backend's own estimate is shown.
func stagedCluster(pkgs []core.Update, st *srcState, totalBytes int64) string {
	var parts []string
	if st.stage == core.StageDownload && totalBytes > 0 {
		var got int64
		for i, u := range pkgs {
			f := st.downloaded(u.Name)
			if pkgRowStatus(i, u.Name, st) == statDone {
				f = 1
			}
			got += int64(clamp01(f) * float64(u.SizeBytes))
		}
		parts = append(parts, formatBytes(got)+"/"+formatBytes(totalBytes))
		if el := st.elapsed().Seconds(); el > 0 && got > 0 {
			parts = append(parts, formatBytes(int64(float64(got)/el))+"/s")
		}
	} else if st.status != "" {
		parts = append(parts, st.status)
	}
	if st.remaining > 0 {
		parts = append(parts, "ETA "+formatDuration(st.remaining))
	}
	return strings.Join(parts, sepTight)
}

// applyBarWidth is the per-row progress-bar width, or 0 on panels too narrow
// to spare it. Callers add 2 for the leading gap.
func applyBarWidth(contentW int) int {
	if contentW >= 48 {
		return clampInt(contentW/5, 10, 18)
	}
	return 0
}

// applyColWidthsForWidth sizes src's apply-panel columns for a precomputed
// panel width. Full-width panels size across every backend's packages so
// columns line up down the stack; a tiled panel sizes from its own.
func (m Model) applyColWidthsForWidth(src string, totalW int) (nameW, newW int) {
	contentW := max(max(totalW-2, 8)-panelGutter, 4)
	colW := contentW
	if barW := applyBarWidth(contentW); barW > 0 {
		colW = contentW - barW - 2
	}
	var pkgs []core.Update
	if totalW < m.width {
		pkgs = m.applying[src]
	} else {
		for _, s := range m.appliedSources() {
			pkgs = append(pkgs, m.applying[s]...)
		}
	}
	return applyColumns(pkgs, colW)
}

// applyColumns sizes an apply panel's name / new-version columns, capped so
// the per-row bar and note keep room even with long distro versions.
func applyColumns(pkgs []core.Update, innerW int) (nameW, newW int) {
	const overhead = 1 + 1 + 2 // icon, space, gap
	for _, u := range pkgs {
		if w := plainWidth(u.Name); w > nameW {
			nameW = w
		}
		if w := plainWidth(displayVersion(u.NewVersion)); w > newW {
			newW = w
		}
	}
	nameW = min(nameW, 28)
	newW = min(newW, 16)

	avail := max(innerW-overhead, 6)
	for nameW+newW > avail {
		switch {
		case newW > 8:
			newW--
		case nameW > 12:
			nameW--
		case newW > 3:
			newW--
		case nameW > 4:
			nameW--
		default:
			return nameW, newW
		}
	}
	return nameW, newW
}

// progressBar renders an overall bar for fraction f, colored by st's state.
func progressBar(f float64, w int, st *srcState) string {
	fill := colAccent
	switch {
	case st != nil && st.failed:
		fill = colErr
	case st != nil && st.finished:
		fill = colOk
	}
	return coloredBar(f, w, fill)
}

// rowProgressBar draws one apply row's bar, colored by its status and wrapped
// in dim brackets so per-row bars read as distinct units.
func rowProgressBar(f float64, w int, status pkgStat) string {
	fill := colDim
	switch status {
	case statActive:
		fill = colAccent
	case statDone:
		fill = colOk
	case statFailed:
		fill = colErr
	}
	if w < 6 {
		return coloredBar(f, w, fill)
	}
	return renderedLBrack + coloredBar(f, w-2, fill) + renderedRBrack
}

func barFillStyle(fill string) lipgloss.Style {
	switch fill {
	case colAccent:
		return barAccentStyle
	case colOk:
		return okStyle
	case colErr:
		return errStyle
	case colDim:
		return dimStyle
	default:
		return lipgloss.NewStyle().Foreground(lipgloss.Color(fill))
	}
}

// coloredBar renders a ████░░░░ bar of width w with a dim empty track.
func coloredBar(f float64, w int, fill string) string {
	if w < 4 {
		return strings.Repeat(" ", max(w, 0))
	}
	filled := int(math.Round(clamp01(f) * float64(w)))
	var b strings.Builder
	if filled > 0 {
		b.WriteString(barFillStyle(fill).Render(strings.Repeat("█", filled)))
	}
	if empty := w - filled; empty > 0 {
		b.WriteString(dimStyle.Render(strings.Repeat("░", empty)))
	}
	return b.String()
}

// indeterminateBar renders an animated bouncing segment across a dim track so
// indeterminate phases (like RPM post-install hooks) visibly show live motion.
func indeterminateBar(w, tick int) string {
	if w < 4 {
		return strings.Repeat(" ", max(w, 0))
	}
	seg := clampInt(w/4, 2, 6)
	travel := w - seg
	if travel <= 0 {
		return barAccentStyle.Render(strings.Repeat("█", w))
	}
	step := (tick / 2) % (2 * travel)
	pos := step
	if step > travel {
		pos = 2*travel - step
	}
	var b strings.Builder
	if pos > 0 {
		b.WriteString(dimStyle.Render(strings.Repeat("░", pos)))
	}
	b.WriteString(barAccentStyle.Render(strings.Repeat("█", seg)))
	if tail := w - pos - seg; tail > 0 {
		b.WriteString(dimStyle.Render(strings.Repeat("░", tail)))
	}
	return b.String()
}

// rowFraction derives an apply row's bar fill from its status. Backends with
// no per-package data report 0 for active rows, which simply fill on
// completion.
func rowFraction(status pkgStat, name string, st *srcState) float64 {
	switch status {
	case statDone:
		return 1.0
	case statFetched:
		return 0.5 * st.downloaded(name) // download fills the first half
	case statActive, statFailed:
		if st == nil {
			return 0
		}
		if st.dlFrac == nil {
			return clamp01(st.pkgFrac[name])
		}
		// Staged: the download fills the first half, the install the second.
		dl := st.dlFrac[name]
		if st.stage == core.StageInstall || st.pkgFrac[name] > 0 {
			dl = 1
		}
		return clamp01(0.5*clamp01(dl) + 0.5*st.pkgFrac[name])
	}
	return 0
}

// applyOverallFraction is the mean of the per-row fractions. Each row's
// fraction is monotonic, so the bar only advances — unlike a naive
// (done + current-item)/total, which snaps backwards when a new package's
// fraction resets (e.g. PackageKit).
func applyOverallFraction(pkgs []core.Update, st *srcState) float64 {
	if st != nil && st.hasOverall {
		return st.overall // backend's whole-transaction figure, deps included
	}
	if len(pkgs) == 0 {
		return 0
	}
	var sum float64
	for i, u := range pkgs {
		sum += rowFraction(pkgRowStatus(i, u.Name, st), u.Name, st)
	}
	return sum / float64(len(pkgs))
}

func stFraction(st *srcState) float64 {
	if st == nil {
		return 0
	}
	return st.fraction
}
