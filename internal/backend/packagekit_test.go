package backend

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.dalton.dog/spruce/internal/core"
)

// TestPackageKitDryRunIsPreviewOnly guards against dnf5 ignoring SIMULATE: a
// dry run must never touch the system bus or call UpdatePackages. Only the
// preview branch emits "Would update"; the timeout catches the real path
// leaking through and blocking on polkit.
func TestPackageKitDryRunIsPreviewOnly(t *testing.T) {
	sel := []core.Update{
		{Name: "bash", NewVersion: "5.2.1", Source: "system", Ref: "bash;5.2.1;x86_64;updates", Kind: "package"},
		{Name: "coreutils", NewVersion: "9.4", Source: "system", Ref: "coreutils;9.4;x86_64;updates", Kind: "package"},
	}
	plan := core.Plan{Backend: "system", Selected: sel, NeedsRoot: true, DryRun: true}

	ch, err := PackageKit{}.Apply(context.Background(), plan)
	if err != nil {
		t.Fatalf("Apply returned error: %v", err)
	}

	var (
		phaseItems []string
		items      int
		dones      int
		doneOK     bool
	)
	timeout := time.After(5 * time.Second)
collect:
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				break collect
			}
			switch ev.Kind {
			case core.EventError:
				t.Fatalf("dry run emitted an error event (it should never touch the system): %q", ev.Text)
			case core.EventPhase:
				if ev.Phase != "Would update" {
					t.Errorf("dry run phase = %q, want %q — the real apply path leaked through", ev.Phase, "Would update")
				}
				phaseItems = append(phaseItems, ev.Item)
			case core.EventItemDone:
				items++
			case core.EventDone:
				dones++
				doneOK = ev.OK
			}
		case <-timeout:
			t.Fatal("dry run did not finish promptly — the real D-Bus path may have leaked through")
		}
	}

	if got, want := len(phaseItems), len(sel); got != want {
		t.Fatalf("got %d \"Would update\" phases, want %d", got, want)
	}
	for i, u := range sel {
		if phaseItems[i] != u.Name {
			t.Errorf("phase %d item = %q, want %q", i, phaseItems[i], u.Name)
		}
	}
	if items != len(sel) {
		t.Errorf("got %d ItemDone events, want %d", items, len(sel))
	}
	if dones != 1 || !doneOK {
		t.Errorf("got %d EventDone (ok=%v), want exactly one successful done", dones, doneOK)
	}
}

func TestPkErrorAndExitSignals(t *testing.T) {
	// Empty details fall back to a readable PkErrorEnum label instead of "".
	empty := pkErrorFromSignal([]any{uint32(pkErrorPackageDownloadFailed), "   "})
	if empty.Error() != "failed to download packages" {
		t.Errorf("empty-details error = %q, want %q", empty.Error(), "failed to download packages")
	}
	if !pkIsDownloadError(empty) {
		t.Error("pkErrorPackageDownloadFailed should be classified as a download error")
	}

	// dnf5 surfaces PackageDownloadError under transaction-error (16) with
	// "Failed to download packages"; it should still get the stale-cache hint.
	dnf5DL := pkErrorFromSignal([]any{uint32(pkErrorTransactionError), "Failed to download packages"})
	if !pkIsDownloadError(dnf5DL) {
		t.Error("dnf5 Failed to download packages should be classified as a download error")
	}
	if got := formatPkApplyError(dnf5DL); !strings.Contains(got, "ctrl+r") {
		t.Errorf("download error %q missing rescan hint", got)
	}

	// Non-download errors pass through verbatim.
	other := pkErrorFromSignal([]any{uint32(pkErrorDepResolutionFailed), "nothing provides libfoo.so.6"})
	if pkIsDownloadError(other) {
		t.Error("dep resolution error misclassified as download error")
	}
	if got := formatPkApplyError(other); got != "nothing provides libfoo.so.6" {
		t.Errorf("other error = %q, want verbatim details", got)
	}

	// Finished signals report non-success exits instead of silently succeeding.
	if err := pkExitError([]any{uint32(pkExitSuccess), uint32(100)}); err != nil {
		t.Errorf("pkExitSuccess returned error: %v", err)
	}
	if err := pkExitError([]any{uint32(pkExitFailed), uint32(100)}); err == nil {
		t.Error("pkExitFailed returned nil error")
	}
	if err := pkExitError([]any{uint32(pkExitKeyRequired), uint32(100)}); err == nil || !strings.Contains(err.Error(), "GPG") {
		t.Errorf("pkExitKeyRequired error = %v, want GPG key hint", err)
	}
}
