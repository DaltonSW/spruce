// Package tui implements the Bubble Tea (v2) + Bloom front-end. It depends only
// on core.Backend + the backend registry, never on any specific package manager.
package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"bloomfx.dev/bloom"
	"bloomfx.dev/bloom/anim"
	"bloomfx.dev/bloom/key"
	"bloomfx.dev/bloom/style"
	"bloomfx.dev/petals/feedback"
	"bloomfx.dev/petals/feedback/toast"
	"bloomfx.dev/petals/help"
	"bloomfx.dev/petals/nav"
	tea "charm.land/bubbletea/v2"

	"go.dalton.dog/spruce/internal/config"
	"go.dalton.dog/spruce/internal/core"
)

// Stable bloom node IDs for focus, layout animation, scrollbars, and tests.
const (
	idApp         bloom.ID = "app"
	idSelecting   bloom.ID = "selecting"
	idApplying    bloom.ID = "applying"
	idHeader      bloom.ID = "header"
	idActivityLog bloom.ID = "activity-log"

	idModalReview  bloom.ID = "modal-review"
	idModalInstall bloom.ID = "modal-install"
	idModalBrewAsk bloom.ID = "modal-brew-ask"
	idModalManage  bloom.ID = "modal-manage"

	idBtnApply  bloom.ID = "btn-apply"
	idBtnAlways bloom.ID = "btn-always"
	idBtnDryRun bloom.ID = "btn-dry-run"
	idBtnCancel bloom.ID = "btn-cancel"
	idBtnClose  bloom.ID = "btn-close"

	idStatusDryRun    bloom.ID = "status-dry-run"
	idStatusLogFilter bloom.ID = "status-log-filter"
)

func panelID(src string) bloom.ID          { return bloom.ID("panel/" + src) }
func panelSlotID(src string) bloom.ID      { return bloom.ID("slot/" + src) }
func panelListID(src string) bloom.ID      { return bloom.ID("list/" + src) }
func applyPanelSlotID(src string) bloom.ID { return bloom.ID("apply-slot/" + src) }
func applyListID(src string) bloom.ID      { return bloom.ID("apply-list/" + src) }

type state int

const (
	stateDiscovering state = iota
	stateSelecting
	stateReviewing
	stateConfirmInstall
	stateBrewAsk
	stateManageBackends
	stateApplying
	stateDone
)

// row is one selectable line in the Selecting list.
type row struct {
	source string
	update core.Update
}

// srcState tracks live progress for one backend during Applying.
type srcState struct {
	phase       string
	status      string // transaction-wide phase label (EventStatus)
	item        string
	anchor      string // last item that's in the selection; holds the scroll while a dependency is active
	done        int
	fraction    float64            // 0–1 progress for the current item, if reported
	pkgFrac     map[string]float64 // monotonic per-package progress, by name
	failed      bool               // fatal, backend-wide error (no specific item)
	finished    bool
	errText     string
	failedItems map[string]bool // items that errored while the backend kept going
	seen        map[string]bool // names that have been the active item
	doneItems   map[string]bool // items a backend named in EventItemDone

	// Staged backends (PackageKit) fetch everything before installing anything.
	stage         core.Stage
	dlFrac        map[string]float64 // download-stage progress by name; nil if never staged
	downloading   map[string]bool    // items currently mid-download (0 < dlFrac < 1)
	dlSeq         map[string]int     // first-seen download order for stable active-band placement
	dlSeqNext     int
	overall       float64 // whole-transaction progress from EventOverall
	hasOverall    bool
	indeterminate bool          // true when EventOverall reports unknown progress (e.g. post-install hooks)
	remaining     time.Duration // backend's own time-left estimate; 0 = unknown
	logs          []string      // tail of this backend's raw output

	scrollOffset int // persisted viewport offset for the apply panel's bloom.List

	started     time.Time
	statusSince time.Time // when st.status last changed
	finishedAt  time.Time // freezes the elapsed timer

	// Bloom feedback petals driving this panel's live bars and phase spinner.
	bar        *feedback.Progress
	barStarted bool
	rowBars    map[string]*feedback.Progress
	rowStatus  map[string]pkgStat
	statusSpin *feedback.Spinner
}

// ensureOverallBar returns this backend's overall feedback.Progress bar,
// creating it lazily (e.g. for unit tests that construct srcState directly).
func (st *srcState) ensureOverallBar(met *feedback.Metronome) *feedback.Progress {
	if st.bar == nil {
		st.bar = feedback.NewProgress().
			StylesFunc(spruceOverallBarStyles).
			Readouts(feedback.Percent)
		if met != nil {
			st.bar.Metronome(met)
		}
	}
	return st.bar
}

// ensureStatusSpin returns this backend's phase spinner (for "preparing…" and
// indeterminate hook phases), creating it lazily when needed.
func (st *srcState) ensureStatusSpin(met *feedback.Metronome) *feedback.Spinner {
	if st.statusSpin == nil {
		st.statusSpin = feedback.NewSpinner("preparing…").
			StylesFunc(spruceDotsSpinnerStyles)
		if met != nil {
			st.statusSpin.Metronome(met)
		}
	}
	return st.statusSpin
}

// rowBarFor returns the per-package feedback.Progress bar for name, updating
// its status style and target value without rebuilding styles unnecessarily.
// Pass w == 0 outside layout so width is only applied once the panel width is
// known.
func (st *srcState) rowBarFor(name string, status pkgStat, frac float64, w int, met *feedback.Metronome) (*feedback.Progress, tea.Cmd) {
	if st.rowBars == nil {
		st.rowBars = map[string]*feedback.Progress{}
		st.rowStatus = map[string]pkgStat{}
	}
	p, ok := st.rowBars[name]
	if !ok {
		stCopy := status
		p = feedback.NewProgress().
			Readouts(0).
			StylesFunc(func(sc style.Scope) feedback.ProgressStyles {
				return spruceRowBarStyles(sc, stCopy)
			})
		if w > 0 {
			p.Width(w)
		}
		if met != nil {
			p.Metronome(met)
		}
		p.Set(clamp01(frac))
		st.rowBars[name] = p
		st.rowStatus[name] = status
		if status == statActive {
			return p, p.Start()
		}
		return p, nil
	}
	if w > 0 {
		p.Width(w)
	}
	var cmds []tea.Cmd
	if st.rowStatus[name] != status {
		stCopy := status
		p.StylesFunc(func(sc style.Scope) feedback.ProgressStyles {
			return spruceRowBarStyles(sc, stCopy)
		})
		st.rowStatus[name] = status
		if status == statActive {
			cmds = append(cmds, p.Start())
		}
	}
	target := clamp01(frac)
	if status == statDone {
		p.Set(1)
	} else if target != p.Value() {
		cmds = append(cmds, p.To(target))
	}
	return p, tea.Batch(cmds...)
}

// syncFeedback updates this backend's overall progress bar, per-row bars, and
// phase spinner to match its latest state.
func (st *srcState) syncFeedback(pkgs []core.Update, met *feedback.Metronome) tea.Cmd {
	var cmds []tea.Cmd
	bar := st.ensureOverallBar(met)
	spin := st.ensureStatusSpin(met)

	if st.finished || st.failed {
		if st.failed {
			spin.Finish(feedback.Failed)
		} else {
			spin.Finish(feedback.Succeeded)
			bar.Total(1).Set(1)
		}
		for i, u := range pkgs {
			status := pkgRowStatus(i, u.Name, st)
			_, cmd := st.rowBarFor(u.Name, status, rowFraction(status, u.Name, st), 0, met)
			cmds = append(cmds, cmd)
		}
		return tea.Batch(cmds...)
	}

	frac := applyOverallFraction(pkgs, st)
	preparing := st.item == "" && st.done == 0 && frac == 0
	if st.indeterminate || preparing {
		if bar.Known() {
			bar.Total(0).Readouts(0)
		}
		if !st.barStarted {
			st.barStarted = true
			cmds = append(cmds, bar.Start())
		}
		label := st.status
		if label == "" {
			if st.indeterminate {
				label = "working…"
			} else {
				label = "preparing…"
			}
		}
		spin.Label(label)
		if !spin.Spinning() {
			cmds = append(cmds, spin.Start())
		}
	} else {
		if !bar.Known() {
			bar.Total(1).Readouts(feedback.Percent)
		}
		if !st.barStarted {
			st.barStarted = true
			cmds = append(cmds, bar.Start())
		}
		if f := clamp01(frac); f != bar.Value() {
			cmds = append(cmds, bar.To(f))
		}
		if spin.Spinning() {
			spin.Finish(feedback.Running)
		}
	}

	for i, u := range pkgs {
		status := pkgRowStatus(i, u.Name, st)
		if status == statActive || st.rowBars[u.Name] != nil {
			_, cmd := st.rowBarFor(u.Name, status, rowFraction(status, u.Name, st), 0, met)
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// updateFeedback forwards msg to every feedback petal owned by this backend.
func (st *srcState) updateFeedback(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	if st.bar != nil {
		if cmd, ok := st.bar.Update(msg); ok {
			cmds = append(cmds, cmd)
		}
	}
	if st.statusSpin != nil {
		if cmd, ok := st.statusSpin.Update(msg); ok {
			cmds = append(cmds, cmd)
		}
	}
	// Any row bar may still be springing, but only active ones glint on beats.
	all := false
	switch msg.(type) {
	case anim.FrameMsg, tea.FocusMsg, tea.BlurMsg:
		all = true
	}
	for name, rb := range st.rowBars {
		if !all && st.rowStatus[name] != statActive {
			continue
		}
		if cmd, ok := rb.Update(msg); ok {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// elapsed is how long this backend has been (or was) applying. Zero before the
// first event; frozen once finished.
func (st *srcState) elapsed() time.Duration {
	if st.started.IsZero() {
		return 0
	}
	if !st.finishedAt.IsZero() {
		return st.finishedAt.Sub(st.started)
	}
	return time.Since(st.started)
}

// statusElapsed is how long the current transaction-wide status has been active.
func (st *srcState) statusElapsed() time.Duration {
	if st.statusSince.IsZero() {
		return 0
	}
	if !st.finishedAt.IsZero() {
		return st.finishedAt.Sub(st.statusSince)
	}
	return time.Since(st.statusSince)
}

// markSeen records that name has been the active item, so the apply view can
// mark it done once a later package takes over — needed for PackageKit, which
// never emits EventItemDone.
func (st *srcState) markSeen(name string) {
	if name == "" {
		return
	}
	if st.seen == nil {
		st.seen = map[string]bool{}
	}
	st.seen[name] = true
}

// noteDownload records download-stage progress for name, kept monotonic.
// Downloading doesn't count as seen: the package isn't applied yet.
func (st *srcState) noteDownload(name string, frac float64) {
	if st.dlFrac == nil {
		st.dlFrac = map[string]float64{}
	}
	if st.dlSeq == nil {
		st.dlSeq = map[string]int{}
	}
	if _, seen := st.dlSeq[name]; !seen {
		st.dlSeqNext++
		st.dlSeq[name] = st.dlSeqNext
	}
	if frac >= st.dlFrac[name] {
		st.dlFrac[name] = frac
	}
}

func (st *srcState) setDownloading(name string, active bool) {
	if name == "" {
		return
	}
	if active {
		if st.downloading == nil {
			st.downloading = map[string]bool{}
		}
		st.downloading[name] = true
		return
	}
	delete(st.downloading, name)
}

// isDownloading reports whether name is currently transferring bytes during a
// staged backend's download phase. Multiple items may be downloading at once
// (e.g. dnf5 parallel downloads).
func (st *srcState) isDownloading(name string) bool {
	if st == nil || st.stage != core.StageDownload || st.finished || st.failed {
		return false
	}
	if st.downloading[name] {
		return true
	}
	return st.item == name && st.dlFrac[name] < 1
}

// downloaded is name's real download fraction; once the install stage starts
// every fetch is over, so anything recorded counts as complete.
func (st *srcState) downloaded(name string) float64 {
	f, ok := st.dlFrac[name]
	if ok && st.stage == core.StageInstall {
		return 1
	}
	return clamp01(f)
}

// appendLog keeps a bounded tail of the backend's output for its panel.
func (st *srcState) appendLog(line string) {
	const max = 200
	st.logs = append(st.logs, line)
	if len(st.logs) > max {
		st.logs = st.logs[len(st.logs)-max:]
	}
}

// logEntry is one line in the activity log. isError marks EventError lines so
// the failures-only filter needn't guess from the rendered "✗ " prefix.
type logEntry struct {
	source  string
	text    string
	isError bool
}

const maxGlobalLogLines = 1000

// Model is the whole application state. Methods take pointer receivers so
// bloom's Root, Focus, and mouse handlers always mutate the live model.
type Model struct {
	ctx    context.Context
	cancel context.CancelFunc

	ui       *bloom.Root
	focusMgr bloom.Focus

	state         state
	width, height int

	keys keyMap

	// Discovery results, keyed for Apply routing.
	byName map[string]core.Backend
	errs   map[string]string // backend name -> Check error

	// Selecting. Each backend ("source") gets its own always-visible panel.
	rows       []row
	discovered []string        // detected, non-ignored backends, in Available() order
	checking   map[string]bool // backends whose Check() hasn't returned yet
	checkGen   map[string]int  // per-backend check generation; drops stale in-flight results
	selected   map[string]bool // keyed by Update.ID()
	focus      int             // index into panels()
	// checkWait names a backend whose in-flight Check blocked a review/install,
	// shown in the status line (and as a toast) until cleared.
	checkWait string

	// Per-backend cursor and scroll offset for bloom.List panels.
	cursors map[string]int
	offsets map[string]int

	// allNames is every detected backend, ignored or not, for the
	// manage-backends screen. manageCursor indexes into it.
	allNames     []string
	manageCursor int

	// installTarget is the single package for stateConfirmInstall, independent
	// of m.selected.
	installTarget *row

	cfg config.Config
	// brewSkipAsk is session-only consent to suppress brew's ask-mode prompts,
	// so later applies in the same run don't ask again.
	brewSkipAsk bool
	// brewAskReturn is the state stateBrewAsk falls back to on cancel.
	brewAskReturn state

	// Reviewing / ConfirmInstall
	// plans holds the resolved Plan per backend for the current confirm screen,
	// reused as Apply's input so each backend is planned once. planning is true
	// while resolvePlansCmd is in flight; planSeq invalidates stale responses
	// and planCancel aborts the in-flight resolution on cancel.
	plans      map[string]core.Plan
	planning   bool
	planSeq    int
	planCancel context.CancelFunc
	// planCache memoizes single-package plans by Update.ID() so re-opening an
	// install-one modal skips the brew dry-run. Cleared on restartChecks so
	// versions can't go stale.
	planCache map[string]core.Plan

	// Applying
	applyCh    <-chan core.ProgressEvent
	cancelling bool // Ctrl+C pressed during Apply; waiting briefly for cleanup
	progress   map[string]*srcState
	// applying is the exact selection handed to this apply run, read instead
	// of m.selected so a single-package install shows only that package.
	applying map[string][]core.Update

	// Activity log state backed by bloom.Viewport + bloom.Buffer.
	globalLog       []logEntry
	logBuf          *bloom.Buffer
	logErrBuf       *bloom.Buffer
	logPos          bloom.ViewportPos
	logFailuresOnly bool

	// Transient toast notifications backed by bloomfx.dev/petals/feedback/toast.
	toasts     *toast.Stack
	rescanning bool

	// Context-aware footer bars, status bar, and searchable ? keybindings
	// overlay backed by bloomfx.dev/petals/help and bloomfx.dev/petals/nav.
	statusBar    *nav.StatusBar
	helpBar      *help.Bar
	modalHelpBar *help.Bar
	helpOverlay  *help.Overlay

	// Flags from the CLI.
	autoYes          bool // -y
	autoApplyPending bool // one-shot -y trigger for the initial startup check
	demo             bool // --demo
	dryRun           bool // --dry-run
	version          string

	// updateVer is the launch-time release check result; nil until it returns.
	updateVer *versionResult

	// Shared metronome and feedback spinners driving all loading indicators.
	metronome       *feedback.Metronome
	discoverSpin    *feedback.Spinner
	checkingSpin    *feedback.Spinner
	badgeSpin       *feedback.Spinner
	panelCheckSpins map[string]*feedback.Spinner
	planSpin        *feedback.Spinner
	applySpin       *feedback.Spinner
	cancelSpin      *feedback.Spinner
	rowSpin         *feedback.Spinner

	borderLoop anim.Sequence // keeps frames coming for the header card's comet

	// Frame limiter for Applying; see limitFrame.
	lastView    tea.View
	lastDraw    time.Time
	nextDraw    time.Time // earliest next background redraw
	skipDraw    bool
	drawPending bool
}

// applyFrameGap is the least time between background redraws while Applying.
const applyFrameGap = time.Second / 20

// drawMsg draws the state left over from redraws that limitFrame skipped.
type drawMsg struct{}

// limitFrame decides whether the View after msg can reuse the last frame.
// Bubble Tea calls View per message, and progress events and animation ticks
// arrive far faster than frames can be drawn. Input always redraws at once.
func (m *Model) limitFrame(msg tea.Msg) tea.Cmd {
	m.skipDraw = false
	switch msg.(type) {
	case drawMsg:
		m.drawPending = false
	case tea.KeyMsg, tea.MouseClickMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg,
		tea.WindowSizeMsg, tea.ColorProfileMsg:
		return nil
	}
	wait := time.Until(m.nextDraw)
	if m.state != stateApplying || wait <= 0 {
		return nil
	}
	m.skipDraw = true
	if m.drawPending {
		return nil
	}
	m.drawPending = true
	return tea.Tick(wait, func(time.Time) tea.Msg { return drawMsg{} })
}

// Options carries the CLI flags that shape a run.
type Options struct {
	AutoYes bool
	Demo    bool
	DryRun  bool
	// Version is the build-time version stamp, checked against GitHub's latest
	// release on launch.
	Version string
	// Config is the persisted preferences; the zero value is fine.
	Config config.Config
}

// New builds the initial model. ctx is cancelled when the user quits, which
// aborts any in-flight backend work.
func New(ctx context.Context, cancel context.CancelFunc, opts Options) *Model {
	met := feedback.NewMetronome()
	m := &Model{
		ctx:              ctx,
		cancel:           cancel,
		state:            stateDiscovering,
		keys:             defaultKeys(),
		byName:           map[string]core.Backend{},
		errs:             map[string]string{},
		checking:         map[string]bool{},
		checkGen:         map[string]int{},
		selected:         map[string]bool{},
		cursors:          map[string]int{},
		offsets:          map[string]int{},
		progress:         map[string]*srcState{},
		planCache:        map[string]core.Plan{},
		panelCheckSpins:  map[string]*feedback.Spinner{},
		logBuf:           bloom.NewBuffer(""),
		logErrBuf:        bloom.NewBuffer(""),
		logPos:           bloom.ViewportEnd,
		autoYes:          opts.AutoYes,
		autoApplyPending: opts.AutoYes,
		demo:             opts.Demo,
		dryRun:           opts.DryRun,
		version:          opts.Version,
		cfg:              opts.Config,
		metronome:        met,
		borderLoop:       anim.NewLoop(cometLap, anim.FPS(30)),
	}
	m.discoverSpin = feedback.NewSpinner("Looking for available package managers…").
		StylesFunc(spruceDotsSpinnerStyles).
		Metronome(met)
	m.checkingSpin = feedback.NewSpinner("checking…").
		StylesFunc(spruceDotsSpinnerStyles).
		Metronome(met)
	m.badgeSpin = feedback.NewSpinner("").
		StylesFunc(spruceDotsSpinnerStyles).
		Metronome(met)
	m.planSpin = feedback.NewSpinner("resolving dependencies…").
		StylesFunc(spruceDotsSpinnerStyles).
		ShowElapsed(3 * time.Second).
		SlowAfter(15 * time.Second).
		Metronome(met)
	m.applySpin = feedback.NewSpinner("applying").
		StylesFunc(spruceDotsSpinnerStyles).
		Metronome(met)
	m.cancelSpin = feedback.NewSpinner("cancelling…").
		StylesFunc(spruceWarningSpinnerStyles).
		Metronome(met)
	m.rowSpin = feedback.NewSpinner("").
		StylesFunc(spruceBrailleSpinnerStyles).
		Metronome(met)

	fk := bloom.DefaultFocusKeyMap()
	fk.Next = fk.Next.WithSecondary().WithOrder(8)
	fk.Prev = fk.Prev.WithSecondary().WithOrder(8)
	fk.Press = fk.Press.WithHelp("enter").WithOrder(-1).WithWeight(3)

	m.ui = bloom.New(
		bloom.WithTheme(spruceTheme()),
		bloom.WithFocus(&m.focusMgr),
		bloom.WithFocusKeys(fk),
		bloom.WithTooltips(bloom.Tooltips{
			Delay: 350 * time.Millisecond,
			Warm:  400 * time.Millisecond,
		}),
	)
	m.toasts = toast.New(m.ui).
		Position(bloom.End, bloom.Start).
		Margin(1).
		Focus(&m.focusMgr).
		Variant(toast.Card)
	m.statusBar = nav.NewStatusBar().
		StylesFunc(spruceStatusBarStyles)
	m.helpBar = help.NewBar(m.ui).
		StylesFunc(spruceHelpBarStyles).
		Annotate(m.annotateHint)
	m.modalHelpBar = help.NewBar(m.ui).
		StylesFunc(spruceModalHelpBarStyles).
		Annotate(m.annotateHint)
	m.helpOverlay = help.NewOverlay(m.ui).
		StylesFunc(spruceHelpOverlayStyles).
		Annotate(m.annotateHint).
		ScopeName(m.helpScopeName)
	return m
}

// panelCheckSpinner returns the per-backend checking spinner, creating it
// lazily if needed (e.g. in tests that flip m.checking directly).
func (m *Model) panelCheckSpinner(src string) *feedback.Spinner {
	if m.panelCheckSpins == nil {
		m.panelCheckSpins = map[string]*feedback.Spinner{}
	}
	if sp, ok := m.panelCheckSpins[src]; ok {
		return sp
	}
	sp := feedback.NewSpinner("checking for updates…").
		StylesFunc(spruceDotsSpinnerStyles).
		ShowElapsed(5 * time.Second).
		SlowAfter(20 * time.Second)
	if m.metronome != nil {
		sp.Metronome(m.metronome)
	}
	m.panelCheckSpins[src] = sp
	return sp
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		m.ui.Init(),
		availableCmd(m.demo),
		checkVersionCmd(m.ctx, m.version),
		m.discoverSpin.Start(),
	)
}

// borderAnimating reports whether the header card's comet border is running.
func (m *Model) borderAnimating() bool {
	return len(m.checking) > 0 || m.state == stateApplying
}

// notifyInfo shows an informational toast notification.
func (m *Model) notifyInfo(text string) tea.Cmd {
	if m.toasts == nil {
		return nil
	}
	return m.toasts.Show(toast.Info(text))
}

// notifySuccess shows a success toast notification.
func (m *Model) notifySuccess(text string) tea.Cmd {
	if m.toasts == nil {
		return nil
	}
	return m.toasts.Show(toast.Success(text))
}

// notifyWarning shows a warning toast notification.
func (m *Model) notifyWarning(text string) tea.Cmd {
	if m.toasts == nil {
		return nil
	}
	return m.toasts.Show(toast.Warning(text))
}

// updateFeedback advances all feedback spinners, progress bars, and toasts.
func (m *Model) updateFeedback(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for _, sp := range []*feedback.Spinner{
		m.discoverSpin, m.checkingSpin, m.badgeSpin,
		m.planSpin, m.applySpin, m.cancelSpin, m.rowSpin,
	} {
		if sp != nil {
			if cmd, ok := sp.Update(msg); ok {
				cmds = append(cmds, cmd)
			}
		}
	}
	for _, sp := range m.panelCheckSpins {
		if sp != nil {
			if cmd, ok := sp.Update(msg); ok {
				cmds = append(cmds, cmd)
			}
		}
	}
	for _, st := range m.progress {
		if st != nil {
			cmds = append(cmds, st.updateFeedback(msg))
		}
	}
	if m.toasts != nil {
		if cmd, ok := m.toasts.Update(msg); ok {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{m.limitFrame(msg)}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.syncAllPanels()

	case tea.ColorProfileMsg:
		if m.ui != nil {
			if depth := style.DepthOf(msg.Profile); depth != m.ui.Theme().Depth() {
				m.ui.SetTheme(spruceThemeFor(depth))
			}
		}

	case tea.KeyPressMsg:
		if m.state == stateSelecting {
			m.checkWait = ""
		}
		if m.ui != nil && m.ui.Frame() == nil {
			m.renderCurrentView()
		}

	case bloom.CopyMsg:
		if len(msg.Text) > 0 {
			cmds = append(cmds, m.notifySuccess(fmt.Sprintf("Copied %d characters", len(msg.Text))))
		}

	case availableMsg:
		_, cmd := m.onAvailable(msg)
		cmds = append(cmds, cmd)

	case checkStreamMsg:
		cmds = append(cmds, waitForCheck(msg.ch))

	case checkedMsg:
		_, cmd := m.onChecked(msg)
		cmds = append(cmds, cmd)

	case checkDoneMsg:
		_, cmd := m.onCheckDone()
		cmds = append(cmds, cmd)

	case applyReadyMsg:
		m.applyCh = msg.ch
		cmds = append(cmds, waitForEvent(m.applyCh))

	case applyEventMsg:
		cmds = append(cmds, m.applyEvent(msg.ev), waitForEvent(m.applyCh))

	case applyDoneMsg:
		if m.cancelling {
			return m, tea.Quit
		}
		m.state = stateDone
		if m.applySpin != nil {
			m.applySpin.Finish(feedback.Succeeded)
		}
		if m.rowSpin != nil {
			m.rowSpin.Finish(feedback.Succeeded)
		}
		if m.cancelSpin != nil {
			m.cancelSpin.Finish(feedback.Canceled)
		}
		for _, st := range m.progress {
			if st == nil {
				continue
			}
			st.indeterminate = false
			if st.statusSpin != nil && st.statusSpin.Spinning() {
				st.statusSpin.Finish(feedback.Succeeded)
			}
			if st.bar != nil && !st.bar.Known() {
				st.bar.Total(1).Set(1)
			}
		}

	case cancelTimeoutMsg:
		if m.cancelling {
			return m, tea.Quit
		}

	case plansResolvedMsg:
		_, cmd := m.onPlansResolved(msg)
		cmds = append(cmds, cmd)

	case versionCheckedMsg:
		m.updateVer = &msg.result
	}

	// Keep the border comet animation aligned with live checking/applying work.
	if m.borderAnimating() {
		if !m.borderLoop.Animating() {
			cmds = append(cmds, m.borderLoop.Loop())
		}
	} else if m.borderLoop.Animating() {
		m.borderLoop.Stop()
	}

	// Drive bloom animations, feedback petals (spinners, progress bars, toasts),
	// help overlay paste handling, and Root (key routing, layout animation,
	// tooltips, hover, mouse handlers).
	cmds = append(cmds, anim.Update(msg, &m.borderLoop))
	cmds = append(cmds, m.updateFeedback(msg))
	if m.helpOverlay != nil {
		if cmd, used := m.helpOverlay.Update(msg, m.ui.Frame()); used {
			cmds = append(cmds, cmd)
		}
	}
	if m.ui != nil {
		cmds = append(cmds, m.ui.Update(msg))
	}

	// Keep m.focus aligned if a mouse click or key focused a panel via WithFocus.
	m.syncFocusFromMgr()

	return m, tea.Batch(cmds...)
}

// syncFocusFromMgr mirrors bloom.Focus back into m.focus when on Selecting.
func (m *Model) syncFocusFromMgr() {
	if m.state != stateSelecting {
		return
	}
	cur := m.focusMgr.Current()
	if cur == "" {
		return
	}
	for i, src := range m.panels() {
		if panelID(src) == cur {
			m.focus = i
			return
		}
	}
}

// pushModalFocus confines bloom.Focus to modalID and optionally focuses defID.
func (m *Model) pushModalFocus(modalID, defID bloom.ID) {
	m.focusMgr.Push(modalID)
	if defID != "" {
		m.focusMgr.Set(defID)
	}
}

// popModalFocus leaves the current modal scope and restores panel focus.
func (m *Model) popModalFocus() {
	if m.focusMgr.Scope() != "" {
		m.focusMgr.Pop()
	}
	if src := m.focusedSource(); src != "" && m.state == stateSelecting {
		m.focusMgr.Set(panelID(src))
	}
}

// closeActiveModal dismisses whichever modal state is open (used by Esc and
// clicking outside a modal layer).
func (m *Model) closeActiveModal() {
	switch m.state {
	case stateReviewing:
		m.cancelPlanning()
		m.plans = nil
		m.state = stateSelecting
		m.popModalFocus()
	case stateConfirmInstall:
		m.cancelPlanning()
		m.plans = nil
		m.installTarget = nil
		m.state = stateSelecting
		m.popModalFocus()
	case stateBrewAsk:
		m.state = m.brewAskReturn
		m.popModalFocus()
	case stateManageBackends:
		m.state = stateSelecting
		m.popModalFocus()
	}
}

// onPlansResolved stores the resolved plans and derives the apply selection.
// If the user already committed to apply (-y, or Apply pressed before planning
// finished), it launches the apply now.
func (m *Model) onPlansResolved(msg plansResolvedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.planSeq {
		return m, nil
	}
	if m.planCancel != nil {
		m.planCancel()
		m.planCancel = nil
	}
	m.plans = msg.plans
	m.planning = false
	if m.planSpin != nil {
		m.planSpin.Finish(feedback.Succeeded)
	}
	m.stampBrewConsent()
	m.applying = map[string][]core.Update{}
	for name, p := range m.plans {
		m.applying[name] = p.Selected
		// Cache successful single-package plans so re-opening that install-one
		// modal skips the brew dry-run, without caching transient Plan errors.
		if len(p.Selected) == 1 && !msg.planErrs[name] {
			m.planCache[p.Selected[0].ID()] = p
		}
	}
	if m.state == stateApplying && m.applyCh == nil {
		seedCmd := m.seedApplyProgress()
		return m, tea.Batch(startApplyCmd(m.ctx, m.plans, m.byName, m.dryRun), seedCmd, m.startApplySpinners())
	}
	return m, nil
}

// beginApply is the single choke point for every apply action. It gates on
// brew's ask-mode consent before handing off to startApply.
func (m *Model) beginApply() (tea.Model, tea.Cmd) {
	if m.needsBrewAsk() {
		m.brewAskReturn = m.state
		m.state = stateBrewAsk
		m.pushModalFocus(idModalBrewAsk, idBtnApply)
		return m, nil
	}
	return m.startApply()
}

// needsBrewAsk reports whether the pending selection includes brew and the
// user hasn't consented (this run or via config) to suppress its ask-mode
// prompts.
func (m *Model) needsBrewAsk() bool {
	if m.demo || m.dryRun || m.autoYes || m.brewSkipAsk || m.cfg.BrewAutoConfirm {
		return false
	}
	if m.installTarget != nil {
		return m.installTarget.source == "brew"
	}
	return len(m.selectionByBackend()["brew"]) > 0
}

// startApply transitions into Applying. When plans are still resolving it
// parks there and lets onPlansResolved launch the run.
func (m *Model) startApply() (tea.Model, tea.Cmd) {
	m.applying = m.pendingApplySelection()
	m.state = stateApplying
	m.installTarget = nil
	for m.focusMgr.Scope() != "" {
		m.focusMgr.Pop()
	}
	m.stampBrewConsent()
	if m.planning {
		return m, m.startApplySpinners()
	}
	seedCmd := m.seedApplyProgress()
	return m, tea.Batch(startApplyCmd(m.ctx, m.plans, m.byName, m.dryRun), seedCmd, m.startApplySpinners())
}

// startApplySpinners starts the shared Applying status and active-row spinners.
func (m *Model) startApplySpinners() tea.Cmd {
	var cmds []tea.Cmd
	if m.applySpin != nil {
		cmds = append(cmds, m.applySpin.Start())
	}
	if m.rowSpin != nil {
		cmds = append(cmds, m.rowSpin.Start())
	}
	return tea.Batch(cmds...)
}

// pendingApplySelection mirrors the selection startPlanning was called with
// for the current screen, for use before the resolved Plan is back.
func (m *Model) pendingApplySelection() map[string][]core.Update {
	if m.installTarget != nil {
		u := m.installTarget.update
		u.Pinned = false
		return map[string][]core.Update{m.installTarget.source: {u}}
	}
	return m.selectionByBackend()
}

// stampBrewConsent records on the brew plan whether spruce may suppress its
// ask-mode prompts. A no-op until resolved; onPlansResolved calls it again.
func (m *Model) stampBrewConsent() {
	p, ok := m.plans["brew"]
	if !ok {
		return
	}
	p.AutoConfirmPrompts = m.autoYes || m.brewSkipAsk || m.cfg.BrewAutoConfirm
	m.plans["brew"] = p
}

// seedApplyProgress stamps every backend's start time now, so the elapsed
// timer includes silent prep (dnf5's depsolve can run many seconds before its
// first event). applyEvent won't reset an already-started clock.
func (m *Model) seedApplyProgress() tea.Cmd {
	var cmds []tea.Cmd
	for name, p := range m.plans {
		if len(p.Selected) == 0 {
			continue
		}
		if m.progress[name] == nil {
			m.progress[name] = &srcState{started: time.Now(), status: "preparing…"}
		}
		cmds = append(cmds, m.progress[name].syncFeedback(p.Selected, m.metronome))
	}
	return tea.Batch(cmds...)
}

// handleCancel runs on ctrl+c (Priority). If text is selected, it copies
// instead of quitting; during an active apply it cancels and waits briefly
// for cleanup before force-quitting on a second press.
func (m *Model) handleCancel() tea.Cmd {
	if m.ui != nil {
		if cmd := m.ui.CopySelection(); cmd != nil {
			return cmd
		}
	}
	m.cancel()
	if m.state == stateApplying && m.applyCh != nil && !m.cancelling {
		m.cancelling = true
		var cancelCmd tea.Cmd
		if m.cancelSpin != nil {
			cancelCmd = m.cancelSpin.Start()
		}
		return tea.Batch(
			cancelCmd,
			tea.Tick(3*time.Second, func(time.Time) tea.Msg { return cancelTimeoutMsg{} }),
		)
	}
	return tea.Quit
}

func (m *Model) handleQuit() tea.Cmd {
	m.cancel()
	return tea.Quit
}

func (m *Model) isModalState() bool {
	switch m.state {
	case stateReviewing, stateConfirmInstall, stateBrewAsk, stateManageBackends:
		return true
	}
	return false
}

// toggleLogFilter flips the activity log between all entries and failures only,
// re-pinning the viewport to the tail.
func (m *Model) toggleLogFilter() {
	m.logFailuresOnly = !m.logFailuresOnly
	m.logPos = bloom.ViewportEnd
}

// logViewport returns the current Activity Log ViewportView from the last
// frame, falling back to solving the layout when no frame has been drawn yet.
func (m *Model) logViewport() (bloom.ViewportView, bool) {
	if m.ui != nil && m.ui.Frame() != nil {
		if v, ok := m.ui.Frame().Viewport(idActivityLog); ok {
			return v, true
		}
	}
	w, h := m.width, m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return bloom.Solve(w, h, m.layout()).Viewport(idActivityLog)
}

func (m *Model) scrollLog(fn func(bloom.ViewportView) bloom.ViewportPos) tea.Cmd {
	if v, ok := m.logViewport(); ok {
		m.logPos = fn(v)
	}
	return nil
}

// panelKeyHandlers returns the Bloom key handlers bound to each focusable
// backend panel on the Selecting screen.
func (m *Model) panelKeyHandlers() []key.Handler {
	return []key.Handler{
		key.Do(m.keys.Up, func() tea.Cmd { m.moveCursor(-1); return nil }),
		key.Do(m.keys.Down, func() tea.Cmd { m.moveCursor(1); return nil }),
		key.Do(m.keys.PageUp, func() tea.Cmd { m.moveCursor(-m.panelPageStep(m.focusedSource())); return nil }),
		key.Do(m.keys.PageDown, func() tea.Cmd { m.moveCursor(m.panelPageStep(m.focusedSource())); return nil }),
		key.Do(m.keys.Home, func() tea.Cmd { m.setCursor(m.focusedSource(), 0); return nil }),
		key.Do(m.keys.End, func() tea.Cmd {
			src := m.focusedSource()
			m.setCursor(src, len(m.sourceRows(src))-1)
			return nil
		}),
		key.Do(m.keys.Toggle, func() tea.Cmd { m.toggleCurrent(); return nil }),
		key.Do(m.keys.Install, m.handleInstallOne),
		key.Do(m.keys.InstallPanel, m.handleInstallPanel),
	}
}

// selectingKeyHandlers returns the Bloom key handlers bound to the Selecting
// screen container.
func (m *Model) selectingKeyHandlers() []key.Handler {
	return []key.Handler{
		key.Do(m.keys.Left, func() tea.Cmd {
			if m.focus > 0 {
				m.setFocus(m.focus - 1)
			}
			return nil
		}),
		key.Do(m.keys.Right, func() tea.Cmd {
			if m.focus < len(m.panels())-1 {
				m.setFocus(m.focus + 1)
			}
			return nil
		}),
		key.Do(m.keys.Tab, func() tea.Cmd {
			if n := len(m.panels()); n > 0 {
				m.setFocus((m.focus + 1) % n)
			}
			return nil
		}),
		key.Do(m.keys.ShiftTab, func() tea.Cmd {
			if n := len(m.panels()); n > 0 {
				m.setFocus((m.focus - 1 + n) % n)
			}
			return nil
		}),
		key.Show(m.keys.Jump),
		key.Func(m.handleJump),
		key.Do(m.keys.All, func() tea.Cmd { m.setAllInSource(m.focusedSource(), true); return nil }),
		key.Do(m.keys.AllGlobal, func() tea.Cmd { m.setAll(true); return nil }),
		key.Do(m.keys.None, func() tea.Cmd { m.setAllInSource(m.focusedSource(), false); return nil }),
		key.Do(m.keys.NoneGlobal, func() tea.Cmd { m.setAll(false); return nil }),
		key.Do(m.keys.DryRun, m.handleDryRunToggle),
		key.Do(m.keys.Review, m.handleReview),
		key.Do(m.keys.Rescan, m.handleRescan),
		key.Do(m.keys.Manage, func() tea.Cmd { m.openManageBackends(); return nil }),
		key.Do(m.keys.Quit, m.handleQuit),
	}
}

// applyingKeyHandlers returns the Bloom key handlers bound to the Applying and
// Done screens.
func (m *Model) applyingKeyHandlers() []key.Handler {
	hs := []key.Handler{
		key.Do(m.keys.Log.Up, func() tea.Cmd { return m.scrollLog(func(v bloom.ViewportView) bloom.ViewportPos { return v.Up(1) }) }),
		key.Do(m.keys.Log.Down, func() tea.Cmd { return m.scrollLog(func(v bloom.ViewportView) bloom.ViewportPos { return v.Down(1) }) }),
		key.Do(m.keys.Log.PageUp, func() tea.Cmd { return m.scrollLog(func(v bloom.ViewportView) bloom.ViewportPos { return v.PageUp() }) }),
		key.Do(m.keys.Log.PageDown, func() tea.Cmd {
			return m.scrollLog(func(v bloom.ViewportView) bloom.ViewportPos { return v.PageDown() })
		}),
		key.Do(m.keys.Log.Home, func() tea.Cmd { return m.scrollLog(func(v bloom.ViewportView) bloom.ViewportPos { return v.Top() }) }),
		key.Do(m.keys.Log.End, func() tea.Cmd {
			return m.scrollLog(func(bloom.ViewportView) bloom.ViewportPos { return bloom.ViewportEnd })
		}),
		key.Do(m.keys.Log.LogFilter, func() tea.Cmd { m.toggleLogFilter(); return nil }),
	}
	if m.state == stateDone {
		hs = append(hs,
			key.Do(m.keys.More, func() tea.Cmd { _, cmd := m.returnToUpdates(); return cmd }),
			key.Do(m.keys.QuitDone, m.handleQuit),
		)
	}
	return hs
}

func (m *Model) handleJump(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if !m.keys.Jump.Matches(msg) {
		return nil, false
	}
	if d, err := strconv.Atoi(msg.String()); err == nil && d >= 1 && d <= len(m.panels()) {
		m.setFocus(d - 1)
	}
	return nil, true
}

func (m *Model) handleDryRunToggle() tea.Cmd {
	m.dryRun = !m.dryRun
	if m.dryRun {
		return m.notifyWarning("Dry-run enabled")
	}
	return m.notifyInfo("Dry-run disabled")
}

func (m *Model) handleReview() tea.Cmd {
	m.checkWait = ""
	if !m.anySelected() {
		return nil
	}
	sel := m.selectionByBackend()
	if m.blockOnChecking(sel) {
		return m.notifyWarning("Wait for " + m.checkWait + " to finish checking")
	}
	_, cmd := m.openReview(sel)
	return cmd
}

func (m *Model) handleInstallPanel() tea.Cmd {
	m.checkWait = ""
	if m.blockOnChecking(map[string][]core.Update{m.focusedSource(): nil}) {
		return m.notifyWarning("Wait for " + m.checkWait + " to finish checking")
	}
	// N, then a, then Enter in one keystroke.
	m.setAll(false)
	m.setAllInSource(m.focusedSource(), true)
	if !m.anySelected() {
		return nil
	}
	_, cmd := m.openReview(m.selectionByBackend())
	return cmd
}

func (m *Model) handleInstallOne() tea.Cmd {
	m.checkWait = ""
	r, ok := m.currentRow()
	if !ok {
		return nil
	}
	if m.blockOnChecking(map[string][]core.Update{r.source: nil}) {
		return m.notifyWarning("Wait for " + m.checkWait + " to finish checking")
	}
	_, cmd := m.openInstallOne(r)
	return cmd
}

func (m *Model) handleRescan() tea.Cmd {
	if len(m.checking) > 0 {
		return nil
	}
	_, cmd := m.restartChecks()
	return cmd
}

// annotateHint enriches help.Bar and help.Overlay hints with live app state
// (availability, reasons, active toggles, and context-specific visibility).
func (m *Model) annotateHint(h *help.Hint) {
	switch h.ID {
	case "app.cancel":
		if m.ui != nil {
			if _, ok := m.ui.Selection(); ok {
				h.Label = "copy"
				h.Secondary = false
				return
			}
		}
		switch m.state {
		case stateApplying:
			h.Secondary = false
			if m.cancelling {
				h.Label = "force quit"
			} else {
				h.Label = "cancel"
			}
		case stateDiscovering:
			h.Label = "quit"
			h.Secondary = false
		default:
			h.Label = "quit"
			h.Secondary = true
		}
	case "focus.next", "focus.prev":
		toastsFocused := m.toasts != nil && m.toasts.Focused()
		if !m.isModalState() && !toastsFocused {
			h.Hidden = true
		}
	case "select.prev-panel", "select.next-panel", "select.tab-next", "select.tab-prev", "select.jump":
		if len(m.panels()) <= 1 {
			h.Hidden = true
		}
	case "panel.toggle":
		if m.state == stateSelecting {
			if r, ok := m.currentRow(); !ok {
				h.Status, h.Why = feedback.Unavailable, "no updates in this panel"
			} else if r.update.Pinned {
				h.Status, h.Why = feedback.Unavailable, "pinned — press i to install individually"
			}
		}
	case "panel.install":
		if _, ok := m.currentRow(); !ok {
			h.Status, h.Why = feedback.Unavailable, "no updates in this panel"
		}
	case "select.review":
		if !m.anySelected() {
			h.Status, h.Why = feedback.Unavailable, "select at least one package"
		}
	case "select.rescan":
		if len(m.checking) > 0 {
			h.Status, h.Why = feedback.Unavailable, "checks already in progress"
		}
	case "select.dry-run":
		if m.dryRun {
			h.Label = "dry-run: on"
		}
	case "log.filter":
		if m.logFailuresOnly {
			h.Label = "show all logs"
		}
	}
}

// helpScopeName maps Bloom node IDs to clean column titles in help.Overlay.
func (m *Model) helpScopeName(s bloom.KeyScope) string {
	id := string(s.ID)
	switch {
	case strings.HasPrefix(id, "panel/"):
		return "Panel"
	case strings.HasPrefix(id, "btn-"):
		return "Button"
	case s.ID == idSelecting:
		return "Updates"
	case s.ID == idApplying:
		if m.state == stateDone {
			return "Done"
		}
		return "Activity Log"
	case s.ID == idModalReview:
		return "Review"
	case s.ID == idModalInstall:
		return "Install"
	case s.ID == idModalBrewAsk:
		return "Homebrew"
	case s.ID == idModalManage:
		return "Manage Backends"
	case s.ID == idApp:
		return "App"
	}
	return ""
}

// restartChecks returns from the Done screen to a fresh Selecting list,
// re-running Check on every discovered backend.
func (m *Model) restartChecks() (tea.Model, tea.Cmd) {
	backends := make([]core.Backend, 0, len(m.discovered))
	for _, name := range m.discovered {
		if b := m.byName[name]; b != nil {
			backends = append(backends, b)
			m.bumpCheckGen(name)
			m.checking[name] = true
		}
	}

	m.rows = nil
	m.selected = map[string]bool{}
	m.errs = map[string]string{}
	m.progress = map[string]*srcState{}
	m.applying = nil
	m.cancelPlanning()
	m.plans = nil
	m.planCache = map[string]core.Plan{}
	m.applyCh = nil
	m.focus = 0
	m.clearGlobalLog()
	m.cursors = map[string]int{}
	m.offsets = map[string]int{}
	m.syncAllPanels()

	m.state = stateSelecting
	if len(backends) == 0 {
		return m, nil
	}
	m.rescanning = true
	cmds := []tea.Cmd{
		startRescanCmd(m.ctx, backends, m.checkGen),
		m.startCheckingSpinners(m.discovered),
		m.ensureBorderLoop(),
	}
	if m.toasts != nil {
		cmds = append(cmds, m.toasts.Show(toast.Loading("Rescanning package managers").ID("rescan")))
	}
	return m, tea.Batch(cmds...)
}

// returnToUpdates is the fast return from the Done screen: it reuses cached
// rows instead of re-running Check, pruning only cleanly applied packages so
// failures can be retried. Dry runs never mutated the system, so nothing is
// pruned.
func (m *Model) returnToUpdates() (tea.Model, tea.Cmd) {
	if !m.dryRun {
		remove := map[string]bool{}
		for name, ups := range m.applying {
			st := m.progress[name]
			if st == nil || !st.finished || st.failed {
				continue
			}
			for _, u := range ups {
				if st.failedItems[u.Name] {
					continue
				}
				remove[u.ID()] = true
			}
		}

		if len(remove) > 0 {
			kept := m.rows[:0:0]
			for _, r := range m.rows {
				id := r.update.ID()
				if remove[id] {
					delete(m.selected, id)
					delete(m.planCache, id)
					continue
				}
				kept = append(kept, r)
			}
			m.rows = kept
		}
	}

	// Reset only per-apply-run state; keep discovery and the surviving selection.
	m.progress = map[string]*srcState{}
	m.applying = nil
	m.cancelPlanning()
	m.plans = nil
	m.applyCh = nil
	m.installTarget = nil
	m.clearGlobalLog()

	// Fresh cursors/offsets so they can't dangle past the now-shorter slices.
	m.cursors = map[string]int{}
	m.offsets = map[string]int{}
	m.focus = 0
	m.syncAllPanels()

	m.state = stateSelecting
	return m, nil
}

func (m *Model) openReview(sel map[string][]core.Update) (tea.Model, tea.Cmd) {
	m.state = stateReviewing
	m.pushModalFocus(idModalReview, idBtnApply)
	return m.startPlanning(sel)
}

func (m *Model) openInstallOne(r row) (tea.Model, tea.Cmd) {
	rr := r
	m.installTarget = &rr
	m.state = stateConfirmInstall
	m.pushModalFocus(idModalInstall, idBtnApply)
	// Clear Pinned on the copy so backends that skip pinned items in Apply
	// (e.g. brew) honor this explicit per-package override.
	u := rr.update
	u.Pinned = false
	return m.startPlanning(map[string][]core.Update{rr.source: {u}})
}

func (m *Model) openManageBackends() {
	m.state = stateManageBackends
	if m.manageCursor >= len(m.allNames) {
		m.manageCursor = 0
	}
	// Push scope without focusing the Close button so Space toggles the
	// highlighted backend row rather than pressing Close.
	m.pushModalFocus(idModalManage, "")
}

// blockOnChecking reports whether any backend in sel is still checking, so a
// plan is never built from a progressive check's partial rows (no sizes or
// installed versions yet). Records the first such backend in m.checkWait.
func (m *Model) blockOnChecking(sel map[string][]core.Update) bool {
	for _, name := range m.panels() {
		if _, ok := sel[name]; ok && m.checking[name] {
			m.checkWait = name
			return true
		}
	}
	return false
}

// cancelPlanning invalidates any in-flight resolvePlansCmd and cancels its
// context so stale responses are dropped when the user leaves a modal or starts
// a new plan.
func (m *Model) cancelPlanning() {
	m.planSeq++
	m.planning = false
	if m.planSpin != nil {
		m.planSpin.Finish(feedback.Canceled)
	}
	if m.planCancel != nil {
		m.planCancel()
		m.planCancel = nil
	}
}

// startPlanning resolves the Plan for sel: instantly when fully cached,
// otherwise in the background until plansResolvedMsg lands.
func (m *Model) startPlanning(sel map[string][]core.Update) (tea.Model, tea.Cmd) {
	m.cancelPlanning()
	if plans, ok := m.cachedPlans(sel); ok {
		m.plans = plans
		return m, nil
	}
	m.plans = nil
	m.planning = true
	planCtx, cancel := context.WithCancel(m.ctx)
	m.planCancel = cancel
	var spinCmd tea.Cmd
	if m.planSpin != nil {
		spinCmd = m.planSpin.Start()
	}
	return m, tea.Batch(resolvePlansCmd(planCtx, m.planSeq, sel, m.byName), spinCmd)
}

// cachedPlans returns cached Plans for sel, succeeding only when every
// backend's selection is a single cached package (the install-one modal).
func (m *Model) cachedPlans(sel map[string][]core.Update) (map[string]core.Plan, bool) {
	out := make(map[string]core.Plan, len(sel))
	for name, ups := range sel {
		if len(ups) != 1 {
			return nil, false
		}
		p, ok := m.planCache[ups[0].ID()]
		if !ok {
			return nil, false
		}
		out[name] = p
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// cursorOf returns src's clamped cursor index, or 0 when empty.
func (m *Model) cursorOf(src string, total int) int {
	if total <= 0 {
		return 0
	}
	return clampInt(m.cursors[src], 0, total-1)
}

// setCursor moves src's cursor, syncing its scroll offset from the last frame.
func (m *Model) setCursor(src string, idx int) {
	if src == "" {
		return
	}
	total := len(m.sourceRows(src))
	if total == 0 {
		m.cursors[src] = 0
		m.offsets[src] = 0
		return
	}
	if m.ui != nil && m.ui.Frame() != nil {
		if lv, ok := m.ui.Frame().List(panelListID(src)); ok {
			m.offsets[src] = lv.First
		}
	}
	m.cursors[src] = clampInt(idx, 0, total-1)
}

// moveCursor moves the focused panel's cursor by delta rows, clamped locally.
func (m *Model) moveCursor(delta int) {
	src := m.focusedSource()
	if src == "" {
		return
	}
	total := len(m.sourceRows(src))
	if total == 0 {
		return
	}
	m.setCursor(src, m.cursorOf(src, total)+delta)
}

// panelPageStep returns how many rows PgUp/PgDn moves in src's panel.
func (m *Model) panelPageStep(src string) int {
	if m.ui != nil && m.ui.Frame() != nil {
		if lv, ok := m.ui.Frame().List(panelListID(src)); ok && lv.Visible > 0 {
			return max(lv.Visible-1, 1)
		}
	}
	return max(m.panelTotalHeight(src)-3, 1)
}

// setFocus moves panel focus by index and keeps bloom.Focus synced.
func (m *Model) setFocus(i int) {
	ps := m.panels()
	if len(ps) == 0 {
		m.focus = 0
		return
	}
	m.focus = clampInt(i, 0, len(ps)-1)
	m.focusMgr.Set(panelID(ps[m.focus]))
}

// focusSource focuses the panel for src if present.
func (m *Model) focusSource(src string) {
	for i, s := range m.panels() {
		if s == src {
			m.setFocus(i)
			return
		}
	}
}

// ensureBorderLoop starts the continuous border comet loop when not already running.
func (m *Model) ensureBorderLoop() tea.Cmd {
	if !m.borderLoop.Animating() {
		return m.borderLoop.Loop()
	}
	return nil
}

// startCheckingSpinners starts the checking status/badge spinners and one
// per-panel checking spinner for each name in names.
func (m *Model) startCheckingSpinners(names []string) tea.Cmd {
	var cmds []tea.Cmd
	if m.checkingSpin != nil {
		cmds = append(cmds, m.checkingSpin.Start())
	}
	if m.badgeSpin != nil {
		cmds = append(cmds, m.badgeSpin.Start())
	}
	for _, name := range names {
		cmds = append(cmds, m.panelCheckSpinner(name).Start())
	}
	return tea.Batch(cmds...)
}

// onAvailable shows every detected backend's panel right away, then starts the
// streaming Check. Ignored backends are recorded for the manage-backends
// screen but get no panel or Check.
func (m *Model) onAvailable(msg availableMsg) (tea.Model, tea.Cmd) {
	if m.discoverSpin != nil {
		m.discoverSpin.Finish(feedback.Succeeded)
	}
	toCheck := make([]core.Backend, 0, len(msg.backends))
	for _, b := range msg.backends {
		name := b.Name()
		m.byName[name] = b
		m.allNames = append(m.allNames, name)
		if m.cfg.IsIgnored(name) {
			continue
		}
		m.discovered = append(m.discovered, name)
		m.checking[name] = true
		toCheck = append(toCheck, b)
	}
	m.state = stateSelecting
	if len(m.discovered) > 0 {
		m.setFocus(0)
	}
	if len(toCheck) == 0 {
		return m, nil
	}
	return m, tea.Batch(
		startCheckCmd(m.ctx, toCheck, m.checkGen),
		m.startCheckingSpinners(m.discovered),
		m.ensureBorderLoop(),
	)
}

func (m *Model) bumpCheckGen(name string) {
	if m.checkGen == nil {
		m.checkGen = map[string]int{}
	}
	m.checkGen[name]++
}

func (m *Model) dropSourceRows(name string) {
	kept := m.rows[:0:0]
	for _, r := range m.rows {
		if r.source == name {
			delete(m.selected, r.update.ID())
			delete(m.planCache, r.update.ID())
			continue
		}
		kept = append(kept, r)
	}
	m.rows = kept
}

// toggleIgnored flips whether name is ignored, persists it (except in --demo),
// and applies it live: dropping the panel and any pending Check, or restoring
// the panel and re-running Check.
func (m *Model) toggleIgnored(name string) tea.Cmd {
	if name == "" {
		return nil
	}
	if m.cfg.IgnoredBackends == nil {
		m.cfg.IgnoredBackends = map[string]bool{}
	}

	if m.cfg.IsIgnored(name) {
		delete(m.cfg.IgnoredBackends, name)
		delete(m.errs, name)
		if !slices.Contains(m.discovered, name) {
			m.discovered = append(m.discovered, name)
		}
		cmds := []tea.Cmd{m.ensureBorderLoop()}
		if b, ok := m.byName[name]; ok {
			m.bumpCheckGen(name)
			m.checking[name] = true
			cmds = append(cmds,
				startCheckCmd(m.ctx, []core.Backend{b}, m.checkGen),
				m.startCheckingSpinners([]string{name}),
			)
		}
		if !m.demo {
			cmds = append(cmds, saveConfigCmd(m.cfg))
		}
		m.syncAllPanels()
		return tea.Batch(cmds...)
	}

	m.cfg.IgnoredBackends[name] = true
	m.bumpCheckGen(name)
	m.discovered = slices.DeleteFunc(m.discovered, func(s string) bool { return s == name })
	delete(m.checking, name)
	if sp, ok := m.panelCheckSpins[name]; ok {
		sp.Finish(feedback.Canceled)
		delete(m.panelCheckSpins, name)
	}
	if len(m.checking) == 0 {
		if m.checkingSpin != nil {
			m.checkingSpin.Finish(feedback.Succeeded)
		}
		if m.badgeSpin != nil {
			m.badgeSpin.Finish(feedback.Succeeded)
		}
	}
	delete(m.errs, name)
	delete(m.progress, name)
	m.dropSourceRows(name)
	m.syncAllPanels()
	if m.demo {
		return nil
	}
	return saveConfigCmd(m.cfg)
}

// onChecked folds one backend's Check result (or progressive snapshot) in as it
// arrives, preserving any checkboxes the user already toggled during
// progressive enrichment.
func (m *Model) onChecked(msg checkedMsg) (tea.Model, tea.Cmd) {
	r := msg.result
	name := r.Backend.Name()
	if msg.gen != m.checkGen[name] || m.cfg.IsIgnored(name) {
		return m, waitForCheck(msg.ch)
	}
	if !msg.partial {
		delete(m.checking, name)
		if sp, ok := m.panelCheckSpins[name]; ok {
			if r.Err != nil {
				sp.Finish(feedback.Failed)
			} else {
				sp.Finish(feedback.Succeeded)
			}
			delete(m.panelCheckSpins, name)
		}
		if len(m.checking) == 0 {
			if m.checkingSpin != nil {
				m.checkingSpin.Finish(feedback.Succeeded)
			}
			if m.badgeSpin != nil {
				m.badgeSpin.Finish(feedback.Succeeded)
			}
		}
		if m.checkWait == name {
			m.checkWait = ""
		}
	}
	priorSel := map[string]bool{}
	for _, row := range m.rows {
		if row.source == name {
			id := row.update.ID()
			if v, ok := m.selected[id]; ok {
				priorSel[id] = v
			}
		}
	}
	m.dropSourceRows(name)
	if r.Err != nil {
		m.errs[name] = r.Err.Error()
	} else {
		delete(m.errs, name)
		for _, u := range r.Updates {
			m.rows = append(m.rows, row{source: name, update: u})
			id := u.ID()
			if prev, ok := priorSel[id]; ok {
				m.selected[id] = prev
			} else {
				// Default: everything selectable is selected; pinned stays off.
				m.selected[id] = !u.Pinned
			}
		}
	}
	m.syncAllPanels()
	return m, waitForCheck(msg.ch)
}

// onCheckDone fires once a check stream closes; -y auto-applies once after
// the initial startup checks finish.
func (m *Model) onCheckDone() (tea.Model, tea.Cmd) {
	if len(m.checking) > 0 {
		return m, nil
	}
	var cmds []tea.Cmd
	if m.rescanning {
		m.rescanning = false
		if m.toasts != nil {
			if n := len(m.errs); n > 0 {
				cmds = append(cmds, m.toasts.Show(
					toast.Warning("Rescan finished with errors").
						Detail(fmt.Sprintf("%d package manager%s failed", n, plural(n))).
						ID("rescan"),
				))
			} else {
				cmds = append(cmds, m.toasts.Show(toast.Success("Rescan complete").ID("rescan")))
			}
		}
	}
	if m.autoApplyPending {
		m.autoApplyPending = false
		if m.state == stateSelecting && m.anySelected() {
			// Park in Applying so the spinner shows while plans resolve;
			// onPlansResolved launches the apply.
			m.cancelPlanning()
			m.planning = true
			m.state = stateApplying
			planCtx, cancel := context.WithCancel(m.ctx)
			m.planCancel = cancel
			if m.planSpin != nil {
				cmds = append(cmds, m.planSpin.Start())
			}
			cmds = append(cmds,
				resolvePlansCmd(planCtx, m.planSeq, m.selectionByBackend(), m.byName),
				m.startApplySpinners(),
			)
		}
	}
	if len(cmds) == 0 {
		return m, nil
	}
	return m, tea.Batch(cmds...)
}

// --- selection helpers -----------------------------------------------------

func (m *Model) toggleCurrent() {
	r, ok := m.currentRow()
	if !ok || r.update.Pinned {
		return // nothing focused, or pinned items can't be selected
	}
	id := r.update.ID()
	m.selected[id] = !m.selected[id]
}

func (m *Model) toggleRow(r row) {
	if r.update.Pinned {
		return
	}
	id := r.update.ID()
	m.selected[id] = !m.selected[id]
}

// currentRow returns the row under the cursor in the focused panel.
func (m *Model) currentRow() (row, bool) {
	src := m.focusedSource()
	if src == "" {
		return row{}, false
	}
	rs := m.sourceRows(src)
	if len(rs) == 0 {
		return row{}, false
	}
	i := m.cursorOf(src, len(rs))
	return rs[i], true
}

func (m *Model) setAll(v bool) {
	for _, r := range m.rows {
		if r.update.Pinned {
			continue
		}
		m.selected[r.update.ID()] = v
	}
}

// setAllInSource selects (or clears) every non-pinned update in src only.
func (m *Model) setAllInSource(src string, v bool) {
	if src == "" {
		return
	}
	for _, r := range m.rows {
		if r.source != src || r.update.Pinned {
			continue
		}
		m.selected[r.update.ID()] = v
	}
}

func (m *Model) anySelected() bool {
	for _, v := range m.selected {
		if v {
			return true
		}
	}
	return false
}

// selectionByBackend groups the currently-selected updates by backend name.
func (m *Model) selectionByBackend() map[string][]core.Update {
	out := map[string][]core.Update{}
	for _, r := range m.rows {
		if m.selected[r.update.ID()] {
			out[r.source] = append(out[r.source], r.update)
		}
	}
	return out
}

// --- apply event handling --------------------------------------------------

func (m *Model) applyEvent(ev core.ProgressEvent) tea.Cmd {
	st := m.progress[ev.Source]
	if st == nil {
		st = &srcState{}
		m.progress[ev.Source] = st
	}
	if st.started.IsZero() {
		st.started = time.Now()
	}
	switch ev.Kind {
	case core.EventPhase:
		st.phase = ev.Phase
		st.fraction = 0
		st.stage = ev.Stage
		if ev.Stage != core.StageDownload {
			st.downloading = nil
		}
		switch {
		case ev.Item != "" && ev.Stage == core.StageDownload:
			st.item = ev.Item
			st.noteDownload(ev.Item, 0)
		case ev.Item != "":
			st.item = ev.Item
			st.markSeen(ev.Item)
		case ev.Stage != core.StageNone:
			st.item = "" // stage change with nothing active, e.g. downloads finished
		}
	case core.EventProgress:
		st.fraction = ev.Fraction
		st.stage = ev.Stage
		if ev.Item != "" && ev.Stage == core.StageDownload {
			st.item = ev.Item
			st.noteDownload(ev.Item, ev.Fraction)
			st.setDownloading(ev.Item, st.dlFrac[ev.Item] < 1)
		} else if ev.Item != "" {
			st.item = ev.Item
			st.markSeen(ev.Item)
			if st.pkgFrac == nil {
				st.pkgFrac = map[string]float64{}
			}
			if ev.Fraction > st.pkgFrac[ev.Item] {
				st.pkgFrac[ev.Item] = ev.Fraction
			}
		}
	case core.EventItemDone:
		st.done++
		st.fraction = 0
		if ev.Item != "" {
			if st.doneItems == nil {
				st.doneItems = map[string]bool{}
			}
			st.doneItems[ev.Item] = true
		}
	case core.EventOverall:
		if ev.Fraction < 0 {
			st.indeterminate = true
			st.remaining = 0
		} else {
			st.indeterminate = false
			st.overall = clamp01(ev.Fraction)
			st.hasOverall = true
			st.remaining = ev.Remaining
		}
	case core.EventError:
		// An item error marks just that row failed (the backend keeps going); a
		// backend-wide error (no item, e.g. npm's root-owned-prefix bail) fails
		// the whole panel.
		if ev.Item != "" {
			if st.failedItems == nil {
				st.failedItems = map[string]bool{}
			}
			st.failedItems[ev.Item] = true
		} else {
			st.failed = true
			st.errText = ev.Text
			st.downloading = nil
		}
		st.appendLog("✗ " + ev.Text)
		m.appendGlobalLog(ev.Source, "✗ "+ev.Text, true)
	case core.EventStatus:
		// Deliberately touches nothing else, so it can't disturb per-package
		// state.
		if ev.Phase != st.status {
			st.status = ev.Phase
			st.statusSince = time.Now()
		}
	case core.EventPrompt:
		st.appendLog("⏸ " + ev.Text)
		m.appendGlobalLog(ev.Source, "⏸ "+ev.Text, false)
	case core.EventDone:
		st.finished = true
		st.indeterminate = false
		st.downloading = nil
		st.phase = "Done"
		if st.finishedAt.IsZero() {
			st.finishedAt = time.Now()
		}
	case core.EventLog:
		st.appendLog(ev.Text)
		if ev.Text != "" {
			m.appendGlobalLog(ev.Source, ev.Text, false)
		}
	}
	if st.item != "" && indexOfPkg(m.applying[ev.Source], st.item) >= 0 {
		st.anchor = st.item
	}
	return st.syncFeedback(m.applying[ev.Source], m.metronome)
}

// indexOfPkg is name's position in pkgs, or -1 (e.g. a dependency PackageKit
// pulled in that isn't in the selection).
func indexOfPkg(pkgs []core.Update, name string) int {
	for i, u := range pkgs {
		if u.Name == name {
			return i
		}
	}
	return -1
}

func (m *Model) clearGlobalLog() {
	m.globalLog = nil
	if m.logBuf != nil {
		m.logBuf.Clear()
	}
	if m.logErrBuf != nil {
		m.logErrBuf.Clear()
	}
	m.logPos = bloom.ViewportEnd
}

func appendCappedLine(buf *bloom.Buffer, line string) {
	if buf == nil {
		return
	}
	buf.Append(line)
	if over := buf.Len() - maxGlobalLogLines; over > 0 {
		buf.Delete(bloom.Pos{}, bloom.Pos{Line: over})
	}
}

// appendGlobalLog records one activity-log line (splitting multi-line messages
// so embedded newlines become separate lines), keeping both the structured
// slice and the bloom.Buffers bounded.
func (m *Model) appendGlobalLog(source, text string, isError bool) {
	if m.logBuf == nil {
		m.logBuf = bloom.NewBuffer("")
	}
	if m.logErrBuf == nil {
		m.logErrBuf = bloom.NewBuffer("")
	}
	label := m.sourceLabel(source)
	for _, line := range strings.Split(strings.TrimRight(text, "\r\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		m.globalLog = append(m.globalLog, logEntry{source: source, text: line, isError: isError})
		styled := label + " " + dimStyle.Render(stripCR(line))
		appendCappedLine(m.logBuf, styled)
		if isError {
			appendCappedLine(m.logErrBuf, styled)
		}
	}
	if len(m.globalLog) > maxGlobalLogLines {
		m.globalLog = m.globalLog[len(m.globalLog)-maxGlobalLogLines:]
	}
}

// activeLogBuf returns the bloom.Buffer for the current filter mode.
func (m *Model) activeLogBuf() *bloom.Buffer {
	if m.logFailuresOnly {
		if m.logErrBuf == nil {
			m.logErrBuf = bloom.NewBuffer("")
		}
		return m.logErrBuf
	}
	if m.logBuf == nil {
		m.logBuf = bloom.NewBuffer("")
	}
	return m.logBuf
}

// visibleLog is the globalLog entries the current filter shows.
func (m *Model) visibleLog() []logEntry {
	if !m.logFailuresOnly {
		return m.globalLog
	}
	out := make([]logEntry, 0, len(m.globalLog))
	for _, e := range m.globalLog {
		if e.isError {
			out = append(out, e)
		}
	}
	return out
}
