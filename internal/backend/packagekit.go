package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/lrstanley/go-nf/glyphs/fa"

	"go.dalton.dog/spruce/internal/core"
)

// PackageKit drives the system package manager through the PackageKit daemon
// over D-Bus: structured progress and polkit auth, no sudo or output parsing.
type PackageKit struct{}

const (
	pkService  = "org.freedesktop.PackageKit"
	pkRootPath = "/org/freedesktop/PackageKit"
	pkTxIface  = "org.freedesktop.PackageKit.Transaction"

	// PK_TRANSACTION_FLAG_ENUM_ONLY_TRUSTED, required or PackageKit demands
	// package-install-untrusted polkit auth (which fails instantly). Wire value
	// is a bitfield indexed by enum value (NONE=0, ONLY_TRUSTED=1, ...), so bit
	// 1<<1, not 1<<0.
	pkFlagOnlyTrusted = uint64(1 << 1)

	// Filter bitfield, same enum-indexed encoding as above.
	pkFilterInstalled = uint64(1 << 2) // PK_FILTER_ENUM_INSTALLED

	// PkErrorEnum values (sequential, from libpackagekit-glib2).
	pkErrorNoNetwork                 = 2
	pkErrorGPGFailure                = 5
	pkErrorPackageDownloadFailed     = 10
	pkErrorDepResolutionFailed       = 13
	pkErrorTransactionError          = 16
	pkErrorTransactionCancelled      = 17
	pkErrorCannotGetLock             = 26
	pkErrorFileConflicts             = 35
	pkErrorPackageConflicts          = 36
	pkErrorNoMoreMirrorsToTry        = 43
	pkErrorNoSpaceOnDevice           = 46
	pkErrorNotAuthorized             = 48
	pkErrorCannotInstallRepoUnsigned = 50
	pkErrorCannotUpdateRepoUnsigned  = 51

	// PkExitEnum values (sequential, from libpackagekit-glib2).
	pkExitSuccess       = 1
	pkExitFailed        = 2
	pkExitCancelled     = 3
	pkExitKeyRequired   = 4
	pkExitEulaRequired  = 5
	pkExitKilled        = 6
	pkExitNeedUntrusted = 8
)

var pkLockErrorText = regexp.MustCompile(`(?i)\b(obtain|acquir|get|tak)\w*\b.*\block\b`)

// pkError carries both PackageKit's structured PkErrorEnum and its detail text
// so callers can classify errors (e.g. stale-cache download failures) and never
// surface an empty error string.
type pkError struct {
	code    uint64
	details string
}

func (e *pkError) Error() string {
	if s := strings.TrimSpace(e.details); s != "" {
		return s
	}
	return pkErrorLabel(e.code)
}

func pkErrorFromSignal(body []any) *pkError {
	var code uint64
	var details string
	if len(body) > 0 {
		code, _ = toUint(body[0])
	}
	if len(body) > 1 {
		details, _ = body[1].(string)
	}
	return &pkError{code: code, details: details}
}

func pkExitError(body []any) error {
	if len(body) == 0 {
		return nil
	}
	exit, ok := toUint(body[0])
	if !ok || exit == pkExitSuccess {
		return nil
	}
	return fmt.Errorf("%s", pkExitLabel(exit))
}

func pkIsDownloadError(err error) bool {
	if err == nil {
		return false
	}
	var pke *pkError
	if errors.As(err, &pke) {
		if pke.code == pkErrorPackageDownloadFailed || pke.code == pkErrorNoMoreMirrorsToTry {
			return true
		}
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "failed to download packages") ||
		strings.Contains(lower, "cannot download") ||
		strings.Contains(lower, "all mirrors were tried")
}

// pkIsLockError matches on text as well as code because dnf5 surfaces some lock
// failures under generic error codes.
func pkIsLockError(err error) bool {
	if err == nil {
		return false
	}
	var pke *pkError
	if errors.As(err, &pke) && pke.code == pkErrorCannotGetLock {
		return true
	}
	return pkLockErrorText.MatchString(err.Error())
}

func formatPkApplyError(err error) string {
	msg := err.Error()
	if pkIsDownloadError(err) {
		return msg + " (repository metadata may be stale — press enter then ctrl+r to rescan)"
	}
	return msg
}

func (PackageKit) Name() string  { return "system" }
func (PackageKit) Icon() string  { return fa.Linux.String() }
func (PackageKit) Color() string { return "#a3be8c" } // green — core system packages

func (PackageKit) Available() bool {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()

	bus := conn.BusObject()
	// The daemon is D-Bus activated on demand, so it usually isn't running yet.
	// Treat it as available if it's either running or activatable.
	var running bool
	if err := bus.Call("org.freedesktop.DBus.NameHasOwner", 0, pkService).Store(&running); err == nil && running {
		return true
	}
	var activatable []string
	if err := bus.Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&activatable); err != nil {
		return false
	}
	for _, n := range activatable {
		if n == pkService {
			return true
		}
	}
	return false
}

// createTransaction asks the daemon for a fresh transaction object path.
func createTransaction(ctx context.Context, conn *dbus.Conn) (dbus.ObjectPath, error) {
	root := conn.Object(pkService, pkRootPath)
	var tpath dbus.ObjectPath
	err := root.CallWithContext(ctx, pkService+".CreateTransaction", 0).Store(&tpath)
	return tpath, err
}

// runTransaction subscribes to a transaction's signals, invokes one of its
// methods, and dispatches signals to onSignal until Finished/ErrorCode or ctx
// cancellation. It blocks until the transaction completes.
func runTransaction(
	ctx context.Context,
	conn *dbus.Conn,
	tpath dbus.ObjectPath,
	method string,
	args []any,
	onSignal func(name string, body []any),
) error {
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchObjectPath(tpath),
		dbus.WithMatchInterface(pkTxIface),
	); err != nil {
		return err
	}
	defer func() {
		_ = conn.RemoveMatchSignal(
			dbus.WithMatchObjectPath(tpath),
			dbus.WithMatchInterface(pkTxIface),
		)
	}()

	// The Status property carries the live phase, the only signal during
	// dnf5's long silent depsolve. Best-effort: labels are cosmetic, so a
	// failure here must not fail the upgrade.
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchObjectPath(tpath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
	); err == nil {
		defer func() {
			_ = conn.RemoveMatchSignal(
				dbus.WithMatchObjectPath(tpath),
				dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
			)
		}()
	}

	sigs := make(chan *dbus.Signal, 128)
	conn.Signal(sigs)
	defer conn.RemoveSignal(sigs)

	// Method returns once the request is accepted; results arrive as signals.
	tx := conn.Object(pkService, tpath)
	if call := tx.CallWithContext(ctx, method, 0, args...); call.Err != nil {
		return call.Err
	}

	for {
		select {
		case <-ctx.Done():
			// Abort the daemon-side transaction rather than leaving an upgrade
			// running after cancellation. Use a detached timeout since ctx is
			// already done.
			cancelCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = tx.CallWithContext(cancelCtx, pkTxIface+".Cancel", 0).Err
			cancel()
			return ctx.Err()
		case sig := <-sigs:
			if sig.Path != tpath {
				continue
			}
			short := sig.Name[strings.LastIndexByte(sig.Name, '.')+1:]
			switch short {
			case "ErrorCode":
				return pkErrorFromSignal(sig.Body)
			case "Finished":
				return pkExitError(sig.Body)
			default:
				if onSignal != nil {
					onSignal(short, sig.Body)
				}
			}
		}
	}
}

func pkRefreshMarkerPath() string {
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "spruce", "pk-refresh-needed")
}

func pkNeedsRefresh() bool {
	p := pkRefreshMarkerPath()
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func pkMarkNeedsRefresh() {
	p := pkRefreshMarkerPath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	_ = os.WriteFile(p, nil, 0o644)
}

func pkClearNeedsRefresh() {
	if p := pkRefreshMarkerPath(); p != "" {
		_ = os.Remove(p)
	}
}

func refreshCache(ctx context.Context, conn *dbus.Conn, force bool) error {
	tpath, err := createTransaction(ctx, conn)
	if err != nil {
		return err
	}
	return runTransaction(ctx, conn, tpath, pkTxIface+".RefreshCache", []any{force}, nil)
}

// Refresh implements core.Refresher, forcing PackageKit to re-fetch repository
// metadata so stale mirror caches don't survive an explicit user rescan.
func (PackageKit) Refresh(ctx context.Context) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if err := refreshCache(ctx, conn, true); err != nil {
		return err
	}
	pkClearNeedsRefresh()
	return nil
}

func (p PackageKit) Check(ctx context.Context) ([]core.Update, error) {
	return p.CheckProgressive(ctx, nil)
}

// CheckProgressive implements core.ProgressiveChecker so the UI can display
// updates as soon as GetUpdates finishes while Resolve (installed versions)
// and GetDetails (download sizes) run in follow-up transactions.
func (PackageKit) CheckProgressive(ctx context.Context, emit func([]core.Update)) ([]core.Update, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()

	// If a prior Apply hit a package-download error (e.g. superseded RPMs on
	// mirrors), force-refresh repo metadata once before querying updates again.
	if pkNeedsRefresh() {
		if refreshCache(ctx, conn, true) == nil {
			pkClearNeedsRefresh()
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	tpath, err := createTransaction(ctx, conn)
	if err != nil {
		return nil, err
	}

	var raw []core.Update
	err = runTransaction(ctx, conn, tpath,
		pkTxIface+".GetUpdates", []any{uint64(0)},
		func(name string, body []any) {
			if name != "Package" || len(body) < 2 {
				return
			}
			pkgID, _ := body[1].(string)
			n, v := parsePackageID(pkgID)
			raw = append(raw, core.Update{
				Name:       n,
				NewVersion: v,
				Source:     "system",
				Ref:        pkgID,
				Kind:       "package",
			})
		})
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}

	// Look up local source-package metadata right away (~15ms read-only) so
	// subpackages appear condensed on the very first progressive paint. Falls
	// back to GetDetails URL grouping below when unavailable.
	sources := resolveLocalSources(ctx, pkBackendName(ctx, conn), raw)
	if emit != nil {
		emit(condensePackageKitUpdates(raw, sources, nil))
	}

	// GetUpdates only reports the candidate version; resolve installed versions
	// in a second transaction (deduplicating multilib names). Best-effort: on
	// failure CurrentVersion stays empty.
	seenNames := make(map[string]bool, len(raw))
	names := make([]string, 0, len(raw))
	for _, u := range raw {
		if !seenNames[u.Name] {
			seenNames[u.Name] = true
			names = append(names, u.Name)
		}
	}
	if installed := resolveInstalled(ctx, conn, names); installed != nil {
		for i := range raw {
			raw[i].CurrentVersion = installed[pkgKey(raw[i].Ref)]
		}
		if emit != nil {
			emit(condensePackageKitUpdates(raw, sources, nil))
		}
	}

	// Best-effort: on error sizes stay unknown (0) and URL fallback is skipped.
	ids := make([]string, len(raw))
	for i, u := range raw {
		ids[i] = u.Ref
	}
	details := resolveDetails(ctx, conn, ids)
	if details != nil {
		for i := range raw {
			raw[i].SizeBytes = details[raw[i].Ref].size
		}
	}
	return condensePackageKitUpdates(raw, sources, details), nil
}

// resolveDetails returns each package's download size and upstream URL keyed by
// package_id, fetched in one GetDetails transaction. Returns nil on any error.
func resolveDetails(ctx context.Context, conn *dbus.Conn, ids []string) map[string]pkDetails {
	if len(ids) == 0 {
		return nil
	}
	tpath, err := createTransaction(ctx, conn)
	if err != nil {
		return nil
	}
	details := map[string]pkDetails{}
	err = runTransaction(ctx, conn, tpath,
		pkTxIface+".GetDetails", []any{ids},
		func(name string, body []any) {
			if name != "Details" {
				return
			}
			if id, d, ok := parseDetails(body); ok {
				details[id] = d
			}
		})
	if err != nil {
		return nil
	}
	return details
}

// parseDetails pulls a package_id, download size, and upstream URL from a
// Details signal, handling both the a{sv} dict form (dnf5) and the older
// positional form (id, license, group, detail, url, size). A cached update's
// download size is 0 and stays unknown rather than falling back to the much
// larger installed size.
func parseDetails(body []any) (id string, d pkDetails, ok bool) {
	if len(body) == 1 {
		m, isMap := body[0].(map[string]dbus.Variant)
		if !isMap {
			return "", pkDetails{}, false
		}
		if v, has := m["package-id"]; has {
			id, _ = v.Value().(string)
		}
		if v, has := m["download-size"]; has {
			if n, good := toUint(v.Value()); good {
				d.size = int64(n)
			}
		}
		if v, has := m["url"]; has {
			d.url, _ = v.Value().(string)
		}
		return id, d, id != ""
	}
	if len(body) >= 6 {
		id, _ = body[0].(string)
		d.url, _ = body[4].(string)
		if n, good := toUint(body[5]); good {
			d.size = int64(n)
		}
		return id, d, id != ""
	}
	return "", pkDetails{}, false
}

// resolveInstalled returns installed versions for the given package names,
// keyed by name;arch so multilib packages (same name, different arch) don't
// clobber each other. Returns nil on any error.
func resolveInstalled(ctx context.Context, conn *dbus.Conn, names []string) map[string]string {
	ids, err := resolveInstalledIDs(ctx, conn, names)
	if err != nil {
		return nil
	}
	versions := map[string]string{}
	for _, id := range ids {
		_, v := parsePackageID(id)
		versions[pkgKey(id)] = v
	}
	return versions
}

// resolveInstalledIDs returns the package_id of every installed version of the
// given names; install-only packages such as kernels can have several.
func resolveInstalledIDs(ctx context.Context, conn *dbus.Conn, names []string) ([]string, error) {
	tpath, err := createTransaction(ctx, conn)
	if err != nil {
		return nil, err
	}
	var ids []string
	err = runTransaction(ctx, conn, tpath,
		pkTxIface+".Resolve", []any{pkFilterInstalled, names},
		func(name string, body []any) {
			if name != "Package" || len(body) < 2 {
				return
			}
			if id, _ := body[1].(string); id != "" {
				ids = append(ids, id)
			}
		})
	return ids, err
}

func (p PackageKit) Plan(ctx context.Context, selected []core.Update) (core.Plan, error) {
	return core.Plan{Backend: p.Name(), Selected: selected, NeedsRoot: true}, nil
}

func (PackageKit) Apply(ctx context.Context, plan core.Plan) (<-chan core.ProgressEvent, error) {
	events := make(chan core.ProgressEvent, 64)

	members := pkPlanMembers(plan.Selected)
	ids := make([]string, 0, len(members))
	for _, u := range members {
		if u.Ref != "" {
			ids = append(ids, u.Ref)
		}
	}

	go func() {
		defer close(events)

		// dnf5's SIMULATE flag isn't reliably honored (it has applied for real), so
		// dry runs skip UpdatePackages entirely rather than trusting it.
		if plan.DryRun {
			events <- core.ProgressEvent{Kind: core.EventLog, Source: "system",
				Text: "(dry run — preview only, PackageKit is not invoked)"}
			for _, u := range plan.Selected {
				events <- core.ProgressEvent{Kind: core.EventPhase, Source: "system",
					Item: u.Name, Phase: "Would update"}
				events <- core.ProgressEvent{Kind: core.EventItemDone, Source: "system", OK: true}
			}
			events <- core.ProgressEvent{Kind: core.EventDone, Source: "system", OK: true}
			return
		}

		conn, err := dbus.ConnectSystemBus()
		if err != nil {
			events <- core.ProgressEvent{Kind: core.EventError, Source: "system", Text: err.Error()}
			events <- core.ProgressEvent{Kind: core.EventDone, Source: "system"}
			return
		}
		defer func() { _ = conn.Close() }()

		tpath, err := createTransaction(ctx, conn)
		if err != nil {
			events <- core.ProgressEvent{Kind: core.EventError, Source: "system", Text: err.Error()}
			events <- core.ProgressEvent{Kind: core.EventDone, Source: "system"}
			return
		}

		// Polkit prompts here. Dry runs returned above and never reach this
		// mutating call.
		track := newPkApply(plan.Selected, func(ev core.ProgressEvent) {
			select {
			case events <- ev:
			case <-ctx.Done():
			}
		})
		track.enableHookWatcher(ctx, packageKitPID(ctx, conn))
		defer track.stopHooks()
		err = runTransaction(ctx, conn, tpath,
			pkTxIface+".UpdatePackages", []any{pkFlagOnlyTrusted, ids}, track.signal)
		track.stopHooks()
		if track.installStarted && pkIsLockError(err) {
			track.send(core.ProgressEvent{Kind: core.EventStatus, Phase: "verifying installed packages…"})
			if pkVerifyInstalled(ctx, members, pkVerifyTimeout, pkVerifyInterval,
				func(ctx context.Context, names []string) ([]string, error) {
					return resolveInstalledIDs(ctx, conn, names)
				}) {
				track.send(core.ProgressEvent{Kind: core.EventLog,
					Text: "PackageKit reported a lock error after installing (" + err.Error() +
						"), but every selected package is at its new version"})
				for _, u := range plan.Selected {
					track.finish(u.Name)
				}
				err = nil
			}
		}
		if err != nil {
			if pkIsDownloadError(err) {
				pkMarkNeedsRefresh()
			}
			events <- core.ProgressEvent{Kind: core.EventError, Source: "system", Text: formatPkApplyError(err)}
		}
		events <- core.ProgressEvent{Kind: core.EventDone, Source: "system", OK: err == nil}
	}()

	return events, nil
}

// pkErrorLabel maps common PkErrorEnum values to a human-readable fallback when
// PackageKit omits ErrorCode details.
func pkErrorLabel(code uint64) string {
	switch code {
	case pkErrorNoNetwork:
		return "no network connection"
	case pkErrorGPGFailure, pkErrorCannotInstallRepoUnsigned, pkErrorCannotUpdateRepoUnsigned:
		return "package signature verification failed"
	case pkErrorPackageDownloadFailed, pkErrorNoMoreMirrorsToTry:
		return "failed to download packages"
	case pkErrorDepResolutionFailed:
		return "dependency resolution failed"
	case pkErrorTransactionError:
		return "package transaction failed"
	case pkErrorTransactionCancelled:
		return "transaction cancelled"
	case pkErrorCannotGetLock:
		return "could not acquire package manager lock"
	case pkErrorFileConflicts:
		return "file conflict in transaction"
	case pkErrorPackageConflicts:
		return "package conflict in transaction"
	case pkErrorNoSpaceOnDevice:
		return "not enough disk space"
	case pkErrorNotAuthorized:
		return "authorization failed"
	default:
		return fmt.Sprintf("PackageKit error (%d)", code)
	}
}

func pkExitLabel(exit uint64) string {
	switch exit {
	case pkExitCancelled:
		return "transaction cancelled"
	case pkExitKeyRequired:
		return "repository GPG key import required"
	case pkExitEulaRequired:
		return "license agreement required"
	case pkExitKilled:
		return "transaction killed"
	case pkExitNeedUntrusted:
		return "untrusted packages require confirmation"
	default:
		return "package transaction failed"
	}
}

// pkStatusLabel maps a PkStatusEnum (sequential, not a bitfield) to a phase
// label, or "" for statuses not worth surfacing so the UI keeps its prior
// label.
func pkStatusLabel(status uint64) string {
	switch status {
	case 1, 30: // WAIT, WAITING_FOR_LOCK
		return "waiting…"
	case 31: // WAITING_FOR_AUTH
		return "waiting for authorization…"
	case 2: // SETUP
		return "setting up…"
	case 7: // REFRESH_CACHE
		return "refreshing cache…"
	case 27: // LOADING_CACHE
		return "loading cache…"
	case 13: // DEP_RESOLVE
		return "resolving dependencies…"
	case 8, 20, 21, 22, 23, 24, 25: // DOWNLOAD + DOWNLOAD_*
		return "downloading…"
	case 14: // SIG_CHECK
		return "checking signatures…"
	case 15: // TEST_COMMIT
		return "testing changes…"
	case 9: // INSTALL
		return "installing…"
	case 10: // UPDATE
		return "updating…"
	case 16: // COMMIT
		return "applying changes…"
	case 6: // REMOVE
		return "removing…"
	case 11: // CLEANUP
		return "cleaning up…"
	case 36: // RUN_HOOK
		return "running hooks…"
	default:
		return ""
	}
}

// parsePackageID splits a PackageKit package_id ("name;version;arch;data").
func parsePackageID(id string) (name, version string) {
	parts := strings.Split(id, ";")
	if len(parts) > 0 {
		name = parts[0]
	}
	if len(parts) > 1 {
		version = parts[1]
	}
	return
}

// pkgKey is the "name;arch" portion of a package_id, stable across installed
// and candidate versions even on multilib systems.
func pkgKey(id string) string {
	parts := strings.Split(id, ";")
	name, arch := "", ""
	if len(parts) > 0 {
		name = parts[0]
	}
	if len(parts) > 2 {
		arch = parts[2]
	}
	return name + ";" + arch
}

// toUint coerces the various unsigned integer types D-Bus may hand back.
func toUint(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint32:
		return uint64(n), true
	case uint64:
		return n, true
	case int32:
		return uint64(n), true
	case int64:
		return uint64(n), true
	default:
		return 0, false
	}
}
