// Package ptyrun runs a child process under a PTY and streams its output, since
// many CLIs only emit rich progress when stdout is a TTY.
package ptyrun

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// cancelGrace is how long Stream waits after SIGTERM before escalating to
// SIGKILL, giving package managers a chance to release lockfiles cleanly.
var cancelGrace = time.Second

// Chunk is a piece of child output.
type Chunk struct {
	Data string
}

// Options configures a Stream run.
type Options struct {
	Env []string // full environment for the child (defaults to os.Environ)
	Dir string   // working directory, optional
}

// Stream spawns argv under a PTY and returns a channel of output chunks plus an
// error channel that yields the exit result exactly once after the chunk
// channel closes. The child and its process group are killed if ctx is
// cancelled.
func Stream(ctx context.Context, argv []string, opts Options) (<-chan Chunk, <-chan error) {
	chunks := make(chan Chunk, 32)
	done := make(chan error, 1)

	if len(argv) == 0 {
		close(chunks)
		done <- errors.New("ptyrun: empty argv")
		return chunks, done
	}
	if err := ctx.Err(); err != nil {
		close(chunks)
		done <- err
		return chunks, done
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	if opts.Env != nil {
		cmd.Env = opts.Env
	} else {
		cmd.Env = os.Environ()
	}
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}

	// Stdin stays off the PTY (pinned to /dev/null below) so TTY-gated CLIs
	// like Homebrew Cask fail non-interactively instead of prompting. Setctty
	// defaults to fd 0, so the slave goes through ExtraFiles at fd 3 instead.
	ptmx, tty, err := pty.Open()
	if err != nil {
		close(chunks)
		done <- err
		return chunks, done
	}

	devNull, err := os.Open(os.DevNull)
	if err != nil {
		_ = tty.Close()
		_ = ptmx.Close()
		close(chunks)
		done <- err
		return chunks, done
	}

	cmd.Stdin = devNull
	cmd.Stdout = tty
	cmd.Stderr = tty
	cmd.ExtraFiles = []*os.File{tty}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}

	err = cmd.Start()
	_ = tty.Close() // the child has its own copy; the parent only needs ptmx
	if err != nil {
		_ = devNull.Close()
		_ = ptmx.Close()
		close(chunks)
		done <- err
		return chunks, done
	}

	// Pump PTY output onto a channel so it can be multiplexed against ctx.
	raw := make(chan string, 32)
	go func() {
		defer close(raw)
		buf := make([]byte, 64*1024)
		for {
			n, rerr := ptmx.Read(buf)
			if n > 0 {
				select {
				case raw <- string(buf[:n]):
				case <-ctx.Done():
					return
				}
			}
			if rerr != nil {
				return // EOF / EIO when the child exits or ptmx closes
			}
		}
	}()

	go func() {
		var waitErr error
		terminated := false
		defer func() {
			_ = ptmx.Close()
			close(chunks)
			if terminated {
				// Report cancellation only when we actually killed the child, so an
				// item that exited on its own keeps its real result.
				waitErr = ctx.Err()
			} else {
				waitErr = cmd.Wait()
			}
			done <- waitErr
			_ = devNull.Close()
		}()

		terminateGroup := func() {
			terminated = true
			if cmd.Process != nil {
				// Setsid makes cmd.Process.Pid the process group leader; send
				// SIGTERM to the whole group first so tools can clean up locks,
				// then escalate to SIGKILL if they don't exit within cancelGrace.
				pgid := cmd.Process.Pid
				deadline := time.Now().Add(cancelGrace)
				_ = syscall.Kill(-pgid, syscall.SIGTERM)
				_ = cmd.Process.Signal(syscall.SIGTERM)

				// The exit status is moot once cancelled; Wait just reaps.
				waitDone := make(chan struct{})
				go func() { _ = cmd.Wait(); close(waitDone) }()

				timer := time.NewTimer(cancelGrace)
				select {
				case <-waitDone:
					timer.Stop()
				case <-timer.C:
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
					_ = cmd.Process.Kill()
					<-waitDone
				}
				// The leader exiting doesn't mean the group did: give stragglers
				// the rest of the grace period, then SIGKILL whatever is left.
				for syscall.Kill(-pgid, 0) == nil {
					if !time.Now().Before(deadline) {
						_ = syscall.Kill(-pgid, syscall.SIGKILL)
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
			}
			// ptmx is in blocking mode (creack/pty calls Fd()), so Close alone
			// won't unblock Read; draining relies on the group being dead above.
			_ = ptmx.Close()
			for range raw {
			}
		}

		for {
			select {
			case <-ctx.Done():
				terminateGroup()
				return
			case s, ok := <-raw:
				if !ok {
					// The reader also exits on ctx.Done, closing raw while the
					// child may still be running: terminate rather than Wait.
					if ctx.Err() != nil {
						terminateGroup()
					}
					return
				}
				select {
				case chunks <- Chunk{Data: s}:
				case <-ctx.Done():
					terminateGroup()
					return
				}
			}
		}
	}()

	return chunks, done
}
