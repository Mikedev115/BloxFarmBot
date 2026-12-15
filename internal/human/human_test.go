package human

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

func maxDeviation(p0, p3 Point, pts []Point) float64 {
	dx, dy := float64(p3.X-p0.X), float64(p3.Y-p0.Y)
	d := math.Hypot(dx, dy)
	best := 0.0
	for _, p := range pts {
		best = math.Max(best, math.Abs(dx*float64(p.Y-p0.Y)-dy*float64(p.X-p0.X))/d)
	}
	return best
}

func TestPathEndsOnTargetAndIsCurved(t *testing.T) {
	p0, p3 := Point{100, 100}, Point{900, 500}
	pts := BezierPoints(p0, p3, rand.New(rand.NewSource(5)), 1, 0)
	if pts[len(pts)-1] != p3 {
		t.Fatalf("must end on target, ended %v", pts[len(pts)-1])
	}
	if d := maxDeviation(p0, p3, pts); d <= 3 {
		t.Fatalf("path is a straight line (deviation %.1f)", d)
	}
	if len(pts) < 10 || len(pts) > 90 {
		t.Fatalf("steps %d out of 10..90", len(pts))
	}
}

func TestHumannessZeroNearlyStraight(t *testing.T) {
	p0, p3 := Point{0, 0}, Point{800, 0}
	pts := BezierPoints(p0, p3, rand.New(rand.NewSource(5)), 0, 0)
	if d := maxDeviation(p0, p3, pts); d > 1 {
		t.Fatalf("deviation %.1f", d)
	}
}

func TestStepCountBoundsAndDeterminism(t *testing.T) {
	if StepCount(5) != 10 || StepCount(100000) != 90 {
		t.Fatal("step count bounds")
	}
	a := BezierPoints(Point{}, Point{300, 200}, rand.New(rand.NewSource(9)), 1, 0)
	b := BezierPoints(Point{}, Point{300, 200}, rand.New(rand.NewSource(9)), 1, 0)
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("same seed must give the same path")
		}
	}
}

func TestNegativeCoordinates(t *testing.T) {
	pts := BezierPoints(Point{100, 100}, Point{-1500, 300}, rand.New(rand.NewSource(2)), 1, 0)
	if pts[len(pts)-1] != (Point{-1500, 300}) {
		t.Fatal("must reach a monitor left of the primary")
	}
}

func inRange(d time.Duration, lo, hi float64) bool {
	v := float64(d) / float64(time.Millisecond)
	return v >= lo-1e-9 && v <= hi+1e-9
}

func TestTimingRangesMatchSpec(t *testing.T) {
	h := NewHuman(rand.New(rand.NewSource(1)), 1, 1)
	minH, maxH := time.Hour, time.Duration(0)
	for i := 0; i < 500; i++ {
		c := h.ClickHold()
		if !inRange(c, 35, 95) || !inRange(h.PreClick(), 12, 55) || !inRange(h.KeyHold(), 45, 110) || !inRange(h.ScrollGap(), 40, 160) {
			t.Fatal("timing outside SPEC §6 ranges")
		}
		minH, maxH = min(minH, c), max(maxH, c)
	}
	if maxH-minH < 20*time.Millisecond {
		t.Fatalf("click hold spread only %v", maxH-minH)
	}
}

func TestSpeedAndHumannessScale(t *testing.T) {
	fast := NewHuman(rand.New(rand.NewSource(1)), 1, 2)
	for i := 0; i < 100; i++ {
		if !inRange(fast.ClickHold(), 17.5, 47.5) {
			t.Fatal("speed 2 must halve durations")
		}
	}
	flat := NewHuman(rand.New(rand.NewSource(1)), 0, 1)
	for i := 0; i < 20; i++ {
		if flat.ClickHold() != 65*time.Millisecond {
			t.Fatal("humanness 0 collapses to the midpoint")
		}
	}
}

func TestLandingOffset(t *testing.T) {
	h := NewHuman(rand.New(rand.NewSource(3)), 1, 1)
	for i := 0; i < 200; i++ {
		p := h.Landing(Point{50, 50})
		dx, dy := p.X-50, p.Y-50
		if dx == 0 || dy == 0 || abs(dx) > 3 || abs(dy) > 3 {
			t.Fatalf("landing offset %d,%d", dx, dy)
		}
	}
	if (NewHuman(nil, 0, 1)).Landing(Point{7, 8}) != (Point{7, 8}) {
		t.Fatal("humanness 0 lands exactly")
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestMoveDurationGrowsAndVaries(t *testing.T) {
	if MoveDurationMs(1500, rand.New(rand.NewSource(1)), 1, 1) <= MoveDurationMs(100, rand.New(rand.NewSource(1)), 1, 1) {
		t.Fatal("longer move must take longer")
	}
	rng := rand.New(rand.NewSource(4))
	seen := map[int]bool{}
	for i := 0; i < 50; i++ {
		seen[int(MoveDurationMs(500, rng, 1, 1))] = true
	}
	if len(seen) < 5 {
		t.Fatal("durations should vary")
	}
}

type fakeMover struct {
	x, y   int
	moves  []Point
	failAt int
}

func (f *fakeMover) CursorPos() (int, int) { return f.x, f.y }
func (f *fakeMover) MoveTo(x, y int) error {
	f.x, f.y = x, y
	f.moves = append(f.moves, Point{x, y})
	return nil
}

func TestMoveToTravelsThenSkipsWhenNear(t *testing.T) {
	h := NewHuman(rand.New(rand.NewSource(8)), 1, 1)
	m := &fakeMover{}
	var slept time.Duration
	sleep := func(d time.Duration) bool { slept += d; return true }
	if ok, err := h.MoveTo(m, sleep, 800, 400); !ok || err != nil {
		t.Fatal("move failed")
	}
	if len(m.moves) < 10 || slept <= 0 {
		t.Fatalf("expected a travelled path, got %d moves, slept %v", len(m.moves), slept)
	}
	n := len(m.moves)
	h.MoveTo(m, sleep, 800, 400) // already within NearPx of the landing point
	if len(m.moves) != n {
		t.Fatal("re-click at the same spot must not travel again")
	}
}

func TestMoveToStopsWhenSleepInterrupted(t *testing.T) {
	h := NewHuman(rand.New(rand.NewSource(8)), 1, 1)
	m := &fakeMover{}
	calls := 0
	ok, _ := h.MoveTo(m, func(time.Duration) bool { calls++; return calls < 3 }, 900, 900)
	if ok || len(m.moves) != 3 {
		t.Fatalf("must stop at once: ok=%v moves=%d", ok, len(m.moves))
	}
}

func TestForPicksDirectOnlyWhenExact(t *testing.T) {
	if _, ok := For(0, 1, nil).(Direct); !ok {
		t.Fatal("humanness 0 + speed 1 should use Direct")
	}
	if _, ok := For(0, 2, nil).(*Human); !ok {
		t.Fatal("speed != 1 needs the Human style")
	}
}
