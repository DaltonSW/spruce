package backend

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

const hookPollInterval = 750 * time.Millisecond

// packageKitPID asks D-Bus for packagekitd's PID so the hook watcher can
// inspect its child processes in /proc. Best-effort: returns 0 on any error.
func packageKitPID(ctx context.Context, conn *dbus.Conn) int {
	var pid uint32
	err := conn.BusObject().CallWithContext(
		ctx, "org.freedesktop.DBus.GetConnectionUnixProcessID", 0, pkService,
	).Store(&pid)
	if err != nil {
		return 0
	}
	return int(pid)
}

// watchPackageKitHooks polls /proc for active descendant processes of
// packagekitd while RPM/dpkg/alpm post-install hooks run (PackageKit's dnf5
// backend emits no further signals after RUN_HOOK). Emits live EventStatus
// updates and deduplicated Activity Log lines as hooks change.
func watchPackageKitHooks(ctx context.Context, pkPID int, emit func(core.ProgressEvent)) {
	if pkPID <= 0 {
		return
	}

	var (
		lastLabel   string
		emptyStreak int
		logged      = map[string]bool{}
	)

	poll := func() {
		label, ok := scanHookProcess("/proc", pkPID)
		if !ok {
			if lastLabel != "" {
				emptyStreak++
				// Wait two polls before reverting so brief gaps between hooks
				// don't flicker back to the generic label.
				if emptyStreak >= 2 {
					lastLabel = ""
					emptyStreak = 0
					emit(core.ProgressEvent{
						Kind:   core.EventStatus,
						Source: "system",
						Phase:  "running hooks…",
					})
				}
			}
			return
		}
		emptyStreak = 0
		if label == lastLabel {
			return
		}
		lastLabel = label
		emit(core.ProgressEvent{
			Kind:   core.EventStatus,
			Source: "system",
			Phase:  label + "…",
		})
		if !logged[label] {
			logged[label] = true
			emit(core.ProgressEvent{
				Kind:   core.EventLog,
				Source: "system",
				Text:   "hook: " + label,
			})
		}
	}

	poll()
	ticker := time.NewTicker(hookPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			poll()
		}
	}
}

type procEntry struct {
	pid   int
	ppid  int
	comm  string
	depth int
}

// scanHookProcess inspects procRoot (normally "/proc") for descendants of
// rootPID and returns a human-readable description of the active hook.
func scanHookProcess(procRoot string, rootPID int) (string, bool) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return "", false
	}

	byPID := make(map[int]procEntry, len(entries))
	children := make(map[int][]int)
	for _, de := range entries {
		if !de.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(de.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procRoot, de.Name(), "stat"))
		if err != nil {
			continue
		}
		comm, ppid, ok := parseProcStatPPID(string(raw))
		if !ok {
			continue
		}
		byPID[pid] = procEntry{pid: pid, ppid: ppid, comm: comm}
		children[ppid] = append(children[ppid], pid)
	}

	// BFS from rootPID to collect all descendants with their depth.
	var desc []procEntry
	type qitem struct {
		pid   int
		depth int
	}
	queue := []qitem{{pid: rootPID, depth: 0}}
	visited := map[int]bool{rootPID: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		kids := children[cur.pid]
		sort.Ints(kids)
		for _, k := range kids {
			if visited[k] {
				continue
			}
			visited[k] = true
			e := byPID[k]
			e.depth = cur.depth + 1
			desc = append(desc, e)
			queue = append(queue, qitem{pid: k, depth: e.depth})
		}
	}
	if len(desc) == 0 {
		return "", false
	}

	// Prefer the highest-priority recognized system hook anywhere in the tree so
	// e.g. kernel-install -> dracut -> cp steadily reports "building initramfs
	// (dracut)" instead of flickering on short-lived leaf commands.
	bestRank := -1
	bestLabel := ""
	for _, e := range desc {
		if label, rank, ok := knownHookLabel(e.comm); ok && rank > bestRank {
			bestRank = rank
			bestLabel = label
		}
	}
	if bestLabel != "" {
		return bestLabel, true
	}

	// Fallback: shallowest non-wrapper descendant (so we report the hook command
	// rather than /bin/sh or a transient leaf helper).
	for _, e := range desc {
		if !isWrapperOrNoise(e.comm) {
			return "running " + e.comm, true
		}
	}
	return "", false
}

// parseProcStatPPID extracts the process name (comm) and parent PID from a
// Linux /proc/<pid>/stat line: "<pid> (<comm>) <state> <ppid> ...".
// comm may itself contain spaces or parentheses, so we locate the last ')'.
func parseProcStatPPID(statLine string) (comm string, ppid int, ok bool) {
	open := strings.IndexByte(statLine, '(')
	close := strings.LastIndexByte(statLine, ')')
	if open < 0 || close <= open+1 || close+2 >= len(statLine) {
		return "", 0, false
	}
	comm = statLine[open+1 : close]
	fields := strings.Fields(statLine[close+1:])
	if len(fields) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return "", 0, false
	}
	return comm, ppid, true
}

type hookInfo struct {
	label string
	rank  int // higher wins when multiple recognized hooks appear in one chain
}

var knownHooks = map[string]hookInfo{
	"dracut":                  {"building initramfs (dracut)", 100},
	"update-initramfs":        {"building initramfs (update-initramfs)", 100},
	"mkinitcpio":              {"building initramfs (mkinitcpio)", 100},
	"semodule":                {"rebuilding SELinux policy (semodule)", 95},
	"restorecon":              {"relabeling SELinux contexts (restorecon)", 90},
	"setfiles":                {"relabeling SELinux contexts (setfiles)", 90},
	"fixfiles":                {"relabeling SELinux contexts (fixfiles)", 90},
	"akmods":                  {"building kernel modules (akmods)", 90},
	"akmodsbuild":             {"building kernel modules (akmods)", 95},
	"dkms":                    {"building kernel modules (dkms)", 90},
	"rpmbuild":                {"building kernel modules (rpmbuild)", 85},
	"depmod":                  {"updating module dependencies (depmod)", 85},
	"grub2-mkconfig":          {"updating boot loader (grub2-mkconfig)", 85},
	"grub-mkconfig":           {"updating boot loader (grub-mkconfig)", 85},
	"grubby":                  {"updating boot loader (grubby)", 85},
	"bootctl":                 {"updating boot loader (bootctl)", 85},
	"kernel-install":          {"installing kernel (kernel-install)", 80},
	"mandb":                   {"updating man-db cache (mandb)", 70},
	"fc-cache":                {"rebuilding font cache (fc-cache)", 70},
	"systemd-hwdb":            {"updating hardware database (systemd-hwdb)", 70},
	"udevadm":                 {"reloading udev rules (udevadm)", 65},
	"systemd-tmpfiles":        {"applying tmpfiles rules", 60},
	"systemd-sysusers":        {"updating system users", 60},
	"systemctl":               {"reloading system services (systemctl)", 55},
	"glib-compile-schemas":    {"compiling GLib schemas", 60},
	"gtk-update-icon-cache":   {"updating icon cache", 60},
	"gtk4-update-icon-cache":  {"updating icon cache", 60},
	"update-desktop-database": {"updating desktop database", 60},
	"update-mime-database":    {"updating MIME database", 60},
	"update-ca-trust":         {"updating CA certificates", 65},
	"ldconfig":                {"updating library cache (ldconfig)", 50},
	"install-info":            {"updating info pages", 50},
}

func knownHookLabel(comm string) (string, int, bool) {
	if h, ok := knownHooks[comm]; ok {
		return h.label, h.rank, true
	}
	// /proc/<pid>/stat truncates comm to 15 bytes (TASK_COMM_LEN - 1), so also
	// match long hook names by their 15-byte prefix.
	if len(comm) == 15 {
		for name, h := range knownHooks {
			if len(name) > 15 && name[:15] == comm {
				return h.label, h.rank, true
			}
		}
	}
	return "", 0, false
}

func isWrapperOrNoise(comm string) bool {
	switch comm {
	case "sh", "bash", "dash", "ash", "env", "flock", "nice", "ionice", "timeout",
		"cat", "cp", "mv", "rm", "mkdir", "chmod", "chown", "ln", "install",
		"sed", "awk", "gawk", "grep", "egrep", "fgrep", "find", "xargs",
		"sort", "uniq", "cut", "tr", "head", "tail", "wc", "tee",
		"basename", "dirname", "readlink", "stat", "test", "[", "true", "false", "sleep":
		return true
	}
	return false
}
