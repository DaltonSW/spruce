package tui

import (
	"image/color"
	"math"
	"time"

	"bloomfx.dev/bloom/canvas"
)

const (
	cometLap  = 8 * time.Second // once around the header card
	cometTail = 60.0            // columns the tail fades over
	cometNose = 3.0             // columns the head fades in over
)

// softComet is fx.Comet with a head that fades in, so it glides between cells
// instead of jumping a whole cell at a time.
type softComet struct{ color color.Color }

// cometPhase reads the clock so uneven redraws don't make the comet stutter.
func cometPhase(now time.Time) float64 {
	return float64(now.UnixNano()%int64(cometLap)) / float64(cometLap)
}

// Apply implements fx.Effect, travelling clockwise from the top-left corner.
func (e softComet) Apply(s *canvas.Surface, t float64) {
	w, h := s.Width(), s.Height()
	if w < 2 || h < 2 {
		return
	}
	// Rows count double: cells are about twice as tall as they are wide.
	across, down := float64(w-1), 2*float64(h-1)
	lap := 2 * (across + down)
	head := (t - math.Floor(t)) * lap

	paint := func(x, y int, at float64) {
		if !s.Visible(x, y) {
			return
		}
		if k := cometGlow(head-at, lap); k > 0 {
			c := s.Cell(x, y)
			c.Style.Fg = s.Mix(s.Fg(c), e.color, k)
		}
	}
	for x := range w {
		paint(x, 0, float64(x))
		paint(x, h-1, 2*across+down-float64(x))
	}
	for y := 1; y < h-1; y++ {
		paint(w-1, y, across+2*float64(y))
		paint(0, y, lap-2*float64(y))
	}
}

// cometGlow is the brightness, 0 to 1, at a point behind columns back from the
// head on a loop lap columns long.
func cometGlow(behind, lap float64) float64 {
	behind = math.Mod(behind+lap, lap)
	tail := min(cometTail, lap-cometNose)
	k := max(1-behind/tail, 1-(lap-behind)/cometNose, 0)
	return k * k * (3 - 2*k)
}
