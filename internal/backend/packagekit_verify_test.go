package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"go.dalton.dog/spruce/internal/core"
)

func TestPkIsLockError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&pkError{code: pkErrorCannotGetLock}, true},
		{&pkError{code: pkErrorTransactionError, details: "Failed to obtain system repo lock"}, true},
		{errors.New("cannot acquire the transaction lock"), true},
		{&pkError{code: pkErrorTransactionError, details: "failed to get block device"}, false},
		{&pkError{code: pkErrorFileConflicts}, false},
	} {
		if got := pkIsLockError(tc.err); got != tc.want {
			t.Errorf("pkIsLockError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestPkVerifyInstalled(t *testing.T) {
	selected := []core.Update{
		{Name: "kernel-core", Ref: "kernel-core;7.3.10;x86_64;updates"},
		{Name: "llvm-libs", Ref: "llvm-libs;23.1.8;x86_64;updates"},
		{Name: "llvm-libs", Ref: "llvm-libs;23.1.8;i686;updates"},
	}
	// The old kernel stays installed and is listed after the new one.
	complete := []string{
		"kernel-core;7.3.10;x86_64;installed:updates",
		"kernel-core;7.3.9;x86_64;installed:updates",
		"llvm-libs;23.1.8;x86_64;installed:updates",
		"llvm-libs;23.1.8;i686;installed:updates",
	}
	verify := func(lookup func(int) ([]string, error)) bool {
		calls := 0
		return pkVerifyInstalled(context.Background(), selected, 50*time.Millisecond, time.Millisecond,
			func(context.Context, []string) ([]string, error) {
				calls++
				return lookup(calls)
			})
	}

	if !verify(func(int) ([]string, error) { return complete, nil }) {
		t.Error("complete install not verified")
	}
	if !verify(func(n int) ([]string, error) {
		if n < 3 {
			return nil, errors.New("locked")
		}
		return complete, nil
	}) {
		t.Error("lookup not retried after errors")
	}
	if verify(func(int) ([]string, error) { return complete[1:], nil }) {
		t.Error("verified with only the old kernel installed")
	}
	if verify(func(int) ([]string, error) { return complete[:3], nil }) {
		t.Error("verified with one arch missing")
	}
	// Condensed groups must verify every underlying member, not just the group row.
	grouped := []core.Update{
		{
			Name:    "llvm-libs",
			Ref:     selected[1].Ref,
			Members: selected[1:3],
		},
	}
	if !pkVerifyInstalled(context.Background(), grouped, 50*time.Millisecond, time.Millisecond,
		func(context.Context, []string) ([]string, error) { return complete, nil }) {
		t.Error("grouped multilib update not verified when both arches installed")
	}
	if pkVerifyInstalled(context.Background(), grouped, 10*time.Millisecond, time.Millisecond,
		func(context.Context, []string) ([]string, error) { return complete[:3], nil }) {
		t.Error("grouped multilib update verified with i686 member missing")
	}
	if verify(func(int) ([]string, error) { return complete, errors.New("locked") }) {
		t.Error("verified from a failed lookup")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if pkVerifyInstalled(ctx, selected, time.Minute, time.Minute,
		func(ctx context.Context, _ []string) ([]string, error) { return nil, ctx.Err() }) {
		t.Error("verified after cancellation")
	}
	if time.Since(start) > 5*time.Second {
		t.Error("cancellation not respected")
	}
}

// Pre-install checks move stage to StageInstall, but a lock error there is a
// real failure, so they must not count as the install having started.
func TestPkApplyInstallStarted(t *testing.T) {
	a := newPkApply(nil, func(core.ProgressEvent) {})
	a.signal("Package", pkgSig(pkInfoDownloading, "a"))
	a.signal("PropertiesChanged", []any{pkTxIface, map[string]dbus.Variant{"Status": dbus.MakeVariant(uint32(15))}})
	if a.installStarted {
		t.Error("installStarted set before any package installed")
	}
	a.signal("Package", pkgSig(pkInfoUpdating, "a"))
	if !a.installStarted {
		t.Error("installStarted not set by an install")
	}
}
