"""In-process controller: the one object the GUI talks to.

Owns the Engine, the hotkeys and screen capture. The GUI never sends input itself; it calls
start/stop/apply and polls `snapshot()` + `drain_events()`. Thread-safe hand-off to the GUI is a
queue (hotkey callbacks run on the hotkey thread, never touch Tk).
"""

from __future__ import annotations

import collections
import logging
import queue
import random
import time
from typing import Callable, Optional

from . import winapi
from .config import Settings
from .engine import Engine, Hotkeys, RunOptions, DirectStyle, dry_run
from .human import HumanStyle
from .plan import key_to_vk

_log = logging.getLogger("bloxfarmbot")


def build_style(settings: Settings, rng: Optional[random.Random] = None):
    if settings.humanness <= 0 and settings.speed == 1.0:
        return DirectStyle()
    return HumanStyle(rng, settings.humanness, settings.speed)


class Controller:
    def __init__(self, settings: Settings, *, io=None, keystate: Callable[[int], bool] = winapi.key_pressed,
                 monitors: Callable[[], list[winapi.Monitor]] = winapi.list_monitors, start_hotkeys: bool = True):
        self.settings = settings
        self._monitors = monitors
        self.events: "queue.Queue[tuple]" = queue.Queue()
        self.engine = Engine(settings.plan, self._options(), io=io, style=build_style(settings),
                             monitor_rects=lambda: [m.rect for m in self._monitors()], log=self._log)
        # feed for the on-screen overlay (engine thread appends, GUI thread consumes; deque ops are thread-safe)
        self.clicks: "collections.deque[tuple]" = collections.deque(maxlen=128)
        self.last_action = ""
        self.engine.on_action = self._on_action
        self.hotkeys = Hotkeys(keystate=keystate, log=self._log)
        self._bind_hotkeys()
        if start_hotkeys:
            self.hotkeys.start()

    # ---- helpers ----------------------------------------------------------
    def _log(self, msg: str) -> None:
        _log.info(msg)
        self.events.put(("log", time.strftime("%H:%M:%S"), msg))

    def _on_action(self, kind: str, x, y, text: str, button: str = "") -> None:
        self.last_action = text + (f" ({x},{y})" if x is not None else "")
        if kind == "click" and x is not None:
            self.clicks.append((x, y, button, time.perf_counter()))

    def monitors(self) -> list[winapi.Monitor]:
        return self._monitors()

    def selected_monitor(self) -> Optional[winapi.Monitor]:
        mons = self.monitors()
        if not mons:
            return None
        idx = self.settings.monitor_index
        return mons[idx] if 0 <= idx < len(mons) else mons[0]

    def _options(self) -> RunOptions:
        mon = self.selected_monitor()
        return RunOptions(self.settings.window_title.strip(), self.settings.guard, mon.rect if mon else None)

    def _bind_hotkeys(self) -> None:
        s = self.settings
        self.hotkeys.clear()
        self.hotkeys.bind(key_to_vk(s.hotkey_toggle), self.engine.toggle)
        self.hotkeys.bind(key_to_vk(s.hotkey_exit), self._on_exit_key)
        self.hotkeys.bind(key_to_vk(s.hotkey_pick), self._on_pick_key)

    def _on_exit_key(self) -> None:
        self.engine.stop(wait=False)
        self.events.put(("exit",))

    def _on_pick_key(self) -> None:
        x, y = winapi.cursor_pos()
        self.events.put(("pick", x, y))

    # ---- commands ----------------------------------------------------------
    def apply(self, settings: Settings) -> None:
        """Take new settings; effective immediately, even while running (applies from the next round)."""
        old = self.settings
        self.settings = settings
        self.engine.plan = settings.plan
        self.engine.opt = self._options()
        self.engine.style = build_style(settings)
        if (old.hotkey_toggle, old.hotkey_exit, old.hotkey_pick) != \
                (settings.hotkey_toggle, settings.hotkey_exit, settings.hotkey_pick):
            self._bind_hotkeys()

    def start(self) -> bool:
        mon = self.selected_monitor()
        if mon and mon.index != self.settings.monitor_index:
            self._log(f"จอที่บันทึกไว้ไม่มีแล้ว — ใช้จอ {mon.index + 1} แทน")
        ok = self.engine.start()
        if ok:
            self._log("เริ่มทำงาน")
        elif self.engine.last_error:
            self._log("เริ่มไม่ได้: " + self.engine.last_error)
        return ok

    def stop(self) -> None:
        if self.engine.is_running():
            self.engine.stop(wait=False)   # never block the GUI thread (see engine notes)
            self._log("หยุดทำงาน")

    def toggle(self) -> None:
        self.stop() if self.engine.is_running() else self.start()

    def snapshot(self) -> dict:
        snap = self.engine.snapshot()
        plan = self.settings.plan
        per_round = sum(1 for s in plan.steps if s.kind == "click")
        cycle = plan.interval_ms + (plan.burst_count - 1) * plan.burst_gap_ms
        snap["cps_target"] = per_round * plan.burst_count * 1000 / cycle if cycle > 0 else 0.0
        return snap

    def drain_events(self) -> list[tuple]:
        out = []
        while True:
            try:
                out.append(self.events.get_nowait())
            except queue.Empty:
                return out

    def capture(self, monitor: winapi.Monitor, width: int) -> tuple[str, int]:
        """(png_base64, height) of one monitor scaled to `width`."""
        height = max(1, round(width * monitor.height / monitor.width))
        return winapi.capture_png_base64(monitor.rect, width, height), height

    def dry_run(self, rounds: int = 5) -> list[tuple]:
        return dry_run(self.settings.plan, rounds, style=build_style(self.settings))

    def close(self) -> None:
        self.hotkeys.stop()
        self.engine.stop(wait=True)
        self.engine.release_held()
