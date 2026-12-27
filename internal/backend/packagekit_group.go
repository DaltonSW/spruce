package backend

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

// pkDetails carries the per-package metadata parsed from a PackageKit Details
// signal: download size plus upstream URL (used as a fallback grouping key when
// local source-package metadata isn't available).
type pkDetails struct {
	size int64
	url  string
}

// pkBackendName queries the PackageKit daemon's BackendName property (e.g.
// "dnf5", "apt", "alpm") so local source-package lookups only touch the package
// database that PackageKit actually manages. Returns "" on any error.
func pkBackendName(ctx context.Context, conn *dbus.Conn) string {
	var name string
	err := conn.Object(pkService, pkRootPath).
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, pkService, "BackendName").
		Store(&name)
	if err != nil {
		return ""
	}
	return name
}

// resolveLocalSources maps installed packages to their upstream source package
// name (RPM SOURCERPM, dpkg source:Package, or pacman pkgbase) using strictly
// read-only local package-database queries. Returned keys include both
// "name;arch" and a bare "name" fallback. Returns nil when unsupported or on
// error, letting callers fall back to PackageKit GetDetails URL grouping.
func resolveLocalSources(ctx context.Context, backendName string, ups []core.Update) map[string]string {
	if len(ups) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ups))
	names := make([]string, 0, len(ups))
	for _, u := range ups {
		if u.Name != "" && !seen[u.Name] {
			seen[u.Name] = true
			names = append(names, u.Name)
		}
	}
	switch strings.ToLower(backendName) {
	case "dnf", "dnf5", "yum", "zypp", "hawkey":
		return resolveRPMSources(ctx, names)
	case "apt", "aptcc":
		return resolveDPKGSources(ctx, names)
	case "alpm":
		return resolvePacmanSources("/var/lib/pacman/local", names)
	default:
		return nil
	}
}

const sourceQueryChunk = 250

func resolveRPMSources(ctx context.Context, names []string) map[string]string {
	if _, err := exec.LookPath("rpm"); err != nil {
		return nil
	}
	out := map[string]string{}
	for start := 0; start < len(names); start += sourceQueryChunk {
		end := min(start+sourceQueryChunk, len(names))
		argv := append([]string{"-q", "--qf", "%{NAME}\t%{ARCH}\t%{SOURCERPM}\n", "--"}, names[start:end]...)
		cmd := exec.CommandContext(ctx, "rpm", argv...)
		cmd.Env = envBase()
		// rpm -q exits non-zero when any requested name is absent while still
		// printing all found packages to stdout, so parse stdout regardless.
		raw, _ := cmd.Output()
		if ctx.Err() != nil {
			return nil
		}
		for k, v := range parseRPMSources(string(raw)) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseRPMSources parses tab-separated "name\tarch\tsourcerpm" lines from
// `rpm -q --qf`. Non-matching lines (such as "package foo is not installed")
// are skipped.
func parseRPMSources(raw string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		parts := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(parts) != 3 {
			continue
		}
		name, arch, srpm := parts[0], parts[1], parts[2]
		src := parseSourceRPM(srpm)
		if name == "" || src == "" {
			continue
		}
		if arch != "" {
			out[name+";"+arch] = src
		}
		if _, exists := out[name]; !exists {
			out[name] = src
		}
	}
	return out
}

// parseSourceRPM extracts the source package name from an RPM SOURCERPM value
// like "sssd-2.13.2-2.fc45.src.rpm" -> "sssd".
func parseSourceRPM(srpm string) string {
	srpm = strings.TrimSpace(srpm)
	if srpm == "" || srpm == "(none)" {
		return ""
	}
	for _, suffix := range []string{".src.rpm", ".nosrc.rpm"} {
		if trimmed, ok := strings.CutSuffix(srpm, suffix); ok {
			srpm = trimmed
			break
		}
	}
	// Strip "-<release>" then "-<version>".
	i := strings.LastIndexByte(srpm, '-')
	if i <= 0 {
		return ""
	}
	j := strings.LastIndexByte(srpm[:i], '-')
	if j <= 0 {
		return ""
	}
	return srpm[:j]
}

func resolveDPKGSources(ctx context.Context, names []string) map[string]string {
	if _, err := exec.LookPath("dpkg-query"); err != nil {
		return nil
	}
	out := map[string]string{}
	for start := 0; start < len(names); start += sourceQueryChunk {
		end := min(start+sourceQueryChunk, len(names))
		argv := append([]string{"-W", "-f=${Package}\t${Architecture}\t${source:Package}\n", "--"}, names[start:end]...)
		cmd := exec.CommandContext(ctx, "dpkg-query", argv...)
		cmd.Env = envBase()
		raw, _ := cmd.Output()
		if ctx.Err() != nil {
			return nil
		}
		for k, v := range parseDPKGSources(string(raw)) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parseDPKGSources parses tab-separated "pkg\tarch\tsource" lines from
// `dpkg-query -W`.
func parseDPKGSources(raw string) map[string]string {
	out := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		parts := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(parts) != 3 {
			continue
		}
		name, arch, src := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2])
		if name == "" {
			continue
		}
		if src == "" {
			src = name
		}
		if arch != "" {
			out[name+";"+arch] = src
		}
		if _, exists := out[name]; !exists {
			out[name] = src
		}
	}
	return out
}

// resolvePacmanSources reads %NAME%/%BASE% from Arch's local pacman database
// for the requested package names.
func resolvePacmanSources(localDir string, names []string) map[string]string {
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return nil
	}
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	out := map[string]string{}
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		// Directory names are "<pkgname>-<pkgver>-<pkgrel>". Strip the last
		// two hyphen-separated components to quickly filter to wanted names.
		dirName := de.Name()
		i := strings.LastIndexByte(dirName, '-')
		if i <= 0 {
			continue
		}
		j := strings.LastIndexByte(dirName[:i], '-')
		if j <= 0 || !wanted[dirName[:j]] {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(localDir, dirName, "desc"))
		if err != nil {
			continue
		}
		name, arch, base := parsePacmanDesc(string(raw))
		if name == "" {
			continue
		}
		if base == "" {
			base = name
		}
		if arch != "" {
			out[name+";"+arch] = base
		}
		if _, exists := out[name]; !exists {
			out[name] = base
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func parsePacmanDesc(raw string) (name, arch, base string) {
	var section string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			section = ""
			continue
		}
		if strings.HasPrefix(line, "%") && strings.HasSuffix(line, "%") {
			section = line
			continue
		}
		switch section {
		case "%NAME%":
			name = line
		case "%ARCH%":
			arch = line
		case "%BASE%":
			base = line
		}
	}
	return name, arch, base
}

// umbrellaURLs are generic upstream homepages shared by unrelated packages
// that happen to share a version number, excluded from URL-based fallback
// grouping.
var umbrellaURLs = map[string]bool{
	"http://www.x.org":            true,
	"https://www.x.org":           true,
	"http://x.org":                true,
	"https://x.org":               true,
	"http://www.gnu.org":          true,
	"https://www.gnu.org":         true,
	"http://fedoraproject.org":    true,
	"https://fedoraproject.org":   true,
	"https://pagure.io":           true,
	"https://github.com":          true,
	"https://gitlab.com":          true,
	"https://www.freedesktop.org": true,
	"http://www.freedesktop.org":  true,
}

func normalizeGroupURL(raw string) string {
	u := strings.TrimSpace(strings.ToLower(raw))
	u = strings.TrimRight(u, "/")
	if u == "" || u == "(none)" || umbrellaURLs[u] {
		return ""
	}
	return u
}

// pkgRepo returns the repository/data segment of a PackageKit package_id.
func pkgRepo(id string) string {
	parts := strings.Split(id, ";")
	if len(parts) > 3 {
		return parts[3]
	}
	return ""
}

// condensePackageKitUpdates rolls subpackages built from the same source
// package (and multilib arch twins) into grouped core.Update rows while keeping
// every underlying package in Update.Members so UpdatePackages still upgrades
// them all. Output is sorted alphabetically by display name.
func condensePackageKitUpdates(raw []core.Update, sources map[string]string, details map[string]pkDetails) []core.Update {
	if len(raw) == 0 {
		return nil
	}

	type bucket struct {
		explicitName string
		members      []core.Update
	}
	buckets := map[string]*bucket{}
	var order []string

	for _, u := range raw {
		var key, explicit string
		if sources != nil {
			if src := sources[pkgKey(u.Ref)]; src != "" {
				key = "src\x00" + src
				explicit = src
			} else if src := sources[u.Name]; src != "" {
				key = "src\x00" + src
				explicit = src
			}
		}
		if key == "" && details != nil {
			if d, ok := details[u.Ref]; ok {
				if normURL := normalizeGroupURL(d.url); normURL != "" && u.NewVersion != "" {
					key = "url\x00" + pkgRepo(u.Ref) + "\x00" + normURL + "\x00" + u.NewVersion
				}
			}
		}
		if key == "" {
			// Collapse multilib pairs (same Name + NewVersion, different arch)
			// even without source or URL metadata.
			key = "pkg\x00" + u.Name + "\x00" + u.NewVersion
			explicit = u.Name
		}

		b, ok := buckets[key]
		if !ok {
			b = &bucket{explicitName: explicit}
			buckets[key] = b
			order = append(order, key)
		}
		b.members = append(b.members, u)
	}

	out := make([]core.Update, 0, len(order))
	for _, key := range order {
		b := buckets[key]
		slices.SortFunc(b.members, func(a, c core.Update) int {
			if d := strings.Compare(a.Name, c.Name); d != 0 {
				return d
			}
			return strings.Compare(a.Ref, c.Ref)
		})
		if len(b.members) == 1 {
			u := b.members[0]
			u.Members = nil
			out = append(out, u)
			continue
		}

		groupName := chooseGroupName(b.explicitName, b.members)
		rep := pickRepresentative(groupName, b.members)
		curVer := rep.CurrentVersion
		if curVer == "" {
			for _, m := range b.members {
				if m.CurrentVersion != "" {
					curVer = m.CurrentVersion
					break
				}
			}
		}
		var totalSize int64
		for _, m := range b.members {
			totalSize += m.SizeBytes
		}
		out = append(out, core.Update{
			Name:           groupName,
			CurrentVersion: curVer,
			NewVersion:     rep.NewVersion,
			Source:         rep.Source,
			Repo:           rep.Repo,
			Ref:            rep.Ref,
			SizeBytes:      totalSize,
			Kind:           rep.Kind,
			Members:        slices.Clone(b.members),
		})
	}

	// Ensure every Update.Name (and therefore Update.ID()) is unique even if
	// an inferred URL group name collides with another entry.
	nameCounts := make(map[string]int, len(out))
	for _, u := range out {
		nameCounts[u.Name]++
	}
	if len(nameCounts) < len(out) {
		seen := make(map[string]int, len(out))
		for i := range out {
			n := out[i].Name
			if nameCounts[n] <= 1 {
				continue
			}
			seen[n]++
			if seen[n] > 1 && out[i].NewVersion != "" {
				out[i].Name = n + " (" + out[i].NewVersion + ")"
			}
		}
	}

	slices.SortFunc(out, func(a, b core.Update) int {
		if d := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// chooseGroupName selects a concise, recognizable display name for a condensed
// group. Multilib twins keep their shared package name; otherwise an explicit
// source package name wins, falling back to the majority name prefix.
func chooseGroupName(explicit string, members []core.Update) string {
	allSame := true
	for _, m := range members[1:] {
		if m.Name != members[0].Name {
			allSame = false
			break
		}
	}
	if allSame {
		return members[0].Name
	}
	if explicit != "" {
		return explicit
	}
	return inferGroupName(members)
}

// inferGroupName picks a group name from member package names when no local
// source-package metadata is available (pure-PackageKit URL fallback).
func inferGroupName(members []core.Update) string {
	// If one member's full name is a hyphen-delimited prefix of at least half
	// the group (e.g. "git" in git/git-core/git-subtree/perl-Git), use it.
	names := make([]string, len(members))
	for i, m := range members {
		names[i] = m.Name
	}
	bestExact, bestExactCount := "", 0
	for _, cand := range names {
		count := 0
		for _, n := range names {
			if n == cand || strings.HasPrefix(n, cand+"-") {
				count++
			}
		}
		if count > bestExactCount || (count == bestExactCount && (bestExact == "" || len(cand) < len(bestExact))) {
			bestExact = cand
			bestExactCount = count
		}
	}
	if bestExactCount*2 >= len(names) && bestExactCount > 1 {
		return bestExact
	}

	// Otherwise look for a majority leading hyphen segment (e.g. "sssd" across
	// sssd-common, sssd-client, sssd-kcm, libsss_*).
	counts := map[string]int{}
	for _, n := range names {
		seg, _, _ := strings.Cut(n, "-")
		counts[seg]++
	}
	bestSeg, bestCount := "", 0
	for seg, c := range counts {
		if c > bestCount || (c == bestCount && seg < bestSeg) {
			bestSeg = seg
			bestCount = c
		}
	}
	if bestCount*2 >= len(names) && bestCount > 1 {
		// Extend to a longer common hyphen prefix among matching members (e.g.
		// "kde-settings" across kde-settings-plasma, kde-settings-sddm).
		var matching [][]string
		for _, n := range names {
			if n == bestSeg || strings.HasPrefix(n, bestSeg+"-") {
				matching = append(matching, strings.Split(n, "-"))
			}
		}
		prefix := matching[0]
		for _, segs := range matching[1:] {
			limit := min(len(prefix), len(segs))
			k := 0
			for k < limit && prefix[k] == segs[k] {
				k++
			}
			prefix = prefix[:k]
		}
		if len(prefix) > 0 {
			return strings.Join(prefix, "-")
		}
		return bestSeg
	}

	// Last resort: shortest member name.
	best := names[0]
	for _, n := range names[1:] {
		if len(n) < len(best) || (len(n) == len(best) && n < best) {
			best = n
		}
	}
	return best
}

// pickRepresentative picks the member whose version/repo best represents the
// group: an exact name match wins (e.g. "brltty" over "brlapi"), then the
// shortest "<group>-*" subpackage, then the shortest member overall.
func pickRepresentative(groupName string, members []core.Update) core.Update {
	for _, m := range members {
		if m.Name == groupName {
			return m
		}
	}
	bestIdx := -1
	prefix := groupName + "-"
	for i, m := range members {
		if strings.HasPrefix(m.Name, prefix) {
			if bestIdx < 0 || len(m.Name) < len(members[bestIdx].Name) {
				bestIdx = i
			}
		}
	}
	if bestIdx >= 0 {
		return members[bestIdx]
	}
	best := members[0]
	for _, m := range members[1:] {
		if len(m.Name) < len(best.Name) {
			best = m
		}
	}
	return best
}

// pkPlanMembers flattens condensed groups back into the underlying packages so
// UpdatePackages and post-install verification always act on every package_id.
func pkPlanMembers(selected []core.Update) []core.Update {
	var out []core.Update
	for _, u := range selected {
		if len(u.Members) > 0 {
			out = append(out, u.Members...)
		} else {
			out = append(out, u)
		}
	}
	return out
}
