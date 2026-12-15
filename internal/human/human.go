// Package human makes input timing and mouse paths feel natural (SPEC §6). Everything random goes
// through an injected *rand.Rand so tests are repeatable.
//
// Humanness 0 = machine-exact (fastest), 1 = full spread. Speed divides every duration.
// This is about natural-feeling, tunable automation — not a promise of being undetectable.
package human

import (
	"math"
	"math/rand"
	"time"
)

type Point struct{ X, Y int }

// Mover is what a style needs from the outside world to travel the cursor.
type Mover interface {
	CursorPos() (int, int)
	MoveTo(x, y int) error
}

// Sleeper blocks for d and returns false if the sleep was cut short (stop requested).
type Sleeper func(d time.Duration) bool

// Style is the timing/mouse behaviour the engine asks for.
type Style interface {
	ClickHold() time.Duration
	PreClick() time.Duration // wind-up before pressing
	KeyHold() time.Duration
	ScrollGap() time.Duration
	// Jump is for a cursor that comes from somewhere unrelated (another program's window, another monitor): a long
	// human-style glide there is pointless and slow, so go straight to the target (still landing 1-3 px off).
	Jump(m Mover, x, y int) error
	// MoveTo travels the cursor to (x,y). Returns false if stopped or an input error occurred.
	MoveTo(m Mover, sleep Sleeper, x, y int) (bool, error)
}

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

// For picks the cheapest style that satisfies the settings.
func For(humanness, speed float64, rng *rand.Rand) Style {
	if humanness <= 0 && speed == 1 {
		return Direct{}
	}
	return NewHuman(rng, humanness, speed)
}

// ---------------------------------------------------------------- direct

// Direct: jump to the target, fixed short holds.
type Direct struct{}

func (Direct) ClickHold() time.Duration     { return 10 * time.Millisecond }
func (Direct) PreClick() time.Duration      { return 0 }
func (Direct) KeyHold() time.Duration       { return 20 * time.Millisecond }
func (Direct) ScrollGap() time.Duration     { return 15 * time.Millisecond }
func (Direct) Jump(m Mover, x, y int) error { return m.MoveTo(x, y) }
func (Direct) MoveTo(m Mover, _ Sleeper, x, y int) (bool, error) {
	return true, m.MoveTo(x, y)
}

// ---------------------------------------------------------------- human

type Human struct {
	rng   *rand.Rand
	h     float64
	speed float64
}

// NearPx: already this close to the target means no travel (keeps rapid re-clicks fast).
const NearPx = 5

func NewHuman(rng *rand.Rand, humanness, speed float64) *Human {
	if rng == nil {
		rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	return &Human{rng: rng, h: math.Max(0, math.Min(1, humanness)), speed: math.Max(0.1, speed)}
}

// mix: random value in [lo,hi], spread shrunk toward the midpoint as humanness -> 0.
func mix(rng *rand.Rand, lo, hi, h float64) float64 {
	mid := (lo + hi) / 2
	return mid + (lo+rng.Float64()*(hi-lo)-mid)*h
}

func (s *Human) ClickHold() time.Duration { return ms(mix(s.rng, 35, 95, s.h) / s.speed) }
func (s *Human) PreClick() time.Duration  { return ms(mix(s.rng, 12, 55, s.h) / s.speed) }
func (s *Human) KeyHold() time.Duration   { return ms(mix(s.rng, 45, 110, s.h) / s.speed) }
func (s *Human) ScrollGap() time.Duration { return ms(mix(s.rng, 40, 160, s.h) / s.speed) }

// Landing aims 1-3 px off the exact point (sign random per axis); exact when humanness is 0.
func (s *Human) Landing(p Point) Point {
	if s.h <= 0 {
		return p
	}
	off := func() int {
		v := 1 + s.rng.Intn(3)
		if s.rng.Intn(2) == 0 {
			return -v
		}
		return v
	}
	return Point{p.X + off(), p.Y + off()}
}

func (s *Human) Jump(m Mover, x, y int) error {
	p := s.Landing(Point{x, y})
	return m.MoveTo(p.X, p.Y)
}

func (s *Human) MoveTo(m Mover, sleep Sleeper, x, y int) (bool, error) {
	cx, cy := m.CursorPos()
	dist := math.Hypot(float64(x-cx), float64(y-cy))
	if dist <= NearPx {
		return true, nil
	}
	end := s.Landing(Point{x, y})
	path := BezierPoints(Point{cx, cy}, end, s.rng, s.h, 0)
	perStep := MoveDurationMs(dist, s.rng, s.h, s.speed) / float64(len(path))
	for _, p := range path {
		if err := m.MoveTo(p.X, p.Y); err != nil {
			return false, err
		}
		if !sleep(ms(perStep * mix(s.rng, 0.7, 1.3, s.h))) {
			return false, nil
		}
	}
	return true, nil
}

// ---------------------------------------------------------------- maths

func EaseInOut(t float64) float64 { return t * t * (3 - 2*t) }

// StepCount: 10-90 steps depending on distance.
func StepCount(distance float64) int { return max(10, min(90, int(distance/12))) }

// BezierPoints: cubic Bezier with 2 random control points + ease-in-out timing.
// Excludes p0, always ends exactly on p3. steps<=0 picks StepCount(distance).
func BezierPoints(p0, p3 Point, rng *rand.Rand, humanness float64, steps int) []Point {
	dx, dy := float64(p3.X-p0.X), float64(p3.Y-p0.Y)
	dist := math.Hypot(dx, dy)
	if dist < 1 {
		return []Point{p3}
	}
	n := steps
	if n <= 0 {
		n = StepCount(dist)
	}
	nx, ny := -dy/dist, dx/dist // unit normal: control points bow the path sideways
	spread := dist * 0.22 * humanness
	ctrl := func(frac float64) (float64, float64) {
		off := (rng.Float64()*2 - 1) * spread
		return float64(p0.X) + dx*frac + nx*off, float64(p0.Y) + dy*frac + ny*off
	}
	c1x, c1y := ctrl(0.33)
	c2x, c2y := ctrl(0.66)
	pts := make([]Point, 0, n)
	for i := 1; i <= n; i++ {
		t := EaseInOut(float64(i) / float64(n))
		u := 1 - t
		x := u*u*u*float64(p0.X) + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*float64(p3.X)
		y := u*u*u*float64(p0.Y) + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*float64(p3.Y)
		pts = append(pts, Point{int(math.Round(x)), int(math.Round(y))})
	}
	pts[len(pts)-1] = p3
	return pts
}

// MoveDurationMs: Fitts-like — longer moves take longer, +-15% natural variation.
func MoveDurationMs(distance float64, rng *rand.Rand, humanness, speed float64) float64 {
	base := 90 + 85*math.Log2(1+distance/40)
	return base * mix(rng, 0.85, 1.15, humanness) / speed
}
