package backend

import "go.dalton.dog/spruce/internal/core"

// all returns one instance of every known backend, in display order. New
// backends get added here and nowhere else.
func all() []core.Backend {
	return []core.Backend{
		PackageKit{},
		Brew{},
		Flatpak{},
		Snap{},
		Go{},
		Npm{},
		Pipx{},
		Uv{},
	}
}

// Available returns the backends that actually exist on this system.
func Available() []core.Backend {
	var out []core.Backend
	for _, b := range all() {
		if b.Available() {
			out = append(out, b)
		}
	}
	return out
}

// CheckResult pairs a backend with the outcome of its Check.
type CheckResult struct {
	Backend core.Backend
	Updates []core.Update
	Err     error
}
