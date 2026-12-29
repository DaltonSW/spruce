package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/key"
	"bloomfx.dev/bloom/on"
	"bloomfx.dev/bloom/style"
	"bloomfx.dev/petals/feedback"
	"bloomfx.dev/petals/nav"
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
			bloom.Fill(nil),
			bloom.Fixed(1, m.applyingStatusBar(nil)),
			bloom.Fixed(1, m.helpBar),
		).ID(idApplying).Keys(key.Do(m.keys.QuitDone, m.handleQuit))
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

	return bloom.Column(
		bloom.Fill(grid),
		bloom.Fixed(1, m.applyingStatusBar(srcs)),
		bloom.Fixed(1, m.helpBar),
	).ID(idApplying).Keys(m.applyingKeyHandlers()...)
}

func (m *Model) applyingStatusBar(srcs []string) bloom.Child {
	done, failed, total := 0, 0, len(srcs)
	for _, s := range srcs {
		st := m.progress[s]
		if st == nil {
			continue
		}
		if st.finished || st.failed {
			done++
		}
		if st.failed || len(st.failedItems) > 0 {
			failed++
		}
	}

	var left []nav.Segment
	switch {
	case m.cancelling:
		left = []nav.Segment{
			{Child: m.cancelSpin, Tone: style.Warning, Weight: 4},
			{
				Text:   "press ctrl+c again to force quit",
				Short:  "ctrl+c to force quit",
				Tone:   style.Warning,
				Weight: 3,
			},
		}
	case m.state != stateDone:
		left = []nav.Segment{
			{Child: m.applySpin, Tone: style.Primary, Weight: 4},
			{
				Text:   fmt.Sprintf("%d of %d package managers finished", done, total),
				Short:  fmt.Sprintf("%d/%d done", done, total),
				Weight: 2,
			},
		}
	default:
		badgeTone := style.Success
		if failed > 0 {
			badgeTone = style.Danger
		}
		left = []nav.Segment{
			{Text: "DONE", Tone: badgeTone, Badge: true, Weight: 4},
			{
				Text:   fmt.Sprintf("%d of %d package managers finished", done, total),
				Short:  fmt.Sprintf("%d/%d done", done, total),
				Weight: 2,
			},
		}
		if failed > 0 {
			left = append(left, nav.Segment{
				Text:   fmt.Sprintf("%d failed", failed),
				Tone:   style.Danger,
				Weight: 3,
			})
		}
	}

	var right []nav.Segment
	if total > 0 {
		filterText, filterTone := "log: all", style.Neutral
		if m.logFailuresOnly {
			filterText, filterTone = "log: failures", style.Warning
		}
		right = append(right, nav.Segment{
			ID:      idStatusLogFilter,
			Text:    filterText,
			Short:   "log",
			Tone:    filterTone,
			Weight:  1,
			Tip:     "Click or press f to toggle failures-only filter",
			OnClick: func() tea.Cmd { m.toggleLogFilter(); return nil },
		})
	}
	right = append(right, m.dryRunStatusSegment(false))

	return m.statusBar.Left(left...).Center().Right(right...)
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
// bottom progress bar, and accent border while running.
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
		return m.applyRowNode(idx, pkgs[idx], st, nameW, newW, barW)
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

		footer := m.applyBottomNode(pkgs, st, done, frac, totalBytes)

		body = bloom.Column(
			bloom.Fill(pkgList),
			bloom.Fixed(1, bloom.Text(spacerText).Style(dimStyle).Truncate()).Collapsible(1),
			bloom.Fixed(1, footer),
		)
	}

	var boxStyle lipgloss.Style
	switch {
	case st != nil && st.failed:
		boxStyle = statusBoxStyle(colErr)
	case st != nil && st.finished:
		boxStyle = statusBoxStyle(colOk)
	case m.state == stateDone:
		boxStyle = statusBoxStyle(colHelp)
	default:
		boxStyle = statusBoxStyle(gradientMiddle)
	}

	sb := bloom.ScrollbarOf(listID).Style(scrollbarStyle).HoverStyle(scrollbarHoverStyle)
	if st != nil {
		sb = sb.OnScroll(func(first int) tea.Cmd {
			st.scrollOffset = clampInt(first, 0, max(total-1, 0))
			return nil
		})
	}

	return bloom.Box(boxStyle, body).
		Edge(bloom.Top, bloom.Start, panelTitleEdge(index, src, m.sourceIcon(src), m.sourceColor(src))).
		Edge(bloom.Top, bloom.End, bloom.Text(right).Style(dimStyle)).
		Edge(bloom.Right, bloom.Stretch, sb)
}

// globalLogPanelNode draws the activity log using bloom.Viewport with live
// following, word wrapping, mouse text selection, draggable scrollbar, and a
// clickable failures-only filter chip on the border.
func (m *Model) globalLogPanelNode() bloom.Child {
	buf := m.activeLogBuf()
	var content bloom.Child
	hasLines := buf.Len() > 0
	if hasLines {
		content = bloom.Viewport(buf).
			ID(idActivityLog).
			At(m.logPos).
			Follow().
			Wrap(bloom.WrapWords).
			Selectable().
			OnScroll(func(p bloom.ViewportPos) tea.Cmd {
				m.logPos = p
				return nil
			})
	} else {
		emptyMsg := "No log output yet"
		if m.logFailuresOnly {
			emptyMsg = "No failures recorded"
		}
		content = bloom.Centered(bloom.Text(emptyMsg).Style(dimStyle))
	}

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

	box := bloom.Box(statusBoxStyle(colHelp), content).
		Edge(bloom.Top, bloom.Start, panelTitleEdge(0, "Activity Log", "", "")).
		Edge(bloom.Top, bloom.End, filterChip)
	if hasLines {
		box = box.Edge(bloom.Right, bloom.Stretch,
			bloom.ScrollbarOf(idActivityLog).
				Style(scrollbarStyle).
				HoverStyle(scrollbarHoverStyle),
		)
	}
	return box
}

// applyRowNode draws one package line in an apply panel using feedback.Spinner
// for active items and feedback.Progress for per-row gauges.
func (m *Model) applyRowNode(i int, u core.Update, st *srcState, nameW, newW, barW int) bloom.Child {
	status := pkgRowStatus(i, u.Name, st)
	prepActive := st != nil && !st.finished && !st.failed && st.status != "" &&
		st.item == "" && i == st.done && st.stage == core.StageNone

	var iconNode bloom.Child
	switch {
	case status == statDone:
		iconNode = bloom.Text(okStyle.Render("✓")).NoWrap()
	case status == statActive || prepActive:
		if m.rowSpin != nil {
			iconNode = m.rowSpin
		} else {
			iconNode = bloom.Text(cursorStyle.Render("⠋")).NoWrap()
		}
	case status == statFailed:
		iconNode = bloom.Text(errStyle.Render("✗")).NoWrap()
	case status == statFetched:
		iconNode = bloom.Text(dimStyle.Render("↓")).NoWrap()
	default:
		iconNode = bloom.Text(dimStyle.Render("○")).NoWrap()
	}

	cells := []bloom.Child{
		bloom.Fixed(1, iconNode),
		bloom.Fixed(1, nil),
		bloom.Fixed(nameW, bloom.Text(truncate(u.DisplayName(), nameW)).NoWrap()),
		bloom.Fixed(2, nil),
		bloom.Fixed(newW, bloom.Text(truncate(displayVersion(u.NewVersion), newW)).Style(dimStyle).NoWrap()),
	}

	if barW > 0 {
		var barNode bloom.Child
		if st != nil {
			rb, _ := st.rowBarFor(u.Name, status, rowFraction(status, u.Name, st), barW, m.metronome)
			barNode = rb
		} else {
			barNode = bloom.Text(strings.Repeat("─", barW)).Style(dimStyle).NoWrap()
		}
		cells = append(cells,
			bloom.Fixed(2, nil),
			bloom.Fixed(barW, barNode),
		)
	}

	note := ""
	switch {
	case status == statActive && st != nil:
		note = applyActiveNote(u, st)
	case prepActive:
		note = st.status
	}
	if note != "" {
		cells = append(cells,
			bloom.Fixed(2, nil),
			bloom.Fill(bloom.Text("· "+note).Style(dimStyle).Truncate()),
		)
	}
	return bloom.Row(cells...)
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

// applyBottomNode is the panel's footer: an error, a done summary, an
// indeterminate sweeping progress bar + calm status spinner, or a determinate
// spring-animated gradient BlockBar with rate/ETA readout.
func (m *Model) applyBottomNode(pkgs []core.Update, st *srcState, done int, frac float64, totalBytes int64) bloom.Child {
	switch {
	case st != nil && st.failed:
		return bloom.Text("✗ " + st.errText).Style(errStyle).Truncate()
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
		return bloom.Text(note).NoWrap()
	default:
		preparing := st != nil && !st.finished && st.item == "" && done == 0 && frac == 0
		if st != nil && !st.finished && (st.indeterminate || preparing) {
			label := st.status
			if label == "" {
				if st.indeterminate {
					label = "working…"
				} else {
					label = "preparing…"
				}
			}
			bar := st.ensureOverallBar(m.metronome)
			if bar.Known() {
				bar.Total(0).Readouts(0)
			}
			spin := st.ensureStatusSpin(m.metronome)
			spin.Label(label)

			statusParts := []bloom.Child{bloom.Auto(spin)}
			if d := st.statusElapsed(); d >= 5*time.Second {
				durStyle := dimStyle
				if d >= 30*time.Second {
					durStyle = pinStyle
				}
				statusParts = append(statusParts,
					bloom.Auto(bloom.Text(sepTight+formatDuration(d)).Style(durStyle).NoWrap()),
				)
			}
			return bloom.Row(
				bloom.Fill(bar).Min(8).Collapsible(1),
				bloom.Auto(bloom.Row(statusParts...)),
			).Gap(2)
		}

		frac = clamp01(frac)
		var bar *feedback.Progress
		if st != nil {
			bar = st.ensureOverallBar(m.metronome)
			if !bar.Known() {
				bar.Total(1).Readouts(feedback.Percent)
			}
			if !st.barStarted {
				bar.Set(frac)
			}
		} else {
			bar = feedback.NewProgress().
				StylesFunc(spruceOverallBarStyles).
				Readouts(feedback.Percent).
				Set(frac)
		}

		right := rateETA(st, frac, totalBytes)
		if st != nil && (st.dlFrac != nil || st.hasOverall) {
			right = stagedCluster(pkgs, st, totalBytes)
		}
		if right == "" {
			return bar
		}
		return bloom.Row(
			bloom.Fill(bar).Min(12),
			bloom.Auto(bloom.Text(right).Style(dimStyle).NoWrap()).Collapsible(1),
		).Gap(2)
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
