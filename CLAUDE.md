# CLAUDE.md

`spruce` is a Go (1.27+) + Charm **v2** (`charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`) + Bloom (`bloomfx.dev/bloom`, `bloomfx.dev/petals`) TUI front-end over system package managers (PackageKit/D-Bus, `brew`, `flatpak`, snapd REST, `go`, `npm`, `pipx`, `uv`). It drives the real tools and never reimplements a package manager. AppImage is out of scope.

## Commands

```sh
go run . --demo        # fake backends covering every panel state (fastest UI loop)
go run . --dry-run     # read-only simulation
go test -race ./...    # all tests
go vet ./... && gofmt -l internal/
```

## Architecture

**Core boundary:** `internal/tui` depends only on `internal/core` and `internal/backend`'s registry—never on a specific manager.

- `internal/core` — `Backend` plus optional `ProgressiveChecker` and `Refresher`; data types `Update`, `Plan`, `ProgressEvent`. Read this first.
- `internal/backend` — one file per manager (`packagekit.go` + `packagekit_apply.go` + `packagekit_group.go` + `packagekit_hooks.go`, `brew.go`, `flatpak.go`, `snap.go`, `goinstall.go`, `npm.go`, `pipx.go`, `uv.go`, `demo.go`), Nerd Font icons via `github.com/lrstanley/go-nf`, shared PTY helper in `util.go`, discovery in `registry.go`. Register new backends **only** in `all()` in `registry.go`.
- `internal/ptyrun` — PTY streaming helper with non-TTY stdin and process-group cancellation.
- `internal/tui` — Bubble Tea v2 + Bloom state machine (`Discovering → Selecting → Reviewing → Applying → Done`, pointer-receiver `Model` wired to `bloom.Root`) split across `model.go`, `messages.go`, `keys.go`, `theme.go`, `view.go`, `layout.go`, `modals.go`, `view_applying.go`, `format.go`, `comet.go`. Uses `petals/feedback` (spinners, progress bars, toasts), `petals/help` (`help.Bar` + `?` `help.Overlay`), `petals/nav` (`StatusBar`), and `petals/media/fig` (FIGlet banner).
- `internal/config` — atomic JSON prefs (`BrewAutoConfirm`, `IgnoredBackends`).
- `internal/version` — non-blocking GitHub release check.
- `cmd` — fang/cobra root command; `Version` stamped via `-ldflags "-X go.dalton.dog/spruce/cmd.Version=..."`.

## Contracts & Gotchas

- **Safety gate:** `Check` and `Plan` are strictly read-only; only `Apply` mutates (after review/confirm, or `-y`). Root goes through polkit/snapd—never raw `sudo`.
- **Never use PackageKit SIMULATE for dry-run:** dnf5 has been observed to ignore `SIMULATE` and apply for real. `PackageKit.Apply` skips `UpdatePackages` entirely on `plan.DryRun`—do not replace this with a simulate flag.
- **`Apply` contract:** run in a goroutine, return a channel closed on exit, respect `ctx` cancellation, emit `EventPrompt` on interactive prompts, and route via `ProgressEvent.Source`.
- **Staged vs. unstaged progress:** PackageKit condenses related subpackages into `Update.Members` (`packagekit_group.go`) and runs download then install in one transaction without native per-package completion; `pkApply` (`packagekit_apply.go`) aggregates per-member progress and infers `EventItemDone` from install transitions, `packagekit_hooks.go` watches `/proc` during `RUN_HOOK` indeterminate phases, and the TUI falls back to `srcState.markSeen` for unstaged backends.
- **Charm v2 paths:** always import `charm.land/...`, not `github.com/charmbracelet/...`.
