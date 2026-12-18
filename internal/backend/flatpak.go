package backend

import (
	"context"
	"os/exec"
	"strings"
	"sync"

	"github.com/dustin/go-humanize"

	"go.dalton.dog/spruce/internal/core"
	"go.dalton.dog/spruce/internal/ptyrun"
)

// Flatpak wraps the flatpak CLI. The list comes from `remote-ls --updates` with
// machine-readable columns; the upgrade is `flatpak update -y` under a PTY.
type Flatpak struct{}

func (Flatpak) Name() string  { return "flatpak" }
func (Flatpak) Icon() string  { return "" }       // nf-fa-cube
func (Flatpak) Color() string { return "#4a90d9" } // blue — the Flatpak brand

func (Flatpak) Available() bool {
	_, err := exec.LookPath("flatpak")
	return err == nil
}

func (Flatpak) Check(ctx context.Context) ([]core.Update, error) {
	// Query each remote separately so one broken remote doesn't fail the rest.
	remotes, err := flatpakRemotes(ctx)
	if err != nil {
		return nil, err
	}
	if len(remotes) == 0 {
		return nil, nil
	}

	// Run `flatpak list` and every remote's `remote-ls --updates` concurrently;
	// outputs stay in remote order so parsing is deterministic.
	var (
		installed map[string]flatpakInstall
		outputs   = make([][]byte, len(remotes))
		wg        sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		installed = flatpakInstalledVersions(ctx)
	}()
	for i, remote := range remotes {
		wg.Add(1)
		go func(i int, remote string) {
			defer wg.Done()
			cmd := exec.CommandContext(ctx, "flatpak", "remote-ls", remote, "--updates",
				"--columns=application,version,origin,commit,download-size")
			cmd.Env = envBase()
			out, _ := cmd.Output() // tolerate a failing remote
			outputs[i] = out
		}(i, remote)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return parseFlatpakUpdates(outputs, installed), nil
}

// parseFlatpakUpdates merges tab-separated `remote-ls --updates` outputs with
// installed version/commit info, deduplicating by app@origin.
func parseFlatpakUpdates(outputs [][]byte, installed map[string]flatpakInstall) []core.Update {
	seen := map[string]bool{}
	var ups []core.Update
	for _, out := range outputs {
		for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			if line == "" {
				continue
			}
			f := strings.Split(line, "\t")
			cur := installed[f[0]]
			u := core.Update{Source: "flatpak", Kind: "app", Name: f[0],
				CurrentVersion: cur.version}
			if len(f) > 1 {
				u.NewVersion = f[1]
			}
			if len(f) > 2 {
				u.Repo = f[2]
			}
			var newCommit string
			if len(f) > 3 {
				newCommit = f[3]
			}
			if len(f) > 4 {
				if n, err := humanize.ParseBytes(f[4]); err == nil {
					u.SizeBytes = int64(n)
				}
			}
			// Version often doesn't change between releases; fall back to the
			// commit when it matches: "1.2 (aaaaaaa) -> bbbbbbb".
			if u.NewVersion == u.CurrentVersion {
				from, to := shortCommit(cur.commit), shortCommit(newCommit)
				u.CurrentVersion = joinVersionCommit(u.CurrentVersion, from)
				if to != "" {
					u.NewVersion = to
				}
			}
			key := u.Name + "@" + u.Repo
			if seen[key] {
				continue
			}
			seen[key] = true
			ups = append(ups, u)
		}
	}
	return ups
}

// shortCommit truncates a flatpak commit hash to a git-like short form.
func shortCommit(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// joinVersionCommit renders a version with its disambiguating commit. With no
// version (common for runtimes) it shows just the commit.
func joinVersionCommit(version, commit string) string {
	if version == "" {
		return commit
	}
	return version + " (" + commit + ")"
}

// flatpakRemotes lists configured remote names.
func flatpakRemotes(ctx context.Context) ([]string, error) {
	cmd := exec.CommandContext(ctx, "flatpak", "remotes", "--columns=name")
	cmd.Env = envBase()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// flatpakInstall is the installed version plus its active commit, used to
// disambiguate updates whose version string doesn't change.
type flatpakInstall struct {
	version string
	commit  string
}

// flatpakInstalledVersions returns installed versions keyed by application id,
// or nil on error.
func flatpakInstalledVersions(ctx context.Context) map[string]flatpakInstall {
	// No --app filter: the updates list includes runtimes, so we need their
	// installed versions too.
	cmd := exec.CommandContext(ctx, "flatpak", "list",
		"--columns=application,version,active")
	cmd.Env = envBase()
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	versions := map[string]flatpakInstall{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		inst := flatpakInstall{version: f[1]}
		if len(f) > 2 {
			inst.commit = f[2]
		}
		versions[f[0]] = inst
	}
	return versions
}

func (f Flatpak) Plan(ctx context.Context, selected []core.Update) (core.Plan, error) {
	return core.Plan{Backend: f.Name(), Selected: selected, NeedsRoot: false}, nil
}

func (f Flatpak) Apply(ctx context.Context, plan core.Plan) (<-chan core.ProgressEvent, error) {
	events := make(chan core.ProgressEvent, 64)

	go func() {
		defer close(events)
		if plan.DryRun {
			events <- core.ProgressEvent{Kind: core.EventLog, Source: "flatpak",
				Text: "(dry run — fetching only, not deploying)"}
		}
		for _, u := range plan.Selected {
			if ctx.Err() != nil {
				break
			}
			f.runUpdate(ctx, events, u, plan.DryRun)
		}
		events <- core.ProgressEvent{Kind: core.EventDone, Source: "flatpak", OK: ctx.Err() == nil}
	}()

	return events, nil
}

// runUpdate streams a single `flatpak update -y --noninteractive <name>`. One
// app per invocation lets us announce the active item up front and mark it
// done from its own process exit, rather than inferring completion from a
// shared multi-app stream.
func (f Flatpak) runUpdate(ctx context.Context, events chan<- core.ProgressEvent, u core.Update, dryRun bool) {
	argv := []string{"flatpak", "update", "-y", "--noninteractive"}
	if dryRun {
		// --no-deploy fetches the update but never deploys it: safe & repeatable.
		argv = append(argv, "--no-deploy")
	}
	argv = append(argv, u.Name)

	events <- core.ProgressEvent{Kind: core.EventPhase, Source: "flatpak", Item: u.Name, Phase: "Updating"}

	chunks, done := ptyrun.Stream(ctx, argv, ptyrun.Options{Env: envBase()})

	var carry string
	emit := func(line string) {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return
		}
		events <- core.ProgressEvent{Kind: core.EventLog, Source: "flatpak", Item: u.Name, Text: line}
		if strings.HasPrefix(line, "Updating") || strings.HasPrefix(line, "Installing") {
			events <- core.ProgressEvent{Kind: core.EventPhase, Source: "flatpak", Item: u.Name, Phase: "Updating"}
		}
	}

	for ch := range chunks {
		carry += ch.Data
		for {
			i := strings.IndexByte(carry, '\n')
			if i < 0 {
				break
			}
			emit(carry[:i])
			carry = carry[i+1:]
		}
	}
	emit(carry)

	if err := <-done; err != nil {
		events <- core.ProgressEvent{Kind: core.EventError, Source: "flatpak", Item: u.Name, Text: err.Error()}
		return
	}
	events <- core.ProgressEvent{Kind: core.EventItemDone, Source: "flatpak", Item: u.Name, OK: true}
}
