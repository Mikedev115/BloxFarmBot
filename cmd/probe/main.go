// probe prints what the Win32 layer sees on this machine: monitors, open windows (with program names),
// the foreground window, and a cursor round-trip on every monitor. Developer tool, sends no clicks or keys.
package main

import (
	"fmt"

	"bloxfarmbot/internal/winapi"
)

func main() {
	fmt.Println("DPI aware:", winapi.SetDPIAware())
	mons := winapi.Monitors()
	for _, m := range mons {
		fmt.Printf("monitor %d  %v  primary=%v  (%dx%d)\n", m.Index, m.Rect, m.Primary, m.Rect.W(), m.Rect.H())
	}
	fmt.Println("virtual screen:", winapi.VirtualScreen())

	fg := winapi.Foreground()
	fmt.Printf("\nforeground: %q  %s  pid=%d\n", fg.Title, fg.Program, fg.PID)

	fmt.Println("\nwindows (topmost first):")
	for _, w := range winapi.Windows() {
		min := ""
		if w.Minimized {
			min = " [minimized]"
		}
		fmt.Printf("  %-26s %-48.48q pid=%-6d%s\n", w.Program, w.Title, w.PID, min)
	}

	ox, oy := winapi.CursorPos()
	fmt.Println("\ncursor round-trip (move_to then read back):")
	for _, m := range mons {
		cx, cy := (m.Rect.L+m.Rect.R)/2, (m.Rect.T+m.Rect.B)/2
		_ = winapi.MoveTo(cx, cy)
		gx, gy := winapi.CursorPos()
		fmt.Printf("  monitor %d: sent (%d,%d) got (%d,%d)  ok=%v\n", m.Index, cx, cy, gx, gy, gx == cx && gy == cy)
	}
	_ = winapi.MoveTo(ox, oy)
	fmt.Println("restored cursor to", ox, oy)
}
