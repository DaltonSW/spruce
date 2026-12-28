package tui

import (
	"math"
	"testing"
)

// Between frames no cell's brightness may jump, including where the loop wraps.
func TestCometGlowIsContinuous(t *testing.T) {
	const lap, step = 184.0, 0.1
	for d := 0.0; d < lap; d += step {
		if jump := math.Abs(cometGlow(d+step, lap) - cometGlow(d, lap)); jump > 0.06 {
			t.Fatalf("brightness jumps by %.2f at %.1f columns behind the head", jump, d)
		}
	}
	if g := cometGlow(0, lap); g != 1 {
		t.Errorf("head brightness = %v, want 1", g)
	}
	if g := cometGlow(cometTail+1, lap); g != 0 {
		t.Errorf("brightness past the tail = %v, want 0", g)
	}
}
