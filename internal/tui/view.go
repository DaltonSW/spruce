package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/on"
	"bloomfx.dev/petals/media/fig"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"go.dalton.dog/spruce/internal/core"
)

// helpKeycap renders one binding as a bold-accent key plus its dim label
// ("q quit"), no brackets.
func helpKeycap(b key.Binding) string {
	h := b.Help()
	if h.Key == "" && h.Desc == "" {
		return ""
	}
	cap := helpKeyStyle.Render(h.Key)
	if h.Desc == "" {
		return cap
	}
	return cap + " " + dimStyle.Render(h.Desc)
}

// helpRow joins enabled bindings into one footer line, truncated with an
// ellipsis when wider than width.
func helpRow(width int, bindings []key.Binding) string {
	sep := helpStyle.Render(sepTight)
	sepW := lipgloss.Width(sep)
	tail := " " + helpStyle.Render("…")
	tailW := lipgloss.Width(tail)

	var b strings.Builder
	total := 0
	for _, bind := range bindings {
		if !bind.Enabled() {
			continue
		}
		s := helpKeycap(bind)
		if s == "" {
			continue
		}
		w := lipgloss.Width(s)
		if total > 0 {
			s = sep + s
			w += sepW
		}
		if width > 0 && total+w > width {
			if total+tailW <= width {
				b.WriteString(tail)
			}
			break
		}
		total += w
		b.WriteString(s)
	}
	return b.String()
}

// helpGroups renders one labeled footer row per group, labels padded to a
// common width so the keycaps align into a column.
func helpGroups(width int, groups []helpGroup) string {
	labelW := 0
	for _, g := range groups {
		if w := lipgloss.Width(g.label); w > labelW {
			labelW = w
		}
	}
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteString("\n")
		}
		label := helpGroupStyle.Render(padRight(g.label, labelW))
		if width > 0 {
			rem := width - labelW - 2
			if rem <= 0 {
				b.WriteString(ansi.Truncate(label, width, "…"))
				continue
			}
			b.WriteString(label + "  " + helpRow(rem, g.bindings))
		} else {
			b.WriteString(label + "  " + helpRow(0, g.bindings))
		}
	}
	return b.String()
}

// bannerNode returns the cached responsive FIGlet "spruce" wordmark with
// Bloom's multi-stop gradient paint and automatic font step-down.
func bannerNode() fig.TextNode {
	return cachedBanner
}

// versionNotice returns the version / update-available lines shown below the
// banner, joined by newlines (empty when neither is set).
func (m *Model) versionNotice() string {
	var lines []string
	if m.updateVer != nil && m.updateVer.Available {
		lines = append(lines, dimStyle.Render("↑ spruce "+m.updateVer.Latest+" is available"))
	}
	if m.version != "" {
		lines = append(lines, gradientText(m.version))
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}

// headerNoticeCount returns how many notice lines sit under the banner.
func (m *Model) headerNoticeCount() int {
	n := 0
	if m.updateVer != nil && m.updateVer.Available {
		n += strings.Count(m.updateVer.Latest, "\n") + 1
	}
	if m.version != "" {
		n += strings.Count(m.version, "\n") + 1
	}
	return n
}

// headerHeight returns the header box's bordered height at width.
func (m *Model) headerHeight(width int) int {
	innerW := max(width-panelFrameW, 4)
	// Pass a generous height bound so fig.TextNode picks the font by width
	// (H=0 means zero available height, which forces the 1-line fallback).
	sz := bannerNode().Measure(bloom.Size{W: innerW, H: 100})
	return max(sz.H, 1) + m.headerNoticeCount() + panelFrameH
}

// headerNode returns the bordered header box containing the FIGlet wordmark
// and optional version/update notice, centered inside the column. A comet
// circles its border while checks or an apply are running.
func (m *Model) headerNode() bloom.Child {
	children := []bloom.Child{
		bloom.Auto(bannerNode()),
	}
	if m.updateVer != nil && m.updateVer.Available {
		children = append(children, bloom.Auto(
			bloom.Text("↑ spruce "+m.updateVer.Latest+" is available").Style(dimStyle).Truncate(),
		))
	}
	if m.version != "" {
		children = append(children, bloom.Auto(
			bloom.Text(gradientText(m.version)).NoWrap(),
		))
	}
	content := bloom.Column(children...).Align(bloom.Center)
	if !m.borderAnimating() {
		return bloom.Box(headerBoxStyle, content)
	}
	// Dim the border under the comet so its head and tail stand out.
	return bloom.Box(statusBoxStyle(dimBorder), content).
		BorderFx(cometPhase(time.Now()), softComet{lipgloss.Color(gradientMiddle)})
}

// View renders the Bloom layout tree into a Bubble Tea v2 view with mouse,
// focus, tooltips, and background color configured.
func (m *Model) View() tea.View {
	if m.skipDraw && m.state == stateApplying {
		return m.lastView
	}
	drawn := time.Now()
	v := m.ui.ViewSize(m.width, m.height, m.layout())
	v.AltScreen = true
	v.ReportFocus = true
	v.BackgroundColor = lipgloss.Color(background)
	m.lastView, m.lastDraw = v, drawn
	// Rest at least as long as the draw took, so slow machines keep up too.
	m.nextDraw = drawn.Add(max(applyFrameGap, 2*time.Since(drawn)))
	return v
}

// layout builds the full Bloom node tree for the current state, always wrapped
// in a persistent Overlay so modal Enter/Exit transitions and toasts animate
// seamlessly across frames.
func (m *Model) layout() bloom.Child {
	var base bloom.Child
	switch m.state {
	case stateDiscovering:
		base = m.discoveringScreenNode()
	case stateApplying, stateDone:
		base = m.applyingScreenNode()
	default:
		base = m.selectingScreenNode()
	}

	var layers []bloom.LayerNode
	switch m.state {
	case stateReviewing:
		layers = append(layers, m.reviewModalLayer())
	case stateConfirmInstall:
		layers = append(layers, m.installModalLayer())
	case stateBrewAsk:
		layers = append(layers, m.brewAskModalLayer())
	case stateManageBackends:
		layers = append(layers, m.manageBackendsModalLayer())
	}

	page := bloom.Overlay(bloom.MinSize(40, 10, base), layers...)
	if m.toasts != nil {
		return m.toasts.Attach(page)
	}
	return page
}

func (m *Model) discoveringScreenNode() bloom.Child {
	return bloom.Column(
		bloom.Auto(m.headerNode()),
		bloom.Fixed(1, nil),
		bloom.Auto(m.discoverSpin),
	)
}

func (m *Model) selectingScreenNode() bloom.Child {
	if len(m.panelSources()) == 0 {
		msg := "No supported package managers found."
		bindings := []key.Binding{m.keys.Quit}
		if len(m.allNames) > 0 {
			msg = "All detected package managers are ignored."
			bindings = []key.Binding{m.keys.Manage, m.keys.Quit}
		}
		return bloom.Column(
			bloom.Auto(bloom.Text(msg).Style(dimStyle)),
			bloom.Fixed(1, nil),
			bloom.Auto(m.helpRowNode(bindings)),
		)
	}

	ps := m.panels()
	focusedSrc := m.focusedSource()
	bySource := m.rowsBySource()

	grid := bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		availW, availH := ctx.Width(), ctx.Height()
		if availW <= 0 {
			availW = max(m.width, 80)
		}
		if availH <= 0 {
			availH = m.selectAvailHeight()
		}
		cols := m.selectLayoutIn(ps, bySource, availW, availH)
		var sharedCols [4]int
		sharedColsReady := false
		return buildColumnsNode(cols, m.headerNode(), func(box panelBox) bloom.Child {
			contentW := max(box.w-panelFrameW, 4)
			var colW *[4]int
			if len(cols) == 1 {
				if !sharedColsReady {
					n, c, nv, s := panelColumns(m.rows, contentW)
					sharedCols = [4]int{n, c, nv, s}
					sharedColsReady = true
				}
				colW = &sharedCols
			}
			return m.selectingPanelNode(box.src, bySource[box.src], box.w, box.index, box.src == focusedSrc, colW)
		}, panelSlotID)
	})

	return bloom.Column(
		bloom.Fill(grid),
		bloom.Auto(m.selectingStatusNode()),
		bloom.Auto(m.helpGroupsNode(m.keys.selectingHelp())),
	)
}

func (m *Model) selectingStatusNode() bloom.Child {
	parts := []bloom.Child{
		bloom.Auto(bloom.Text(fmt.Sprintf("%d of %d selected", m.countSelected(), len(m.rows))).Style(dimStyle)),
	}
	if b := m.selectedBytes(); b > 0 {
		parts = append(parts, bloom.Auto(bloom.Text(sep+formatBytes(b)+" to download").Style(dimStyle)))
	}
	if n := len(m.checking); n > 0 {
		m.checkingSpin.Label(fmt.Sprintf("checking %d…", n))
		parts = append(parts,
			bloom.Auto(bloom.Text(sep).Style(dimStyle)),
			bloom.Auto(m.checkingSpin),
		)
	}
	if m.checkWait != "" {
		parts = append(parts, bloom.Auto(bloom.Text(sep+"wait for "+m.checkWait+" to finish checking").Style(pinStyle)))
	}
	if m.dryRun {
		parts = append(parts, bloom.Auto(
			bloom.Text("  DRY RUN").Style(pinStyle).HoverStyle(helpKeyStyle).
				Tooltip("Click or press d to toggle dry-run").
				On(on.Click(func() tea.Cmd {
					m.dryRun = !m.dryRun
					return m.notifyInfo("Dry-run disabled")
				})),
		))
	}
	return bloom.Row(parts...)
}

func (m *Model) helpRowNode(bindings []key.Binding) bloom.Child {
	return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		w := ctx.Width()
		if w <= 0 {
			w = m.width
		}
		return bloom.Text(helpRow(w, bindings)).NoWrap()
	})
}

func (m *Model) helpGroupsNode(groups []helpGroup) bloom.Child {
	return bloom.LayoutFunc(func(ctx bloom.Context) bloom.Child {
		w := ctx.Width()
		if w <= 0 {
			w = m.width
		}
		return bloom.Text(helpGroups(w, groups)).NoWrap()
	})
}

// renderCurrentView renders the current layout tree to a string for tests and
// benchmarks without requiring an interactive terminal.
func (m *Model) renderCurrentView() string {
	w, h := m.width, m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return m.ui.Render(w, h, m.layout())
}

// panelSources is every detected backend, even those still checking or with
// zero updates. Falls back to rows-derived order when discovered is empty
// (e.g. in tests).
func (m *Model) panelSources() []string {
	if len(m.discovered) > 0 {
		return m.discovered
	}
	return m.orderedSources()
}

// panels returns the backends to render, in display order.
func (m *Model) panels() []string {
	return m.panelSources()
}

func (m *Model) countSelected() int {
	n := 0
	for _, r := range m.rows {
		if m.selected[r.update.ID()] {
			n++
		}
	}
	return n
}

// selectedBytes is the total download size of the current selection, across all
// backends; 0 when no sizes are known.
func (m *Model) selectedBytes() int64 {
	var b int64
	for _, r := range m.rows {
		if m.selected[r.update.ID()] {
			b += r.update.SizeBytes
		}
	}
	return b
}

// rowsBySource partitions m.rows by backend name in a single pass.
func (m *Model) rowsBySource() map[string][]row {
	out := make(map[string][]row)
	for _, r := range m.rows {
		out[r.source] = append(out[r.source], r)
	}
	return out
}

// sourceRows returns the rows belonging to one backend, in list order.
func (m *Model) sourceRows(src string) []row {
	var out []row
	for _, r := range m.rows {
		if r.source == src {
			out = append(out, r)
		}
	}
	return out
}

// sourceColor is a backend's Color(), or "".
func (m *Model) sourceColor(src string) string {
	if b := m.byName[src]; b != nil {
		return b.Color()
	}
	return ""
}

// sourceIcon is the glyph a backend shows beside its name, or "".
func (m *Model) sourceIcon(src string) string {
	if b := m.byName[src]; b != nil {
		return b.Icon()
	}
	return ""
}

// sourceLabel is a backend's icon + upper-cased name in its accent color.
func (m *Model) sourceLabel(src string) string {
	style := groupStyle
	if c := m.sourceColor(src); c != "" {
		style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(c))
	}
	name := strings.ToUpper(src)
	if icon := m.sourceIcon(src); icon != "" {
		return style.Render(icon + " " + name)
	}
	return style.Render(name)
}

// panelTitleEdge builds the border-edge title node placed on a box's top-start
// border (number badge + icon + uppercased name).
func panelTitleEdge(index int, src, icon, color string) bloom.Child {
	style := groupStyle
	if color != "" {
		style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(color))
	}
	var parts strings.Builder
	parts.WriteByte(' ')
	if index > 0 {
		parts.WriteString(helpKeyStyle.Render(strconv.Itoa(index)))
		parts.WriteByte(' ')
	}
	title := strings.ToUpper(src)
	if icon != "" {
		title = icon + " " + title
	}
	parts.WriteString(style.Render(title))
	parts.WriteByte(' ')
	return bloom.Text(parts.String()).Truncate()
}

// focusedSource is the backend whose panel currently has focus, or "" if none.
func (m *Model) focusedSource() string {
	ps := m.panels()
	if m.focus >= 0 && m.focus < len(ps) {
		return ps[m.focus]
	}
	return ""
}

// syncAllPanels clamps focus, cursors, and offsets after resizes or new check
// results.
func (m *Model) syncAllPanels() {
	ps := m.panels()
	if m.focus >= len(ps) {
		m.focus = 0
	}
	bySource := m.rowsBySource()
	for _, src := range ps {
		n := len(bySource[src])
		if n == 0 {
			m.cursors[src] = 0
			m.offsets[src] = 0
			continue
		}
		m.cursors[src] = clampInt(m.cursors[src], 0, n-1)
		m.offsets[src] = clampInt(m.offsets[src], 0, n-1)
	}
	if m.state == stateSelecting && len(ps) > 0 {
		m.focusMgr.Set(panelID(ps[m.focus]))
	}
}

// selectingPanelNode draws one backend's panel as a Bloom Box with border-edge
// title, counter/spinner, virtualized bloom.List, and draggable scrollbar.
func (m *Model) selectingPanelNode(src string, rs []row, colW, index int, focused bool, sharedCols *[4]int) bloom.Child {
	sel := 0
	for _, r := range rs {
		if m.selected[r.update.ID()] {
			sel++
		}
	}

	checking := m.checking[src]
	errText, errored := m.errs[src]

	var rightEdge bloom.Child
	switch {
	case checking && len(rs) > 0:
		rightEdge = bloom.Row(
			bloom.Auto(bloom.Text(fmt.Sprintf(" %d/%d ", sel, len(rs))).Style(dimStyle).NoWrap()),
			bloom.Auto(m.badgeSpin),
			bloom.Fixed(1, nil),
		)
	case checking:
		// Empty checking panels already show a centered spinner inside the box.
		rightEdge = nil
	default:
		rightEdge = bloom.Text(fmt.Sprintf(" %d/%d ", sel, len(rs))).Style(dimStyle)
	}

	listID := panelListID(src)
	var body bloom.Child
	hasList := false

	switch {
	case checking && len(rs) == 0:
		body = bloom.Centered(m.panelCheckSpinner(src))
	case errored:
		body = bloom.Centered(bloom.Text("✗ " + errText).Style(errStyle).Truncate().Tooltip(errText))
	case len(rs) == 0:
		body = bloom.Centered(bloom.Text("Everything up-to-date!").Style(okStyle))
	default:
		hasList = true
		cur := m.cursorOf(src, len(rs))
		contentW := max(colW-panelFrameW, 4)

		var nameW, curW, newW, sizeW int
		if sharedCols != nil {
			nameW, curW, newW, sizeW = sharedCols[0], sharedCols[1], sharedCols[2], sharedCols[3]
		} else {
			nameW, curW, newW, sizeW = panelColumns(rs, contentW)
		}

		body = bloom.List(len(rs), func(i int) bloom.Child {
			return m.selectingRowNode(src, rs[i], i, focused && i == cur, nameW, curW, newW, sizeW)
		}).
			Offset(m.offsets[src]).
			Keep(cur).
			ID(listID).
			On(on.Scroll(func(_, dy int) tea.Cmd {
				if lv, ok := m.ui.Frame().List(listID); ok {
					m.offsets[src] = lv.First
				}
				next := clampInt(m.cursorOf(src, len(rs))+dy*3, 0, len(rs)-1)
				if next == m.cursors[src] {
					return on.Pass
				}
				m.cursors[src] = next
				return nil
			}))
	}

	color := m.sourceColor(src)
	boxStyle := panelBoxStyle(focused, color)
	if checking {
		boxStyle = statusBoxStyle(dimBorder)
	}

	box := bloom.Box(boxStyle, body).
		ID(panelID(src)).
		Focusable().
		Edge(bloom.Top, bloom.Start, panelTitleEdge(index, src, m.sourceIcon(src), color)).
		On(on.Click(func() tea.Cmd {
			m.focusSource(src)
			return nil
		}))
	if rightEdge != nil {
		box = box.Edge(bloom.Top, bloom.End, rightEdge)
	}

	if hasList {
		box = box.Edge(bloom.Right, bloom.Stretch,
			bloom.ScrollbarOf(listID).
				OnScroll(func(first int) tea.Cmd {
					m.offsets[src] = first
					if lv, ok := m.ui.Frame().List(listID); ok && lv.Visible > 0 {
						m.cursors[src] = clampInt(m.cursors[src], first, min(first+lv.Visible-1, len(rs)-1))
					}
					return nil
				}).
				Style(scrollbarStyle).
				HoverStyle(scrollbarHoverStyle),
		)
	}

	if !checking && !focused {
		box = box.HoverStyle(panelHoverBoxStyle(color))
	}

	return box
}

// selectingRowNode builds one clickable package row with automatic truncation
// tooltips on long package names and versions.
func (m *Model) selectingRowNode(src string, r row, i int, isCursor bool, nameW, curW, newW, sizeW int) bloom.Child {
	cursor := "  "
	if isCursor {
		cursor = renderedCursor
	}
	check := "[ ]"
	if m.selected[r.update.ID()] {
		check = renderedCheck
	}

	nameNode := bloom.Text(r.update.DisplayName()).Truncate().HoverStyle(rowHoverStyle)
	if tip := memberSummary(r.update, 10); tip != "" {
		nameNode = nameNode.Tooltip(tip)
	}

	cells := []bloom.Child{
		bloom.Fixed(6, bloom.Text(cursor+check+" ").NoWrap()),
		bloom.Fixed(nameW, nameNode),
		bloom.Fixed(2, nil),
		bloom.Fixed(curW, bloom.Text(displayVersion(r.update.CurrentVersion)).Style(dimStyle).Truncate()),
		bloom.Fixed(3, bloom.Text(renderedArrow).NoWrap()),
		bloom.Fixed(newW, bloom.Text(displayVersion(r.update.NewVersion)).Truncate()),
	}
	if sizeW > 0 {
		cells = append(cells,
			bloom.Fixed(2, nil),
			bloom.Fixed(sizeW, bloom.Text(padLeft(truncate(formatBytes(r.update.SizeBytes), sizeW), sizeW)).Style(dimStyle).NoWrap()),
		)
	}
	if r.update.Pinned {
		cells = append(cells,
			bloom.Fixed(1, nil),
			bloom.Auto(bloom.Text(renderedPin).NoWrap().Tooltip("Pinned — press i or double-click to upgrade individually")),
		)
	}

	rowNode := bloom.Row(cells...).On(
		on.Click(func() tea.Cmd {
			m.focusSource(src)
			m.setCursor(src, i)
			m.toggleRow(r)
			return nil
		}),
		on.DoubleClick(func() tea.Cmd {
			m.focusSource(src)
			m.setCursor(src, i)
			if m.blockOnChecking(map[string][]core.Update{src: nil}) {
				return m.notifyWarning("Wait for " + m.checkWait + " to finish checking")
			}
			_, cmd := m.openInstallOne(r)
			return cmd
		}),
	)
	return rowNode
}

// panelColumns sizes the name / current / new / size columns from the data,
// capped so the row never overflows innerW.
func panelColumns(rs []row, innerW int) (nameW, curW, newW, sizeW int) {
	const overhead = 2 + 3 + 1 + 2 + 3 // cursor, check, space, gap, " → "
	pinSlack := 0
	for _, r := range rs {
		if w := plainWidth(r.update.DisplayName()); w > nameW {
			nameW = w
		}
		if w := plainWidth(displayVersion(r.update.CurrentVersion)); w > curW {
			curW = w
		}
		if w := plainWidth(displayVersion(r.update.NewVersion)); w > newW {
			newW = w
		}
		if r.update.SizeBytes > 0 {
			if w := plainWidth(formatBytes(r.update.SizeBytes)); w > sizeW {
				sizeW = w
			}
		}
		if r.update.Pinned {
			pinSlack = 6 // " (pin)"
		}
	}
	curW = min(curW, 18)
	newW = min(newW, 18)
	sizeW = min(sizeW, 9)

	sizeCol := func() int {
		if sizeW > 0 {
			return 2 + sizeW
		}
		return 0
	}
	avail := max(innerW-overhead-pinSlack, 6)

	for nameW+curW+newW+sizeCol() > avail {
		switch {
		case sizeW > 0:
			sizeW = 0
		case curW > 6:
			curW--
		case newW > 6:
			newW--
		case nameW > 12:
			nameW--
		case curW > 3:
			curW--
		case newW > 3:
			newW--
		case nameW > 4:
			nameW--
		default:
			return nameW, curW, newW, sizeW
		}
	}
	return nameW, curW, newW, sizeW
}

// dryRunBadge is a "DRY RUN" tag when simulating.
func (m *Model) dryRunBadge() string {
	if !m.dryRun {
		return ""
	}
	return "  " + pinStyle.Render("DRY RUN")
}

// orderedSources returns backend names in first-appearance order in rows.
func (m *Model) orderedSources() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range m.rows {
		if !seen[r.source] {
			seen[r.source] = true
			out = append(out, r.source)
		}
	}
	return out
}
