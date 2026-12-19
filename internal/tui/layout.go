package tui

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	colorful "github.com/lucasb-eyer/go-colorful"
)

// gradLUT precomputes SGR foreground escape sequences around gradPalette so
// gradientBox avoids HCL blending and lipgloss style allocations every tick.
const gradLUTLen = 256

var gradLUT [gradLUTLen]string

func init() {
	for i := range gradLUTLen {
		r, g, b := loopColor(float64(i) / float64(gradLUTLen)).RGB255()
		gradLUT[i] = fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
	}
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

// solidBoxColor wraps content lines in a rounded border of the given color.
func solidBoxColor(content []string, innerW int, color string) string {
	return drawBox(content, innerW, lipgloss.RoundedBorder(), color)
}
