package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/on"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"go.dalton.dog/spruce/internal/core"
)

// applyingScreenNode mirrors the Selecting layout: one panel per applied
// backend, plus the Activity Log Viewport tiled into the column with the most
// spare vertical room.
func (m *Model) applyingScreenNode() bloom.Child {
	srcs := m.appliedSources()
	if len(srcs) == 0 {
		return bloom.Column(
			bloom.Auto(bloom.Text("Nothing to apply.").Style(dimStyle)),
			bloom.Fixed(1, nil),
			bloom.Auto(m.helpRowNode([]key.Binding{m.keys.QuitDone})),
		)
	}

	grid := bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		availW, availH := ctx.Width(), ctx.Height()
		if availW <= 0 {
			availW = max(m.width, 80)
		}
		if availH <= 0 {
			availH = m.selectAvailHeight()
		}
		cols, _ := m.applyGridIn(availW, availH)
		return buildColumnsNode(cols, m.headerNode(), func(box panelBox) bloom.Child {
			if box.src == logSrc {
				return m.globalLogPanelNode()
			}
			return m.applyPanelNode(box.src, box.w, box.index)
		}, applyPanelSlotID)
	})

	helpBindings := m.keys.applyingHelp()
	if m.state == stateDone {
		helpBindings = m.keys.doneHelp()
	}

	return bloom.Column(
		bloom.Fill(grid),
		bloom.Auto(m.applyingStatusNode(srcs)),
		bloom.Auto(m.helpRowNode(helpBindings)),
	)
}

func (m *Model) applyingStatusNode(srcs []string) bloom.Child {
	done, total := 0, len(srcs)
	for _, s := range srcs {
		if st := m.progress[s]; st != nil && (st.finished || st.failed) {
			done++
		}
	}
	status := dimStyle.Render(fmt.Sprintf("%d of %d package managers finished", done, total))
	switch {
	case m.cancelling:
		status = pinStyle.Render(fmt.Sprintf("%s cancelling…%spress ctrl+c again to force quit", m.spin(), sep))
	case m.state != stateDone:
		status = dimStyle.Render(fmt.Sprintf("%s applying%s%d of %d package managers finished", m.spin(), sep, done, total))
	}
	status += m.dryRunBadge()
	return bloom.Text(status).NoWrap()
}

// appliedSources is the backends in this apply run, in display order.
func (m *Model) appliedSources() []string {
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
	case st.isDownloading(name):
		return statActive
	case st.item != "" && name == st.item && st.stage != core.StageDownload:
		return statActive
	case st.dlFrac == nil && st.seen[name]:
		return statDone
	}
	if _, ok := st.dlFrac[name]; ok {
		return statFetched
	}
	if st.dlFrac != nil && st.seen[name] {
		return statFetched
	}
	return statPending
}

// applyRowBucket assigns each status a display tier for staged backends so
// failed and actively downloading/installing rows stay pinned at the top of
// the panel rather than chasing scattered D-Bus signals up and down the list.
func applyRowBucket(s pkgStat) int {
	switch s {
	case statFailed:
		return 0
	case statActive:
		return 1
	case statFetched:
		return 2
	case statPending:
		return 3
	default: // statDone
		return 4
	}
}

// applyDisplayOrder returns indices into pkgs in display order. Staged
// backends (PackageKit) bucket rows by live status so parallel downloads and
// out-of-order RPM installs never yank the viewport, settling back into
// original order once finished (with failures first). Unstaged sequential
// backends preserve their original order.
func applyDisplayOrder(pkgs []core.Update, st *srcState) []int {
	n := len(pkgs)
	order := make([]int, n)
	for i := range n {
		order[i] = i
	}
	if st == nil || st.dlFrac == nil || n <= 1 {
		return order
	}
	statuses := make([]pkgStat, n)
	for i, u := range pkgs {
		statuses[i] = pkgRowStatus(i, u.Name, st)
	}
	slices.SortStableFunc(order, func(a, b int) int {
		ba, bb := applyRowBucket(statuses[a]), applyRowBucket(statuses[b])
		if ba != bb {
			return cmp.Compare(ba, bb)
		}
		// Keep concurrently downloading rows in first-started order so existing
		// active downloads stay on fixed lines as new ones start alongside them.
		if statuses[a] == statActive && st.stage == core.StageDownload {
			sa, sb := st.dlSeq[pkgs[a].Name], st.dlSeq[pkgs[b].Name]
			if sa != sb {
				return cmp.Compare(sa, sb)
			}
		}
		return cmp.Compare(a, b)
	})
	return order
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

// applyPanelNode builds one backend's live apply box as a Bloom Box with
// border-edge title/counter/timer, virtualized package List, wrapped error or
// bottom progress bar, and animated comet border while running.
func (m *Model) applyPanelNode(src string, colW, index int) bloom.Child {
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
	right += " "

	listID := applyListID(src)
	contentW := max(colW-panelFrameW, 4)
	barW := applyBarWidth(contentW)
	nameW, newW := m.applyColWidthsForWidth(src, colW)
	staged := st != nil && st.dlFrac != nil
	order := applyDisplayOrder(pkgs, st)

	offset := 0
	if st != nil {
		offset = clampInt(st.scrollOffset, 0, max(total-1, 0))
	}
	if !staged && (st == nil || !st.finished) && m.ui != nil && m.ui.Frame() != nil {
		// Preserve the settled scroll offset across frames so Keep() scrolls
		// minimally instead of snapping back to 0 when the active item is
		// already visible.
		if lv, ok := m.ui.Frame().List(listID); ok {
			offset = clampInt(lv.First, 0, max(total-1, 0))
		}
	}

	pkgList := bloom.List(total, func(pos int) bloom.Child {
		idx := order[pos]
		return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
			w := ctx.Width()
			if w <= 0 {
				w = contentW
			}
			return bloom.Text(m.renderApplyRow(idx, pkgs[idx], st, nameW, newW, barW, w)).NoWrap()
		})
	}).Offset(offset).ID(listID)

	if !staged && (st == nil || !st.finished) {
		pkgList = pkgList.Keep(activeRow(pkgs, st))
	}
	if st != nil {
		pkgList = pkgList.On(on.Scroll(func(_, dy int) tea.Cmd {
			if m.ui != nil && m.ui.Frame() != nil {
				if lv, ok := m.ui.Frame().List(listID); ok {
					st.scrollOffset = lv.First
				}
			}
			next := clampInt(st.scrollOffset+dy*3, 0, max(total-1, 0))
			if next == st.scrollOffset {
				return on.Pass
			}
			st.scrollOffset = next
			return nil
		}))
	}

	var body bloom.Child
	if st != nil && st.failed && st.errText != "" {
		// Reserve full height for the wrapped error at the bottom so large
		// package lists never clip the error out of view.
		children := []bloom.Child{bloom.Fill(pkgList)}
		if total > 0 {
			children = append(children, bloom.Fixed(1, nil))
		}
		children = append(children, bloom.Auto(bloom.Text("✗ "+st.errText).Style(errStyle)))
		body = bloom.Column(children...)
	} else {
		var totalBytes int64
		for _, u := range pkgs {
			totalBytes += u.SizeBytes
		}
		frac := applyOverallFraction(pkgs, st)

		spacerText := ""
		if st != nil && !st.finished && !st.failed && st.item != "" && indexOfPkg(pkgs, st.item) < 0 {
			spacerText = "↳ " + strings.TrimSpace(st.phase+" "+st.item)
		}

		footer := bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
			w := ctx.Width()
			if w <= 0 {
				w = contentW
			}
			return bloom.Text(m.applyBottomLine(pkgs, st, done, frac, totalBytes, w)).NoWrap()
		})

		body = bloom.Column(
			bloom.Fill(pkgList),
			bloom.Fixed(1, bloom.Text(spacerText).Style(dimStyle).Truncate()).Collapsible(1),
			bloom.Fixed(1, footer),
		)
	}

	var boxStyle lipgloss.Style
	running := false
	switch {
	case st != nil && st.failed:
		boxStyle = statusBoxStyle(colErr)
	case st != nil && st.finished:
		boxStyle = statusBoxStyle(colOk)
	case m.state == stateDone:
		boxStyle = statusBoxStyle(colHelp)
	default:
		boxStyle = statusBoxStyle(dimBorder)
		running = true
	}

	sb := bloom.ScrollbarOf(listID).Style(scrollbarStyle).HoverStyle(scrollbarHoverStyle)
	if st != nil {
		sb = sb.OnScroll(func(first int) tea.Cmd {
			st.scrollOffset = clampInt(first, 0, max(total-1, 0))
			return nil
		})
	}

	box := bloom.Box(boxStyle, body).
		Edge(bloom.Top, bloom.Start, panelTitleEdge(index, src, m.sourceIcon(src), m.sourceColor(src))).
		Edge(bloom.Top, bloom.End, bloom.Text(right).Style(dimStyle)).
		Edge(bloom.Right, bloom.Stretch, sb)

	if running {
		box = box.BorderFx(m.borderLoop.Float(), fx.Comet{
			Color:  lipgloss.Color(gradientMiddle),
			Length: 12,
		})
	}
	return box
}

// globalLogPanelNode draws the activity log using bloom.Viewport with live
// following, word wrapping, mouse text selection, draggable scrollbar, and a
// clickable failures-only filter chip on the border.
func (m *Model) globalLogPanelNode() bloom.Child {
	vp := bloom.Viewport(m.activeLogBuf()).
		ID(idActivityLog).
		At(m.logPos).
		Follow().
		Wrap(bloom.WrapWords).
		Selectable().
		OnScroll(func(p bloom.ViewportPos) tea.Cmd {
			m.logPos = p
			return nil
		})

	filterLabel := " all "
	filterStyle := chipStyle
	if m.logFailuresOnly {
		filterLabel = " failures only "
		filterStyle = chipActiveStyle
	}
	filterChip := bloom.Text(filterLabel).
		Style(filterStyle).
		HoverStyle(chipHoverStyle).
		Tooltip("Click or press f to toggle failures-only filter").
		On(on.Click(func() tea.Cmd {
			m.toggleLogFilter()
			return nil
		}))

	return bloom.Box(statusBoxStyle(colHelp), vp).
		Edge(bloom.Top, bloom.Start, panelTitleEdge(0, "Activity Log", "", "")).
		Edge(bloom.Top, bloom.End, filterChip).
		Edge(bloom.Right, bloom.Stretch,
			bloom.ScrollbarOf(idActivityLog).
				Style(scrollbarStyle).
				HoverStyle(scrollbarHoverStyle),
		)
}

// renderApplyRow draws one package line in an apply panel.
func (m *Model) renderApplyRow(i int, u core.Update, st *srcState, nameW, newW, barW, innerW int) string {
	status := pkgRowStatus(i, u.Name, st)
	prepActive := st != nil && !st.finished && !st.failed && st.status != "" &&
		st.item == "" && i == st.done && st.stage == core.StageNone

	var icon string
	switch {
	case status == statDone:
		icon = okStyle.Render("✓")
	case status == statActive || prepActive:
		icon = cursorStyle.Render(m.spin())
	case status == statFailed:
		icon = errStyle.Render("✗")
	case status == statFetched:
		icon = dimStyle.Render("↓")
	default:
		icon = dimStyle.Render("○")
	}

	name := padRight(truncate(u.DisplayName(), nameW), nameW)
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
		if avail := innerW - lipgloss.Width(line) - 4; avail > 0 {
			line += "  " + dimStyle.Render("· "+truncate(note, avail))
		}
	}
	return line
}

// applyActiveNote is the active package's phase plus, when the backend reports
// numeric progress, downloaded/size and percent. Concurrent staged downloads
// read their own per-package fraction so parallel transfers don't cross-talk.
func applyActiveNote(u core.Update, st *srcState) string {
	note := st.phase
	var frac float64
	switch {
	case st.isDownloading(u.Name):
		note = "Downloading"
		frac = clamp01(st.dlFrac[u.Name])
	case st.dlFrac != nil && st.stage == core.StageInstall:
		if st.pkgFrac != nil {
			frac = clamp01(st.pkgFrac[u.Name])
		}
	default:
		frac = clamp01(stFraction(st))
	}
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
func (m *Model) applyBottomLine(pkgs []core.Update, st *srcState, done int, frac float64, totalBytes int64, w int) string {
	switch {
	case st != nil && st.failed:
		return errStyle.Render(truncate("✗ "+st.errText, max(w, 1)))
	case st != nil && st.finished:
		summary := fmt.Sprintf("%d upgraded", done)
		note := okStyle.Render("✓ done (" + summary + ")")
		if n := len(st.failedItems); n > 0 {
			note = okStyle.Render("done ("+summary+", ") +
				errStyle.Render(fmt.Sprintf("%d failed", n)) + okStyle.Render(")")
		}
		if d := st.elapsed(); d > 0 {
			note += dimStyle.Render(sepTight + formatDuration(d))
		}
		return note
	default:
		if st != nil && !st.finished && st.indeterminate {
			label := st.status
			if label == "" {
				label = "working…"
			}
			if d := st.statusElapsed(); d >= 5*time.Second {
				label += sepTight + formatDuration(d)
			}
			right := m.spin() + " " + label
			const minBar = 8
			if rightW := lipgloss.Width(right); rightW+2+minBar <= w {
				barW := max(w-rightW-2, minBar)
				return indeterminateBar(barW, m.tick) + "  " + dimStyle.Render(right)
			}
			return dimStyle.Render(truncate(right, max(w, 1)))
		}
		if st != nil && !st.finished && st.item == "" && done == 0 && frac == 0 {
			label := st.status
			if label == "" {
				label = "preparing…"
			}
			if d := st.statusElapsed(); d >= 5*time.Second {
				label += sepTight + formatDuration(d)
			}
			return dimStyle.Render(truncate(m.spin()+" "+label, max(w, 1)))
		}
		frac = clamp01(frac)
		right := rateETA(st, frac, totalBytes)
		if st != nil && (st.dlFrac != nil || st.hasOverall) {
			right = stagedCluster(pkgs, st, totalBytes)
		}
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
// no size is known.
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

// stagedCluster is the footer's right side for a staged backend.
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
// to spare it.
func applyBarWidth(contentW int) int {
	if contentW >= 48 {
		return clampInt(contentW/5, 10, 18)
	}
	return 0
}

// applyColWidthsForWidth sizes src's apply-panel columns for a precomputed
// panel width.
func (m *Model) applyColWidthsForWidth(src string, totalW int) (nameW, newW int) {
	contentW := max(totalW-panelFrameW, 4)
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

// applyColumns sizes an apply panel's name / new-version columns.
func applyColumns(pkgs []core.Update, innerW int) (nameW, newW int) {
	const overhead = 1 + 1 + 2 // icon, space, gap
	for _, u := range pkgs {
		if w := plainWidth(u.DisplayName()); w > nameW {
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

// rowProgressBar draws one apply row's bar, colored by its status.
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

// indeterminateBar renders an animated bouncing segment across a dim track.
func indeterminateBar(w, tick int) string {
	if w < 4 {
		return strings.Repeat(" ", max(w, 0))
	}
	seg := clampInt(w/4, 2, 6)
	travel := w - seg
	if travel <= 0 {
		return barAccentStyle.Render(strings.Repeat("█", w))
	}
	step := tick % (2 * travel)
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

// rowFraction derives an apply row's bar fill from its status.
func rowFraction(status pkgStat, name string, st *srcState) float64 {
	switch status {
	case statDone:
		return 1.0
	case statFetched:
		if st != nil && st.pkgFrac != nil && st.pkgFrac[name] > 0 {
			return clamp01(0.5 + 0.5*st.pkgFrac[name])
		}
		return 0.5 * st.downloaded(name)
	case statActive, statFailed:
		if st == nil {
			return 0
		}
		if st.dlFrac == nil {
			return clamp01(st.pkgFrac[name])
		}
		dl := st.dlFrac[name]
		if st.stage == core.StageInstall || st.pkgFrac[name] > 0 {
			dl = 1
		}
		return clamp01(0.5*clamp01(dl) + 0.5*st.pkgFrac[name])
	}
	return 0
}

// applyOverallFraction is the mean of the per-row fractions, or the backend's
// whole-transaction figure when reported.
func applyOverallFraction(pkgs []core.Update, st *srcState) float64 {
	if st != nil && st.hasOverall {
		return st.overall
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
