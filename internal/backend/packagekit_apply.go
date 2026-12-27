package backend

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

const pkStatusRunHook = 36

// PkInfoEnum values carried in a Package signal's first field during a transaction.
const (
	pkInfoDownloading  = 10
	pkInfoUpdating     = 11
	pkInfoInstalling   = 12
	pkInfoRemoving     = 13
	pkInfoCleanup      = 14
	pkInfoObsoleting   = 15
	pkInfoFinished     = 18
	pkInfoReinstalling = 19
	pkInfoDowngrading  = 20
	pkInfoPreparing    = 21
	pkInfoDecompress   = 22
)

// pkGroup aggregates PackageKit per-member download and install progress back
// onto the condensed core.Update row shown in the UI.
type pkGroup struct {
	name        string
	members     map[string]int64   // memberKey -> download size in bytes (0 if unknown)
	dlFrac      map[string]float64 // memberKey -> monotonic download fraction (0..1)
	instFrac    map[string]float64 // memberKey -> monotonic install fraction (0..1)
	installed   map[string]bool    // memberKey -> finished installing
	totalBytes  int64
	hasAllSizes bool
}

func (g *pkGroup) noteDownload(key string, frac float64) {
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	if _, ok := g.dlFrac[key]; !ok || frac > g.dlFrac[key] {
		g.dlFrac[key] = frac
	}
}

func (g *pkGroup) downloadFraction() float64 {
	if len(g.members) == 0 {
		return 0
	}
	if g.hasAllSizes && g.totalBytes > 0 {
		var got float64
		for key, sz := range g.members {
			got += g.dlFrac[key] * float64(sz)
		}
		return got / float64(g.totalBytes)
	}
	var sum float64
	for key := range g.members {
		sum += g.dlFrac[key]
	}
	return sum / float64(len(g.members))
}

func (g *pkGroup) noteInstallProgress(key string, frac float64) {
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	if frac > g.instFrac[key] {
		g.instFrac[key] = frac
	}
}

func (g *pkGroup) installFraction() float64 {
	if len(g.members) == 0 {
		return 0
	}
	var sum float64
	for key := range g.members {
		if g.installed[key] {
			sum += 1
		} else {
			sum += g.instFrac[key]
		}
	}
	return sum / float64(len(g.members))
}

// pkApply turns an UpdatePackages transaction's signals into ProgressEvents.
// PackageKit downloads everything, then installs, and never reports a package
// as finished, so completion is inferred from the install stage alone.
type pkApply struct {
	emit          func(core.ProgressEvent)
	selected      map[string]bool
	byMember      map[string]*pkGroup // memberKey ("name;arch" or bare "name") -> owning group
	done          map[string]bool
	installingKey string // member currently in the install stage
	stage         core.Stage
	remaining     time.Duration
	lastStatus    uint64

	// installStarted is set by the first package install, unlike stage, which
	// already reads StageInstall during pre-install checks.
	installStarted bool

	// Optional hook process watcher, active only during PK_STATUS_ENUM_RUN_HOOK.
	hookCtx    context.Context
	pkPID      int
	hookCancel context.CancelFunc
	hookWG     sync.WaitGroup
}

func newPkApply(selected []core.Update, emit func(core.ProgressEvent)) *pkApply {
	a := &pkApply{
		emit:     emit,
		selected: map[string]bool{},
		byMember: map[string]*pkGroup{},
		done:     map[string]bool{},
	}
	for _, u := range selected {
		a.selected[u.Name] = true
		members := u.Members
		if len(members) == 0 {
			members = []core.Update{u}
		}
		g := &pkGroup{
			name:        u.Name,
			members:     make(map[string]int64, len(members)),
			dlFrac:      make(map[string]float64, len(members)),
			instFrac:    make(map[string]float64, len(members)),
			installed:   make(map[string]bool, len(members)),
			hasAllSizes: true,
		}
		for _, m := range members {
			key := pkMemberKey(m)
			g.members[key] = m.SizeBytes
			if m.SizeBytes > 0 {
				g.totalBytes += m.SizeBytes
			} else {
				g.hasAllSizes = false
			}
			a.byMember[key] = g
		}
	}
	return a
}

// pkMemberKey returns "name;arch" when u.Ref carries an arch (distinguishing
// multilib twins inside one group), or bare u.Name otherwise.
func pkMemberKey(u core.Update) string {
	if u.Ref != "" {
		if k := pkgKey(u.Ref); k != ";" && !strings.HasSuffix(k, ";") {
			return k
		}
	}
	return u.Name
}

// lookup maps a PackageKit package_id to its owning condensed group and member
// key, or returns nil for unselected dependencies.
func (a *pkApply) lookup(id string) (grp *pkGroup, memberKey, name string) {
	name, _ = parsePackageID(id)
	key := pkgKey(id)
	if g := a.byMember[key]; g != nil {
		return g, key, name
	}
	if g := a.byMember[name]; g != nil {
		return g, name, name
	}
	return nil, key, name
}

// enableHookWatcher attaches packagekitd's PID so entering RUN_HOOK starts a
// /proc watcher for active post-install scripts. Call stopHooks() when done.
func (a *pkApply) enableHookWatcher(ctx context.Context, pkPID int) {
	a.hookCtx = ctx
	a.pkPID = pkPID
}

func (a *pkApply) startHooks() {
	if a.hookCancel != nil || a.pkPID <= 0 || a.hookCtx == nil {
		return
	}
	hctx, cancel := context.WithCancel(a.hookCtx)
	a.hookCancel = cancel
	a.hookWG.Add(1)
	go func() {
		defer a.hookWG.Done()
		watchPackageKitHooks(hctx, a.pkPID, a.emit)
	}()
}

// stopHooks stops any running hook watcher and waits for its goroutine to exit.
func (a *pkApply) stopHooks() {
	if a.hookCancel != nil {
		a.hookCancel()
		a.hookCancel = nil
	}
	a.hookWG.Wait()
}

func (a *pkApply) send(ev core.ProgressEvent) {
	ev.Source = "system"
	a.emit(ev)
}

// finish reports a selected package/group as done, once. Dependencies are skipped.
func (a *pkApply) finish(name string) {
	if name == "" || !a.selected[name] || a.done[name] {
		return
	}
	a.done[name] = true
	a.send(core.ProgressEvent{Kind: core.EventItemDone, Item: name, OK: true})
}

// finishMember records one member package as installed and emits EventItemDone
// for its parent group once every member in the group is complete.
func (a *pkApply) finishMember(key string) {
	if key == "" {
		return
	}
	g := a.byMember[key]
	if g == nil {
		if bare, _, ok := strings.Cut(key, ";"); ok {
			if g2 := a.byMember[bare]; g2 != nil {
				g = g2
				key = bare
			}
		}
	}
	if g == nil || g.installed[key] {
		return
	}
	g.installed[key] = true
	if len(g.members) > 1 {
		a.send(core.ProgressEvent{Kind: core.EventProgress, Item: g.name,
			Fraction: g.installFraction(), Stage: core.StageInstall})
	}
	if len(g.installed) >= len(g.members) {
		a.finish(g.name)
	}
}

func (a *pkApply) signal(name string, body []any) {
	switch name {
	case "Package":
		if len(body) >= 2 {
			info, _ := toUint(body[0])
			id, _ := body[1].(string)
			a.pkg(info, id)
		}
	case "ItemProgress":
		if len(body) >= 3 {
			id, _ := body[0].(string)
			status, _ := toUint(body[1])
			pct, _ := toUint(body[2])
			if pct > 100 { // 101 = unknown
				return
			}
			stage := a.stage
			if pkStatusIsDownload(status) {
				stage = core.StageDownload
			}
			frac := float64(pct) / 100.0
			grp, memberKey, pkgName := a.lookup(id)
			if grp != nil {
				if stage == core.StageDownload {
					grp.noteDownload(memberKey, frac)
					a.send(core.ProgressEvent{Kind: core.EventProgress, Item: grp.name,
						Fraction: grp.downloadFraction(), Stage: stage})
				} else {
					grp.noteInstallProgress(memberKey, frac)
					a.send(core.ProgressEvent{Kind: core.EventProgress, Item: grp.name,
						Fraction: grp.installFraction(), Stage: stage})
				}
				return
			}
			a.send(core.ProgressEvent{Kind: core.EventProgress, Item: pkgName,
				Fraction: frac, Stage: stage})
		}
	case "PropertiesChanged":
		// sa{sv}as: [iface, changed, invalidated].
		if len(body) >= 2 {
			if props, ok := body[1].(map[string]dbus.Variant); ok {
				a.props(props)
			}
		}
	}
}

func (a *pkApply) pkg(info uint64, id string) {
	grp, memberKey, n := a.lookup(id)
	target := n
	if grp != nil {
		target = grp.name
	}
	switch info {
	case pkInfoDownloading:
		a.stage = core.StageDownload
		if grp != nil {
			grp.noteDownload(memberKey, 0)
			a.send(core.ProgressEvent{Kind: core.EventPhase, Item: grp.name, Phase: "Downloading", Stage: core.StageDownload})
			if len(grp.members) > 1 {
				if f := grp.downloadFraction(); f > 0 {
					a.send(core.ProgressEvent{Kind: core.EventProgress, Item: grp.name, Fraction: f, Stage: core.StageDownload})
				}
			}
			return
		}
		a.send(core.ProgressEvent{Kind: core.EventPhase, Item: n, Phase: "Downloading", Stage: core.StageDownload})
	case pkInfoUpdating, pkInfoInstalling, pkInfoReinstalling, pkInfoDowngrading:
		if a.installingKey != memberKey {
			a.finishMember(a.installingKey)
		}
		a.installingKey = memberKey
		a.installStarted = true
		a.stage = core.StageInstall
		a.send(core.ProgressEvent{Kind: core.EventPhase, Item: target, Phase: pkInfoLabel(info), Stage: core.StageInstall})
		if grp != nil && len(grp.members) > 1 {
			if f := grp.installFraction(); f > 0 {
				a.send(core.ProgressEvent{Kind: core.EventProgress, Item: grp.name, Fraction: f, Stage: core.StageInstall})
			}
		}
	case pkInfoFinished:
		a.finishMember(memberKey)
	case pkInfoCleanup, pkInfoRemoving, pkInfoObsoleting:
		// Erasing a package's old version means its new one is already in place.
		a.finishMember(memberKey)
		a.send(core.ProgressEvent{Kind: core.EventStatus, Phase: pkInfoLabel(info) + " " + n + "…"})
	case pkInfoPreparing, pkInfoDecompress:
		// Sub-steps of the install stage; not worth moving the active row for.
	default:
		// Unrecognized info: keep the old unstaged behaviour rather than guess.
		a.send(core.ProgressEvent{Kind: core.EventPhase, Item: target, Phase: "Updating"})
	}
}

func (a *pkApply) props(props map[string]dbus.Variant) {
	if v, has := props["Status"]; has {
		if s, ok := toUint(v.Value()); ok {
			if a.stage == core.StageDownload && pkStatusIsPostDownload(s) {
				// Downloads are over; stop showing the last fetched package as active.
				a.stage = core.StageInstall
				a.send(core.ProgressEvent{Kind: core.EventPhase, Stage: core.StageInstall})
			}
			if s == pkStatusRunHook {
				// Package unpacking/cleanup is over; finish any trailing row,
				// mark progress indeterminate, and start watching hook children.
				if a.installingKey != "" {
					a.finishMember(a.installingKey)
					a.installingKey = ""
				}
				a.stage = core.StageInstall
				a.remaining = 0
				a.send(core.ProgressEvent{Kind: core.EventPhase, Stage: core.StageInstall})
				a.send(core.ProgressEvent{Kind: core.EventOverall, Fraction: -1})
				if a.lastStatus != pkStatusRunHook {
					a.send(core.ProgressEvent{Kind: core.EventLog,
						Text: "running post-install hooks (initramfs, SELinux, system triggers — this may take several minutes)"})
				}
			} else if a.lastStatus == pkStatusRunHook {
				a.stopHooks()
			}
			if label := pkStatusLabel(s); label != "" {
				a.send(core.ProgressEvent{Kind: core.EventStatus, Phase: label})
				if s != a.lastStatus && s != pkStatusRunHook && pkStatusShouldLog(s) {
					a.send(core.ProgressEvent{Kind: core.EventLog, Text: label})
				}
			}
			if s == pkStatusRunHook {
				// Start after emitting the baseline "running hooks…" status so
				// an immediate hook match isn't overwritten by the generic label.
				a.startHooks()
			}
			a.lastStatus = s
		}
	}
	if v, has := props["RemainingTime"]; has {
		if secs, ok := toUint(v.Value()); ok {
			a.remaining = time.Duration(secs) * time.Second
		}
	}
	if v, has := props["Percentage"]; has {
		if pct, ok := toUint(v.Value()); ok {
			if pct <= 100 {
				a.send(core.ProgressEvent{Kind: core.EventOverall,
					Fraction: float64(pct) / 100.0, Remaining: a.remaining})
			} else if a.stage == core.StageInstall {
				// PackageKit uses 101 (PK_BACKEND_PERCENTAGE_INVALID) for
				// indeterminate phases such as post-install scriptlets.
				a.remaining = 0
				a.send(core.ProgressEvent{Kind: core.EventOverall, Fraction: -1})
			}
		}
	}
}

const (
	pkVerifyTimeout  = 20 * time.Second
	pkVerifyInterval = 2 * time.Second
)

// pkVerifyInstalled reports whether every selected package is installed at its
// target version. A kernel update can start akmods, whose own dnf run holds the
// lock just as PackageKit wraps up, failing a transaction that already
// committed. Lookups are retried until timeout since that lock can block them.
func pkVerifyInstalled(ctx context.Context, selected []core.Update, timeout, interval time.Duration,
	lookup func(context.Context, []string) ([]string, error),
) bool {
	members := pkPlanMembers(selected)
	if len(members) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	seen := map[string]bool{}
	var names []string
	for _, u := range members {
		if !seen[u.Name] {
			seen[u.Name] = true
			names = append(names, u.Name)
		}
	}
	for {
		if ids, err := lookup(ctx, names); err == nil && pkAllInstalled(members, ids) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(interval):
		}
	}
}

// pkAllInstalled matches on name, version and arch; the package_id's data field
// differs between available and installed packages.
func pkAllInstalled(selected []core.Update, installedIDs []string) bool {
	key := func(id string) string {
		_, v := parsePackageID(id)
		return pkgKey(id) + ";" + v
	}
	have := make(map[string]bool, len(installedIDs))
	for _, id := range installedIDs {
		have[key(id)] = true
	}
	for _, u := range selected {
		if !have[key(u.Ref)] {
			return false
		}
	}
	return true
}

// pkStatusShouldLog picks the major transaction milestones worth recording in
// the Activity Log so long system runs aren't silent there.
func pkStatusShouldLog(s uint64) bool {
	switch s {
	case 13, 8, 14, 15, 16: // DEP_RESOLVE, DOWNLOAD, SIG_CHECK, TEST_COMMIT, COMMIT
		return true
	}
	return false
}

func pkInfoLabel(info uint64) string {
	switch info {
	case pkInfoInstalling:
		return "Installing"
	case pkInfoReinstalling:
		return "Reinstalling"
	case pkInfoDowngrading:
		return "Downgrading"
	case pkInfoCleanup:
		return "cleaning up"
	case pkInfoRemoving:
		return "removing"
	case pkInfoObsoleting:
		return "obsoleting"
	default:
		return "Updating"
	}
}

// pkStatusIsDownload reports DOWNLOAD and its DOWNLOAD_* variants.
func pkStatusIsDownload(s uint64) bool {
	return s == 8 || (s >= 20 && s <= 25)
}

// pkStatusIsPostDownload reports the statuses dnf5 moves to once fetching is
// done: signature check, test commit, commit, install/update, cleanup, hooks.
func pkStatusIsPostDownload(s uint64) bool {
	switch s {
	case 9, 10, 11, 14, 15, 16, 36:
		return true
	}
	return false
}
