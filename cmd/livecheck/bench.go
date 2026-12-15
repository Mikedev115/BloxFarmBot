package main

import (
	"fmt"
	"time"

	"bloxfarmbot/internal/engine"
	"bloxfarmbot/internal/winapi"
)

func timeIt(name string, n int, f func()) {
	var worst, total time.Duration
	for i := 0; i < n; i++ {
		t := time.Now()
		f()
		d := time.Since(t)
		total += d
		if d > worst {
			worst = d
		}
	}
	fmt.Printf("  %-26s avg %8.2f ms   worst %8.2f ms\n", name, float64(total)/float64(n)/1e6, float64(worst)/1e6)
}

// bench times each Win32 call the scheduler makes, so a slow one is obvious.
func bench() {
	os := engine.WinOS{}
	wins := os.Windows()
	var a, b winapi.Window
	for _, w := range wins {
		if w.Title == "BFB-A" {
			a = w
		}
		if w.Title == "BFB-B" {
			b = w
		}
	}
	fmt.Printf("windows listed: %d  A=%v B=%v\n", len(wins), a.HWND != 0, b.HWND != 0)
	timeIt("Windows()", 5, func() { os.Windows() })
	timeIt("Monitors()", 20, func() { os.Monitors() })
	timeIt("ForegroundHWND()", 50, func() { os.ForegroundHWND() })
	timeIt("Foreground() (full)", 20, func() { os.Foreground() })
	timeIt("ClientRect()", 50, func() { os.ClientRect(a.HWND) })
	timeIt("IsWindow()", 50, func() { os.IsWindow(a.HWND) })
	i := 0
	timeIt("Activate() A<->B", 6, func() {
		if i%2 == 0 {
			os.Activate(a.HWND)
		} else {
			os.Activate(b.HWND)
		}
		i++
	})
	os.Activate(a.HWND)
	timeIt("MoveTo()", 10, func() { os.MoveTo(a.Rect.L+200, a.Rect.T+200) })
	timeIt("MouseButton down+up", 10, func() { os.MouseButton("left", true); os.MouseButton("left", false) })
	timeIt("Key e down+up", 10, func() { os.Key(0x45, true); os.Key(0x45, false) })
}
