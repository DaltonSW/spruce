package tui

import (
	"fmt"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/fx"
	"bloomfx.dev/bloom/key"
	"bloomfx.dev/bloom/on"
	tea "charm.land/bubbletea/v2"
)

// modalNoteWidth caps the width of confirm/consent modal text so wrapped notes
// stay readable on wide terminals.
const modalNoteWidth = 60

var modalAnimOpts = []anim.Option{
	anim.Duration(180 * time.Millisecond),
	anim.Ease(anim.OutCubic),
}

// modalLayer wraps body in a centered, dimmed-backdrop, drop-shadowed modal
// Bloom layer with Enter/Exit transitions and click-outside dismissal.
func (m *Model) modalLayer(id bloom.ID, title string, body bloom.Child) bloom.LayerNode {
	box := bloom.Box(modalBoxStyle, body).
		Edge(bloom.Top, bloom.Start, bloom.Text(" "+title+" ").Style(titleStyle))

	return bloom.Layer(box).
		ID(id).
		Modal().
		Margin(2).
		Backdrop(fx.Dim{Amount: 0.6}).
		Shadow(2, 1, fx.Dim{Amount: 0.7}).
		Enter(modalAnimOpts, fx.Slide{From: bloom.Bottom}, fx.Fade{}).
		Exit(modalAnimOpts, fx.Fade{}).
		On(on.ClickOutside(func() tea.Cmd {
			m.closeActiveModal()
			return nil
		}))
}

// modalButton builds a focusable, keyboard-pressable, clickable modal button.
func (m *Model) modalButton(id bloom.ID, label string, primary bool, action func() tea.Cmd) bloom.Child {
	st := buttonStyle
	hover := buttonHoverStyle
	if primary {
		st = buttonPrimaryStyle
		hover = buttonPrimaryHoverStyle
	}
	if m.focusMgr.Is(id) {
		st = buttonFocusedStyle
	}
	return bloom.Auto(
		bloom.Box(st, bloom.Text(label)).
			ID(id).
			Focusable().
			HoverStyle(hover).
			On(on.Press(action)),
	)
}

// planNoteNodes returns the Plan section nodes for review/install modals:
// either a calm feedback.Spinner while resolving or wrapped yellow warning
// notes.
func (m *Model) planNoteNodes() []bloom.Child {
	if m.planning {
		return []bloom.Child{
			bloom.Fixed(1, nil),
			bloom.Auto(m.planSpin),
		}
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
	maxW := min(modalNoteWidth, max(m.width-12, 24))
	out := []bloom.Child{bloom.Fixed(1, nil)}
	for _, n := range notes {
		for _, line := range wrapLines(n, maxW) {
			out = append(out, bloom.Auto(bloom.Text(line).Style(pinStyle)))
		}
	}
	return out
}

// reviewModalLayer builds the apply confirmation modal with per-backend counts,
// total download size, resolved plan notes, and clickable action buttons.
func (m *Model) reviewModalLayer() bloom.LayerNode {
	sel := m.selectionByBackend()

	var rows []bloom.Child
	total := 0
	var totalBytes int64
	for _, s := range m.panelSources() {
		ups := sel[s]
		if len(ups) == 0 {
			continue
		}
		n := 0
		var bytes int64
		for _, u := range ups {
			n += u.PackageCount()
			bytes += u.SizeBytes
		}
		total += n
		totalBytes += bytes
		line := fmt.Sprintf("%s  %s",
			padRight(m.sourceLabel(s), 12),
			padRight(fmt.Sprintf("%d package%s", n, plural(n)), 14))
		if bytes > 0 {
			line += dimStyle.Render(padLeft(formatBytes(bytes), 9))
		}
		rows = append(rows, bloom.Auto(bloom.Text(line).NoWrap()))
	}

	title := "Apply updates?"
	if m.dryRun {
		title += " · DRY RUN"
	}

	children := []bloom.Child{}
	if total == 0 {
		children = append(children, bloom.Auto(bloom.Text("Nothing selected.").Style(dimStyle)))
	} else {
		children = append(children, rows...)
		summary := fmt.Sprintf("%s across %d package manager%s",
			okStyle.Render(fmt.Sprintf("%d package%s", total, plural(total))),
			len(rows), plural(len(rows)))
		if totalBytes > 0 {
			summary += dimStyle.Render(sep + formatBytes(totalBytes) + " to download")
		}
		children = append(children, bloom.Fixed(1, nil), bloom.Auto(bloom.Text(summary).NoWrap()))
	}
	children = append(children, m.planNoteNodes()...)

	dryLabel := "dry-run: off"
	if m.dryRun {
		dryLabel = "dry-run: on"
	}
	actions := bloom.Row(
		m.modalButton(idBtnApply, "Apply", true, func() tea.Cmd {
			_, cmd := m.beginApply()
			return cmd
		}),
		m.modalButton(idBtnDryRun, dryLabel, false, func() tea.Cmd {
			m.dryRun = !m.dryRun
			return nil
		}),
		m.modalButton(idBtnCancel, "Cancel", false, func() tea.Cmd {
			m.closeActiveModal()
			return nil
		}),
	).Gap(1)

	children = append(children,
		bloom.Fixed(1, nil),
		bloom.Auto(actions),
		bloom.Fixed(1, nil),
		bloom.Auto(m.modalHelpBar),
	)

	return m.modalLayer(idModalReview, title, bloom.Column(children...)).Keys(
		key.Do(m.keys.Apply, func() tea.Cmd { _, cmd := m.beginApply(); return cmd }),
		key.Do(m.keys.DryRun, func() tea.Cmd { m.dryRun = !m.dryRun; return nil }),
		key.Do(m.keys.Back, func() tea.Cmd { m.closeActiveModal(); return nil }),
		key.Do(m.keys.Quit, m.handleQuit),
	)
}

// installModalLayer builds the single-package install confirmation modal.
func (m *Model) installModalLayer() bloom.LayerNode {
	title := "Install this package?"
	if m.dryRun {
		title += " · DRY RUN"
	}

	children := []bloom.Child{}
	if m.installTarget == nil {
		children = append(children, bloom.Auto(bloom.Text("Nothing selected.").Style(dimStyle)))
	} else {
		t := m.installTarget
		u := t.update
		line := fmt.Sprintf("%s  %s", padRight(m.sourceLabel(t.source), 12), u.DisplayName())
		children = append(children, bloom.Auto(bloom.Text(line).NoWrap()))
		ver := fmt.Sprintf("%s → %s", displayVersion(u.CurrentVersion), displayVersion(u.NewVersion))
		if u.SizeBytes > 0 {
			ver += sep + formatBytes(u.SizeBytes) + " to download"
		}
		children = append(children, bloom.Auto(bloom.Text(ver).Style(dimStyle)))
		if summary := memberSummary(u, 8); summary != "" {
			maxW := min(modalNoteWidth, max(m.width-12, 24))
			for _, ln := range wrapLines(summary, maxW) {
				children = append(children, bloom.Auto(bloom.Text(ln).Style(dimStyle)))
			}
		}
	}
	children = append(children, m.planNoteNodes()...)

	dryLabel := "dry-run: off"
	if m.dryRun {
		dryLabel = "dry-run: on"
	}
	actions := bloom.Row(
		m.modalButton(idBtnApply, "Install", true, func() tea.Cmd {
			_, cmd := m.beginApply()
			return cmd
		}),
		m.modalButton(idBtnDryRun, dryLabel, false, func() tea.Cmd {
			m.dryRun = !m.dryRun
			return nil
		}),
		m.modalButton(idBtnCancel, "Cancel", false, func() tea.Cmd {
			m.closeActiveModal()
			return nil
		}),
	).Gap(1)

	children = append(children,
		bloom.Fixed(1, nil),
		bloom.Auto(actions),
		bloom.Fixed(1, nil),
		bloom.Auto(m.modalHelpBar),
	)

	return m.modalLayer(idModalInstall, title, bloom.Column(children...)).Keys(
		key.Do(m.keys.Apply, func() tea.Cmd { _, cmd := m.beginApply(); return cmd }),
		key.Do(m.keys.DryRun, func() tea.Cmd { m.dryRun = !m.dryRun; return nil }),
		key.Do(m.keys.Back, func() tea.Cmd { m.closeActiveModal(); return nil }),
		key.Do(m.keys.Quit, m.handleQuit),
	)
}

// brewAskModalLayer offers to answer brew's per-install confirmations on the
// user's behalf — once, or permanently via config.
func (m *Model) brewAskModalLayer() bloom.LayerNode {
	actions := bloom.Row(
		m.modalButton(idBtnApply, "Yes, once", true, func() tea.Cmd {
			m.brewSkipAsk = true
			_, cmd := m.startApply()
			return cmd
		}),
		m.modalButton(idBtnAlways, "Always", false, func() tea.Cmd {
			m.brewSkipAsk = true
			m.cfg.BrewAutoConfirm = true
			_, cmd := m.startApply()
			return tea.Batch(cmd, saveConfigCmd(m.cfg))
		}),
		m.modalButton(idBtnCancel, "Cancel", false, func() tea.Cmd {
			m.closeActiveModal()
			return nil
		}),
	).Gap(1)

	body := bloom.Column(
		bloom.Auto(bloom.Text("Homebrew normally asks you to confirm each install or").Style(dimStyle)),
		bloom.Auto(bloom.Text("upgrade. You already reviewed this selection with spruce —").Style(dimStyle)),
		bloom.Auto(bloom.Text("should spruce answer yes on your behalf?").Style(dimStyle)),
		bloom.Fixed(1, nil),
		bloom.Auto(actions),
		bloom.Fixed(1, nil),
		bloom.Auto(m.modalHelpBar),
	)
	return m.modalLayer(idModalBrewAsk, "Homebrew wants to confirm installs", body).Keys(
		key.Do(m.keys.Apply, func() tea.Cmd {
			m.brewSkipAsk = true
			_, cmd := m.startApply()
			return cmd
		}),
		key.Do(m.keys.Always, func() tea.Cmd {
			m.brewSkipAsk = true
			m.cfg.BrewAutoConfirm = true
			_, cmd := m.startApply()
			return tea.Batch(cmd, saveConfigCmd(m.cfg))
		}),
		key.Do(m.keys.Back, func() tea.Cmd { m.closeActiveModal(); return nil }),
		key.Do(m.keys.Quit, m.handleQuit),
	)
}

// manageBackendsModalLayer lists every detected backend with its ignored state,
// allowing both keyboard and click toggling.
func (m *Model) manageBackendsModalLayer() bloom.LayerNode {
	children := []bloom.Child{
		bloom.Auto(bloom.Text("Ignored backends are never checked and never get a panel.").Style(dimStyle)),
		bloom.Fixed(1, nil),
	}
	if len(m.allNames) == 0 {
		children = append(children, bloom.Auto(bloom.Text("No backends detected.").Style(dimStyle)))
	}
	for i, name := range m.allNames {
		idx, backendName := i, name
		cursor := "  "
		if idx == m.manageCursor {
			cursor = renderedCursor
		}
		mark := "[ ] "
		status := ""
		if m.cfg.IsIgnored(backendName) {
			mark = "[x] "
			status = dimStyle.Render(" (ignored)")
		}
		line := cursor + mark + m.sourceLabel(backendName) + status
		children = append(children, bloom.Auto(
			bloom.Text(line).NoWrap().HoverStyle(rowHoverStyle).On(on.Click(func() tea.Cmd {
				m.manageCursor = idx
				return m.toggleIgnored(backendName)
			})),
		))
	}

	actions := bloom.Row(
		m.modalButton(idBtnClose, "Done", true, func() tea.Cmd {
			m.closeActiveModal()
			return nil
		}),
	)

	children = append(children,
		bloom.Fixed(1, nil),
		bloom.Auto(actions),
		bloom.Fixed(1, nil),
		bloom.Auto(m.modalHelpBar),
	)

	return m.modalLayer(idModalManage, "Manage backends", bloom.Column(children...)).Keys(
		key.Do(m.keys.Up, func() tea.Cmd {
			if m.manageCursor > 0 {
				m.manageCursor--
			}
			return nil
		}),
		key.Do(m.keys.Down, func() tea.Cmd {
			if m.manageCursor < len(m.allNames)-1 {
				m.manageCursor++
			}
			return nil
		}),
		key.Do(m.keys.Toggle, func() tea.Cmd {
			if m.manageCursor >= 0 && m.manageCursor < len(m.allNames) {
				return m.toggleIgnored(m.allNames[m.manageCursor])
			}
			return nil
		}),
		key.Do(m.keys.Back, func() tea.Cmd { m.closeActiveModal(); return nil }),
		key.Do(m.keys.Quit, m.handleQuit),
	)
}
