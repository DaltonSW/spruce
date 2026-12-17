// Package config persists spruce's user preferences across runs.
package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

// Config is spruce's persisted user preferences.
type Config struct {
	// BrewAutoConfirm means the user chose "don't ask again" for suppressing
	// brew's confirmation prompts.
	BrewAutoConfirm bool `json:"brew_auto_confirm"`
	// IgnoredBackends holds opted-out Backend.Name()s, which are never checked
	// and never get a panel.
	IgnoredBackends map[string]bool `json:"ignored_backends,omitempty"`
}

// IsIgnored reports whether the named backend has been opted out of. Safe to
// call on a zero-value Config.
func (c Config) IsIgnored(name string) bool {
	return c.IgnoredBackends[name]
}

// Clone returns a deep copy of c so it can be passed safely to another goroutine.
func (c Config) Clone() Config {
	c.IgnoredBackends = maps.Clone(c.IgnoredBackends)
	return c
}

// Path returns the config file location: $SPRUCE_CONFIG_FILE if set, else
// os.UserConfigDir()/spruce/config.json.
func Path() (string, error) {
	if p := os.Getenv("SPRUCE_CONFIG_FILE"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve config directory: %w", err)
	}
	return filepath.Join(dir, "spruce", "config.json"), nil
}

// Load reads the config file. A missing file is not an error — it returns a
// zero-value Config.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read config file: %w", err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config file: %w", err)
	}
	return cfg, nil
}

// Save writes the config file atomically (unique temp file + rename), creating
// its parent directory if needed.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write config file: %w", err)
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		return fmt.Errorf("chmod config file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close config file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename config file: %w", err)
	}
	cleanup = false
	return nil
}
