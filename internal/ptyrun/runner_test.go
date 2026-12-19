package ptyrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStreamStdinIsNotATTY guards against TTY-gated CLIs (e.g. Homebrew
// Cask) prompting interactively instead of failing non-interactively.
func TestStreamStdinIsNotATTY(t *testing.T) {
	argv := []string{"sh", "-c", "if [ -t 0 ]; then echo TTY; else echo NOTTY; fi"}
	chunks, done := Stream(context.Background(), argv, Options{})

	var out strings.Builder
	for ch := range chunks {
		out.WriteString(ch.Data)
	}
	if err := <-done; err != nil {
		t.Fatalf("Stream: %v", err)
	}

	got := strings.TrimSpace(out.String())
	if got != "NOTTY" {
		t.Fatalf("expected child to see a non-TTY stdin, got %q", got)
	}
}

// TestStreamCancelKillsGrandchildren guards against orphaned grandchildren
// surviving cancellation or holding the PTY slave open and deadlocking Stream.
func TestStreamCancelKillsGrandchildren(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	marker := filepath.Join(t.TempDir(), "survived")
	argv := []string{"sh", "-c", `(sleep 0.25 && touch "$1") & echo READY; wait`, "_", marker}
	chunks, done := Stream(ctx, argv, Options{})

	var out strings.Builder
	deadline := time.After(3 * time.Second)
	for !strings.Contains(out.String(), "READY\n") && !strings.Contains(out.String(), "READY\r\n") {
		select {
		case ch, ok := <-chunks:
			if !ok {
				t.Fatalf("chunks closed before READY printed (out=%q)", out.String())
			}
			out.WriteString(ch.Data)
		case <-deadline:
			t.Fatalf("timed out waiting for READY (out=%q)", out.String())
		}
	}

	cancel()

	drainDone := make(chan struct{})
	go func() {
		for range chunks {
		}
		close(drainDone)
	}()

	select {
	case <-drainDone:
	case <-time.After(3 * time.Second):
		t.Fatal("chunks did not close after cancellation (grandchild held PTY open)")
	}

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("done err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("done channel did not return after cancellation")
	}

	// If the grandchild survived, it would create marker after 250ms.
	time.Sleep(350 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("grandchild survived Stream cancellation and created marker file")
	}
}

// TestStreamCancelUnblocksFullChunksChannel guards against the pump goroutine
// deadlocking on chunks <- when a consumer stops reading after cancellation.
func TestStreamCancelUnblocksFullChunksChannel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	argv := []string{"sh", "-c", "while true; do echo spam; done"}
	_, done := Stream(ctx, argv, Options{})

	// Let the child fill the chunks buffer without reading from it.
	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("done err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stream deadlocked when chunks channel was full on cancel")
	}
}

func TestStreamEmptyArgv(t *testing.T) {
	chunks, done := Stream(context.Background(), nil, Options{})
	for range chunks {
		t.Fatal("unexpected chunk for empty argv")
	}
	if err := <-done; err == nil {
		t.Fatal("expected error for empty argv")
	}
}

// TestStreamCancelSendsSIGTERMFirst verifies cooperative processes get a chance
// to run their SIGTERM cleanup handler before any SIGKILL escalation.
func TestStreamCancelSendsSIGTERMFirst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cleaned := filepath.Join(t.TempDir(), "cleaned")
	argv := []string{"sh", "-c", `trap 'touch "$1"; exit 0' TERM; sleep 60 & echo READY; wait`, "_", cleaned}
	chunks, done := Stream(ctx, argv, Options{})

	var out strings.Builder
	deadline := time.After(3 * time.Second)
	for !strings.Contains(out.String(), "READY\n") && !strings.Contains(out.String(), "READY\r\n") {
		select {
		case ch, ok := <-chunks:
			if !ok {
				t.Fatalf("chunks closed before READY (out=%q)", out.String())
			}
			out.WriteString(ch.Data)
		case <-deadline:
			t.Fatalf("timed out waiting for READY (out=%q)", out.String())
		}
	}

	cancel()
	for range chunks {
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("done err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(cleaned); err != nil {
		t.Fatalf("expected SIGTERM cleanup handler to create marker file: %v", err)
	}
}

// TestStreamCancelEscalatesToSIGKILL verifies a child that ignores SIGTERM is
// forcibly killed after cancelGrace.
func TestStreamCancelEscalatesToSIGKILL(t *testing.T) {
	orig := cancelGrace
	cancelGrace = 150 * time.Millisecond
	t.Cleanup(func() { cancelGrace = orig })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	argv := []string{"sh", "-c", `trap '' TERM; echo READY; sleep 60`}
	chunks, done := Stream(ctx, argv, Options{})

	var out strings.Builder
	deadline := time.After(3 * time.Second)
	for !strings.Contains(out.String(), "READY\n") && !strings.Contains(out.String(), "READY\r\n") {
		select {
		case ch, ok := <-chunks:
			if !ok {
				t.Fatalf("chunks closed before READY (out=%q)", out.String())
			}
			out.WriteString(ch.Data)
		case <-deadline:
			t.Fatalf("timed out waiting for READY (out=%q)", out.String())
		}
	}

	cancel()
	for range chunks {
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("done err = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stream did not escalate to SIGKILL for SIGTERM-ignoring child")
	}
}

// TestStreamCancelKillsStragglersAfterLeaderExits verifies a grandchild that
// ignores SIGTERM and SIGHUP is still killed when the leader exits promptly.
func TestStreamCancelKillsStragglersAfterLeaderExits(t *testing.T) {
	orig := cancelGrace
	cancelGrace = 150 * time.Millisecond
	t.Cleanup(func() { cancelGrace = orig })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	marker := filepath.Join(t.TempDir(), "survived")
	argv := []string{"sh", "-c",
		`trap 'exit 0' TERM; sh -c 'trap "" TERM HUP; echo READY; sleep 0.5; touch "$1"' _ "$1" & wait`,
		"_", marker}
	chunks, done := Stream(ctx, argv, Options{})

	var out strings.Builder
	deadline := time.After(3 * time.Second)
	for !strings.Contains(out.String(), "READY") {
		select {
		case ch, ok := <-chunks:
			if !ok {
				t.Fatalf("chunks closed before READY (out=%q)", out.String())
			}
			out.WriteString(ch.Data)
		case <-deadline:
			t.Fatalf("timed out waiting for READY (out=%q)", out.String())
		}
	}

	cancel()
	for range chunks {
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("done err = %v, want context.Canceled", err)
	}
	time.Sleep(600 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("SIGTERM-ignoring grandchild survived after the leader exited")
	}
}

// TestStreamNormalExitKeepsResult verifies a child that exits on its own
// reports its real exit status even if ctx is cancelled afterwards.
func TestStreamNormalExitKeepsResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	chunks, done := Stream(ctx, []string{"sh", "-c", "echo hi"}, Options{})
	for range chunks {
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("done err = %v, want nil for a child that exited cleanly", err)
	}
}
