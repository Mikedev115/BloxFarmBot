package engine

import (
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/winapi"
)

// MonitorOf returns the index of the monitor holding the centre of r, or -1.
func MonitorOf(mons []winapi.Monitor, r winapi.Rect) int {
	cx, cy := (r.L+r.R)/2, (r.T+r.B)/2
	for _, m := range mons {
		if m.Rect.Contains(cx, cy) {
			return m.Index
		}
	}
	return -1
}

// PickWindow chooses the live window for a target out of the open windows.
//
// Our own windows and windows already claimed by another job are never candidates. If the target is pinned to a
// monitor, only windows on that monitor count (minimized windows have no position, so they are kept).
// Among several matches it prefers the focused window, then the one chosen last time (stability), then Z-order.
func PickWindow(wins []winapi.Window, mons []winapi.Monitor, t model.Target, ownPID uint32,
	claimed map[uintptr]bool, foreground, current uintptr) (winapi.Window, bool) {
	var cands []winapi.Window
	for _, w := range wins {
		if w.PID == ownPID || claimed[w.HWND] || !t.Matches(w.Program, w.Title) {
			continue
		}
		if t.Monitor != nil && !w.Minimized && MonitorOf(mons, w.Rect) != *t.Monitor {
			continue
		}
		cands = append(cands, w)
	}
	if len(cands) == 0 {
		return winapi.Window{}, false
	}
	pick := cands[0]
	for _, w := range cands {
		if w.HWND == foreground {
			return w, true
		}
		if w.HWND == current {
			pick = w
		}
	}
	return pick, true
}
