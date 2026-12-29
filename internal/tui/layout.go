package tui

import (
	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
)

// minStackPanelH is the floor a Selecting panel can shrink to: top + bottom
// border (with title on the top edge) plus one content row.
const minStackPanelH = 3

// minApplyPanelH is the floor an Applying-screen panel can shrink to: border
// (2) + one package row + spacer + progress bar.
const minApplyPanelH = 5

// minLogBandH is the activity log tile's minimum: border (2) + one log line.
const minLogBandH = 3

// panelFrameH is the vertical chrome of a bordered panel (top + bottom border,
// since panel titles sit on the top border edge via Box.Edge).
const panelFrameH = 2

// panelFrameW is the horizontal chrome of a bordered panel: border (2) +
// Padding(0, 1) (2).
const panelFrameW = 4

// minColW is the narrowest readable column; below it the layout collapses to
// fewer columns. colGap is the blank column between adjacent columns.
const (
	minColW = 64
	colGap  = 1
)

// selectAvailHeight is the approximate height available to the panel grid for
// callers outside View (tests, fallback page-step math). Inside View, Bloom's
// LayoutFunc reads the exact ctx.Height().
func (m *Model) selectAvailHeight() int {
	return max(m.height-2, 6)
}

// panelLayout returns each panel's bordered height, sized to its content. On
// overflow the tallest panel (the system list) drains to floor first, so it
// scrolls while smaller panels stay whole.
func panelLayout(content []int, availH, floor int) []int {
	heights := make([]int, len(content))
	naturals := make([]int, len(content))
	floors := make([]int, len(content))
	for i, c := range content {
		naturals[i] = max(c+panelFrameH, floor)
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

// naturalsOf is each panel's natural bordered height (content + border),
// floored at floor.
func naturalsOf(content []int, floor int) []int {
	n := make([]int, len(content))
	for i, c := range content {
		n[i] = max(c+panelFrameH, floor)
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

// columnLayoutIn flows panels into the fewest columns (up to what fullW
// allows) that place every panel without spilling. remeasure, when non-nil,
// recomputes content-line counts once the column width is known.
func (m *Model) columnLayoutIn(sources []string, content []int, fullW, packAvailH, fitAvailH, floor int, remeasure func(colW int) []int) []column {
	if fullW <= 0 {
		fullW = 80
	}
	maxCols := clampInt((fullW+colGap)/(minColW+colGap), 1, max(len(sources), 1))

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

// selectLayout is the column layout for the Selecting screen at the model's
// current terminal dimensions.
func (m *Model) selectLayout() []column {
	return m.selectLayoutIn(m.panels(), m.rowsBySource(), m.width, m.selectAvailHeight())
}

func (m *Model) selectLayoutIn(ps []string, bySource map[string][]row, fullW, availH int) []column {
	return m.columnLayoutIn(ps, m.panelContentLinesWith(ps, bySource), fullW, availH, availH, minStackPanelH, nil)
}

// applyLayout is the column layout for the Applying screen, with the activity
// log tiled in as one more box.
func (m *Model) applyLayout() []column {
	cols, _ := m.applyGridIn(m.width, m.selectAvailHeight())
	return cols
}

// applyLayoutFitIn is applyLayout's packing for a given rectangle and
// fit-height budget.
func (m *Model) applyLayoutFitIn(fullW, packAvailH, fitAvailH int) []column {
	srcs := m.appliedSources()
	base := make([]int, len(srcs))
	for i, s := range srcs {
		base[i] = max(len(m.applying[s]), 1)
	}
	return m.columnLayoutIn(srcs, base, fullW, packAvailH, fitAvailH, minApplyPanelH, func(colW int) []int {
		errW := max(colW-panelFrameW, 4)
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
func (m *Model) columnHeights(cols []column) []int {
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

// applyGridIn returns the Applying screen's layout with the activity log tiled
// into the column with the most room left, and the log's visible line count
// (-1 if it didn't fit).
func (m *Model) applyGridIn(fullW, availH int) ([]column, int) {
	whole := m.applyLayoutFitIn(fullW, availH, availH)
	if cols, h := m.tileLog(whole, availH); h >= 0 {
		return cols, h
	}
	squeezed := m.applyLayoutFitIn(fullW, availH, max(availH-minLogBandH, 0))
	cols, h := m.tileLog(squeezed, availH)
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
// availH (rightmost on a tie, away from the header), sized to fill it.
func (m *Model) tileLog(cols []column, availH int) ([]column, int) {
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
	return cols, room - panelFrameH
}

// logPanelContentHeight is how many log lines are visible (-1 hides the log).
func (m *Model) logPanelContentHeight() int {
	_, h := m.applyGridIn(m.width, m.selectAvailHeight())
	return h
}

// currentLayout is the active screen's layout.
func (m *Model) currentLayout() []column {
	switch m.state {
	case stateApplying, stateDone:
		return m.applyLayout()
	default:
		return m.selectLayout()
	}
}

// panelBoxFor returns src's computed box in the current layout.
func (m *Model) panelBoxFor(src string) (panelBox, bool) {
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
func (m *Model) panelWidth(src string) int {
	if box, ok := m.panelBoxFor(src); ok {
		return box.w
	}
	return max(m.width, 1)
}

// panelTotalHeight is the bordered height of src's panel.
func (m *Model) panelTotalHeight(src string) int {
	if box, ok := m.panelBoxFor(src); ok {
		return box.h
	}
	return m.selectAvailHeight()
}

// panelContentLinesWith is how many content lines each panel wants, excluding
// border: its update count, or 1 for a checking, errored, or up-to-date panel.
func (m *Model) panelContentLinesWith(ps []string, bySource map[string][]row) []int {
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

// buildColumnsNode turns the computed column flow into a Bloom Row of Columns,
// placing header above column 0 and animating each panel slot with a spring.
func buildColumnsNode(
	cols []column,
	header bloom.Child,
	render func(box panelBox) bloom.Child,
	slotID func(src string) bloom.ID,
) bloom.Child {
	if len(cols) == 0 {
		return header
	}
	colNodes := make([]bloom.Child, len(cols))
	for ci, col := range cols {
		slots := make([]bloom.Child, 0, len(col.boxes)+1)
		if ci == 0 && header != nil {
			slots = append(slots, bloom.Auto(header).ID(idHeader))
		}
		for _, box := range col.boxes {
			child := render(box)
			var slot bloom.SlotNode
			if box.src == logSrc {
				slot = bloom.Fill(child).Min(minLogBandH)
			} else {
				slot = bloom.Fixed(box.h, child)
			}
			if slotID != nil {
				slot = slot.ID(slotID(box.src)).Animate(anim.Spring(18, 1))
			}
			slots = append(slots, slot)
		}
		colNodes[ci] = bloom.Fill(bloom.Column(slots...))
	}
	if len(colNodes) == 1 {
		return colNodes[0]
	}
	return bloom.Row(colNodes...).Gap(colGap)
}
