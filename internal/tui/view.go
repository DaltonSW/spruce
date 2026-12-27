package tui

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"bloomfx.dev/bloom"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/superstarryeyes/bit/ansifonts"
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

// helpRow joins enabled bindings into one footer line. Replaces
// help.ShortHelpView so key and description can be styled separately; like it,
// a row wider than width is truncated with a trailing ellipsis.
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
		// The layout budgets on the footer fitting width, so never overflow.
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

// bannerLines is the "spruce" wordmark, rendered once at startup with its
// gradient baked in as ANSI codes; nil when the font can't load (plain-text
// fallback). bannerWidth is its widest line.
var (
	bannerLines []string
	bannerWidth int
)

func init() {
	font, err := ansifonts.LoadFont(bannerFont)
	if err != nil {
		return // leave bannerLines nil → plain-title fallback
	}

	bannerLines = ansifonts.RenderTextWithOptions("spruce", font, getBannerOpts())
	for _, ln := range bannerLines {
		if w := lipgloss.Width(ln); w > bannerWidth {
			bannerWidth = w
		}
	}
}

// headerContent is the gradient banner when it fits the terminal width, otherwise
// the plain bold title (also used before the first WindowSizeMsg, when width==0).
func headerContent(width int) string {
	if len(bannerLines) == 0 || bannerWidth > width {
		return titleStyle.Render("spruce")
	}
	return strings.Join(bannerLines, "\n")
}

// versionNotice is the version/update-available text shown below the logo.
func (m Model) versionNotice() string {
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

// firstColW returns the first panel column's bordered width from an already
// computed layout, falling back to fallback (at least 1).
func firstColW(cols []column, fallback int) int {
	if len(cols) > 0 && len(cols[0].boxes) > 0 {
		return cols[0].boxes[0].w
	}
	return max(fallback, 1)
}

// firstColumnWidth is the first panel column's bordered width.
func (m Model) firstColumnWidth() int {
	return firstColW(m.currentLayout(), m.width)
}

// headerNoticeCount returns the number of lines headerNoticeLines will emit,
// without allocating or running gradientText during layout passes.
func (m Model) headerNoticeCount() int {
	n := 0
	if m.updateVer != nil && m.updateVer.Available {
		n += strings.Count(m.updateVer.Latest, "\n") + 1
	}
	if m.version != "" {
		n += strings.Count(m.version, "\n") + 1
	}
	return n
}

// headerNoticeLines is versionNotice, truncated to fit innerW.
func (m Model) headerNoticeLines(innerW int) []string {
	notice := m.versionNotice()
	if notice == "" {
		return nil
	}
	lines := strings.Split(notice, "\n")
	for i, ln := range lines {
		lines[i] = ansi.Truncate(ln, innerW, "…")
	}
	return lines
}

// headerBox renders the logo (plus version notice) in a bordered box the
// width of the first panel column, so it reads as one more panel.
func (m Model) headerBox() string {
	return m.headerBoxFor(m.firstColumnWidth())
}

type headerCacheKey struct {
	colW        int
	version     string
	updateAvail bool
	updateLat   string
}

var (
	headerCacheMu  sync.Mutex
	headerCacheK   headerCacheKey
	headerCacheVal string
)

// headerBoxFor renders headerBox at a precomputed column width, avoiding a
// duplicate layout pass when the caller already computed the grid. Results are
// cached by (colW, version, updateVer) since the banner is static across ticks.
func (m Model) headerBoxFor(colW int) string {
	key := headerCacheKey{colW: colW, version: m.version}
	if m.updateVer != nil && m.updateVer.Available {
		key.updateAvail = true
		key.updateLat = m.updateVer.Latest
	}
	headerCacheMu.Lock()
	if headerCacheVal != "" && headerCacheK == key {
		out := headerCacheVal
		headerCacheMu.Unlock()
		return out
	}
	headerCacheMu.Unlock()

	innerW := max(colW-2, 4)

	content := headerContent(innerW)
	lines := strings.Split(content, "\n")
	for i, ln := range lines {
		lines[i] = centerLine(ln, innerW)
	}
	for _, ln := range m.headerNoticeLines(innerW) {
		lines = append(lines, centerLine(ln, innerW))
	}

	out := drawBox(lines, innerW, lipgloss.RoundedBorder(), colAccent)
	headerCacheMu.Lock()
	headerCacheK = key
	headerCacheVal = out
	headerCacheMu.Unlock()
	return out
}

// headerView is headerBox with a blank top-padding line, for screens with no
// panel grid to tile it into.
func (m Model) headerView() string {
	return "\n" + m.headerBox()
}

// headerHeight is headerBox(width)'s bordered height.
func (m Model) headerHeight(width int) int {
	innerW := max(width-2, 4)
	contentH := 1
	if len(bannerLines) > 0 && bannerWidth <= innerW {
		contentH = len(bannerLines)
	}
	return contentH + m.headerNoticeCount() + 2 // + border
}

func (m *Model) View() tea.View {
	var body string
	switch m.state {
	case stateDiscovering:
		body = m.viewDiscovering()
	case stateSelecting:
		body = m.viewSelecting()
	case stateReviewing:
		body = m.viewReviewing()
	case stateConfirmInstall:
		body = m.viewConfirmInstall()
	case stateBrewAsk:
		body = m.viewBrewAsk()
	case stateManageBackends:
		body = m.viewManageBackends()
	case stateApplying, stateDone:
		body = m.viewApplying()
	}

	// Discovering has no grid to tile the header into yet.
	main := body
	if m.state == stateDiscovering {
		main = m.headerView() + "\n\n" + body
	}

	v := m.ui.View(m.width, m.height, bloom.Text(main).NoWrap())
	v.AltScreen = true
	v.ReportFocus = true
	v.BackgroundColor = lipgloss.Color(background)
	return v
}

func (m Model) viewDiscovering() string {
	return fmt.Sprintf("%s Looking for available package managers…", m.spin())
}

func (m Model) viewSelecting() string {
	if len(m.panelSources()) == 0 {
		if len(m.allNames) > 0 {
			return dimStyle.Render("All detected package managers are ignored.") + "\n\n" +
				helpRow(m.width, []key.Binding{m.keys.Manage, m.keys.Quit})
		}
		return dimStyle.Render("No supported package managers found.") + "\n\n" +
			helpRow(m.width, []key.Binding{m.keys.Quit})
	}

	ps := m.panels()
	focusedSrc := ""
	if m.focus >= 0 && m.focus < len(ps) {
		focusedSrc = ps[m.focus]
	}
	bySource := m.rowsBySource()
	cols := m.selectLayoutWith(ps, bySource)
	header := m.headerBoxFor(firstColW(cols, m.width))
	// Full-width stacked panels share column widths across every backend; cache
	// those widths once for the frame rather than rescanning m.rows per panel.
	var sharedCols [4]int
	sharedColsReady := false
	grid := m.renderColumns(cols, header, func(box panelBox) string {
		innerW := max(box.w-2, 8)
		contentW := max(innerW-panelGutter, 4)
		var colW *[4]int
		if box.w >= m.width {
			if !sharedColsReady {
				n, c, nv, s := panelColumns(m.rows, contentW)
				sharedCols = [4]int{n, c, nv, s}
				sharedColsReady = true
			}
			colW = &sharedCols
		}
		return m.renderPanel(box.src, bySource[box.src], box.w, box.h, box.index, box.src == focusedSrc, colW)
	})

	var b strings.Builder
	b.WriteString(grid + "\n")
	status := dimStyle.Render(fmt.Sprintf("%d of %d selected", m.countSelected(), len(m.rows)))
	if b := m.selectedBytes(); b > 0 {
		status += dimStyle.Render(sep + formatBytes(b) + " to download")
	}
	if n := len(m.checking); n > 0 {
		status += dimStyle.Render(fmt.Sprintf("%s%s checking %d…", sep, m.spin(), n))
	}
	if m.checkWait != "" {
		status += pinStyle.Render(sep + "wait for " + m.checkWait + " to finish checking")
	}
	status += m.dryRunBadge()
	b.WriteString(status + "\n")
	b.WriteString(helpGroups(m.width, m.keys.selectingHelp()))
	return b.String()
}

// panelSources is every detected backend, even those still checking or with
// zero updates. Falls back to rows-derived order when discovered is empty
// (e.g. in tests).
func (m Model) panelSources() []string {
	if len(m.discovered) > 0 {
		return m.discovered
	}
	return m.orderedSources()
}

// panels returns the backends to render, in display order. Available() yields
// the system backend first, so it gets the top, tallest panel. A fixed order
// rather than live row counts keeps the layout stable while results stream in.
func (m Model) panels() []string {
	return m.panelSources()
}

func (m Model) countSelected() int {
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
func (m Model) selectedBytes() int64 {
	var b int64
	for _, r := range m.rows {
		if m.selected[r.update.ID()] {
			b += r.update.SizeBytes
		}
	}
	return b
}

// rowsBySource partitions m.rows by backend name in a single pass so layout
// and per-panel rendering don't rescan m.rows for every backend.
func (m Model) rowsBySource() map[string][]row {
	out := make(map[string][]row)
	for _, r := range m.rows {
		out[r.source] = append(out[r.source], r)
	}
	return out
}

// sourceRows returns the rows belonging to one backend, in list order.
func (m Model) sourceRows(src string) []row {
	var out []row
	for _, r := range m.rows {
		if r.source == src {
			out = append(out, r)
		}
	}
	return out
}

// sourceColor is a backend's Color(), or "" (callers fall back to the UI
// default).
func (m Model) sourceColor(src string) string {
	if b := m.byName[src]; b != nil {
		return b.Color()
	}
	return ""
}

// sourceIcon is the glyph a backend shows beside its name (its Icon()), or "".
func (m Model) sourceIcon(src string) string {
	if b := m.byName[src]; b != nil {
		return b.Icon()
	}
	return ""
}

// sourceLabel is a backend's icon + upper-cased name in its accent color, as
// shown at the head of each confirm-modal row.
func (m Model) sourceLabel(src string) string {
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

// panelHeader renders a panel's header line (icon, name, dim right-hand note),
// shared by the selecting and applying panels so they can't drift. Empty
// color/icon fall back to the UI accent and no icon.
func panelHeader(index int, src, right string, contentW int, icon, color string) string {
	style := groupStyle
	if color != "" {
		style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(color))
	}
	// The number badge is the key that jumps to this panel. Reserve its width
	// (and the icon's) so only the name truncates on a narrow panel.
	badge, badgeW := "", 0
	if index > 0 {
		n := strconv.Itoa(index)
		badge = helpKeyStyle.Render(n) + " "
		badgeW = lipgloss.Width(n) + 1
	}
	iconW := 0
	if icon != "" {
		iconW = lipgloss.Width(icon) + 1
	}
	name := truncate(strings.ToUpper(src), max(contentW-lipgloss.Width(right)-iconW-badgeW, 1))
	title := name
	if icon != "" {
		title = icon + " " + name
	}
	return padRight(badge+style.Render(title)+dimStyle.Render(right), contentW)
}

// focusedSource is the backend whose panel currently has focus, or "" if none.
func (m Model) focusedSource() string {
	ps := m.panels()
	if m.focus >= 0 && m.focus < len(ps) {
		return ps[m.focus]
	}
	return ""
}

// tableFor returns the table.Model backing src's panel, creating it on first
// use. The table tracks cursor bounds and page height while renderPanel renders
// only the visible window of rows directly.
func (m *Model) tableFor(src string) *table.Model {
	if t, ok := m.tables[src]; ok {
		return t
	}
	t := table.New(
		table.WithStyles(table.Styles{
			Header:   lipgloss.NewStyle(),
			Cell:     lipgloss.NewStyle(),
			Selected: lipgloss.NewStyle(),
		}),
	)
	m.tables[src] = &t
	return &t
}

// syncTableSize keeps t's row count and page height aligned with its panel
// without pre-rendering off-screen rows into bubbles/table.
func syncTableSize(t *table.Model, rowCount, rowCap int) {
	if wantH := rowCap + 1; t.Height() != wantH {
		t.SetHeight(wantH) // +1 for the table's (blank) header line
	}
	if len(t.Rows()) != rowCount {
		t.SetRows(make([]table.Row, rowCount))
	}
	// Syncing with 0 rows drives the cursor to -1 (bubbles' SetRows underflow);
	// restore it once rows arrive.
	if t.Cursor() < 0 && rowCount > 0 {
		t.SetCursor(0)
	}
}

// scrollOffsetFor keeps src's scroll window anchored around cur within rowCap.
func (m Model) scrollOffsetFor(src string, cur, rowCap, total int) int {
	maxOff := max(total-rowCap, 0)
	off := 0
	if m.tableOffsets != nil {
		off = m.tableOffsets[src]
	}
	if cur < off {
		off = cur
	} else if cur >= off+rowCap {
		off = cur - rowCap + 1
	}
	off = clampInt(off, 0, maxOff)
	if m.tableOffsets != nil {
		m.tableOffsets[src] = off
	}
	return off
}

// syncTable updates src's table row count and height so cursor movement and
// paging match its panel.
func (m *Model) syncTable(src string) {
	if src == "" {
		return
	}
	rs := m.sourceRows(src)
	rowCap, _ := m.panelRowsFor(src)
	syncTableSize(m.tableFor(src), len(rs), rowCap)
}

// syncAllPanels clamps focus and resyncs every table using one shared layout
// pass — needed after a resize or new results, since one growing panel reflows
// every panel's height.
func (m *Model) syncAllPanels() {
	ps := m.panels()
	if m.focus >= len(ps) {
		m.focus = 0
	}
	if len(ps) == 0 {
		return
	}
	bySource := m.rowsBySource()
	cols := m.selectLayoutWith(ps, bySource)
	for _, col := range cols {
		for _, box := range col.boxes {
			innerH := max(box.h-2, 1)
			contentH := max(innerH-1, 1)
			n := len(bySource[box.src])
			rowCap, _ := panelRows(n, contentH)
			syncTableSize(m.tableFor(box.src), n, rowCap)
		}
	}
}

// renderPanel draws one backend's box at exactly totalW × totalH: every
// content line is padded and counted so the grid stays aligned.
func (m Model) renderPanel(src string, rs []row, totalW, totalH, index int, focused bool, sharedCols *[4]int) string {
	innerW := max(totalW-2, 8)
	innerH := max(totalH-2, 1)
	contentW := max(innerW-panelGutter, 4)

	sel := 0
	for _, r := range rs {
		if m.selected[r.update.ID()] {
			sel++
		}
	}

	checking := m.checking[src]
	errText, errored := m.errs[src]

	// While checking, show a spinner (alongside the count once progressive rows
	// have started streaming in).
	right := fmt.Sprintf(" %d/%d", sel, len(rs))
	if checking {
		if len(rs) > 0 {
			right = fmt.Sprintf(" %d/%d %s", sel, len(rs), m.spin())
		} else {
			right = " " + m.spin()
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, panelHeader(index, src, right, contentW, m.sourceIcon(src), m.sourceColor(src)))

	contentH := max(innerH-1, 1)
	switch {
	case checking && len(rs) == 0:
		fillCentered(&lines, contentH, contentW, dimStyle.Render(m.spin()+" checking for updates…"))
	case errored:
		fillCentered(&lines, contentH, contentW, errStyle.Render(truncate("✗ "+errText, max(contentW-2, 1))))
	case len(rs) == 0:
		fillCentered(&lines, contentH, contentW, okStyle.Render("Everything up-to-date!"))
	default:
		rowCap, showStatus := panelRows(len(rs), contentH)
		t := m.tableFor(src)
		syncTableSize(t, len(rs), rowCap)
		cur := clampInt(t.Cursor(), 0, len(rs)-1)
		off := m.scrollOffsetFor(src, cur, rowCap, len(rs))

		var nameW, curW, newW, sizeW int
		if sharedCols != nil {
			nameW, curW, newW, sizeW = sharedCols[0], sharedCols[1], sharedCols[2], sharedCols[3]
		} else {
			nameW, curW, newW, sizeW = panelColumns(rs, contentW)
		}

		// Render only the visible slice rather than styling every off-screen row.
		end := min(off+rowCap, len(rs))
		for i := off; i < end; i++ {
			lines = append(lines, padRight(m.renderPanelRow(rs[i], focused && i == cur, nameW, curW, newW, sizeW), contentW))
		}
		for i := end - off; i < rowCap; i++ {
			lines = append(lines, padRight("", contentW))
		}

		if showStatus {
			above := off
			below := max(len(rs)-rowCap-off, 0)
			status := fmt.Sprintf("↑ %d   ↓ %d", above, below)
			lines = append(lines, padRight(dimStyle.Render(status), contentW))
		}
	}

	for i := range lines {
		lines[i] = indent(lines[i])
	}

	// While checking, the gradient border rotates each tick.
	if checking {
		return gradientBox(lines, innerW, innerH, m.borderPhase())
	}
	return solidBox(lines, innerW, focused, m.sourceColor(src))
}

func (m Model) renderPanelRow(r row, isCursor bool, nameW, curW, newW, sizeW int) string {
	cursor := "  "
	if isCursor {
		cursor = renderedCursor
	}
	check := "[ ]"
	if m.selected[r.update.ID()] {
		check = renderedCheck
	}
	name := padRight(truncate(r.update.Name, nameW), nameW)
	cur := padRight(truncate(displayVersion(r.update.CurrentVersion), curW), curW)
	// Pad nv too, or shorter versions shift the size column and badge left.
	nv := padRight(truncate(displayVersion(r.update.NewVersion), newW), newW)

	line := cursor + check + " " + name + "  " + dimStyle.Render(cur) + renderedArrow + nv
	if sizeW > 0 {
		line += "  " + dimStyle.Render(padLeft(truncate(formatBytes(r.update.SizeBytes), sizeW), sizeW))
	}
	if r.update.Pinned {
		line += " " + renderedPin
	}
	return line
}

// panelColumns sizes the name / current / new / size columns from the data,
// capped so the row never overflows innerW.
func panelColumns(rs []row, innerW int) (nameW, curW, newW, sizeW int) {
	const overhead = 2 + 3 + 1 + 2 + 3 // cursor, check, space, gap, " → "
	pinSlack := 0
	for _, r := range rs {
		if w := plainWidth(r.update.Name); w > nameW {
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
	// Cap version columns: flatpak versions can carry a " (commit)" suffix,
	// and the name is what identifies the package.
	curW = min(curW, 18)
	newW = min(newW, 18)
	sizeW = min(sizeW, 9)

	sizeCol := func() int {
		if sizeW > 0 {
			return 2 + sizeW // "  142 MB"
		}
		return 0
	}
	avail := max(innerW-overhead-pinSlack, 6)

	// Shrink the least-missed information first: size, then versions down to a
	// usable floor, and only then the name.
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

// dryRunBadge is a "DRY RUN" header tag when simulating.
func (m Model) dryRunBadge() string {
	if !m.dryRun {
		return ""
	}
	return "  " + pinStyle.Render("DRY RUN")
}

// orderedSources returns backend names in first-appearance order in rows.
func (m Model) orderedSources() []string {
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
