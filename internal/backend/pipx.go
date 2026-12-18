package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"go.dalton.dog/spruce/internal/core"
	"go.dalton.dog/spruce/internal/ptyrun"
)

// Pipx manages Python CLI tools installed via `pipx install`. With no native
// "outdated", `pipx list --json` is cross-checked against PyPI's latest
// release per package.
type Pipx struct{}

func (Pipx) Name() string  { return "pipx" }
func (Pipx) Icon() string  { return "" }       // nf-dev-python
func (Pipx) Color() string { return "#ffd43b" } // Python yellow

func (Pipx) Available() bool {
	_, err := exec.LookPath("pipx")
	return err == nil
}

// pipxEnv keeps pipx's output parseable. With uv on PATH pipx forwards to uv's
// colored/spinner output, so it needs uvEnv's vars too.
func pipxEnv() []string {
	return append(envBase(), "NO_COLOR=1", "UV_NO_PROGRESS=1")
}

// pipxListJSON is the subset of `pipx list --json` we use: each venv's main
// package.
type pipxListJSON struct {
	Venvs map[string]struct {
		Metadata struct {
			MainPackage struct {
				Package        string `json:"package"`
				PackageVersion string `json:"package_version"`
				Pinned         bool   `json:"pinned"`
			} `json:"main_package"`
		} `json:"metadata"`
	} `json:"venvs"`
}

func (Pipx) Check(ctx context.Context) ([]core.Update, error) {
	cmd := exec.CommandContext(ctx, "pipx", "list", "--json")
	cmd.Env = pipxEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var lst pipxListJSON
	if err := json.Unmarshal(out, &lst); err != nil {
		return nil, err
	}

	type installed struct {
		name    string
		version string
		pinned  bool
	}
	var pkgs []installed
	for _, v := range lst.Venvs {
		mp := v.Metadata.MainPackage
		if mp.Package == "" || mp.PackageVersion == "" {
			continue
		}
		pkgs = append(pkgs, installed{mp.Package, mp.PackageVersion, mp.Pinned})
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].name < pkgs[j].name })

	// Resolution hits PyPI per package; fan out with a bounded pool.
	ups := make([]core.Update, len(pkgs))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range pkgs {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p installed) {
			defer wg.Done()
			defer func() { <-sem }()
			latest := pypiLatestVersion(ctx, p.name)
			if latest == "" || latest == p.version {
				return // up to date, or couldn't resolve — offer nothing
			}
			ups[i] = core.Update{
				Name:           p.name,
				CurrentVersion: p.version,
				NewVersion:     latest,
				Source:         "pipx",
				Kind:           "package",
				Pinned:         p.pinned,
			}
		}(i, p)
	}
	wg.Wait()

	// Compact away slots that produced no update.
	out2 := ups[:0]
	for _, u := range ups {
		if u.Name != "" {
			out2 = append(out2, u)
		}
	}
	return out2, nil
}

// pypiHTTPClient caps latency so one slow/unreachable package can't stall Check.
var pypiHTTPClient = &http.Client{Timeout: 10 * time.Second}

const (
	pypiCacheTTL     = 30 * time.Second
	pypiMaxBodyBytes = 16 << 20
)

type pypiCacheEntry struct {
	version string
	fetched time.Time
}

type pypiCall struct {
	done    chan struct{}
	version string
}

var (
	pypiMu       sync.Mutex
	pypiCache    = map[string]pypiCacheEntry{}
	pypiInflight = map[string]*pypiCall{}
)

// pypiCanonicalName normalizes a Python package name per PEP 503 so pipx and
// uv share cache and in-flight entries regardless of casing or separators.
func pypiCanonicalName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, "_", "-")
	name = strings.ReplaceAll(name, ".", "-")
	return name
}

// pypiLatestVersion resolves a package's newest release via PyPI's JSON API,
// deduplicating concurrent lookups across pipx and uv and caching results
// briefly. Returns "" on any failure.
func pypiLatestVersion(ctx context.Context, name string) string {
	key := pypiCanonicalName(name)
	now := time.Now()

	pypiMu.Lock()
	if ent, ok := pypiCache[key]; ok && now.Sub(ent.fetched) < pypiCacheTTL {
		pypiMu.Unlock()
		return ent.version
	}
	if call, ok := pypiInflight[key]; ok {
		pypiMu.Unlock()
		select {
		case <-call.done:
			return call.version
		case <-ctx.Done():
			return ""
		}
	}
	call := &pypiCall{done: make(chan struct{})}
	pypiInflight[key] = call
	pypiMu.Unlock()

	ver := fetchPyPILatestVersion(ctx, name)

	pypiMu.Lock()
	call.version = ver
	if ver != "" {
		pypiCache[key] = pypiCacheEntry{version: ver, fetched: time.Now()}
	}
	delete(pypiInflight, key)
	close(call.done)
	pypiMu.Unlock()
	return ver
}

func fetchPyPILatestVersion(ctx context.Context, name string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://pypi.org/pypi/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return ""
	}
	resp, err := pypiHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}

	var body struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, pypiMaxBodyBytes)).Decode(&body); err != nil {
		return ""
	}
	return body.Info.Version
}

func (p Pipx) Plan(ctx context.Context, selected []core.Update) (core.Plan, error) {
	plan := core.Plan{Backend: p.Name(), Selected: selected, NeedsRoot: false}
	for _, u := range selected {
		if u.Pinned {
			plan.Notes = append(plan.Notes, fmt.Sprintf(
				"%s is pinned (`pipx pin`) — spruce will skip it; run `pipx unpin %s` to allow upgrades.",
				u.Name, u.Name))
		}
	}
	return plan, nil
}

func (p Pipx) Apply(ctx context.Context, plan core.Plan) (<-chan core.ProgressEvent, error) {
	events := make(chan core.ProgressEvent, 64)

	go func() {
		defer close(events)

		if plan.DryRun {
			// pipx has no real dry-run flag, so never invoke it here — report
			// what would run and stop.
			for _, u := range plan.Selected {
				if u.Pinned {
					continue
				}
				events <- core.ProgressEvent{Kind: core.EventLog, Source: "pipx",
					Text: fmt.Sprintf("(dry run — would run: pipx upgrade %s)", u.Name)}
			}
			events <- core.ProgressEvent{Kind: core.EventDone, Source: "pipx", OK: true}
			return
		}

		for _, u := range plan.Selected {
			if ctx.Err() != nil {
				break
			}
			if u.Pinned {
				continue // never touch pinned packages; pipx would refuse anyway
			}
			p.runUpgrade(ctx, events, u)
		}
		events <- core.ProgressEvent{Kind: core.EventDone, Source: "pipx", OK: ctx.Err() == nil}
	}()

	return events, nil
}

// stripCursorVisibility removes the ANSI cursor hide/show sequences pipx's
// Rich-based spinner wraps around the run (unaffected by NO_COLOR).
func stripCursorVisibility(s string) string {
	s = strings.ReplaceAll(s, "\x1b[?25l", "")
	s = strings.ReplaceAll(s, "\x1b[?25h", "")
	return s
}

// runUpgrade streams one `pipx upgrade <pkg>`. Output is sparse, so
// completion is inferred from a clean exit.
func (Pipx) runUpgrade(ctx context.Context, events chan<- core.ProgressEvent, u core.Update) {
	events <- core.ProgressEvent{Kind: core.EventPhase, Source: "pipx", Item: u.Name, Phase: "Upgrading"}

	argv := []string{"pipx", "upgrade", u.Name}
	chunks, done := ptyrun.Stream(ctx, argv, ptyrun.Options{Env: pipxEnv()})

	var carry string
	emit := func(line string) {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return
		}
		events <- core.ProgressEvent{Kind: core.EventLog, Source: "pipx", Item: u.Name, Text: line}
	}

	for ch := range chunks {
		carry += stripCursorVisibility(ch.Data)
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
		events <- core.ProgressEvent{Kind: core.EventError, Source: "pipx", Item: u.Name, Text: err.Error()}
		return
	}
	events <- core.ProgressEvent{Kind: core.EventItemDone, Source: "pipx", Item: u.Name, OK: true}
}
