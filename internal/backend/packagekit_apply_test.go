package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

func pkgSig(info uint32, name string) []any {
	return []any{info, name + ";1.0;x86_64;fedora", ""}
}

// A download-then-install transaction must report a selected package done only
// once its install stage is over, and never report unselected deps.
func TestPkApplyStagedCompletion(t *testing.T) {
	var evs []core.ProgressEvent
	a := newPkApply([]core.Update{{Name: "a"}, {Name: "b"}}, func(ev core.ProgressEvent) { evs = append(evs, ev) })

	a.signal("Package", pkgSig(pkInfoDownloading, "a"))
	a.signal("Package", pkgSig(pkInfoDownloading, "b"))
	a.signal("PropertiesChanged", []any{pkTxIface, map[string]dbus.Variant{"Status": dbus.MakeVariant(uint32(15))}})
	a.signal("Package", pkgSig(pkInfoUpdating, "a"))
	a.signal("Package", pkgSig(pkInfoInstalling, "libdep"))
	a.signal("Package", pkgSig(pkInfoUpdating, "b"))
	a.signal("Package", pkgSig(pkInfoCleanup, "b"))
	a.signal("PropertiesChanged", []any{pkTxIface, map[string]dbus.Variant{
		"Percentage": dbus.MakeVariant(uint32(80)), "RemainingTime": dbus.MakeVariant(uint32(12))}})

	var done []string
	var sawGap, sawOverall bool
	for _, ev := range evs {
		switch ev.Kind {
		case core.EventItemDone:
			done = append(done, ev.Item)
		case core.EventPhase:
			if ev.Item == "" && ev.Stage == core.StageInstall {
				sawGap = true
			}
			if ev.Phase == "Downloading" && ev.Stage != core.StageDownload {
				t.Errorf("download phase for %s not tagged StageDownload", ev.Item)
			}
		case core.EventOverall:
			sawOverall = ev.Fraction == 0.8 && ev.Remaining.Seconds() == 12
		}
	}
	if len(done) != 2 || done[0] != "a" || done[1] != "b" {
		t.Errorf("done = %v, want [a b]", done)
	}
	if !sawGap {
		t.Error("no item-less StageInstall phase when downloads ended")
	}
	if !sawOverall {
		t.Error("Percentage/RemainingTime not surfaced as EventOverall")
	}
}

// Entering RUN_HOOK must finish any trailing package, mark overall progress
// indeterminate (Fraction < 0), and log a post-install hooks note.
func TestPkApplyRunHookIndeterminateAndLog(t *testing.T) {
	var evs []core.ProgressEvent
	a := newPkApply([]core.Update{{Name: "kernel-core"}}, func(ev core.ProgressEvent) { evs = append(evs, ev) })

	a.signal("Package", pkgSig(pkInfoUpdating, "kernel-core"))
	a.signal("PropertiesChanged", []any{pkTxIface, map[string]dbus.Variant{
		"Status":     dbus.MakeVariant(uint32(pkStatusRunHook)),
		"Percentage": dbus.MakeVariant(uint32(101)),
	}})

	var sawDone, sawIndeterminate, sawHookLog bool
	for _, ev := range evs {
		switch ev.Kind {
		case core.EventItemDone:
			if ev.Item == "kernel-core" {
				sawDone = true
			}
		case core.EventOverall:
			if ev.Fraction < 0 {
				sawIndeterminate = true
			}
		case core.EventLog:
			if strings.Contains(ev.Text, "post-install hooks") {
				sawHookLog = true
			}
		}
	}
	if !sawDone {
		t.Error("trailing installing package was not marked done on RUN_HOOK")
	}
	if !sawIndeterminate {
		t.Error("RUN_HOOK / Percentage=101 did not emit indeterminate EventOverall")
	}
	if !sawHookLog {
		t.Error("RUN_HOOK did not log explanatory post-install hooks message")
	}
}

func writeFakeProc(t *testing.T, root string, pid int, comm string, ppid int) {
	t.Helper()
	dir := filepath.Join(root, fmt.Sprintf("%d", pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) S %d 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0 0 0\n", pid, comm, ppid)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanHookProcess(t *testing.T) {
	// Recognized high-level hook (dracut) wins over parent (kernel-install) and leaf (cp).
	proc := t.TempDir()
	writeFakeProc(t, proc, 100, "packagekitd", 1)
	writeFakeProc(t, proc, 101, "sh", 100)
	writeFakeProc(t, proc, 102, "kernel-install", 101)
	writeFakeProc(t, proc, 103, "dracut", 102)
	writeFakeProc(t, proc, 104, "cp", 103)

	if label, ok := scanHookProcess(proc, 100); !ok || label != "building initramfs (dracut)" {
		t.Fatalf("dracut chain = (%q, %v), want (%q, true)", label, ok, "building initramfs (dracut)")
	}

	// 15-byte truncated comm from /proc/<pid>/stat matches long hook names.
	proc2 := t.TempDir()
	writeFakeProc(t, proc2, 200, "packagekitd", 1)
	writeFakeProc(t, proc2, 201, "update-desktop-", 200)
	if label, ok := scanHookProcess(proc2, 200); !ok || label != "updating desktop database" {
		t.Fatalf("truncated comm = (%q, %v), want (%q, true)", label, ok, "updating desktop database")
	}

	// Fallback skips wrapper shells and reports custom hook commands.
	proc3 := t.TempDir()
	writeFakeProc(t, proc3, 300, "packagekitd", 1)
	writeFakeProc(t, proc3, 301, "sh", 300)
	writeFakeProc(t, proc3, 302, "my-trigger", 301)
	if label, ok := scanHookProcess(proc3, 300); !ok || label != "running my-trigger" {
		t.Fatalf("custom hook = (%q, %v), want (%q, true)", label, ok, "running my-trigger")
	}

	// No children returns false cleanly.
	proc4 := t.TempDir()
	writeFakeProc(t, proc4, 400, "packagekitd", 1)
	if label, ok := scanHookProcess(proc4, 400); ok || label != "" {
		t.Fatalf("no children = (%q, %v), want (\"\", false)", label, ok)
	}

	// parseProcStatPPID handles spaces and parentheses inside comm.
	comm, ppid, ok := parseProcStatPPID("555 (my hook (v2)) S 400 1 1\n")
	if !ok || comm != "my hook (v2)" || ppid != 400 {
		t.Fatalf("parseProcStatPPID = (%q, %d, %v), want (\"my hook (v2)\", 400, true)", comm, ppid, ok)
	}
}
