# BloxFarmBot v2 — design (approved and implemented; see ARCHITECTURE.md for the as-built version)

Goal: a modern GUI, **not tied to Roblox**: pick any program as the target, and run **two (or more) programs at once**.

## 1. Stack (decided)

| Layer | Choice | Why |
|---|---|---|
| Engine | **Go** | single small exe, low CPU, no GIL; same Win32 calls via `golang.org/x/sys/windows` |
| Shell | **Wails v2** (WebView2, already installed) | modern UI, no cgo |
| UI | **plain HTML + CSS + ES modules, no Node, no build step** | owner does not want Node. Svelte needs Node to compile, so it is dropped |
| Python `src/` | kept as the reference implementation until Go passes the same tests | do not throw away the 47 tests / live-verified behaviour |

## 2. Concepts

* **Target** = `program (.exe)` + `title contains` + optional `on monitor N`. Resolved to a real window (HWND) at run time, re-resolved if the window is recreated.
  Two copies of the same program are told apart by monitor (or title).
* **Job** = name + Target + Plan (steps, interval, burst, jitter, pauses) + humanness/speed + coordinate space + enabled.
* **Coordinate space** per job: `window` (x,y relative to the target's client area, survives moving the window) or `screen` (virtual-desktop pixels).
* **Scheduler** = ONE input thread that serves all enabled jobs.

## 3. Running 2 programs at once — the hard constraint

There is **one physical mouse and one keyboard focus**. Input goes to the foreground window, so two programs can never receive input at the same instant. The honest model is **time-slicing**:

1. Every job has its own pacer (its own next-due time).
2. The scheduler runs the job whose round is due first.
3. Before a round it makes the job's window foreground (`SetForegroundWindow` + verify). If it cannot, it sends nothing and retries.
4. Run the round, release held keys, pick the next job.

Consequences (shown in the UI, not hidden):
* CPS is shared: two jobs at 10/s each need ~20/s of one input device. Each job shows its **real** rate and a "late" counter.
* `hold` steps (e.g. hold W) cannot overlap with another job. Rule: a job with `hold` may only run if it is the only enabled job; otherwise validation says so.
* Guard stays strict: nothing is sent unless the intended window is foreground at that moment.
* **Work while the user is elsewhere** (2026-12-16): a round that comes due borrows focus (summons the target window), runs, then hands focus back to the window the user had in front; a minimized target goes back to the taskbar. If the user switches away mid-round, the round stops.

Later option (not in v2.0): **background input** via `PostMessage` per target, for classic apps that accept it. Roblox and most games ignore it, so it is off by default and clearly labelled.

## 4. Modules (Go)

```
internal/winapi     SendInput, monitors, windows (list/resolve/foreground/activate), DPI, timer, capture
internal/plan       Step, Plan, validation (Thai messages)
internal/human      bezier path, timings (same ranges as SPEC §6), injectable rand
internal/engine     Job runner + Scheduler (virtual clock => dry-run + tests), hotkeys
internal/config     Settings{jobs[], global}, atomic save + .bak
internal/overlay    native layered windows
app.go              Wails bindings + events (state tick 150 ms, log)
frontend/           index.html, app.css, app.js (no Node)
```

Layering rule is unchanged: engine never imports UI; UI never sends input.

## 5. UI (modern, dark + light)

* Left: **job list** as cards (status dot, name, target, real clicks/s). `+ Add program`.
* Centre: for the selected job — **target picker** (live list of open windows with program + title, refresh, "grab the next window I click"), **preview** of that window with click-to-add points, **steps** editor.
* Right: tuning (interval, burst, jitter, speed, humanness, pauses), coordinate space, monitor.
* Top bar: **Start all / Stop all**, global hotkeys (F8 toggle, F9 quit, F7 pick point).
* Bottom drawer: log. Everything auto-saves.

## 6. Overlay (lesson learned from the Python build)

Measured: a full-monitor Tk canvas repainted at 30 fps cost ~17 % CPU. v2 uses **small** native layered windows (4 thin border strips, one status pill, pooled click-ripple windows), per-pixel alpha, only repainted when something changes. One colour per job so you can tell the two programs apart.

## 7. Milestones (each ends with real tests)

1. **Go core**: winapi + plan + human + config + engine/scheduler + `go test` parity with the Python tests (virtual-clock dry-run included).
2. **Wails shell + UI** (no Node): job list, target picker, preview, steps, live stats.
3. **Overlay**.
4. **Live tests**: two Notepad-like test windows on two monitors alternating; hotkeys; guard; focus-steal rules; then Roblox.
5. Build exe + shortcut, docs.

## 8. Open points

* Is time-slicing (section 3) acceptable, or do you need true background input for a specific program? (Tell me which programs.)
* Cap on jobs: proposed 4.
