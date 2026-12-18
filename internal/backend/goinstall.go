package backend

import (
	"context"
	"debug/buildinfo"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"

	"golang.org/x/mod/semver"

	"go.dalton.dog/spruce/internal/core"
	"go.dalton.dog/spruce/internal/ptyrun"
)

// Go manages binaries installed via `go install`. With no native "outdated",
// it reads each binary's embedded build info in-process, resolves latest
// versions in one batched `go list -m ...@latest` call, and diffs with semver.
type Go struct{}

func (Go) Name() string  { return "go" }
func (Go) Icon() string  { return "" }       // nf-seti-go
func (Go) Color() string { return "#00add8" } // gopher cyan — the Go brand

func (Go) Available() bool {
	_, err := exec.LookPath("go")
	return err == nil
}

// goEnv stops `go` from downloading a newer toolchain just because a binary
// declares one — we only want to query and install, not bootstrap a compiler.
func goEnv() []string {
	return append(envBase(), "GOTOOLCHAIN=local")
}

// goBin holds the parsed build info for one installed Go binary.
type goBin struct {
	name    string // binary basename, e.g. "gopls"
	module  string // for version resolution
	pkg     string // for `go install`
	version string // installed version, e.g. "v0.14.2"
}

func (Go) Check(ctx context.Context) ([]core.Update, error) {
	dir, err := goBinDir(ctx)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		// No bin dir means nothing was ever `go install`ed — not an error.
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	// Non-Go files, unreadable binaries, and locally-built (devel) binaries
	// have no upstream version to compare and are skipped silently. Reading
	// build info in-process avoids spawning `go version -m` per binary.
	var bins []goBin
	seenMods := map[string]bool{}
	var modules []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		bi, err := buildinfo.ReadFile(path)
		if err != nil {
			continue
		}
		if b, ok := parseBuildInfo(e.Name(), bi); ok {
			bins = append(bins, b)
			if !seenMods[b.module] {
				seenMods[b.module] = true
				modules = append(modules, b.module)
			}
		}
	}
	if len(bins) == 0 {
		return nil, nil
	}

	latestByMod := goLatestVersions(ctx, modules)
	var out []core.Update
	for _, b := range bins {
		latest := latestByMod[b.module]
		if latest == "" || semver.Compare(latest, b.version) <= 0 {
			continue // no resolvable newer version
		}
		out = append(out, core.Update{
			Name:           b.name,
			CurrentVersion: b.version,
			NewVersion:     latest,
			Source:         "go",
			Kind:           "binary",
			Repo:           b.module,
			Ref:            b.pkg,
		})
	}
	return out, nil
}

// goBinDir returns the directory `go install` writes to: $GOBIN if set, else
// the first entry of $GOPATH/bin.
func goBinDir(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "go", "env", "GOBIN", "GOPATH").Output()
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
		return strings.TrimSpace(lines[0]), nil
	}
	if len(lines) > 1 {
		if paths := filepath.SplitList(strings.TrimSpace(lines[1])); len(paths) > 0 && paths[0] != "" {
			return filepath.Join(paths[0], "bin"), nil
		}
	}
	return "", fmt.Errorf("go: neither GOBIN nor GOPATH is set")
}

// parseBuildInfo extracts the module path, package path, and installed version
// from embedded Go build info. Reports ok=false for a missing module or a
// locally-built "(devel)" binary.
func parseBuildInfo(name string, bi *debug.BuildInfo) (goBin, bool) {
	if bi == nil || bi.Main.Path == "" || bi.Main.Version == "" || bi.Main.Version == "(devel)" {
		return goBin{}, false
	}
	pkg := bi.Path
	if pkg == "" {
		pkg = bi.Main.Path
	}
	return goBin{
		name:    name,
		module:  bi.Main.Path,
		pkg:     pkg,
		version: bi.Main.Version,
	}, true
}

// goLatestVersions resolves the newest version of each module in one batched
// `go list -m -e` invocation, returning a map of module path -> version.
// Running from os.TempDir isolates the query from any go.mod/vendor in cwd.
func goLatestVersions(ctx context.Context, modules []string) map[string]string {
	if len(modules) == 0 {
		return nil
	}
	args := make([]string, 0, len(modules)+4)
	args = append(args, "list", "-m", "-e", "-f", "{{.Path}}\t{{.Version}}\t{{if .Error}}{{.Error.Err}}{{end}}")
	for _, m := range modules {
		args = append(args, m+"@latest")
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Env = goEnv()
	cmd.Dir = os.TempDir()
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseGoLatestList(string(out))
}

// parseGoLatestList parses tab-separated lines from goLatestVersions, skipping
// entries that reported a module error or an empty version.
func parseGoLatestList(out string) map[string]string {
	res := make(map[string]string)
	for raw := range strings.SplitSeq(out, "\n") {
		line := strings.TrimRight(raw, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		modPath := strings.TrimSpace(fields[0])
		ver := strings.TrimSpace(fields[1])
		errMsg := ""
		if len(fields) >= 3 {
			errMsg = strings.TrimSpace(fields[2])
		}
		if modPath == "" || ver == "" || errMsg != "" {
			continue
		}
		res[modPath] = ver
	}
	return res
}

func (g Go) Plan(ctx context.Context, selected []core.Update) (core.Plan, error) {
	// `go install` writes to the user's GOBIN — no root, no dependency preview.
	return core.Plan{Backend: g.Name(), Selected: selected, NeedsRoot: false}, nil
}

func (g Go) Apply(ctx context.Context, plan core.Plan) (<-chan core.ProgressEvent, error) {
	events := make(chan core.ProgressEvent, 64)

	go func() {
		defer close(events)

		if plan.DryRun {
			// `go install` has no dry-run flag, so never invoke it here —
			// report what would run and stop.
			for _, u := range plan.Selected {
				events <- core.ProgressEvent{Kind: core.EventLog, Source: "go",
					Text: fmt.Sprintf("(dry run — would run: go install %s@latest)", g.installTarget(u))}
			}
			events <- core.ProgressEvent{Kind: core.EventDone, Source: "go", OK: true}
			return
		}

		for _, u := range plan.Selected {
			if ctx.Err() != nil {
				break
			}
			g.runInstall(ctx, events, u)
		}
		events <- core.ProgressEvent{Kind: core.EventDone, Source: "go", OK: ctx.Err() == nil}
	}()

	return events, nil
}

// installTarget is the package path passed to `go install`, from the update's
// opaque Ref (set in Check); it falls back to the name if Ref is empty.
func (Go) installTarget(u core.Update) string {
	if u.Ref != "" {
		return u.Ref
	}
	return u.Name
}

// runInstall streams one `go install <pkg>@latest`. go's output is sparse, so
// the phase is fixed per binary and completion is inferred from a clean exit.
func (g Go) runInstall(ctx context.Context, events chan<- core.ProgressEvent, u core.Update) {
	target := g.installTarget(u)
	events <- core.ProgressEvent{Kind: core.EventPhase, Source: "go", Item: u.Name, Phase: "Installing"}

	argv := []string{"go", "install", target + "@latest"}
	chunks, done := ptyrun.Stream(ctx, argv, ptyrun.Options{Env: goEnv()})

	var carry string
	emit := func(line string) {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return
		}
		events <- core.ProgressEvent{Kind: core.EventLog, Source: "go", Item: u.Name, Text: line}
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
		events <- core.ProgressEvent{Kind: core.EventError, Source: "go", Item: u.Name, Text: err.Error()}
		return
	}
	events <- core.ProgressEvent{Kind: core.EventItemDone, Source: "go", Item: u.Name, OK: true}
}
