package backend

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Concurrent pipx + uv lookups for the same package (even with different
// PEP 503 casing/separators) must coalesce into a single PyPI HTTP request and
// serve subsequent lookups from cache.
func TestPyPILatestVersionDeduplicatesAndCaches(t *testing.T) {
	origClient := pypiHTTPClient
	t.Cleanup(func() {
		pypiHTTPClient = origClient
		pypiMu.Lock()
		pypiCache = map[string]pypiCacheEntry{}
		pypiInflight = map[string]*pypiCall{}
		pypiMu.Unlock()
	})
	pypiMu.Lock()
	pypiCache = map[string]pypiCacheEntry{}
	pypiInflight = map[string]*pypiCall{}
	pypiMu.Unlock()

	var hits atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	pypiHTTPClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if hits.Add(1) == 1 {
				close(started)
				<-release
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"info":{"version":"1.2.3"}}`)),
			}, nil
		}),
	}

	ctx := context.Background()
	var wg sync.WaitGroup
	results := make([]string, 2)

	wg.Add(1)
	go func() {
		defer wg.Done()
		results[0] = pypiLatestVersion(ctx, "my_tool")
	}()
	<-started

	// Second concurrent lookup with different casing/separator joins in-flight.
	wg.Add(1)
	go func() {
		defer wg.Done()
		results[1] = pypiLatestVersion(ctx, "My-Tool")
	}()

	close(release)
	wg.Wait()

	if results[0] != "1.2.3" || results[1] != "1.2.3" {
		t.Fatalf("results = %v, want [1.2.3 1.2.3]", results)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("HTTP hits = %d, want 1 (in-flight singleflight)", got)
	}

	// Third lookup hits cache without another HTTP request.
	if got := pypiLatestVersion(ctx, "my.tool"); got != "1.2.3" {
		t.Fatalf("cached lookup = %q, want 1.2.3", got)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("HTTP hits after cache lookup = %d, want 1", got)
	}
}
