package backend

import (
	"context"
	"testing"
	"time"

	"go.dalton.dog/spruce/internal/core"
)

// DemoBackends must mirror every real backend registered in all() with
// matching names, icons, and accent colors so --demo stays in sync.
func TestDemoBackendsMatchRegistry(t *testing.T) {
	real := all()
	demo := DemoBackends()
	if len(demo) != len(real) {
		t.Fatalf("DemoBackends has %d entries, registry all() has %d", len(demo), len(real))
	}
	for i := range real {
		if demo[i].Name() != real[i].Name() {
			t.Errorf("index %d: demo name = %q, want %q", i, demo[i].Name(), real[i].Name())
		}
		if demo[i].Icon() != real[i].Icon() {
			t.Errorf("%s: demo icon = %q, want %q", real[i].Name(), demo[i].Icon(), real[i].Icon())
		}
		if demo[i].Color() != real[i].Color() {
			t.Errorf("%s: demo color = %q, want %q", real[i].Name(), demo[i].Color(), real[i].Color())
		}
	}
}

func TestDemoProgressiveCheck(t *testing.T) {
	d := demoBackend{name: "system", count: 5, checkDelay: 15 * time.Millisecond, staged: true}
	var stages int
	ups, err := d.CheckProgressive(context.Background(), func(partial []core.Update) {
		stages++
		if len(partial) != 5 {
			t.Errorf("stage %d len = %d, want 5", stages, len(partial))
		}
	})
	if err != nil {
		t.Fatalf("CheckProgressive: %v", err)
	}
	if stages != 2 {
		t.Errorf("got %d progressive stages, want 2", stages)
	}
	if len(ups) != 5 || ups[0].CurrentVersion == "" || ups[0].SizeBytes == 0 {
		t.Errorf("final updates not fully populated: %+v", ups[0])
	}
	if len(ups[0].Members) < 2 || ups[0].DisplayName() == ups[0].Name {
		t.Errorf("expected condensed Members on demo system entry, got %+v", ups[0])
	}
}
