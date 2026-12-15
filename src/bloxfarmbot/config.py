"""Settings: load / validate / save to %APPDATA%\\BloxFarmBot\\config.json (atomic write + one .bak)."""

from __future__ import annotations

import json
import logging
import logging.handlers
import os
import shutil
from dataclasses import dataclass, field, fields
from typing import Any, Optional

from .plan import Plan, Step, key_to_vk


def app_dir() -> str:
    base = os.environ.get("APPDATA") or os.path.expanduser("~")
    return os.path.join(base, "BloxFarmBot")


def config_path() -> str:
    return os.path.join(app_dir(), "config.json")


def default_plan() -> Plan:
    # works out of the box as a plain auto-clicker at the current cursor position
    return Plan(steps=[Step("click")], interval_ms=100)


@dataclass
class Settings:
    plan: Plan = field(default_factory=default_plan)
    monitor_index: int = 0
    window_title: str = "Roblox"
    guard: bool = True
    speed: float = 1.0
    humanness: float = 1.0
    hotkey_toggle: str = "f8"
    hotkey_exit: str = "f9"
    hotkey_pick: str = "f7"
    preview_width: int = 480
    overlay_hud: bool = True        # frame + status pill on the selected monitor while active
    overlay_ripples: bool = True    # expanding ring at every click
    window_geometry: str = ""

    def validate(self) -> list[str]:
        errs = list(self.plan.validate())
        if not (0.5 <= self.speed <= 3.0):
            errs.append("ความเร็วต้องอยู่ระหว่าง 0.5–3.0")
        if not (0.0 <= self.humanness <= 1.0):
            errs.append("ความเป็นคนต้องอยู่ระหว่าง 0–1")
        if self.guard and not self.window_title.strip():
            errs.append("ต้องใส่ชื่อหน้าต่างเป้าหมาย (หรือปิดการกันหน้าต่าง)")
        keys = (self.hotkey_toggle, self.hotkey_exit, self.hotkey_pick)
        if any(not (k.lower().startswith("f") and key_to_vk(k) is not None) for k in keys):
            errs.append("ปุ่มลัดต้องเป็น F1–F12")
        elif len({k.lower() for k in keys}) != 3:
            errs.append("ปุ่มลัดทั้งสามต้องไม่ซ้ำกัน")
        if not (240 <= self.preview_width <= 1280):
            errs.append("ขนาดพรีวิวต้องอยู่ระหว่าง 240–1280")
        return errs

    def to_dict(self) -> dict[str, Any]:
        d = {f.name: getattr(self, f.name) for f in fields(self) if f.name != "plan"}
        d["plan"] = self.plan.to_dict()
        return d

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> "Settings":
        """Missing keys take defaults; wrong-typed values are ignored."""
        s = cls()
        if isinstance(data.get("plan"), dict):
            s.plan = Plan.from_dict(data["plan"])
        for f in fields(cls):
            if f.name == "plan" or f.name not in data:
                continue
            v, default = data[f.name], getattr(s, f.name)
            if isinstance(default, bool):
                ok = isinstance(v, bool)
            elif isinstance(default, float):
                ok = isinstance(v, (int, float)) and not isinstance(v, bool)
                v = float(v) if ok else v
            elif isinstance(default, int):
                ok = isinstance(v, int) and not isinstance(v, bool)
            else:
                ok = isinstance(v, str)
            if ok:
                setattr(s, f.name, v)
        return s


def _read(path: str) -> Optional[dict]:
    try:
        with open(path, "r", encoding="utf-8") as fh:
            data = json.load(fh)
        return data if isinstance(data, dict) else None
    except (OSError, ValueError):
        return None


def load(path: Optional[str] = None) -> tuple[Settings, list[str]]:
    """Returns (settings, notes). Falls back to the .bak, then to defaults, and says so in `notes`."""
    path = path or config_path()
    notes: list[str] = []
    if not os.path.exists(path) and not os.path.exists(path + ".bak"):
        return Settings(), notes
    data = _read(path)
    if data is None:
        data = _read(path + ".bak")
        notes.append("ไฟล์ตั้งค่าเสีย — ใช้ไฟล์สำรอง (.bak)" if data is not None
                     else "ไฟล์ตั้งค่าเสียและไม่มีไฟล์สำรอง — ใช้ค่าเริ่มต้น")
    return (Settings.from_dict(data) if data is not None else Settings()), notes


def save(settings: Settings, path: Optional[str] = None) -> None:
    path = path or config_path()
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(settings.to_dict(), fh, ensure_ascii=False, indent=2)
        fh.flush()
        os.fsync(fh.fileno())
    if os.path.exists(path) and _read(path) is not None:   # never overwrite a good .bak with a corrupt file
        shutil.copyfile(path, path + ".bak")
    os.replace(tmp, path)


def setup_logging(directory: Optional[str] = None) -> logging.Logger:
    """app-YYYYMMDD.log, rotating at 1 MB, keeping 5 files."""
    import datetime
    directory = directory or os.path.join(app_dir(), "logs")
    os.makedirs(directory, exist_ok=True)
    log = logging.getLogger("bloxfarmbot")
    if not log.handlers:
        name = datetime.date.today().strftime("app-%Y%m%d.log")
        h = logging.handlers.RotatingFileHandler(os.path.join(directory, name), maxBytes=1_000_000,
                                                 backupCount=5, encoding="utf-8")
        h.setFormatter(logging.Formatter("%(asctime)s %(levelname)s %(message)s"))
        log.addHandler(h)
        log.setLevel(logging.INFO)
    return log
