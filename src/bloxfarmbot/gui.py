"""Single-window tkinter front end. It never sends input itself: it edits settings, calls the
Controller, and polls it every 150 ms. Layout: top bar · preview | step table | settings · log."""

from __future__ import annotations

import time
import tkinter as tk
from dataclasses import replace
from tkinter import messagebox, ttk
from typing import Optional

from . import config
from .controller import Controller
from .overlay import Overlay
from .plan import BUTTONS, STEP_KINDS, Plan, Step
from .winapi import Monitor, point_in_rect

KIND_TH = {"click": "คลิก", "key": "กดปุ่ม", "hold": "กดค้าง", "wait": "พัก", "scroll": "เลื่อนล้อ"}
STATE_UI = {"stopped": ("หยุด", "#6b7280"), "running": ("กำลังทำงาน", "#16a34a"),
            "waiting_window": ("รอหน้าต่างเป้าหมาย", "#ca8a04")}
FKEYS = [f"f{i}" for i in range(1, 13)]
POLL_MS, DEBOUNCE_MS, AUTO_PREVIEW_MS = 150, 400, 2000


class StepDialog(tk.Toplevel):
    """Modal editor for one step. `.result` is a validated Step, or None if cancelled."""

    def __init__(self, parent, step: Step):
        super().__init__(parent)
        self.title("แก้ไขท่า")
        self.resizable(False, False)
        self.transient(parent)
        self.result: Optional[Step] = None
        self.v = {k: tk.StringVar(value="" if getattr(step, k) is None else str(getattr(step, k)))
                  for k in ("kind", "x", "y", "button", "key", "ms", "steps")}
        self.v["kind"].set(step.kind)
        rows = [("ชนิด", "kind"), ("x", "x"), ("y", "y"), ("ปุ่มเมาส์", "button"),
                ("ปุ่มคีย์บอร์ด", "key"), ("เวลา (ms)", "ms"), ("ขั้นล้อ (ลบ = ลง)", "steps")]
        frm = ttk.Frame(self, padding=12)
        frm.pack()
        self.widgets = {}
        for i, (label, key) in enumerate(rows):
            ttk.Label(frm, text=label).grid(row=i, column=0, sticky="w", pady=3, padx=(0, 10))
            if key == "kind":
                w = ttk.Combobox(frm, textvariable=self.v[key], values=STEP_KINDS, state="readonly", width=14)
            elif key == "button":
                w = ttk.Combobox(frm, textvariable=self.v[key], values=BUTTONS, state="readonly", width=14)
            else:
                w = ttk.Entry(frm, textvariable=self.v[key], width=16)
            w.grid(row=i, column=1, sticky="w")
            self.widgets[key] = w
        self.v["kind"].trace_add("write", lambda *_: self._enable())
        self._enable()
        btns = ttk.Frame(frm)
        btns.grid(row=len(rows), column=0, columnspan=2, pady=(12, 0), sticky="e")
        ttk.Button(btns, text="ตกลง", command=self._ok).pack(side="left", padx=4)
        ttk.Button(btns, text="ยกเลิก", command=self.destroy).pack(side="left")
        self.bind("<Return>", lambda _e: self._ok())
        self.bind("<Escape>", lambda _e: self.destroy())
        self.grab_set()
        self.wait_window()

    def _enable(self) -> None:
        use = {"click": ("x", "y", "button"), "key": ("key",), "hold": ("key", "ms"),
               "wait": ("ms",), "scroll": ("steps",)}.get(self.v["kind"].get(), ())
        for k, w in self.widgets.items():
            if k != "kind":
                w.configure(state="normal" if k in use else "disabled")

    def _ok(self) -> None:
        def num(key: str, allow_blank: bool = False):
            raw = self.v[key].get().strip()
            if raw == "" and allow_blank:
                return None
            return int(raw)

        try:
            kind = self.v["kind"].get()
            step = Step(kind=kind, button=self.v["button"].get() or "left", key=self.v["key"].get().strip(),
                        x=num("x", True) if kind == "click" else None,
                        y=num("y", True) if kind == "click" else None,
                        ms=num("ms") if kind in ("hold", "wait") else 0,
                        steps=num("steps") if kind == "scroll" else 1)
        except ValueError:
            messagebox.showwarning("ค่าผิดรูป", "ช่องตัวเลขต้องเป็นจำนวนเต็ม", parent=self)
            return
        errs = step.validate("ท่านี้")
        if errs:
            messagebox.showwarning("ค่าผิดรูป — ไม่รับ", "\n".join(errs), parent=self)
            return
        self.result = step
        self.destroy()


class App:
    def __init__(self, ctl: Controller, notes: Optional[list[str]] = None):
        self.ctl = ctl
        self.settings = ctl.settings
        self.steps: list[Step] = list(self.settings.plan.steps)
        self._commit_job = None
        self._img = None
        self._closing = False

        self.root = root = tk.Tk()
        root.title("BloxFarmBot")
        self.k = max(1.0, root.winfo_fpixels("1i") / 96)
        sw, sh = root.winfo_screenwidth(), root.winfo_screenheight()
        root.minsize(min(int(900 * self.k), int(sw * 0.9)), min(int(600 * self.k), int(sh * 0.8)))
        # default size scales with DPI but never exceeds the screen (taskbar + title bar need room)
        w, h = min(int(1060 * self.k), int(sw * 0.9)), min(int(700 * self.k), int(sh * 0.82))
        root.geometry(self._saved_geometry() or f"{w}x{h}+{(sw - w) // 2}+{max(0, (sh - h) // 2 - 40)}")
        ttk.Style(root).configure("Treeview", rowheight=int(22 * self.k))
        root.protocol("WM_DELETE_WINDOW", self.close)

        self._build_topbar()
        body = ttk.Frame(root, padding=(10, 0))
        body.pack(fill="both", expand=True)
        body.columnconfigure(1, weight=1)
        body.rowconfigure(0, weight=1)
        self._build_preview(body).grid(row=0, column=0, sticky="n", padx=(0, 10))
        self._build_steps(body).grid(row=0, column=1, sticky="nsew")
        self._build_settings(body).grid(row=0, column=2, sticky="n", padx=(10, 0))
        self._build_log()
        self.overlay = Overlay(root, ctl, self.k)

        for n in notes or []:
            self._append_log("", n)
        self._load_vars()
        self._refresh_steps()
        self._refresh_monitors()
        self.root.after(200, self._refresh_preview)
        self.root.after(POLL_MS, self._poll)
        self._auto_preview()

    def _saved_geometry(self) -> str:
        """Saved 'WxH+X+Y', or '' if it would land off every connected monitor (e.g. one was unplugged)."""
        import re
        m = re.fullmatch(r"(\d+)x(\d+)([+-]\d+)([+-]\d+)", self.settings.window_geometry or "")
        if not m:
            return ""
        x, y = int(m[3]), int(m[4])
        if not any(point_in_rect(x + 40, y + 40, mon.rect) for mon in self.ctl.monitors()):
            return ""
        return self.settings.window_geometry

    # ------------------------------------------------------------------ build
    def _build_topbar(self) -> None:
        bar = ttk.Frame(self.root, padding=10)
        bar.pack(fill="x")
        self.status = tk.Label(bar, text="หยุด", fg="white", bg="#6b7280", width=20, pady=6,
                               font=("Segoe UI", 11, "bold"))
        self.status.pack(side="left")
        self.btn_start = ttk.Button(bar, text="เริ่ม", width=12, command=self._toggle)
        self.btn_start.pack(side="left", padx=10)
        self.counters = ttk.Label(bar, text="")
        self.counters.pack(side="left", padx=6)
        self.hint = ttk.Label(bar, text="", foreground="#6b7280")
        self.hint.pack(side="right")

    def _build_preview(self, parent) -> ttk.LabelFrame:
        box = ttk.LabelFrame(parent, text="จอที่ทำงาน + พรีวิว (คลิกเพื่อวางจุด)", padding=8)
        top = ttk.Frame(box)
        top.pack(fill="x", pady=(0, 6))
        self.v_monitor = tk.StringVar()
        self.cmb_monitor = ttk.Combobox(top, textvariable=self.v_monitor, state="readonly", width=34)
        self.cmb_monitor.pack(side="left")
        self.cmb_monitor.bind("<<ComboboxSelected>>", self._on_monitor)
        ttk.Button(top, text="รีเฟรช", command=self._refresh_preview).pack(side="left", padx=6)
        self.v_auto = tk.BooleanVar(value=False)
        ttk.Checkbutton(box, text="รีเฟรชอัตโนมัติ (ทุก 2 วิ ตอนหยุดอยู่)", variable=self.v_auto).pack(anchor="w")
        pw = int(self.settings.preview_width * min(self.k, 1.5))
        self.canvas = tk.Canvas(box, width=pw, height=int(pw * 9 / 16), bg="#111827", highlightthickness=1)
        self.canvas.pack(pady=6)
        self.canvas.bind("<Button-1>", self._on_canvas_click)
        self.lbl_cursor = ttk.Label(box, text="", foreground="#6b7280")
        self.lbl_cursor.pack(anchor="w")
        return box

    def _build_steps(self, parent) -> ttk.LabelFrame:
        box = ttk.LabelFrame(parent, text="ลำดับท่า (ทำวนเป็นรอบ)", padding=8)
        bar = ttk.Frame(box)
        bar.pack(fill="x", pady=(0, 6))
        add = ttk.Menubutton(bar, text="เพิ่มท่า ▾")
        menu = tk.Menu(add, tearoff=False)
        for kind in STEP_KINDS:
            menu.add_command(label=KIND_TH[kind], command=lambda k=kind: self._add_step(k))
        add["menu"] = menu
        add.pack(side="left")
        for text, cmd in (("แก้ไข", self._edit_step), ("ขึ้น", lambda: self._move(-1)),
                          ("ลง", lambda: self._move(1)), ("สำเนา", self._dup_step), ("ลบ", self._del_step)):
            ttk.Button(bar, text=text, width=7, command=cmd).pack(side="left", padx=2)
        self.tree = ttk.Treeview(box, columns=("n", "what"), show="headings", height=12, selectmode="browse")
        self.tree.heading("n", text="#")
        self.tree.heading("what", text="ท่า")
        self.tree.column("n", width=40, anchor="center", stretch=False)
        self.tree.column("what", width=260)
        self.tree.tag_configure("bad", foreground="#dc2626")
        self.tree.pack(fill="both", expand=True)
        self.tree.bind("<Double-1>", lambda _e: self._edit_step())
        bottom = ttk.Frame(box)
        bottom.pack(fill="x", pady=(6, 0))
        ttk.Button(bottom, text="ทดลอง (dry-run)", command=self._dry_run).pack(side="left")
        ttk.Button(bottom, text="คืนค่าเริ่มต้น", command=self._reset).pack(side="left", padx=6)
        return box

    def _build_settings(self, parent) -> ttk.Frame:
        col = ttk.Frame(parent)
        self.v = {n: tk.StringVar() for n in
                  ("interval", "burst", "gap", "jitter", "speed", "human", "title", "k_toggle", "k_exit", "k_pick")}
        self.v_guard, self.v_pauses = tk.BooleanVar(), tk.BooleanVar()
        self.v_hud, self.v_ripple = tk.BooleanVar(), tk.BooleanVar()

        def group(title: str, rows: list[tuple[str, str, tuple]]) -> None:
            lf = ttk.LabelFrame(col, text=title, padding=8)
            lf.pack(fill="x", pady=(0, 8))
            for i, (label, var, spec) in enumerate(rows):
                ttk.Label(lf, text=label).grid(row=i, column=0, sticky="w", pady=2, padx=(0, 8))
                kind = spec[0]
                if kind == "spin":
                    w = ttk.Spinbox(lf, textvariable=self.v[var], from_=spec[1], to=spec[2], increment=spec[3], width=9)
                elif kind == "fkey":
                    w = ttk.Combobox(lf, textvariable=self.v[var], values=FKEYS, state="readonly", width=7)
                    w.bind("<<ComboboxSelected>>", lambda _e: self._changed())
                else:
                    w = ttk.Entry(lf, textvariable=self.v[var], width=16)
                w.grid(row=i, column=1, sticky="w")

        group("ความถี่ / กดรัว", [("ช่วงห่าง (ms)", "interval", ("spin", 1, 3600000, 10)),
                                  ("รัวต่อชุด (ครั้ง)", "burst", ("spin", 1, 1000, 1)),
                                  ("เว้นระหว่างรัว (ms)", "gap", ("spin", 0, 60000, 5)),
                                  ("สุ่มเวลา ± (%)", "jitter", ("spin", 0, 100, 5))])
        group("ความเป็นคน", [("ความเร็ว (0.5–3)", "speed", ("spin", 0.5, 3.0, 0.1)),
                             ("ความเป็นคน (0–1)", "human", ("spin", 0.0, 1.0, 0.05))])
        ttk.Checkbutton(col, text="พักสั้น/พักยาวอัตโนมัติ", variable=self.v_pauses,
                        command=self._changed).pack(anchor="w", pady=(0, 8))
        lf = ttk.LabelFrame(col, text="กันหน้าต่าง", padding=8)
        lf.pack(fill="x", pady=(0, 8))
        ttk.Checkbutton(lf, text="ยิงเฉพาะเมื่อหน้าต่างตรง", variable=self.v_guard,
                        command=self._changed).pack(anchor="w")
        ttk.Entry(lf, textvariable=self.v["title"], width=22).pack(anchor="w", pady=(4, 0))
        lf = ttk.LabelFrame(col, text="แสดงบนจอตอนทำงาน", padding=8)
        lf.pack(fill="x", pady=(0, 8))
        ttk.Checkbutton(lf, text="กรอบ + ป้ายสถานะ (กะพริบ)", variable=self.v_hud,
                        command=self._changed).pack(anchor="w")
        ttk.Checkbutton(lf, text="วงกระเพื่อมทุกครั้งที่คลิก", variable=self.v_ripple,
                        command=self._changed).pack(anchor="w")
        group("ปุ่มลัด (ใช้ได้ตอนโฟกัสเกม)", [("เริ่ม/หยุด", "k_toggle", ("fkey",)),
                                              ("ออก", "k_exit", ("fkey",)),
                                              ("เก็บจุดเมาส์", "k_pick", ("fkey",))])
        self.lbl_valid = ttk.Label(col, text="", wraplength=int(230 * self.k))
        self.lbl_valid.pack(anchor="w")
        return col

    def _build_log(self) -> None:
        box = ttk.LabelFrame(self.root, text="log", padding=6)
        box.pack(fill="x", padx=10, pady=10)
        self.log = tk.Text(box, height=7, state="disabled", wrap="word", font=("Consolas", 9))
        sb = ttk.Scrollbar(box, command=self.log.yview)
        self.log.configure(yscrollcommand=sb.set)
        sb.pack(side="right", fill="y")
        self.log.pack(fill="x")

    # ------------------------------------------------------------------ settings <-> widgets
    def _load_vars(self) -> None:
        s, p = self.settings, self.settings.plan
        vals = {"interval": p.interval_ms, "burst": p.burst_count, "gap": p.burst_gap_ms, "jitter": p.jitter_pct,
                "speed": s.speed, "human": s.humanness, "title": s.window_title,
                "k_toggle": s.hotkey_toggle, "k_exit": s.hotkey_exit, "k_pick": s.hotkey_pick}
        for k, val in vals.items():
            self.v[k].set(str(val))
        self.v_guard.set(s.guard)
        self.v_pauses.set(p.pauses_enabled)
        self.v_hud.set(s.overlay_hud)
        self.v_ripple.set(s.overlay_ripples)
        for k in ("interval", "burst", "gap", "jitter", "speed", "human", "title"):
            self.v[k].trace_add("write", lambda *_: self._changed())

    def _collect(self) -> tuple[Optional["config.Settings"], list[str]]:
        """Read the widgets into a Settings. (None, [msg]) when a field isn't a number."""
        try:
            plan = replace(self.settings.plan, steps=list(self.steps),
                           interval_ms=int(self.v["interval"].get()), burst_count=int(self.v["burst"].get()),
                           burst_gap_ms=int(self.v["gap"].get()), jitter_pct=int(self.v["jitter"].get()),
                           pauses_enabled=self.v_pauses.get())
            s = replace(self.settings, plan=plan, speed=float(self.v["speed"].get()),
                        humanness=float(self.v["human"].get()), window_title=self.v["title"].get(),
                        guard=self.v_guard.get(), overlay_hud=self.v_hud.get(),
                        overlay_ripples=self.v_ripple.get(), hotkey_toggle=self.v["k_toggle"].get(),
                        hotkey_exit=self.v["k_exit"].get(), hotkey_pick=self.v["k_pick"].get())
        except ValueError:
            return None, ["ช่องตัวเลขต้องเป็นตัวเลข"]
        return s, s.validate()

    def _changed(self) -> None:
        if self._commit_job:
            self.root.after_cancel(self._commit_job)
        self._commit_job = self.root.after(DEBOUNCE_MS, self._commit)

    def _commit(self) -> None:
        self._commit_job = None
        s, errs = self._collect()
        if s is None:
            self.lbl_valid.configure(text=errs[0], foreground="#dc2626")
            return
        self.settings = s
        self.ctl.apply(s)                  # even if invalid: Start then reports the problem, never runs stale data
        if errs:
            self.lbl_valid.configure(text=errs[0], foreground="#dc2626")
            return
        try:
            config.save(s)
            self.lbl_valid.configure(text="บันทึกแล้ว ✓", foreground="#16a34a")
        except OSError as e:
            self.lbl_valid.configure(text=f"บันทึกไม่ได้: {e}", foreground="#dc2626")

    # ------------------------------------------------------------------ steps table
    def _selected(self) -> Optional[int]:
        sel = self.tree.selection()
        return int(sel[0]) if sel else None

    def _refresh_steps(self, select: Optional[int] = None) -> None:
        mon = self.ctl.selected_monitor()
        self.tree.delete(*self.tree.get_children())
        for i, s in enumerate(self.steps):
            bad = bool(mon and s.kind == "click" and s.x is not None and not point_in_rect(s.x, s.y, mon.rect))
            self.tree.insert("", "end", iid=str(i), values=(i + 1, s.describe() + ("  ⚠ นอกจอที่เลือก" if bad else "")),
                             tags=("bad",) if bad else ())
        if select is not None and 0 <= select < len(self.steps):
            self.tree.selection_set(str(select))
        self._draw_markers()

    def _steps_changed(self, select: Optional[int] = None) -> None:
        self._refresh_steps(select)
        self._changed()

    def _add_step(self, kind: str, step: Optional[Step] = None) -> None:
        proto = step or Step(kind=kind, key="a" if kind in ("key", "hold") else "", ms=500 if kind in ("hold", "wait") else 0,
                             steps=1 if kind == "scroll" else 1)
        res = StepDialog(self.root, proto).result
        if res:
            self.steps.append(res)
            self._steps_changed(len(self.steps) - 1)

    def _edit_step(self) -> None:
        i = self._selected()
        if i is None:
            return
        res = StepDialog(self.root, self.steps[i]).result
        if res:
            self.steps[i] = res
            self._steps_changed(i)

    def _del_step(self) -> None:
        i = self._selected()
        if i is not None:
            del self.steps[i]
            self._steps_changed(min(i, len(self.steps) - 1))

    def _move(self, d: int) -> None:
        i = self._selected()
        if i is not None and 0 <= i + d < len(self.steps):
            self.steps[i], self.steps[i + d] = self.steps[i + d], self.steps[i]
            self._steps_changed(i + d)

    def _dup_step(self) -> None:
        i = self._selected()
        if i is not None:
            self.steps.insert(i + 1, replace(self.steps[i]))
            self._steps_changed(i + 1)

    def _reset(self) -> None:
        if messagebox.askyesno("คืนค่าเริ่มต้น", "ล้างลำดับท่าและตั้งค่ากลับเป็นค่าเริ่มต้นใช่ไหม?", parent=self.root):
            fresh = config.Settings(window_geometry=self.settings.window_geometry)
            self.settings = fresh
            self.steps = list(fresh.plan.steps)
            self._set_vars(fresh)
            self._steps_changed(0)

    def _set_vars(self, s) -> None:
        p = s.plan
        for k, val in {"interval": p.interval_ms, "burst": p.burst_count, "gap": p.burst_gap_ms,
                       "jitter": p.jitter_pct, "speed": s.speed, "human": s.humanness, "title": s.window_title,
                       "k_toggle": s.hotkey_toggle, "k_exit": s.hotkey_exit, "k_pick": s.hotkey_pick}.items():
            self.v[k].set(str(val))
        self.v_guard.set(s.guard)
        self.v_pauses.set(p.pauses_enabled)
        self.v_hud.set(s.overlay_hud)
        self.v_ripple.set(s.overlay_ripples)

    def _dry_run(self) -> None:
        self._commit()
        errs = self.settings.validate()
        if errs:
            messagebox.showwarning("ทดลองไม่ได้", errs[0], parent=self.root)
            return
        events = self.ctl.dry_run(rounds=5)
        win = tk.Toplevel(self.root)
        win.title("ผลทดลอง (dry-run) — ไม่มีการส่งอินพุตจริง")
        txt = tk.Text(win, width=64, height=26, font=("Consolas", 9))
        txt.pack(fill="both", expand=True)
        total = events[-1][0] if events else 0
        clicks = sum(1 for e in events if e[1] == "mouse_down")
        txt.insert("end", f"5 รอบ ใช้เวลารวม ≈ {total:.0f} ms · คลิก {clicks} ครั้ง\n{'-' * 50}\n")
        for t, name, *args in events:
            txt.insert("end", f"{t:10.1f} ms  {name:11s} {' '.join(map(str, args))}\n")
        txt.configure(state="disabled")

    # ------------------------------------------------------------------ preview
    def _refresh_monitors(self) -> None:
        mons = self.ctl.monitors()
        names = [f"จอ {m.index + 1}{' (หลัก)' if m.primary else ''} — {m.width}×{m.height} @ ({m.left},{m.top})"
                 for m in mons]
        self.cmb_monitor["values"] = names
        mon = self.ctl.selected_monitor()
        if mon:
            self.v_monitor.set(names[mon.index])

    def _on_monitor(self, _e=None) -> None:
        idx = self.cmb_monitor.current()
        if idx >= 0:
            self.settings = replace(self.settings, monitor_index=idx)
            self.ctl.apply(self.settings)
            self._changed()
            self._refresh_steps(self._selected())
            self._refresh_preview()

    def _geometry(self, mon: Monitor) -> tuple[int, int]:
        pw = int(self.settings.preview_width * min(self.k, 1.5))
        return pw, max(1, round(pw * mon.height / mon.width))

    def _refresh_preview(self) -> None:
        mon = self.ctl.selected_monitor()
        if not mon:
            return
        pw, ph = self._geometry(mon)
        try:
            b64, _ = self.ctl.capture(mon, pw)
            self._img = tk.PhotoImage(data=b64)
        except Exception as e:  # noqa: BLE001 — a failed capture must not kill the GUI
            self._append_log(time_now(), f"จับภาพไม่ได้: {e}")
            return
        self.canvas.configure(width=pw, height=ph)
        self.canvas.delete("bg")
        self.canvas.create_image(0, 0, anchor="nw", image=self._img, tags="bg")
        self.canvas.tag_lower("bg")
        self._draw_markers()

    def _draw_markers(self) -> None:
        self.canvas.delete("marker")
        mon = self.ctl.selected_monitor()
        if not mon:
            return
        pw, ph = self._geometry(mon)
        for i, s in enumerate(self.steps, 1):
            if s.kind != "click" or s.x is None:
                continue
            ok = point_in_rect(s.x, s.y, mon.rect)
            cx, cy = (s.x - mon.left) * pw / mon.width, (s.y - mon.top) * ph / mon.height
            if not (-20 <= cx <= pw + 20 and -20 <= cy <= ph + 20):
                continue
            col = "#22c55e" if ok else "#ef4444"
            self.canvas.create_oval(cx - 7, cy - 7, cx + 7, cy + 7, outline=col, width=2, tags="marker")
            self.canvas.create_text(cx + 14, cy - 12, text=str(i), fill=col, font=("Segoe UI", 9, "bold"), tags="marker")

    def _on_canvas_click(self, e) -> None:
        mon = self.ctl.selected_monitor()
        if not mon:
            return
        pw, ph = self._geometry(mon)
        x = mon.left + min(max(int(e.x * mon.width / pw), 0), mon.width - 1)
        y = mon.top + min(max(int(e.y * mon.height / ph), 0), mon.height - 1)
        self.steps.append(Step("click", x, y))
        self._steps_changed(len(self.steps) - 1)

    def _auto_preview(self) -> None:
        if self._closing:
            return
        if self.v_auto.get() and not self.ctl.engine.is_running():
            self._refresh_preview()
        self.root.after(AUTO_PREVIEW_MS, self._auto_preview)

    # ------------------------------------------------------------------ run control + polling
    def _toggle(self) -> None:
        if self._commit_job:
            self.root.after_cancel(self._commit_job)
            self._commit()
        self.ctl.toggle()

    def _append_log(self, stamp: str, msg: str) -> None:
        self.log.configure(state="normal")
        self.log.insert("end", f"{stamp} {msg}\n".lstrip())
        if int(self.log.index("end-1c").split(".")[0]) > 500:
            self.log.delete("1.0", "100.0")
        self.log.see("end")
        self.log.configure(state="disabled")

    def _poll(self) -> None:
        if self._closing:
            return
        snap = self.ctl.snapshot()
        text, color = STATE_UI.get(snap["state"], STATE_UI["stopped"])
        if snap["state"] != "stopped":      # blinking dot: the window itself shows the bot is alive
            text = ("● " if int(time.time() * 2) % 2 == 0 else "○ ") + text
        self.status.configure(text=text, bg=color)
        self.btn_start.configure(text="หยุด" if snap["state"] != "stopped" else "เริ่ม")
        m, sec = divmod(int(snap["active_s"]), 60)
        self.counters.configure(
            text=f"รอบ {snap['rounds']} · คลิก {snap['clicks']} · จริง {snap['cps_recent']:.1f}/วิ "
                 f"(เป้า {snap['cps_target']:.1f}) · เวลา {m:02d}:{sec:02d}"
                 + (f" · ข้าม {snap['skipped']}" if snap["skipped"] else ""))
        s = self.settings
        self.hint.configure(text=f"{s.hotkey_toggle.upper()} เริ่ม/หยุด · {s.hotkey_exit.upper()} ออก · "
                                 f"{s.hotkey_pick.upper()} เก็บจุด")
        for ev in self.ctl.drain_events():
            if ev[0] == "log":
                self._append_log(ev[1], ev[2])
            elif ev[0] == "pick":
                self.steps.append(Step("click", ev[1], ev[2]))
                self._steps_changed(len(self.steps) - 1)
                self._append_log(time_now(), f"เก็บจุด ({ev[1]},{ev[2]})")
            elif ev[0] == "exit":
                self.close()
                return
        self.root.after(POLL_MS, self._poll)

    # ------------------------------------------------------------------ lifecycle
    def run(self) -> None:
        self.root.mainloop()

    def close(self) -> None:
        if self._closing:
            return
        self._closing = True
        try:
            self._commit()
            self.settings = replace(self.settings, window_geometry=self.root.geometry())
            if not self.settings.validate():
                config.save(self.settings)
        finally:
            self.overlay.close()
            self.ctl.close()
            self.root.destroy()


def time_now() -> str:
    return time.strftime("%H:%M:%S")
