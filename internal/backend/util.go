package backend

import (
	"context"
	"os"
	"strings"

	"go.dalton.dog/spruce/internal/core"
	"go.dalton.dog/spruce/internal/ptyrun"
)

// envBase returns a copy of the current environment for child processes.
func envBase() []string {
	return append([]string(nil), os.Environ()...)
}

// lastOf returns the last element of a slice, or "" if empty. brew reports
// installed_versions as a list; the newest is last.
func lastOf(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	return xs[len(xs)-1]
}

// firstField returns the first whitespace-delimited token of s.
func firstField(s string) string {
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i]
	}
	return s
}

// streamItem runs argv under a PTY for one item, streaming non-empty
// newline-delimited lines to EventLog (after optional chunk transform and
// per-line hook) and ending with EventError or EventItemDone.
func streamItem(
	ctx context.Context,
	events chan<- core.ProgressEvent,
	source, item string,
	argv []string,
	opts ptyrun.Options,
	transform func(string) string,
	onLine func(string),
) {
	chunks, done := ptyrun.Stream(ctx, argv, opts)

	var carry string
	emit := func(line string) {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return
		}
		events <- core.ProgressEvent{Kind: core.EventLog, Source: source, Item: item, Text: line}
		if onLine != nil {
			onLine(line)
		}
	}

	for ch := range chunks {
		data := ch.Data
		if transform != nil {
			data = transform(data)
		}
		carry += data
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
		events <- core.ProgressEvent{Kind: core.EventError, Source: source, Item: item, Text: err.Error()}
		return
	}
	events <- core.ProgressEvent{Kind: core.EventItemDone, Source: source, Item: item, OK: true}
}
