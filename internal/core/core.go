// Package core defines the backend-agnostic data model and interface. The TUI
// only ever talks to these types; every per-tool difference stays inside a
// backend implementation.
package core

import (
	"context"
	"fmt"
	"time"
)

// Update is one upgradable item, normalized across package managers.
type Update struct {
	Name           string
	CurrentVersion string
	NewVersion     string

	Source    string // which backend produced it, e.g. "brew", "flatpak"
	Repo      string // backend-specific origin (tap, remote, repo), optional
	Ref       string // opaque backend handle (e.g. PackageKit package_id), optional
	SizeBytes int64  // download size if known, else 0
	Pinned    bool
	Kind      string // "package", "cask", "formula", "app", "snap", ...

	// Members holds the underlying packages when a backend condenses related
	// subpackages (e.g. RPM/deb packages built from the same source package, or
	// multilib twins) into one row. Nil/empty for standalone updates.
	Members []Update
}

// ID is a stable identifier for selection bookkeeping in the UI.
func (u Update) ID() string { return u.Source + "/" + u.Name }

// DisplayName returns Name annotated with (+N) when this update condenses
// multiple underlying packages.
func (u Update) DisplayName() string {
	if len(u.Members) > 1 {
		return fmt.Sprintf("%s (+%d)", u.Name, len(u.Members)-1)
	}
	return u.Name
}

// PackageCount returns the number of underlying packages represented by u.
func (u Update) PackageCount() int {
	if len(u.Members) > 1 {
		return len(u.Members)
	}
	return 1
}

// Plan is what Apply would do — fuel for the review/confirm screen.
type Plan struct {
	Backend   string
	Selected  []Update
	NeedsRoot bool // satisfied via polkit/snapd, not raw sudo
	DryRun    bool
	// Notes are shown before committing: extra deps, removals, warnings.
	Notes []string
	// AutoConfirmPrompts lets a backend suppress its own confirmation prompts
	// (e.g. brew's ask-mode); the TUI already got the user's consent.
	AutoConfirmPrompts bool
}

// EventKind classifies a ProgressEvent so the UI knows which fields matter.
type EventKind int

const (
	EventPhase    EventKind = iota // high-level stage ("Downloading", "Installing")
	EventProgress                  // numeric progress for the current item/txn
	EventLog                       // a raw line from the tool
	EventPrompt                    // tool is blocked asking a question
	EventItemDone                  // one package finished
	EventError                     // something went wrong
	EventDone                      // the whole transaction finished
	// EventStatus is a transaction-wide phase label (no item), carried in
	// Phase. Distinct from EventPhase so it never disturbs per-package state.
	EventStatus
	EventOverall // whole-transaction progress (Fraction 0–1, or <0 for indeterminate; Remaining)
)

// Stage says which half of a batched transaction an item event belongs to, for
// backends (PackageKit) that download everything first, then install.
type Stage int

const (
	StageNone     Stage = iota // backend doesn't distinguish stages
	StageDownload              // fetching; the item isn't applied yet
	StageInstall
)

// ProgressEvent is the single currency Apply streams back to the UI.
// Most fields are optional; the UI reads whatever is relevant per Kind.
type ProgressEvent struct {
	Kind     EventKind
	Source   string // backend name, for routing to the right panel
	Item     string
	Phase    string  // for EventPhase
	Fraction float64 // 0.0–1.0 for EventProgress
	Text     string  // log line / prompt question / error message
	OK       bool    // for EventDone / EventItemDone
	Stage    Stage   // for EventPhase / EventProgress
	// Remaining is EventOverall's time-left estimate; 0 means unknown.
	Remaining time.Duration
}

// Backend is one package manager. Implementations live in internal/backend.
type Backend interface {
	// Name is a stable identifier, e.g. "system", "brew", "flatpak", "snap".
	Name() string

	// Icon is a short glyph (emoji or Nerd Font rune) shown beside the name;
	// may be "".
	Icon() string

	// Color is the backend's accent as a lipgloss color string (ANSI index or
	// hex); "" uses the UI default.
	Color() string

	// Available reports whether this manager exists on the current system
	// (binary on PATH, daemon socket present, D-Bus name owned, ...).
	Available() bool

	// Check refreshes metadata and returns what can be upgraded. Read-only.
	Check(ctx context.Context) ([]Update, error)

	// Plan resolves a selection into a concrete preview. Read-only.
	Plan(ctx context.Context, selected []Update) (Plan, error)

	// Apply executes the upgrade in its own goroutine, streaming events until
	// the channel closes, and must respect ctx cancellation. A backend that
	// hits an interactive prompt emits EventPrompt rather than blocking.
	Apply(ctx context.Context, plan Plan) (<-chan ProgressEvent, error)
}

// ProgressiveChecker is an optional extension to Backend for managers whose
// Check obtains an initial update list before slower metadata enrichment
// (e.g. PackageKit's GetUpdates followed by Resolve and GetDetails). Calling
// emit with intermediate snapshots lets the UI populate rows right away while
// enrichment finishes; the final return value is authoritative.
type ProgressiveChecker interface {
	CheckProgressive(ctx context.Context, emit func([]Update)) ([]Update, error)
}

// Refresher is an optional extension to Backend for managers that cache
// repository metadata locally (e.g. PackageKit, Homebrew). Called before
// Check on an explicit user rescan so stale caches are forced fresh.
type Refresher interface {
	Refresh(ctx context.Context) error
}
