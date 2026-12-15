"""Round runner: executes a Plan on a worker thread with drift-free pacing.

Knows nothing about tkinter. OS access goes through an injectable `io` object, the clock and
sleep are injectable too, so the same loop powers real runs, dry-runs (virtual clock) and tests.
"""

from __future__ import annotations

import collections
import random
import threading
import time
from dataclasses import dataclass
from typing import Callable, Optional

from . import winapi
from .plan import Plan, Step, key_to_vk

VK_F7, VK_F8, VK_F9 = 0x76, 0x77, 0x78

STOPPED, RUNNING, WAITING_WINDOW = "stopped", "running", "waiting_window"
BUTTON_NAMES = ("left", "right", "middle")


# ---------------------------------------------------------------- io + style
class RawIO:
    """Real input through SendInput."""

    move = staticmethod(winapi.move_to)
    mouse_button = staticmethod(winapi.mouse_button)
    key_down = staticmethod(winapi.key_down)
    key_up = staticmethod(winapi.key_up)
    wheel = staticmethod(winapi.wheel)
    cursor_pos = staticmethod(winapi.cursor_pos)


class DirectStyle:
    """No humanisation: jump to the target, fixed short holds. `human.HumanStyle` shares this interface."""

    def __init__(self, click_hold_ms: float = 10, key_hold_ms: float = 20, scroll_gap_ms: float = 15):
        self._click, self._key, self._scroll = click_hold_ms, key_hold_ms, scroll_gap_ms

    def click_hold_ms(self) -> float:
        return self._click

    def pre_click_ms(self) -> float:
        return 0.0

    def key_hold_ms(self) -> float:
        return self._key

    def scroll_gap_ms(self) -> float:
        return self._scroll

    def move(self, io, engine: "Engine", x: int, y: int) -> None:
        io.move(x, y)


@dataclass
class RunOptions:
    window_title: str = "Roblox"
    guard: bool = True                      # fire nothing unless the foreground window matches
    monitor_rect: Optional[winapi.Rect] = None   # clicks must land inside this rect (None = any connected monitor)


# ---------------------------------------------------------------- pacing
class Pacer:
    """Delay (seconds) from the start of one round to the start of the next."""

    def __init__(self, plan: "Plan | Callable[[], Plan]", rng: random.Random):
        # accept a getter so a plan edited while running takes effect on the next round
        self._get = plan if callable(plan) else (lambda: plan)
        self.rng, self.rounds = rng, 0
        self._short_in = self._draw(self.plan.short_every)
        self._long_in = self._draw(self.plan.long_every)

    @property
    def plan(self) -> Plan:
        return self._get()

    def _draw(self, rng_pair: tuple[int, int]) -> int:
        return self.rng.randint(rng_pair[0], rng_pair[1])

    def next_delay(self) -> tuple[float, str]:
        p = self.plan
        self.rounds += 1
        in_burst = p.burst_count > 1 and self.rounds % p.burst_count != 0
        base = p.burst_gap_ms if in_burst else p.interval_ms
        j = p.jitter_pct / 100
        delay = max(0.0, base * (1 + self.rng.uniform(-j, j))) / 1000
        label = ""
        if p.pauses_enabled:
            self._short_in -= 1
            self._long_in -= 1
            if self._long_in <= 0:
                delay += self.rng.uniform(*p.long_s)
                self._long_in, label = self._draw(p.long_every), "long_pause"
            elif self._short_in <= 0:
                delay += self.rng.uniform(*p.short_ms) / 1000
                label = "short_pause"
            if self._short_in <= 0:
                self._short_in = self._draw(p.short_every)
        return delay, label


SPIN_S = 0.0005   # busy-wait only the last 0.5 ms. Measured: 2 ms spin cost ~7% CPU for no visible gain;
                  # with timeBeginPeriod(1) the blocking wait is good to ~1 ms and deadlines never drift.


def precise_sleep(seconds: float, stop: threading.Event, clock: Callable[[], float] = time.perf_counter) -> None:
    """Interruptible sleep: block on the stop event until just before the deadline, then spin briefly."""
    deadline = clock() + seconds
    while not stop.is_set():
        remaining = deadline - clock()
        if remaining <= 0:
            return
        if remaining > SPIN_S:
            stop.wait(remaining - SPIN_S)
        else:
            time.sleep(0)


# ---------------------------------------------------------------- engine
class Engine:
    def __init__(self, plan: Plan, options: Optional[RunOptions] = None, *, io=None, style=None,
                 rng: Optional[random.Random] = None, clock: Callable[[], float] = time.perf_counter,
                 sleep: Optional[Callable[[float], None]] = None,
                 foreground: Callable[[], str] = winapi.foreground_title,
                 monitor_rects: Optional[Callable[[], list[winapi.Rect]]] = None,
                 log: Callable[[str], None] = lambda _m: None):
        self.plan, self.opt = plan, options or RunOptions()
        self.io, self.style = io or RawIO(), style or DirectStyle()
        self.rng = rng or random.Random()
        self.clock = clock
        self._stop = threading.Event()
        self._sleep = sleep or (lambda s: precise_sleep(s, self._stop, self.clock))
        self.foreground = foreground
        self.monitor_rects = monitor_rects or (lambda: [m.rect for m in winapi.list_monitors()])
        self.log = log
        # optional observer for the on-screen overlay: cb(kind, x, y, text, button); cheap and non-blocking
        self.on_action: Optional[Callable[[str, Optional[int], Optional[int], str, str], None]] = None

        self.state = STOPPED
        self.rounds = self.clicks = self.skipped = 0
        self.last_error = ""
        self._click_times: collections.deque[float] = collections.deque(maxlen=400)
        self._active = 0.0
        self._seg_start: Optional[float] = None
        self._held_keys: set[int] = set()
        self._held_buttons: set[str] = set()
        self._thread: Optional[threading.Thread] = None

    # ---- public control -------------------------------------------------
    def start(self) -> bool:
        if self._thread and self._thread.is_alive():
            return False
        errs = self.plan.validate()
        if errs:
            self.last_error = errs[0]
            self.log("เริ่มไม่ได้: " + errs[0])
            return False
        self._stop.clear()
        self.last_error = ""
        self.rounds = self.clicks = self.skipped = 0
        self._active, self._seg_start = 0.0, None
        self._click_times.clear()
        self._thread = threading.Thread(target=self._thread_main, name="engine", daemon=True)
        self._thread.start()
        return True

    def stop(self, wait: bool = True) -> None:
        self._stop.set()
        if wait and self._thread and self._thread is not threading.current_thread():
            self._thread.join(timeout=3)

    def toggle(self) -> None:
        if self.is_running():
            self.stop(wait=False)
        else:
            self.start()

    def is_running(self) -> bool:
        return bool(self._thread and self._thread.is_alive())

    def snapshot(self) -> dict:
        now = self.clock()
        active = self._active + (now - self._seg_start if self._seg_start is not None else 0.0)
        times = list(self._click_times)
        recent = 0.0
        if len(times) >= 2 and now - times[-1] < 2.0:
            window = [t for t in times if now - t <= 2.0]
            if len(window) >= 2 and window[-1] > window[0]:
                recent = (len(window) - 1) / (window[-1] - window[0])
        return {"state": self.state, "rounds": self.rounds, "clicks": self.clicks, "skipped": self.skipped,
                "active_s": active, "cps_avg": self.clicks / active if active > 0 else 0.0,
                "cps_recent": recent, "error": self.last_error}

    def release_held(self) -> None:
        """Release every key/button this engine pressed. Safe to call any time."""
        for vk in list(self._held_keys):
            self._safe(self.io.key_up, vk)
            self._held_keys.discard(vk)
        for b in list(self._held_buttons):
            self._safe(self.io.mouse_button, b, False)
            self._held_buttons.discard(b)

    # ---- loop -----------------------------------------------------------
    def _thread_main(self) -> None:
        try:
            with winapi.high_resolution_timer():
                self._loop()
        except Exception as e:  # keep the app alive, report instead
            self.last_error = f"{type(e).__name__}: {e}"
            self.log("engine error: " + self.last_error)
        finally:
            self.release_held()
            self._enter(STOPPED)

    def _loop(self, max_rounds: Optional[int] = None) -> None:
        pacer = Pacer(lambda: self.plan, self.rng)
        self._enter(RUNNING)
        next_t = self.clock()
        done = 0
        while not self._stop.is_set() and (max_rounds is None or done < max_rounds):
            if not self._wait_for_window():
                break
            if self._run_round():
                self.rounds += 1
                done += 1
            delay, label = pacer.next_delay()
            if label:
                self.log(f"{label}: +{delay:.2f}s")
            next_t += delay
            now = self.clock()
            if next_t < now - delay:     # fell behind (guard wait, slow round): resync instead of catching up
                next_t = now
            self._sleep(max(0.0, next_t - self.clock()))
        self.release_held()

    def _enter(self, state: str) -> None:
        now = self.clock()
        if state == RUNNING and self._seg_start is None:
            self._seg_start = now
        elif state != RUNNING and self._seg_start is not None:
            self._active += now - self._seg_start
            self._seg_start = None
        self.state = state

    def _window_ok(self) -> bool:
        if not self.opt.guard:
            return True
        return self.opt.window_title.lower() in self.foreground().lower()

    def _wait_for_window(self) -> bool:
        """Block until the target window is foreground. False if stopped meanwhile."""
        if self._window_ok():
            return not self._stop.is_set()
        self.release_held()
        self._enter(WAITING_WINDOW)
        self.log("หน้าต่างไม่ตรง — รอ")
        while not self._stop.is_set():
            if self._window_ok():
                self._enter(RUNNING)
                self.log("หน้าต่างกลับมา — เดินต่อ")
                return True
            self._sleep(0.05)
        return False

    def _run_round(self) -> bool:
        """One pass over all steps. False if aborted by stop / window loss."""
        for step in self.plan.steps:
            if self._stop.is_set() or not self._window_ok():
                self.release_held()
                return False
            self._do_step(step)
        return True

    # ---- steps ----------------------------------------------------------
    def _in_bounds(self, x: int, y: int) -> bool:
        rects = [self.opt.monitor_rect] if self.opt.monitor_rect else self.monitor_rects()
        return any(winapi.point_in_rect(x, y, r) for r in rects)

    def _do_step(self, s: Step) -> None:
        ms = lambda v: self._sleep(v / 1000)  # noqa: E731
        if s.kind == "click":
            if s.x is not None and s.y is not None:
                if not self._in_bounds(s.x, s.y):
                    self.skipped += 1
                    self.log(f"ข้าม: จุด ({s.x},{s.y}) อยู่นอกจอที่เลือก")
                    return
                self.style.move(self.io, self, s.x, s.y)
            pre = self.style.pre_click_ms()
            if pre > 0:
                ms(pre)
            self.io.mouse_button(s.button, True)
            self._held_buttons.add(s.button)
            ms(self.style.click_hold_ms())
            self.io.mouse_button(s.button, False)
            self._held_buttons.discard(s.button)
            self.clicks += 1
            self._click_times.append(self.clock())
            x, y = self._cursor(s.x, s.y)
            thai = {"left": "ซ้าย", "right": "ขวา", "middle": "กลาง"}.get(s.button, s.button)
            self._notify("click", x, y, f"คลิก{thai}", s.button)
        elif s.kind == "key":
            vk = key_to_vk(s.key)
            self.io.key_down(vk)
            self._held_keys.add(vk)
            self._notify("key", None, None, f"กด {s.key}")
            ms(self.style.key_hold_ms())
            self.io.key_up(vk)
            self._held_keys.discard(vk)
        elif s.kind == "hold":
            vk = key_to_vk(s.key)
            self.io.key_down(vk)
            self._held_keys.add(vk)
            self._notify("hold", None, None, f"กดค้าง {s.key}")
            ms(s.ms)                       # interruptible: stop() cuts it short, finally releases
            self.io.key_up(vk)
            self._held_keys.discard(vk)
        elif s.kind == "wait":
            ms(s.ms)
        elif s.kind == "scroll":
            direction = 1 if s.steps > 0 else -1
            for i in range(abs(s.steps)):
                if self._stop.is_set():
                    break
                self.io.wheel(direction)
                if i == 0:
                    self._notify("scroll", None, None, f"เลื่อนล้อ {s.steps:+d}")
                if i < abs(s.steps) - 1:
                    ms(self.style.scroll_gap_ms())

    def _cursor(self, fallback_x, fallback_y) -> tuple[Optional[int], Optional[int]]:
        """Where the click really landed (after path/landing jitter); the target if the io can't tell."""
        getter = getattr(self.io, "cursor_pos", None)
        if getter:
            try:
                return getter()
            except Exception:  # noqa: BLE001
                pass
        return fallback_x, fallback_y

    def _notify(self, kind: str, x, y, text: str, button: str = "") -> None:
        cb = self.on_action
        if cb:
            try:
                cb(kind, x, y, text, button)
            except Exception:  # noqa: BLE001 — a broken observer must never stop the clicker
                pass

    def _safe(self, fn, *args) -> None:
        try:
            fn(*args)
        except Exception as e:
            self.log(f"release failed: {e}")


# ---------------------------------------------------------------- dry-run
class _VirtualClock:
    def __init__(self):
        self.t = 0.0

    def now(self) -> float:
        return self.t

    def sleep(self, s: float) -> None:
        self.t += max(0.0, s)


class _RecordingIO:
    def __init__(self, clock: _VirtualClock):
        self.clock, self.events, self.pos = clock, [], (0, 0)

    def _rec(self, name, *a):
        self.events.append((round(self.clock.t * 1000, 3), name, *a))

    def cursor_pos(self): return self.pos

    def move(self, x, y):
        self.pos = (x, y)
        self._rec("move", x, y)

    def mouse_button(self, b, down): self._rec("mouse_down" if down else "mouse_up", b)
    def key_down(self, vk): self._rec("key_down", vk)
    def key_up(self, vk): self._rec("key_up", vk)
    def wheel(self, n): self._rec("wheel", n)


def dry_run(plan: Plan, rounds: int = 10, style=None, rng: Optional[random.Random] = None) -> list[tuple]:
    """Simulate `rounds` rounds on a virtual clock. Returns [(t_ms, event, *args), ...]; nothing is sent."""
    vc = _VirtualClock()
    io = _RecordingIO(vc)
    eng = Engine(plan, RunOptions(guard=False), io=io, style=style, rng=rng, clock=vc.now, sleep=vc.sleep,
                 monitor_rects=lambda: [(-10**6, -10**6, 10**6, 10**6)])
    eng._loop(max_rounds=rounds)
    return io.events


# ---------------------------------------------------------------- hotkeys
class Hotkeys:
    """Polls GetAsyncKeyState on a thread (works while a game has focus). Fires callbacks on key-down edges."""

    def __init__(self, poll_ms: int = 15, keystate: Callable[[int], bool] = winapi.key_pressed,
                 log: Callable[[str], None] = lambda _m: None):
        self._bindings: dict[int, Callable[[], None]] = {}
        self._down: dict[int, bool] = {}
        self._poll, self._state, self.log = poll_ms / 1000, keystate, log
        self._stop = threading.Event()
        self._thread: Optional[threading.Thread] = None

    def bind(self, vk: int, callback: Callable[[], None]) -> None:
        self._bindings[vk] = callback
        self._down[vk] = bool(self._state(vk))   # a key already held at bind time must not fire

    def clear(self) -> None:
        self._bindings.clear()
        self._down.clear()

    def poll_once(self) -> None:
        for vk, cb in self._bindings.items():
            now = bool(self._state(vk))
            if now and not self._down[vk]:
                try:
                    cb()
                except Exception as e:
                    self.log(f"hotkey error: {e}")
            self._down[vk] = now

    def start(self) -> None:
        if self._thread and self._thread.is_alive():
            return
        self._stop.clear()

        def run():
            while not self._stop.wait(self._poll):
                self.poll_once()

        self._thread = threading.Thread(target=run, name="hotkeys", daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()
