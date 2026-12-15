"""On-screen proof-of-life, drawn over the selected monitor while the bot is active.

 * a pulsing coloured frame around the whole monitor (green = running, amber = waiting for the game window)
 * a status pill at the top centre: pulsing dot, state, real clicks/s, elapsed time, last action, mini rate graph
 * a ring that expands from every click so you can *see* where the bot is clicking

The window is click-through and never takes focus (winapi.make_overlay), so it cannot disturb the game
or the foreground-window guard. It is hidden while the bot is stopped. Pure drawing — no input is sent here.
"""

from __future__ import annotations

import collections
import math
import time
import tkinter as tk

from . import winapi
from .winapi import point_in_rect

KEY = "#010203"                       # colour-key: this exact colour is see-through
RUN, WAIT = ("#16a34a", "#86efac"), ("#d97706", "#fcd34d")
BUTTON_COLOR = {"left": "#4ade80", "right": "#fbbf24", "middle": "#60a5fa"}
FADE_TO = "#334155"
RIPPLE_S, SPAWN_GAP, MAX_RIPPLES = 0.45, 0.05, 14
SPARK_POINTS = 30


def lerp_color(a: str, b: str, t: float) -> str:
    t = max(0.0, min(1.0, t))
    ca, cb = (int(a[i:i + 2], 16) for i in (1, 3, 5)), (int(b[i:i + 2], 16) for i in (1, 3, 5))
    return "#%02x%02x%02x" % tuple(round(x + (y - x) * t) for x, y in zip(ca, cb))


class Overlay:
    def __init__(self, root: tk.Misc, ctl, scale: float = 1.0, exclude_capture: bool = True):
        self.root, self.ctl, self.k, self.exclude = root, ctl, scale, exclude_capture
        self.win = tk.Toplevel(root)
        self.win.withdraw()
        self.win.title("bfb-hud")
        self.win.overrideredirect(True)
        self.win.configure(bg=KEY)
        self.win.attributes("-topmost", True)
        self.win.attributes("-transparentcolor", KEY)
        self.canvas = tk.Canvas(self.win, bg=KEY, highlightthickness=0, bd=0)
        self.canvas.pack(fill="both", expand=True)

        self._rect = None
        self._visible = False
        self._dead = False
        self._ripples: list[list] = []
        self._last_spawn = 0.0
        self._last_hud = 0.0
        self._spark: collections.deque[float] = collections.deque([0.0] * SPARK_POINTS, maxlen=SPARK_POINTS)
        self._ids: dict[str, int] = {}
        self._geo = (0, 0, 0, 0)       # spark box
        self._tick()

    # ---------------------------------------------------------------- lifecycle
    def close(self) -> None:
        self._dead = True
        try:
            self.win.destroy()
        except tk.TclError:
            pass

    def _hide(self) -> None:
        if self._visible:
            self.win.withdraw()
            self._visible = False
            self._clear_ripples()

    def _show(self, mon: winapi.Monitor) -> None:
        if self._rect != mon.rect:
            w, h = mon.width, mon.height
            self.win.geometry(f"{w}x{h}{mon.left:+d}{mon.top:+d}")
            self.canvas.configure(width=w, height=h)
            self._build(w, h)
            self._rect = mon.rect
        if not self._visible:
            self.win.deiconify()
            self.win.update_idletasks()
            winapi.make_overlay(self.win.winfo_id(), self.exclude)
            self._visible = True

    # ---------------------------------------------------------------- static layout
    def _build(self, w: int, h: int) -> None:
        c, k = self.canvas, self.k
        c.delete("all")
        self._ripples.clear()
        bw = max(2, int(4 * k))
        # Four thin filled strips, NOT one big outlined rectangle: Tk repaints an item's whole bounding box
        # on every change, and a full-monitor box meant repainting ~4 MP at 30 fps (~50% CPU).
        for box in ((0, 0, w, bw), (0, h - bw, w, h), (0, bw, bw, h - bw), (w - bw, bw, w, h - bw)):
            c.create_rectangle(*box, fill=RUN[0], outline="", tags="border")
        self._border_level = None
        pw, ph, r = int(500 * k), int(60 * k), int(30 * k)
        x0, y0 = (w - pw) // 2, int(16 * k)
        x1, y1 = x0 + pw, y0 + ph
        pts = [x0 + r, y0, x1 - r, y0, x1, y0, x1, y0 + r, x1, y1 - r, x1, y1, x1 - r, y1, x0 + r, y1,
               x0, y1, x0, y1 - r, x0, y0 + r, x0, y0]
        self._ids["pill"] = c.create_polygon(pts, smooth=True, fill="#0f172a", outline=RUN[0], width=max(1, int(2 * k)),
                                             tags="hud")
        self._cx, self._cy = x0 + int(32 * k), y0 + ph // 2
        self._ids["dot"] = c.create_oval(0, 0, 0, 0, fill=RUN[0], outline="", tags="hud")
        self._ids["title"] = c.create_text(x0 + int(58 * k), y0 + int(20 * k), anchor="w", fill="white",
                                           font=("Segoe UI", 12, "bold"), text="", tags="hud")
        self._ids["detail"] = c.create_text(x0 + int(58 * k), y0 + int(43 * k), anchor="w", fill="#cbd5e1",
                                            font=("Segoe UI", 9), text="", tags="hud")
        self._geo = (x1 - int(130 * k), y0 + int(14 * k), x1 - int(20 * k), y1 - int(14 * k))
        self._ids["spark"] = c.create_line(0, 0, 0, 0, fill=RUN[1], width=max(2, int(2 * k)), tags="hud")

    # ---------------------------------------------------------------- per-frame
    def _tick(self) -> None:
        if self._dead:
            return
        try:
            self._frame()
        except tk.TclError:
            return                       # window destroyed while closing
        self.root.after(33 if self._ripples else 50, self._tick)

    def _frame(self) -> None:
        now = time.perf_counter()
        s, state = self.ctl.settings, self.ctl.engine.state
        mon = self.ctl.selected_monitor()
        if state == "stopped" or not s.overlay_hud or mon is None:
            self._hide()
            self.ctl.clicks.clear()
            return
        self._show(mon)
        base, light = RUN if state == "running" else WAIT
        pulse = (math.sin(now * 2 * math.pi * 1.2) + 1) / 2
        c, k = self.canvas, self.k
        level = (state, round(pulse * 6))                  # quantised: repaint the frame only when the colour changes
        col = lerp_color(base, light, level[1] / 6)
        if level != self._border_level:
            self._border_level = level
            c.itemconfigure("border", fill=col)
            c.itemconfigure(self._ids["pill"], outline=col)
        rad = (7 + 3 * pulse) * k
        c.coords(self._ids["dot"], self._cx - rad, self._cy - rad, self._cx + rad, self._cy + rad)
        c.itemconfigure(self._ids["dot"], fill=col)
        if now - self._last_hud > 0.2:
            self._last_hud = now
            self._update_text(state, light)
        self._update_ripples(now, mon, s.overlay_ripples)

    def _update_text(self, state: str, light: str) -> None:
        snap = self.ctl.snapshot()
        m, sec = divmod(int(snap["active_s"]), 60)
        s = self.ctl.settings
        if state == "running":
            title = "กำลังทำงาน"
        else:
            title = f"รอหน้าต่างเป้าหมาย ({s.window_title.strip() or '—'})"
        detail = f"{snap['cps_recent']:.1f}/วิ · {m:02d}:{sec:02d} · {self.ctl.last_action or '…'} · {s.hotkey_toggle.upper()} หยุด"
        self.canvas.itemconfigure(self._ids["title"], text=title)
        self.canvas.itemconfigure(self._ids["detail"], text=detail)
        self._spark.append(snap["cps_recent"])
        x0, y0, x1, y1 = self._geo
        top = max(max(self._spark), snap["cps_target"] * 1.2, 1.0)
        step = (x1 - x0) / (SPARK_POINTS - 1)
        pts: list[float] = []
        for i, v in enumerate(self._spark):
            pts += [x0 + i * step, y1 - (y1 - y0) * min(v / top, 1.0)]
        self.canvas.coords(self._ids["spark"], *pts)
        self.canvas.itemconfigure(self._ids["spark"], fill=light)

    def _update_ripples(self, now: float, mon: winapi.Monitor, enabled: bool) -> None:
        c, k = self.canvas, self.k
        while self.ctl.clicks:
            x, y, button, _t = self.ctl.clicks.popleft()
            if not enabled or now - self._last_spawn < SPAWN_GAP or len(self._ripples) >= MAX_RIPPLES:
                continue
            if not point_in_rect(x, y, mon.rect):
                continue
            col = BUTTON_COLOR.get(button, BUTTON_COLOR["left"])
            ring = c.create_oval(0, 0, 0, 0, outline=col, width=max(2, int(4 * k)))
            dot = c.create_oval(0, 0, 0, 0, fill=col, outline="")
            c.tag_lower(ring, "hud")
            c.tag_lower(dot, "hud")
            self._ripples.append([now, x - mon.left, y - mon.top, ring, dot, col])
            self._last_spawn = now
        for r in list(self._ripples):
            t0, cx, cy, ring, dot, col = r
            p = (now - t0) / RIPPLE_S
            if p >= 1:
                c.delete(ring, dot)
                self._ripples.remove(r)
                continue
            e = 1 - (1 - p) ** 3                       # ease-out: fast start, gentle finish
            rad = (10 + 34 * e) * k
            c.coords(ring, cx - rad, cy - rad, cx + rad, cy + rad)
            c.itemconfigure(ring, width=max(1, 4 * (1 - p) * k), outline=lerp_color(col, FADE_TO, p))
            dr = 5 * k * (1 - p)
            c.coords(dot, cx - dr, cy - dr, cx + dr, cy + dr)

    def _clear_ripples(self) -> None:
        for r in self._ripples:
            self.canvas.delete(r[3], r[4])
        self._ripples.clear()
