package config

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spruce", "config.json")
	t.Setenv("SPRUCE_CONFIG_FILE", path)

	want := Config{
		BrewAutoConfirm: true,
		IgnoredBackends: map[string]bool{"npm": true, "snap": true},
	}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.BrewAutoConfirm != want.BrewAutoConfirm {
		t.Errorf("BrewAutoConfirm = %v, want %v", got.BrewAutoConfirm, want.BrewAutoConfirm)
	}
	for _, name := range []string{"npm", "snap"} {
		if !got.IsIgnored(name) {
			t.Errorf("IsIgnored(%q) = false, want true", name)
		}
	}
}

func TestCloneIsolatesIgnoredBackends(t *testing.T) {
	orig := Config{
		BrewAutoConfirm: true,
		IgnoredBackends: map[string]bool{"npm": true},
	}
	cp := orig.Clone()
	orig.IgnoredBackends["brew"] = true
	delete(orig.IgnoredBackends, "npm")

	if !cp.IsIgnored("npm") || cp.IsIgnored("brew") {
		t.Fatalf("Clone shared IgnoredBackends map: %+v", cp.IgnoredBackends)
	}
}

// Concurrent Save calls must not race on a shared temp filename or leave a
// corrupt config behind.
func TestConcurrentSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("SPRUCE_CONFIG_FILE", path)

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cfg := Config{
				BrewAutoConfirm: i%2 == 0,
				IgnoredBackends: map[string]bool{"npm": i%3 == 0},
			}
			if err := Save(cfg); err != nil {
				t.Errorf("concurrent Save %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if _, err := Load(); err != nil {
		t.Fatalf("Load after concurrent saves: %v", err)
	}
}
