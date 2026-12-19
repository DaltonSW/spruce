// Package version checks GitHub for a newer spruce release. Any failure
// (offline, rate-limited, unparseable) is swallowed rather than shown.
package version

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"runtime/debug"
	"strings"
	"time"
)

// latestReleaseURL is spruce's newest non-prerelease. Unauthenticated rate
// limits are plenty for a once-per-launch check.
const latestReleaseURL = "https://api.github.com/repos/DaltonSW/spruce/releases/latest"

// githubRelease is the subset of the releases JSON we care about.
type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

// Result is the outcome of a check; when Available is false the other fields
// are zero.
type Result struct {
	Available bool
	Latest    string
	URL       string
}

// ResolveDev builds a descriptive version for a build whose ldflags-stamped
// cmd.Version was left at "dev". It prefers Go's embedded build info (correct
// for `go install`ed binaries run from anywhere) and only falls back to git in
// the cwd, which works only from inside the checkout. Never errors.
func ResolveDev() string {
	if v := fromBuildInfo(); v != "" {
		return v
	}

	tag := gitTag()
	commit := gitShortCommit()
	parts := make([]string, 0, 3)
	if tag != "" {
		parts = append(parts, tag)
	}
	if commit != "" {
		parts = append(parts, commit)
	}
	if len(parts) == 0 {
		return "dev"
	}
	parts = append(parts, "dev")
	return strings.Join(parts, "-")
}

// fromBuildInfo derives a version from embedded build info. Via
// `go install module@version`, Main.Version is the resolved tag and is
// returned as-is. A local build reports "(devel)", so the embedded
// vcs.revision/vcs.modified settings build a "<rev>-dev" string instead.
// Returns "" if build info has nothing usable.
func fromBuildInfo() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}

	var revision string
	var modified bool
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if revision == "" {
		return ""
	}
	if len(revision) > 12 {
		revision = revision[:12]
	}
	if modified {
		return revision + "-dev-dirty"
	}
	return revision + "-dev"
}

// gitTag returns the most recent tag reachable from HEAD, or "" on failure.
func gitTag() string {
	out, err := exec.Command("git", "describe", "--tags", "--abbrev=0").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gitShortCommit returns HEAD's abbreviated hash, or "" on failure.
func gitShortCommit() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Check reports whether GitHub's latest spruce release is newer than current.
// Bounded by a 10s timeout; any error returns a zero Result.
func Check(ctx context.Context, current string) Result {
	if !shouldCheck(current) {
		return Result{}
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return Result{}
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Result{}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Result{}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Result{}
	}

	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return Result{}
	}
	rel.TagName = strings.TrimSpace(rel.TagName)
	if rel.TagName == "" {
		return Result{}
	}

	if !isNewer(current, rel.TagName) {
		return Result{}
	}
	return Result{Available: true, Latest: rel.TagName, URL: rel.HTMLURL}
}

// shouldCheck skips only an empty version. A dev version like "abc1234-dev"
// is still checked: isNewer ranks its non-numeric leading segment below any
// numbered release, so it surfaces "update available".
func shouldCheck(current string) bool {
	return strings.TrimSpace(current) != ""
}

// segment is one dotted piece of a version: leading number plus the rest.
type segment struct {
	num  int
	rest string
}

// isNewer reports whether latest is higher than current (either may carry a
// leading "v"), comparing dotted segments left to right. Non-numeric segments
// fall back to string comparison.
func isNewer(current, latest string) bool {
	current = strings.TrimPrefix(strings.TrimSpace(current), "v")
	latest = strings.TrimPrefix(strings.TrimSpace(latest), "v")
	if current == "" || latest == "" {
		return false
	}

	c := splitVersion(current)
	l := splitVersion(latest)
	n := max(len(c), len(l))
	for i := range n {
		cv, lv := segAt(c, i), segAt(l, i)
		if cv.num != lv.num {
			return lv.num > cv.num
		}
		if cv.rest != lv.rest {
			return lv.rest > cv.rest
		}
	}
	return false
}

func splitVersion(s string) []segment {
	parts := strings.Split(s, ".")
	out := make([]segment, len(parts))
	for i, p := range parts {
		out[i] = parseSegment(p)
	}
	return out
}

func segAt(segs []segment, i int) segment {
	if i < len(segs) {
		return segs[i]
	}
	return segment{}
}

// parseSegment splits one dotted piece into a leading integer and the
// remaining text. "2" → {2, ""}; "1rc1" → {1, "rc1"}; "alpha" → {0, "alpha"}.
func parseSegment(s string) segment {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	num := 0
	for _, ch := range s[:i] {
		num = num*10 + int(ch-'0')
	}
	return segment{num: num, rest: s[i:]}
}
