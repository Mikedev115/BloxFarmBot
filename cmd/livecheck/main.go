// livecheck runs the real scheduler against real windows (BFB-A / BFB-B test windows) and dumps goroutine stacks if
// it does not stop in time. Developer tool for diagnosing hangs; sends real clicks, so only run it against test windows.
package main

import (
	"fmt"
	"os"
	"runtime/pprof"
	"time"

	"bloxfarmbot/internal/engine"
	"bloxfarmbot/internal/model"
	"bloxfarmbot/internal/overlay"
	"bloxfarmbot/internal/winapi"
)

func job(id, name, title string, x, y, interval int) model.Job {
	j := model.DefaultJob(id, name, "#8FB8AE")
	j.Target = model.Target{Program: "pythonw.exe", Title: title}
	j.Plan.Steps = []model.Step{{Kind: "click", X: model.Ptr(x), Y: model.Ptr(y)}, {Kind: "key", Key: "e"}}
	j.Plan.IntervalMs = interval
	return j
}

func main() {
	winapi.SetDPIAware()
	if len(os.Args) > 1 && os.Args[1] == "roblox" {
		robloxCheck(8)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "bench" {
		bench()
		return
	}
	var ov *overlay.Overlay
	var s *engine.Scheduler
	jobs := []model.Job{job("a", "Alpha", "BFB-A", 300, 200, 150), job("b", "Beta", "BFB-B", 250, 150, 200)}
	jobs[1].Color = "#6EC9D8"
	s = engine.New(engine.Options{Log: func(m string) { fmt.Println("  log:", m) },
		Setup: func() func() { return winapi.HighResTimer(1) }})
	s.SetJobs(jobs)
	if len(os.Args) > 1 && os.Args[1] == "overlay" {
		ov = overlay.New(func() []overlay.JobView {
			var v []overlay.JobView
			stats := map[string]engine.JobStat{}
			for _, st := range s.Snapshot() {
				stats[st.ID] = st
			}
			for _, j := range jobs {
				st := stats[j.ID]
				v = append(v, overlay.JobView{ID: j.ID, Color: j.Color, State: st.State, HWND: st.HWND})
			}
			return v
		})
		ov.Start()
		defer ov.Stop()
		fmt.Println("overlay started")
	}
	if err := s.Start(); err != nil {
		fmt.Println("start:", err)
		return
	}
	for i := 0; i < 8; i++ {
		time.Sleep(500 * time.Millisecond)
		for _, st := range s.Snapshot() {
			fmt.Printf("t=%.1fs %s %-14s rounds=%-3d clicks=%-3d late=%-3d skipped=%d cps=%.1f act=%q win=%q\n",
				float64(i+1)*0.5, st.ID, st.State, st.Rounds, st.Clicks, st.Late, st.Skipped, st.CPSRecent, st.LastAction, st.Window)
		}
	}
	done := make(chan struct{})
	go func() { s.Stop(); close(done) }()
	select {
	case <-done:
		fmt.Println("stopped cleanly")
	case <-time.After(5 * time.Second):
		fmt.Println("STOP DID NOT FINISH — goroutine stacks:")
		pprof.Lookup("goroutine").WriteTo(os.Stdout, 2)
	}
}
