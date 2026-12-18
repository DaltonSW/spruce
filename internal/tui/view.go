package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"
	colorful "github.com/lucasb-eyer/go-colorful"
	"github.com/superstarryeyes/bit/ansifonts"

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

// gradLUT precomputes SGR foreground escape sequences around gradPalette so
// gradientBox avoids HCL blending and lipgloss style allocations at 30fps.
const gradLUTLen = 256

var gradLUT [gradLUTLen]string

func init() {
	for i := range gradLUTLen {
		r, g, b := loopColor(float64(i) / float64(gradLUTLen)).RGB255()
		gradLUT[i] = fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
	}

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

// centerLine pads ln to width w, centered.
func centerLine(ln string, w int) string {
	pad := max(w-lipgloss.Width(ln), 0)
	left := pad / 2
	return strings.Repeat(" ", left) + ln + strings.Repeat(" ", pad-left)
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
// cached by (colW, version, updateVer) since the banner is static at 30fps.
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

func (m Model) View() tea.View {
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

	v := tea.NewView(main)
	v.AltScreen = true
	v.BackgroundColor = lipgloss.Color(background)
	return v
}

func (m Model) viewDiscovering() string {
	return fmt.Sprintf("%s Looking for available package managers…", m.spinner.View())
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
		status += dimStyle.Render(fmt.Sprintf("%s%s checking %d…", sep, m.spinner.View(), n))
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

// selectAvailHeight is the height available to the panel grid, after the
// status line and 3-row help footer below it.
func (m Model) selectAvailHeight() int {
	return max(m.height-4, 6)
}

// minStackPanelH is the floor a panel can shrink to: a border (2) plus a header
// and one content row.
const minStackPanelH = 4

// minApplyPanelH is the floor an Applying-screen panel can shrink to: border
// (2) + header + spacer + progress bar + one package row. Squeezing for the
// activity log must never drop below renderApplyPanel's contentH>=3 threshold
// for the progress bar, which carries the ETA/rate the log doesn't.
const minApplyPanelH = 6

// panelGutter is the blank left margin inside every panel. Content is sized to
// innerW-panelGutter and then prefixed, keeping each line exactly innerW wide.
const panelGutter = 1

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

// panelLayout returns each panel's bordered height, sized to its content. On
// overflow the tallest panel (the system list) drains to floor first, so it
// scrolls while smaller panels stay whole.
func panelLayout(content []int, availH, floor int) []int {
	heights := make([]int, len(content))
	naturals := make([]int, len(content))
	floors := make([]int, len(content))
	for i, c := range content {
		naturals[i] = max(c+3, floor) // 2 border + 1 header + content
		heights[i] = naturals[i]
		floors[i] = floor
	}
	return shrinkToFit(heights, naturals, floors, availH)
}

// shrinkToFit drains heights down to availH, draining the largest entry fully
// to its floor before touching the next. heights is mutated in place and
// returned. If everything's at its floor, the total may still exceed availH.
func shrinkToFit(heights, naturals, floors []int, availH int) []int {
	total := 0
	for _, h := range heights {
		total += h
	}
	for total > availH {
		idx := -1
		for i, h := range heights {
			if h <= floors[i] {
				continue
			}
			if idx < 0 || naturals[i] > naturals[idx] {
				idx = i
			}
		}
		if idx < 0 {
			break // all at the floor; the stack overflows the screen
		}
		take := min(heights[idx]-floors[idx], total-availH)
		heights[idx] -= take
		total -= take
	}
	return heights
}

// minColW is the narrowest readable column; below it the layout collapses to
// fewer columns. colGap is the blank column between adjacent columns.
const (
	minColW = 64
	colGap  = 1
)

// panelBox is one backend's computed placement: bordered size and its 1-based
// number badge (position in panels() order).
type panelBox struct {
	src   string
	w, h  int
	index int
}

// column is a vertical stack of panels sharing one width.
type column struct {
	boxes []panelBox
}

// naturalsOf is each panel's natural bordered height (content + border +
// header), floored at floor.
func naturalsOf(content []int, floor int) []int {
	n := make([]int, len(content))
	for i, c := range content {
		n[i] = max(c+3, floor)
	}
	return n
}

// flowColumns assigns panels to columns in order, filling each to availH
// before wrapping. Column 0 starts headerH tall. A panel taller than the screen
// gets a column to itself (and shrinks later). With maxCols > 0 the last column
// takes whatever's left; maxCols <= 0 means unlimited, to count how many
// columns a full flow needs.
func flowColumns(naturals []int, headerH, availH, maxCols int) [][]int {
	members := [][]int{nil}
	h := headerH
	for i, n := range naturals {
		last := maxCols > 0 && len(members) == maxCols
		if len(members[len(members)-1]) > 0 && h+n > availH && !last {
			members = append(members, nil)
			h = 0
		}
		members[len(members)-1] = append(members[len(members)-1], i)
		h += n
	}
	return members
}

// columnLayout flows panels into the fewest columns (up to what the width
// allows) that place every panel without spilling. remeasure, when non-nil,
// recomputes content-line counts once the column width is known (apply panels
// wrap error text to it). packAvailH decides where columns break, as if the
// grid owned the whole terminal; fitAvailH is the budget each column's panels
// then shrink to. Reserving room (the Applying screen's log tile) via a smaller
// fitAvailH squeezes panel heights without changing which column a panel lands
// in.
func (m Model) columnLayout(sources []string, content []int, packAvailH, fitAvailH, floor int, remeasure func(colW int) []int) []column {
	fullW := m.width
	if fullW <= 0 {
		fullW = 80
	}
	maxCols := clampInt((fullW+colGap)/(minColW+colGap), 1, max(len(sources), 1))

	// Width (and so header height and remeasured content) depends on the column
	// count, so each try reflows from scratch.
	var colW, headerH int
	var members [][]int
	for cols := 1; cols <= maxCols; cols++ {
		colW = (fullW - (cols-1)*colGap) / cols
		if remeasure != nil {
			content = remeasure(colW)
		}
		headerH = m.headerHeight(colW)
		naturals := naturalsOf(content, floor)
		if len(flowColumns(naturals, headerH, packAvailH, 0)) <= cols || cols == maxCols {
			members = flowColumns(naturals, headerH, packAvailH, cols)
			break
		}
	}

	// Fit each column independently; column 0's budget loses headerH.
	columns := make([]column, len(members))
	for c, idxs := range members {
		cont := make([]int, len(idxs))
		for k, i := range idxs {
			cont[k] = content[i]
		}
		budget := fitAvailH
		if c == 0 {
			budget = max(fitAvailH-headerH, floor)
		}
		heights := panelLayout(cont, budget, floor)
		boxes := make([]panelBox, len(idxs))
		for k, i := range idxs {
			boxes[k] = panelBox{src: sources[i], w: colW, h: heights[k], index: i + 1}
		}
		columns[c] = column{boxes: boxes}
	}
	return columns
}

// selectLayout is the column layout for the Selecting screen.
func (m Model) selectLayout() []column {
	return m.selectLayoutWith(m.panels(), m.rowsBySource())
}

func (m Model) selectLayoutWith(ps []string, bySource map[string][]row) []column {
	avail := m.selectAvailHeight()
	return m.columnLayout(ps, m.panelContentLinesWith(ps, bySource), avail, avail, minStackPanelH, nil)
}

// applyLayout is the column layout for the Applying screen, with the activity
// log tiled in as one more box (see applyGrid).
func (m Model) applyLayout() []column {
	cols, _ := m.applyGrid()
	return cols
}

// applyLayoutFit is applyLayout's packing for a given fit-height budget. A
// normal panel reserves two lines for the spacer + progress bar; a failed one
// renders no bar and grows to fit its wrapped error instead.
func (m Model) applyLayoutFit(fitAvailH int) []column {
	srcs := m.appliedSources()
	base := make([]int, len(srcs))
	for i, s := range srcs {
		base[i] = max(len(m.applying[s]), 1)
	}
	return m.columnLayout(srcs, base, m.selectAvailHeight(), fitAvailH, minApplyPanelH, func(colW int) []int {
		errW := max(colW-2-panelGutter, 4)
		content := make([]int, len(srcs))
		for i, s := range srcs {
			if st := m.progress[s]; st != nil && st.failed && st.errText != "" {
				content[i] = base[i] + len(wrapLines("✗ "+st.errText, errW)) + 1
			} else {
				content[i] = base[i] + 2 // spacer + progress-bar lines
			}
		}
		return content
	})
}

// logSrc is the activity log tile's panelBox.src; it can't collide with a
// backend name.
const logSrc = "\x00log"

// columnHeights is each column's height, including column 0's header.
func (m Model) columnHeights(cols []column) []int {
	hs := make([]int, len(cols))
	for c, col := range cols {
		for _, b := range col.boxes {
			hs[c] += b.h
		}
		if c == 0 && len(col.boxes) > 0 {
			hs[c] += m.headerHeight(col.boxes[0].w)
		}
	}
	return hs
}

// minLogBandH is the activity log tile's minimum: border + header + one line.
// Deliberately thin — any more would eat package rows the grid needs more.
const minLogBandH = 4

// applyGrid returns the Applying screen's layout with the activity log tiled
// into the column with the most room left, and the log's visible line count
// (-1 if it didn't fit). The column count always comes from the full height,
// so the log never forces extra, narrower columns; when no column has
// minLogBandH spare, the host column's panels are squeezed to make room. A
// terminal too short for that gets no log rather than overflowing.
func (m Model) applyGrid() ([]column, int) {
	full := m.selectAvailHeight()
	whole := m.applyLayoutFit(full)
	if cols, h := m.tileLog(whole, full); h >= 0 {
		return cols, h
	}
	// Column membership doesn't depend on the fit height, so only the log's
	// host column stays squeezed; the rest get their full height back.
	squeezed := m.applyLayoutFit(max(full-minLogBandH, 0))
	cols, h := m.tileLog(squeezed, full)
	if h < 0 {
		return whole, -1
	}
	for c := range cols {
		if c < len(whole) && cols[c].boxes[len(cols[c].boxes)-1].src != logSrc {
			cols[c] = whole[c]
		}
	}
	return cols, h
}

// tileLog appends the log's box to the column with the most room left within
// availH (rightmost on a tie, away from the header), sized to fill it. Returns
// the log's visible line count, or cols untouched and -1 when no column has
// minLogBandH to spare.
func (m Model) tileLog(cols []column, availH int) ([]column, int) {
	best, room := -1, 0
	for c, h := range m.columnHeights(cols) {
		if left := availH - h; left >= minLogBandH && left >= room {
			best, room = c, left
		}
	}
	if best < 0 || len(cols[best].boxes) == 0 {
		return cols, -1
	}
	col := cols[best]
	col.boxes = append(col.boxes[:len(col.boxes):len(col.boxes)],
		panelBox{src: logSrc, w: col.boxes[0].w, h: room})
	cols[best] = col
	return cols, room - 3 // 2 border + 1 header
}

// logPanelContentHeight is how many log lines are visible (-1 hides the log).
// Shared by the renderer and the scroll handler so scrolling never outruns
// what's drawn.
func (m Model) logPanelContentHeight() int {
	_, h := m.applyGrid()
	return h
}

// currentLayout is the active screen's layout, so table sizing matches what
// the view renders.
func (m Model) currentLayout() []column {
	switch m.state {
	case stateApplying, stateDone:
		return m.applyLayout()
	default:
		return m.selectLayout()
	}
}

// panelBoxFor returns src's computed box in the current layout.
func (m Model) panelBoxFor(src string) (panelBox, bool) {
	for _, col := range m.currentLayout() {
		for _, box := range col.boxes {
			if box.src == src {
				return box, true
			}
		}
	}
	return panelBox{}, false
}

// panelWidth is the total (bordered) width src's panel gets in the layout.
func (m Model) panelWidth(src string) int {
	if box, ok := m.panelBoxFor(src); ok {
		return box.w
	}
	return max(m.width, 1)
}

// panelTotalHeight is the bordered height of src's panel.
func (m Model) panelTotalHeight(src string) int {
	if box, ok := m.panelBoxFor(src); ok {
		return box.h
	}
	return m.selectAvailHeight()
}

// panelContentLinesWith is how many content lines each panel wants, excluding
// border and header: its update count, or 1 for a checking, errored, or
// up-to-date panel.
func (m Model) panelContentLinesWith(ps []string, bySource map[string][]row) []int {
	out := make([]int, len(ps))
	for i, s := range ps {
		_, errored := m.errs[s]
		switch {
		case errored || (m.checking[s] && len(bySource[s]) == 0):
			out[i] = 1
		default:
			out[i] = max(len(bySource[s]), 1)
		}
	}
	return out
}

// panelRows splits a panel's content area (header excluded) into row capacity
// and whether the scroll status line is shown — only when the list overflows
// and at least one row still fits beside it.
func panelRows(rowCount, contentH int) (rowCap int, showStatus bool) {
	if rowCount > contentH && contentH >= 2 {
		return contentH - 1, true
	}
	return contentH, false
}

// panelRowsFor is panelRows for src's panel, mirroring renderPanel's
// accounting.
func (m Model) panelRowsFor(src string) (rowCap int, showStatus bool) {
	innerH := max(m.panelTotalHeight(src)-2, 1)
	contentH := max(innerH-1, 1)
	return panelRows(len(m.sourceRows(src)), contentH)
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
			right = fmt.Sprintf(" %d/%d %s", sel, len(rs), m.spinner.View())
		} else {
			right = " " + m.spinner.View()
		}
	}

	lines := make([]string, 0, innerH)
	lines = append(lines, panelHeader(index, src, right, contentW, m.sourceIcon(src), m.sourceColor(src)))

	contentH := max(innerH-1, 1)
	switch {
	case checking && len(rs) == 0:
		fillCentered(&lines, contentH, contentW, dimStyle.Render(m.spinner.View()+" checking for updates…"))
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
		return gradientBox(lines, innerW, innerH, float64(m.tick)*0.03)
	}
	return solidBox(lines, innerW, focused, m.sourceColor(src))
}

// drawBox wraps pre-padded content lines (each innerW wide) in a solid border
// without re-measuring every rune of the body via lipgloss.Style.Render.
func drawBox(content []string, innerW int, border lipgloss.Border, fg string) string {
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(fg))
	horiz := strings.Repeat(border.Top, innerW)
	top := style.Render(border.TopLeft + horiz + border.TopRight)
	bot := style.Render(border.BottomLeft + horiz + border.BottomRight)
	side := style.Render(border.Left)

	var b strings.Builder
	b.Grow(len(top) + len(bot) + len(content)*(innerW+len(side)*2+4))
	b.WriteString(top)
	b.WriteByte('\n')
	for _, ln := range content {
		b.WriteString(side)
		b.WriteString(ln)
		b.WriteString(side)
		b.WriteByte('\n')
	}
	b.WriteString(bot)
	return b.String()
}

// solidBox borders content in the backend's color: full color and a thick
// border when focused, dimmed and rounded otherwise. No color falls back to
// the accent (focused) or dim (unfocused).
func solidBox(content []string, innerW int, focused bool, color string) string {
	switch {
	case focused && color != "":
		return drawBox(content, innerW, lipgloss.ThickBorder(), color)
	case focused:
		return drawBox(content, innerW, lipgloss.ThickBorder(), colAccent)
	case color != "":
		return drawBox(content, innerW, lipgloss.RoundedBorder(), dimColor(color))
	default:
		return drawBox(content, innerW, lipgloss.RoundedBorder(), dimBorder)
	}
}

// dimColor mutes a hex color mostly via saturation, only lightly darkening, so
// the hue stays identifiable. An unparseable color is returned unchanged.
func dimColor(hex string) string {
	c, err := colorful.Hex(hex)
	if err != nil {
		return hex
	}
	h, s, l := c.Hsl()
	return colorful.Hsl(h, s*0.5, l*0.85).Clamped().Hex()
}

// renderColumns joins the columns side by side, top-aligned, with header (when
// non-empty) stacked above column 0. Boxes in each column already share an
// exact bordered width, so joining directly avoids full-screen grapheme scans.
func (m Model) renderColumns(cols []column, header string, render func(box panelBox) string) string {
	if len(cols) == 0 {
		return header
	}
	colStrings := make([]string, len(cols))
	for ci, col := range cols {
		boxes := make([]string, 0, len(col.boxes)+1)
		if ci == 0 && header != "" {
			boxes = append(boxes, header)
		}
		for _, b := range col.boxes {
			boxes = append(boxes, render(b))
		}
		colStrings[ci] = strings.Join(boxes, "\n")
	}
	if len(colStrings) == 1 {
		return colStrings[0]
	}

	colLines := make([][]string, len(colStrings))
	colPad := make([]string, len(colStrings))
	maxH := 0
	for ci, s := range colStrings {
		lns := strings.Split(s, "\n")
		colLines[ci] = lns
		if len(lns) > maxH {
			maxH = len(lns)
		}
		if len(lns) > 0 {
			colPad[ci] = strings.Repeat(" ", lipgloss.Width(lns[0]))
		}
	}

	gapCol := strings.Repeat(" ", colGap)
	var b strings.Builder
	for r := range maxH {
		if r > 0 {
			b.WriteByte('\n')
		}
		for ci, lns := range colLines {
			if ci > 0 {
				b.WriteString(gapCol)
			}
			if r < len(lns) {
				b.WriteString(lns[r])
			} else {
				b.WriteString(colPad[ci])
			}
		}
	}
	return b.String()
}

// loopSGR looks up the precomputed ANSI foreground escape for position t.
func loopSGR(t float64) string {
	t -= math.Floor(t)
	return gradLUT[int(t*gradLUTLen)%gradLUTLen]
}

// gradientBox wraps content (exactly innerH lines, each innerW wide) in a
// rounded border whose color sweeps the palette around the perimeter. phase
// (in palette loops) rotates it; advance it over time to animate.
func gradientBox(content []string, innerW, innerH int, phase float64) string {
	w, h := innerW+2, innerH+2
	perim := float64(2*w + 2*(h-2))

	var b strings.Builder
	b.Grow(innerH*(innerW+48) + w*16)

	writeHoriz := func(row int, left, mid, right rune) {
		prev := ""
		for col := range w {
			sgr := loopSGR(float64(perimIndex(row, col, w, h))/perim - phase)
			if sgr != prev {
				b.WriteString(sgr)
				prev = sgr
			}
			switch col {
			case 0:
				b.WriteRune(left)
			case w - 1:
				b.WriteRune(right)
			default:
				b.WriteRune(mid)
			}
		}
		b.WriteString("\x1b[m")
	}

	writeHoriz(0, '╭', '─', '╮')
	b.WriteByte('\n')

	for r := range innerH {
		b.WriteString(loopSGR(float64(perimIndex(r+1, 0, w, h))/perim - phase))
		b.WriteString("│\x1b[m")
		b.WriteString(content[r])
		b.WriteString(loopSGR(float64(perimIndex(r+1, w-1, w, h))/perim - phase))
		b.WriteString("│\x1b[m\n")
	}

	writeHoriz(h-1, '╰', '─', '╯')
	return b.String()
}

// perimIndex maps a border cell to its clockwise perimeter position from the
// top-left corner.
func perimIndex(row, col, w, h int) int {
	switch {
	case row == 0:
		return col
	case col == w-1: // corners are counted in top/bottom
		return w + (row - 1)
	case row == h-1:
		return w + (h - 2) + (w - 1 - col)
	default:
		return 2*w + (h - 2) + ((h - 2) - row)
	}
}

// loopColor samples the palette as a closed loop at fractional position t,
// blending in HCL space for an even sweep.
func loopColor(t float64) colorful.Color {
	n := len(gradPalette)
	t -= math.Floor(t)
	x := t * float64(n)
	i := int(x) % n
	j := (i + 1) % n
	return gradPalette[i].BlendHcl(gradPalette[j], x-math.Floor(x)).Clamped()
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

// viewReviewing floats the review modal over the Selecting grid.
func (m Model) viewReviewing() string {
	backdrop := m.viewSelecting()
	modal := m.reviewModal()

	x := max((m.width-lipgloss.Width(modal))/2, 0)
	y := max((lipgloss.Height(backdrop)-lipgloss.Height(modal))/2, 0)

	bg := lipgloss.NewLayer(backdrop)
	fg := lipgloss.NewLayer(modal).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(bg, fg).Render()
}

// viewConfirmInstall floats the single-package install confirmation over the
// Selecting grid.
func (m Model) viewConfirmInstall() string {
	backdrop := m.viewSelecting()
	modal := m.installModal()

	x := max((m.width-lipgloss.Width(modal))/2, 0)
	y := max((lipgloss.Height(backdrop)-lipgloss.Height(modal))/2, 0)

	bg := lipgloss.NewLayer(backdrop)
	fg := lipgloss.NewLayer(modal).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(bg, fg).Render()
}

// viewBrewAsk floats the brew ask-mode consent dialog over the Selecting grid.
func (m Model) viewBrewAsk() string {
	backdrop := m.viewSelecting()
	modal := m.brewAskModal()

	x := max((m.width-lipgloss.Width(modal))/2, 0)
	y := max((lipgloss.Height(backdrop)-lipgloss.Height(modal))/2, 0)

	bg := lipgloss.NewLayer(backdrop)
	fg := lipgloss.NewLayer(modal).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(bg, fg).Render()
}

// brewAskModal offers to answer brew's per-install confirmations on the user's
// behalf — once, or permanently via config.
func (m Model) brewAskModal() string {
	body := []string{
		titleStyle.Render("Homebrew wants to confirm installs"),
		"",
		dimStyle.Render("Homebrew normally asks you to confirm each install or"),
		dimStyle.Render("upgrade. You already reviewed this selection with spruce —"),
		dimStyle.Render("should spruce answer yes on your behalf?"),
		"",
		helpRow(m.width, m.keys.brewAskHelp()),
	}

	content := lipgloss.JoinVertical(lipgloss.Left, body...)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colAccent)).
		Padding(1, 3).
		Render(content)
}

// viewManageBackends floats the manage-backends modal over the Selecting grid.
func (m Model) viewManageBackends() string {
	backdrop := m.viewSelecting()
	modal := m.manageBackendsModal()

	x := max((m.width-lipgloss.Width(modal))/2, 0)
	y := max((lipgloss.Height(backdrop)-lipgloss.Height(modal))/2, 0)

	bg := lipgloss.NewLayer(backdrop)
	fg := lipgloss.NewLayer(modal).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(bg, fg).Render()
}

// manageBackendsModal lists every detected backend with its ignored state, so
// the user can opt one out of future checks (or back in).
func (m Model) manageBackendsModal() string {
	body := []string{
		titleStyle.Render("Manage backends"),
		"",
		dimStyle.Render("Ignored backends are never checked and never get a panel."),
		"",
	}
	if len(m.allNames) == 0 {
		body = append(body, dimStyle.Render("No backends detected."))
	}
	for i, name := range m.allNames {
		cursor := "  "
		if i == m.manageCursor {
			cursor = renderedCursor
		}
		mark := "[ ] "
		status := ""
		if m.cfg.IsIgnored(name) {
			mark = "[x] "
			status = dimStyle.Render(" (ignored)")
		}
		body = append(body, cursor+mark+m.sourceLabel(name)+status)
	}
	body = append(body, "", helpRow(m.width, m.keys.manageHelp()))

	content := lipgloss.JoinVertical(lipgloss.Left, body...)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colAccent)).
		Padding(1, 3).
		Render(content)
}

// installModal is the confirmation box for installing just the hovered
// package.
func (m Model) installModal() string {
	body := []string{titleStyle.Render("Install this package?") + m.dryRunBadge(), ""}
	if m.installTarget == nil {
		body = append(body, dimStyle.Render("Nothing selected."))
	} else {
		t := m.installTarget
		u := t.update
		line := fmt.Sprintf("%s  %s",
			padRight(m.sourceLabel(t.source), 12),
			u.Name)
		body = append(body, line)
		ver := fmt.Sprintf("%s → %s", displayVersion(u.CurrentVersion), displayVersion(u.NewVersion))
		if u.SizeBytes > 0 {
			ver += dimStyle.Render(sep + formatBytes(u.SizeBytes) + " to download")
		}
		body = append(body, dimStyle.Render(ver))
	}
	body = append(body, m.planLines()...)
	body = append(body, "", helpRow(m.width, m.keys.confirmInstallHelp()))

	content := lipgloss.JoinVertical(lipgloss.Left, body...)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colAccent)).
		Padding(1, 3).
		Render(content)
}

// planLines renders the confirm modals' Plan section: a spinner while plans
// resolve, then any backend Notes. Returns nil when there's nothing to show,
// so callers can append it unconditionally.
func (m Model) planLines() []string {
	if m.planning {
		return []string{"", dimStyle.Render(m.spinner.View() + " resolving dependencies…")}
	}
	var notes []string
	for _, s := range m.panelSources() {
		if p, ok := m.plans[s]; ok {
			notes = append(notes, p.Notes...)
		}
	}
	if len(notes) == 0 {
		return nil
	}
	// Notes (e.g. npm's root-owned-prefix warning) can be long; wrap them so the
	// box doesn't grow past the terminal edge.
	maxW := min(modalNoteWidth, max(m.width-8, 20))
	out := []string{""}
	for _, n := range notes {
		for _, line := range wrapLines(n, maxW) {
			out = append(out, pinStyle.Render(line))
		}
	}
	return out
}

// modalNoteWidth is the wrap width for review/install modal Notes.
const modalNoteWidth = 60

// reviewModal is the apply confirmation box: per-backend counts and a total.
func (m Model) reviewModal() string {
	sel := m.selectionByBackend()

	var rows []string
	total := 0
	var totalBytes int64
	for _, s := range m.panelSources() {
		ups := sel[s]
		n := len(ups)
		if n == 0 {
			continue
		}
		total += n
		var bytes int64
		for _, u := range ups {
			bytes += u.SizeBytes
		}
		totalBytes += bytes
		line := fmt.Sprintf("%s  %s",
			padRight(m.sourceLabel(s), 12),
			padRight(fmt.Sprintf("%d package%s", n, plural(n)), 14))
		if bytes > 0 {
			line += dimStyle.Render(padLeft(formatBytes(bytes), 9))
		}
		rows = append(rows, line)
	}

	body := []string{titleStyle.Render("Apply updates?") + m.dryRunBadge(), ""}
	if total == 0 {
		body = append(body, dimStyle.Render("Nothing selected."))
	} else {
		body = append(body, rows...)
		summary := fmt.Sprintf("%s across %d package manager%s",
			okStyle.Render(fmt.Sprintf("%d package%s", total, plural(total))),
			len(rows), plural(len(rows)))
		if totalBytes > 0 {
			summary += dimStyle.Render(sep + formatBytes(totalBytes) + " to download")
		}
		body = append(body, "", summary)
	}
	body = append(body, m.planLines()...)
	body = append(body, "", helpRow(m.width, m.keys.reviewingHelp()))

	content := lipgloss.JoinVertical(lipgloss.Left, body...)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colAccent)).
		Padding(1, 3).
		Render(content)
}

// dryRunBadge is a "DRY RUN" header tag when simulating.
func (m Model) dryRunBadge() string {
	if !m.dryRun {
		return ""
	}
	return "  " + pinStyle.Render("DRY RUN")
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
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

	// Failed apply: the package list, then the full wrapped error (the layout
	// sized the panel to fit it).
	if st != nil && st.failed && st.errText != "" {
		barW := applyBarWidth(contentW)
		nameW, newW := m.applyColWidthsForWidth(src, totalW)
		for i := 0; i < total && len(body) < contentH; i++ {
			body = append(body, padRight(m.renderApplyRow(i, pkgs[i], st, nameW, newW, barW, contentW), contentW))
		}
		if len(body) < contentH {
			body = append(body, padRight("", contentW))
		}
		for _, l := range wrapLines("✗ "+st.errText, contentW) {
			if len(body) >= contentH {
				break
			}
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
		// Silent prep phase (dnf5 spends seconds on metadata/depsolve before its
		// first signal): show a spinner rather than a frozen 0% bar.
		if st != nil && !st.finished && st.item == "" && done == 0 && frac == 0 {
			label := st.status
			if label == "" {
				label = "preparing…"
			}
			return dimStyle.Render(m.spinner.View() + " " + label)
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

func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// stripCR drops carriage returns so PTY progress lines don't smear the panel.
func stripCR(s string) string {
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimRight(s, "\r\n")
}

// solidBoxColor wraps content lines in a rounded border of the given color.
func solidBoxColor(content []string, innerW int, color string) string {
	return drawBox(content, innerW, lipgloss.RoundedBorder(), color)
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
