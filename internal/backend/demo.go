package backend

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"go.dalton.dog/spruce/internal/core"
)

// DemoBackends returns fake backends for --demo that cover every panel state:
// a big scrolling staged list (with progressive check streaming), small lists
// for every supported manager, an up-to-date backend, plan notes, live log
// output, and an apply that fails partway.
func DemoBackends() []core.Backend {
	// A package downloads in 4 ticks of applyStep and installs in ~2 more. The
	// smaller managers are paced so everything finishes smoothly within ~16s.
	return []core.Backend{
		demoBackend{name: "system", icon: PackageKit{}.Icon(), color: "#a3be8c", count: 42, checkDelay: 3600 * time.Millisecond, applyStep: 90 * time.Millisecond, staged: true},
		demoBackend{name: "brew", icon: Brew{}.Icon(), color: "#f6b552", count: 6, checkDelay: 1200 * time.Millisecond, applyStep: 420 * time.Millisecond},
		demoBackend{name: "flatpak", icon: Flatpak{}.Icon(), color: "#4a90d9", count: 3, checkDelay: 2200 * time.Millisecond, applyStep: 560 * time.Millisecond, failApply: true},
		demoBackend{name: "snap", icon: Snap{}.Icon(), color: "#e95420", count: 0, checkDelay: 800 * time.Millisecond, applyStep: 500 * time.Millisecond},
		demoBackend{name: "go", icon: Go{}.Icon(), color: "#00add8", count: 4, checkDelay: 1600 * time.Millisecond, applyStep: 540 * time.Millisecond},
		demoBackend{name: "npm", icon: Npm{}.Icon(), color: "#cb3837", count: 5, checkDelay: 1900 * time.Millisecond, applyStep: 460 * time.Millisecond},
		demoBackend{name: "pipx", icon: Pipx{}.Icon(), color: "#ffd43b", count: 3, checkDelay: 1400 * time.Millisecond, applyStep: 520 * time.Millisecond},
		demoBackend{name: "uv", icon: Uv{}.Icon(), color: "#de5fe9", count: 2, checkDelay: 1000 * time.Millisecond, applyStep: 620 * time.Millisecond},
	}
}

type demoPkg struct {
	name string
	cur  string
	next string
	size int64
}

var demoCatalog = map[string][]demoPkg{
	"brew": {
		{name: "ripgrep", cur: "14.1.0", next: "14.1.1"},
		{name: "fastfetch", cur: "2.72.0", next: "2.73.0"},
		{name: "neovim", cur: "0.10.3", next: "0.10.4"},
		{name: "gh", cur: "2.66.1", next: "2.67.0"},
		{name: "bat", cur: "0.24.0", next: "0.25.0"},
		{name: "fzf", cur: "0.59.0", next: "0.60.2"},
	},
	"flatpak": {
		{name: "org.mozilla.firefox", cur: "135.0", next: "136.0", size: 96_000_000},
		{name: "com.bitwarden.desktop", cur: "2025.2.0", next: "2025.2.1", size: 112_000_000},
		{name: "org.freedesktop.Platform", cur: "24.08", next: "24.08.14", size: 48_000_000},
	},
	"go": {
		{name: "gopls", cur: "v0.17.1", next: "v0.18.1"},
		{name: "golangci-lint", cur: "v1.63.4", next: "v1.64.5"},
		{name: "staticcheck", cur: "v0.5.1", next: "v0.6.0"},
		{name: "vhs", cur: "v0.8.0", next: "v0.9.0"},
	},
	"npm": {
		{name: "typescript", cur: "5.7.3", next: "5.8.2"},
		{name: "eslint", cur: "9.20.0", next: "9.21.0"},
		{name: "prettier", cur: "3.5.1", next: "3.5.3"},
		{name: "pnpm", cur: "10.4.1", next: "10.5.2"},
		{name: "tsx", cur: "4.19.2", next: "4.19.3"},
	},
	"pipx": {
		{name: "black", cur: "24.10.0", next: "25.1.0"},
		{name: "httpie", cur: "3.2.3", next: "3.2.4"},
		{name: "pre-commit", cur: "4.0.1", next: "4.1.0"},
	},
	"uv": {
		{name: "ruff", cur: "0.9.6", next: "0.9.9"},
		{name: "mypy", cur: "1.14.1", next: "1.15.0"},
	},
}

var demoSystemNames = []string{
	"kernel", "mesa", "systemd", "glibc",
	"openssl-libs", "curl", "git", "openssh-clients",
	"pipewire", "wireplumber", "wayland-protocols", "gtk4",
	"glib2", "gnutls", "sqlite-libs", "python3-libs",
	"llvm", "podman", "crun", "containers-common",
	"NetworkManager", "bluez", "dbus-broker", "polkit",
	"flatpak-libs", "ostree-libs", "rpm-libs", "dnf5",
	"vim-enhanced", "bash", "coreutils", "util-linux",
	"tzdata", "ca-certificates", "amd-gpu-firmware", "pango",
	"cairo", "harfbuzz", "fontconfig", "libwayland-client",
	"gstreamer1", "vulkan-loader",
}

// demoSystemGroups populates Update.Members on selected system entries so
// --demo showcases PackageKit's (+N) subpackage condensing and tooltips.
var demoSystemGroups = map[string][]string{
	"kernel":  {"kernel", "kernel-core", "kernel-modules", "kernel-modules-core"},
	"mesa":    {"mesa-dri-drivers", "mesa-filesystem", "mesa-libEGL", "mesa-libGL", "mesa-vulkan-drivers"},
	"systemd": {"systemd", "systemd-libs", "systemd-networkd", "systemd-udev"},
	"curl":    {"curl", "libcurl"},
	"git":     {"git", "git-core", "git-core-doc"},
	"llvm":    {"llvm-libs", "clang-libs", "lld-libs"},
	"dnf5":    {"dnf5", "libdnf5"},
}

type demoBackend struct {
	name       string
	icon       string
	color      string
	count      int
	checkDelay time.Duration
	applyStep  time.Duration // per-package apply pacing; see DemoBackends
	failApply  bool          // emit an error partway through Apply
	staged     bool          // download everything, then install (PackageKit-style)
}

func (d demoBackend) Name() string  { return d.name }
func (d demoBackend) Icon() string  { return d.icon }
func (d demoBackend) Color() string { return d.color }
func (demoBackend) Available() bool { return true }

func (d demoBackend) buildUpdates() []core.Update {
	if cat, ok := demoCatalog[d.name]; ok && d.count <= len(cat) {
		ups := make([]core.Update, 0, d.count)
		for i := range d.count {
			p := cat[i]
			ups = append(ups, core.Update{
				Name:           p.name,
				CurrentVersion: p.cur,
				NewVersion:     p.next,
				Source:         d.name,
				Kind:           "package",
				SizeBytes:      p.size,
			})
		}
		return ups
	}
	ups := make([]core.Update, 0, d.count)
	for i := range d.count {
		name := fmt.Sprintf("%s-package-%02d", d.name, i)
		if d.name == "system" && i < len(demoSystemNames) {
			name = demoSystemNames[i]
		}
		pinned := d.name == "system" && i%13 == 0
		cur := fmt.Sprintf("1.%d.0", i%9)
		next := fmt.Sprintf("1.%d.1", i%9)
		size := int64(40_000+i*97_000) * int64(1+i%7)
		u := core.Update{
			Name:           name,
			CurrentVersion: cur,
			NewVersion:     next,
			Source:         d.name,
			Kind:           "package",
			Pinned:         pinned,
			// Tens of kB to ~200 MB.
			SizeBytes: size,
		}
		if d.name == "system" {
			if memberNames, ok := demoSystemGroups[name]; ok {
				perSize := size / int64(len(memberNames))
				members := make([]core.Update, len(memberNames))
				for j, mn := range memberNames {
					members[j] = core.Update{
						Name:           mn,
						CurrentVersion: cur,
						NewVersion:     next,
						Source:         d.name,
						Kind:           "package",
						SizeBytes:      perSize,
					}
				}
				u.Members = members
			}
		}
		ups = append(ups, u)
	}
	return ups
}

func (d demoBackend) Check(ctx context.Context) ([]core.Update, error) {
	return d.CheckProgressive(ctx, nil)
}

// CheckProgressive implements core.ProgressiveChecker for staged demo backends
// (mirroring PackageKit streaming GetUpdates, then Resolve, then GetDetails).
func (d demoBackend) CheckProgressive(ctx context.Context, emit func([]core.Update)) ([]core.Update, error) {
	ups := d.buildUpdates()
	if !d.staged || emit == nil || len(ups) == 0 {
		if !sleep(ctx, d.checkDelay) {
			return nil, ctx.Err()
		}
		return ups, nil
	}

	step := d.checkDelay / 3
	if !sleep(ctx, step) {
		return nil, ctx.Err()
	}
	// Stage 1: names + new versions (CurrentVersion and SizeBytes not yet resolved).
	stage1 := slices.Clone(ups)
	for i := range stage1 {
		stage1[i].CurrentVersion = ""
		stage1[i].SizeBytes = 0
	}
	emit(stage1)

	if !sleep(ctx, step) {
		return nil, ctx.Err()
	}
	// Stage 2: installed versions resolved.
	stage2 := slices.Clone(ups)
	for i := range stage2 {
		stage2[i].SizeBytes = 0
	}
	emit(stage2)

	if !sleep(ctx, d.checkDelay-2*step) {
		return nil, ctx.Err()
	}
	return ups, nil
}

func (d demoBackend) Plan(_ context.Context, selected []core.Update) (core.Plan, error) {
	plan := core.Plan{
		Backend:   d.name,
		Selected:  selected,
		NeedsRoot: d.name == "system" || d.name == "snap",
	}
	if d.name == "brew" && len(selected) > 0 {
		plan.Notes = []string{
			"brew will also upgrade 1 dependent package:",
			"libgit2 1.8.4 -> 1.9.0 (2.4MB)",
		}
	}
	return plan, nil
}

func (d demoBackend) Apply(ctx context.Context, plan core.Plan) (<-chan core.ProgressEvent, error) {
	events := make(chan core.ProgressEvent, 64)

	go func() {
		defer close(events)
		emit := func(ev core.ProgressEvent) bool {
			ev.Source = d.name
			select {
			case <-ctx.Done():
				return false
			case events <- ev:
				return true
			}
		}

		if plan.DryRun {
			emit(core.ProgressEvent{Kind: core.EventLog, Text: "(demo dry run — nothing changes)"})
		}
		if d.staged {
			d.applyStaged(ctx, plan, emit)
			return
		}

		for i, u := range plan.Selected {
			if !emit(core.ProgressEvent{Kind: core.EventPhase, Item: u.Name, Phase: "Downloading"}) {
				return
			}
			for f := 0.25; f <= 1.0; f += 0.25 {
				if !sleep(ctx, jitter(d.applyStep)) ||
					!emit(core.ProgressEvent{Kind: core.EventProgress, Item: u.Name, Fraction: f}) {
					return
				}
			}
			if !emit(core.ProgressEvent{Kind: core.EventPhase, Item: u.Name, Phase: "Installing"}) {
				return
			}
			if !emit(core.ProgressEvent{Kind: core.EventLog, Item: u.Name, Text: demoLogLine(d.name, u)}) {
				return
			}
			if !sleep(ctx, jitter(2*d.applyStep)) {
				return
			}

			// Fail one item midway (a single-package install succeeds). Like
			// real backends, keep applying the rest rather than aborting.
			if d.failApply && len(plan.Selected) > 1 && i == len(plan.Selected)/2 {
				if !emit(core.ProgressEvent{Kind: core.EventError, Item: u.Name, Text: "simulated failure during install"}) {
					return
				}
				continue
			}
			if !emit(core.ProgressEvent{Kind: core.EventItemDone, Item: u.Name, OK: true}) {
				return
			}
		}
		emit(core.ProgressEvent{Kind: core.EventDone, OK: true})
	}()

	return events, nil
}

func demoLogLine(source string, u core.Update) string {
	switch source {
	case "brew":
		return fmt.Sprintf("==> Pouring %s--%s.bottle.tar.gz", u.Name, u.NewVersion)
	case "flatpak":
		return fmt.Sprintf("Updating %s (%s)", u.Name, u.NewVersion)
	case "go":
		return fmt.Sprintf("go install %s@%s", u.Name, u.NewVersion)
	case "npm":
		return fmt.Sprintf("changed 1 package (%s@%s)", u.Name, u.NewVersion)
	case "pipx":
		return fmt.Sprintf("upgraded package %s from %s to %s", u.Name, u.CurrentVersion, u.NewVersion)
	case "uv":
		return fmt.Sprintf("Updated %s %s -> %s", u.Name, u.CurrentVersion, u.NewVersion)
	default:
		return fmt.Sprintf("upgrading %s (%s)", u.Name, u.NewVersion)
	}
}

// applyStaged mimics a PackageKit transaction: fetch everything, a silent
// test-commit gap, then install (with unselected deps mixed in) and clean up.
func (d demoBackend) applyStaged(ctx context.Context, plan core.Plan, emit func(core.ProgressEvent) bool) {
	n := len(plan.Selected)
	deps := n / 4
	steps := float64(2*n + deps + 4) // download + install + deps + commit gap
	step := 0.0
	overall := func() bool {
		step++
		return emit(core.ProgressEvent{Kind: core.EventOverall, Fraction: min(step/steps, 1)})
	}
	if !emit(core.ProgressEvent{Kind: core.EventStatus, Phase: "downloading…"}) {
		return
	}
	for _, u := range plan.Selected {
		if !emit(core.ProgressEvent{Kind: core.EventPhase, Item: u.Name, Phase: "Downloading", Stage: core.StageDownload}) {
			return
		}
		for f := 0.5; f <= 1.0; f += 0.5 {
			if !sleep(ctx, jitter(d.applyStep/2)) ||
				!emit(core.ProgressEvent{Kind: core.EventProgress, Item: u.Name, Fraction: f, Stage: core.StageDownload}) {
				return
			}
		}
		if !overall() {
			return
		}
	}
	if !emit(core.ProgressEvent{Kind: core.EventPhase, Stage: core.StageInstall}) ||
		!emit(core.ProgressEvent{Kind: core.EventStatus, Phase: "testing changes…"}) {
		return
	}
	for range 4 {
		if !sleep(ctx, 6*d.applyStep) || !overall() {
			return
		}
	}
	if !emit(core.ProgressEvent{Kind: core.EventStatus, Phase: "updating…"}) {
		return
	}
	for i, u := range plan.Selected {
		names := []string{u.Name}
		if deps > 0 && i%4 == 3 {
			names = append([]string{fmt.Sprintf("lib%s-dep-%02d", d.name, i)}, names...)
		}
		for _, name := range names {
			if !emit(core.ProgressEvent{Kind: core.EventPhase, Item: name, Phase: "Updating", Stage: core.StageInstall}) ||
				!sleep(ctx, jitter(2*d.applyStep)) || !overall() {
				return
			}
		}
		if !emit(core.ProgressEvent{Kind: core.EventItemDone, Item: u.Name, OK: true}) {
			return
		}
	}
	if !emit(core.ProgressEvent{Kind: core.EventStatus, Phase: "cleaning up…"}) || !sleep(ctx, 8*d.applyStep) {
		return
	}
	emit(core.ProgressEvent{Kind: core.EventDone, OK: true})
}

// jitter scales d by a random factor in [0.65, 1.35] so demo packages don't all
// install at exactly the same cadence.
func jitter(d time.Duration) time.Duration {
	return time.Duration(float64(d) * (0.65 + 0.7*rand.Float64()))
}

// sleep waits for d or until ctx is cancelled, reporting whether it slept fully.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
