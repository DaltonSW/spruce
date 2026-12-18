package tui

import (
	"fmt"

	"charm.land/lipgloss/v2"
)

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
