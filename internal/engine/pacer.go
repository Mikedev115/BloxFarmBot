package engine

import (
	"math/rand"
	"time"

	"bloxfarmbot/internal/model"
)

// Pacer yields the delay from the start of one round to the start of the next.
// It reads the plan through a getter so edits made while running apply from the next round.
type Pacer struct {
	get     func() model.Plan
	rng     *rand.Rand
	rounds  int
	shortIn int
	longIn  int
}

func NewPacer(get func() model.Plan, rng *rand.Rand) *Pacer {
	p := &Pacer{get: get, rng: rng}
	pl := get()
	p.shortIn = p.draw(pl.ShortEvery)
	p.longIn = p.draw(pl.LongEvery)
	return p
}

func (p *Pacer) draw(r [2]int) int {
	if r[1] < r[0] {
		return r[0]
	}
	return r[0] + p.rng.Intn(r[1]-r[0]+1)
}

// Next returns the delay and a label ("short_pause" / "long_pause" / "").
func (p *Pacer) Next() (time.Duration, string) {
	pl := p.get()
	p.rounds++
	inBurst := pl.BurstCount > 1 && p.rounds%pl.BurstCount != 0
	base := float64(pl.IntervalMs)
	if inBurst {
		base = float64(pl.BurstGapMs)
	}
	j := float64(pl.JitterPct) / 100
	delayMs := max(0, base*(1+(p.rng.Float64()*2-1)*j))
	label := ""
	if pl.PausesEnabled {
		p.shortIn--
		p.longIn--
		switch {
		case p.longIn <= 0:
			delayMs += (float64(pl.LongS[0]) + p.rng.Float64()*float64(pl.LongS[1]-pl.LongS[0])) * 1000
			p.longIn, label = p.draw(pl.LongEvery), "long_pause"
		case p.shortIn <= 0:
			delayMs += float64(pl.ShortMs[0]) + p.rng.Float64()*float64(pl.ShortMs[1]-pl.ShortMs[0])
			label = "short_pause"
		}
		if p.shortIn <= 0 {
			p.shortIn = p.draw(pl.ShortEvery)
		}
	}
	return time.Duration(delayMs * float64(time.Millisecond)), label
}
