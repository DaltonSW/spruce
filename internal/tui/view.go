package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/key"
	"bloomfx.dev/bloom/on"
	"bloomfx.dev/bloom/style"
	"bloomfx.dev/petals/media/fig"
	"bloomfx.dev/petals/nav"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"go.dalton.dog/spruce/internal/core"
)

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

	var page bloom.Child = bloom.Overlay(bloom.MinSize(40, 10, base), layers...)
	if m.toasts != nil {
		page = m.toasts.Attach(page)
	}
	if m.helpOverlay != nil {
		page = m.helpOverlay.Attach(page)
	}
	return bloom.Overlay(page).ID(idApp).Keys(
		key.Do(m.keys.Cancel, m.handleCancel),
	)
}

func (m *Model) discoveringScreenNode() bloom.Child {
	return bloom.Column(
		bloom.Auto(m.headerNode()),
		bloom.Fixed(1, nil),
		bloom.Auto(m.discoverSpin),
		bloom.Fill(nil),
		bloom.Fixed(1, m.discoveringStatusBar()),
		bloom.Fixed(1, m.helpBar),
	)
}

func (m *Model) selectingScreenNode() bloom.Child {
	if len(m.panelSources()) == 0 {
		msg := "No supported package managers found."
		hs := []key.Handler{key.Do(m.keys.Quit, m.handleQuit)}
		if len(m.allNames) > 0 {
			msg = "All detected package managers are ignored."
			hs = []key.Handler{
				key.Do(m.keys.Manage, func() tea.Cmd { m.openManageBackends(); return nil }),
				key.Do(m.keys.Quit, m.handleQuit),
			}
		}
		return bloom.Column(
			bloom.Auto(bloom.Text(msg).Style(dimStyle)),
			bloom.Fill(nil),
			bloom.Fixed(1, m.emptySelectingStatusBar()),
			bloom.Fixed(1, m.helpBar),
		).ID(idSelecting).Keys(hs...)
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
		bloom.Fixed(1, m.selectingStatusBar()),
		bloom.Fixed(1, m.helpBar),
	).ID(idSelecting).Keys(m.selectingKeyHandlers()...)
}

func (m *Model) dryRunStatusSegment(clickable bool) nav.Segment {
	seg := nav.Segment{
		ID:     idStatusDryRun,
		Text:   "DRY RUN",
		Short:  "DRY",
		Tone:   style.Warning,
		Badge:  true,
		Weight: 5,
		Hidden: !m.dryRun,
	}
	if clickable {
		seg.Tip = "Click or press d to toggle dry-run"
		seg.OnClick = func() tea.Cmd {
			m.dryRun = !m.dryRun
			return m.notifyInfo("Dry-run disabled")
		}
	}
	return seg
}

func (m *Model) discoveringStatusBar() bloom.Child {
	return m.statusBar.
		Left(
			nav.Segment{Text: "DISCOVERING", Short: "SCAN", Tone: style.Primary, Badge: true, Weight: 3},
			nav.Segment{Text: "Scanning package managers…", Short: "Scanning…", Weight: 1},
		).
		Center().
		Right(m.dryRunStatusSegment(false))
}

func (m *Model) emptySelectingStatusBar() bloom.Child {
	left := nav.Segment{Text: "No backends", Tone: style.Neutral, Weight: 2}
	if len(m.allNames) > 0 {
		left = nav.Segment{
			Text:   fmt.Sprintf("%d package manager%s ignored", len(m.allNames), plural(len(m.allNames))),
			Short:  fmt.Sprintf("%d ignored", len(m.allNames)),
			Tone:   style.Warning,
			Weight: 2,
		}
	}
	return m.statusBar.
		Left(left).
		Center().
		Right(m.dryRunStatusSegment(false))
}

func (m *Model) selectingStatusBar() bloom.Child {
	sel := m.countSelected()
	total := len(m.rows)
	left := []nav.Segment{
		{
			Text:   fmt.Sprintf("%d of %d selected", sel, total),
			Short:  fmt.Sprintf("%d/%d", sel, total),
			Weight: 3,
		},
	}
	if b := m.selectedBytes(); b > 0 {
		left = append(left, nav.Segment{
			Text:   formatBytes(b) + " to download",
			Short:  formatBytes(b),
			Weight: 1,
		})
	}
	if n := len(m.checking); n > 0 {
		m.checkingSpin.Label(fmt.Sprintf("checking %d…", n))
		left = append(left, nav.Segment{
			Child:  m.checkingSpin,
			Weight: 2,
		})
	}
	if m.checkWait != "" {
		left = append(left, nav.Segment{
			Text:     "wait for " + m.checkWait + " to finish checking",
			Short:    "waiting: " + m.checkWait,
			Tone:     style.Warning,
			Weight:   4,
			MinWidth: 16,
		})
	}

	var right []nav.Segment
	if ps := m.panels(); len(ps) > 1 {
		if src := m.focusedSource(); src != "" {
			right = append(right, nav.Segment{
				Text:   fmt.Sprintf("%d/%d %s", m.focus+1, len(ps), src),
				Short:  fmt.Sprintf("%d/%d", m.focus+1, len(ps)),
				Weight: 0,
				Tip:    "Focused panel (←/→ or tab to switch)",
			})
		}
	}
	right = append(right, m.dryRunStatusSegment(true))

	return m.statusBar.Left(left...).Center().Right(right...)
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
		Keys(m.panelKeyHandlers()...).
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
