// Package engine runs jobs: one scheduler thread serves every enabled job, switching focus between
// their target windows. It knows nothing about the UI. Time and the OS are injected, so the same code
// drives real runs, dry-runs (virtual clock) and tests.
package engine

import (
	"runtime"
	"time"
)

// Clock abstracts time so a whole multi-job run can be simulated instantly.
type Clock interface {
	Now() time.Time
	// Sleep blocks for d, or until interrupt fires. It reports whether the full duration elapsed.
	Sleep(d time.Duration, interrupt <-chan struct{}) bool
}

// spin is the busy-wait tail of RealClock.Sleep. Measured on the Python build: a 2 ms spin cost ~7% CPU for no
// visible gain; deadlines (not sleeps) set the pace, so sub-millisecond error never accumulates.
const spin = 500 * time.Microsecond

type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now() }

func (RealClock) Sleep(d time.Duration, interrupt <-chan struct{}) bool {
	deadline := time.Now().Add(d)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return true
		}
		select {
		case <-interrupt:
			return false
		default:
		}
		if rem > spin {
			t := time.NewTimer(rem - spin)
			select {
			case <-t.C:
			case <-interrupt:
				t.Stop()
				return false
			}
		} else {
			runtime.Gosched()
		}
	}
}

// VirtualClock advances instantly. Single-goroutine use only (dry-run and deterministic tests).
type VirtualClock struct {
	start, now time.Time
	events     []vEvent
}

type vEvent struct {
	at time.Time
	fn func()
}

func NewVirtualClock() *VirtualClock {
	t := time.Unix(1_000_000, 0)
	return &VirtualClock{start: t, now: t}
}

func (v *VirtualClock) Now() time.Time { return v.now }

func (v *VirtualClock) Elapsed() time.Duration { return v.now.Sub(v.start) }

// At schedules fn to run when virtual time reaches start+d (used to change the foreground window mid-run).
func (v *VirtualClock) At(d time.Duration, fn func()) {
	v.events = append(v.events, vEvent{v.start.Add(d), fn})
}

func (v *VirtualClock) Sleep(d time.Duration, _ <-chan struct{}) bool {
	target := v.now.Add(max(d, 0))
	for {
		idx := -1
		for i, e := range v.events {
			if !e.at.After(target) && (idx < 0 || e.at.Before(v.events[idx].at)) {
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		e := v.events[idx]
		v.events = append(v.events[:idx], v.events[idx+1:]...)
		if e.at.After(v.now) {
			v.now = e.at
		}
		e.fn()
	}
	v.now = target
	return true
}
