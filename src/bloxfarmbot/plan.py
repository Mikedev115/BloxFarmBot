"""Data model for what the bot does: a list of steps plus pacing rules.

No OS access here — pure data, validation (Thai messages for the GUI) and JSON round-trip.
"""

from __future__ import annotations

from dataclasses import dataclass, field, fields
from typing import Any, Optional

STEP_KINDS = ("click", "key", "hold", "wait", "scroll")
BUTTONS = ("left", "right", "middle")

_NAMED_VK = {
    "space": 0x20, "enter": 0x0D, "esc": 0x1B, "tab": 0x09, "shift": 0x10, "ctrl": 0x11, "alt": 0x12,
    "left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
}


def key_to_vk(name: str) -> Optional[int]:
    """'a' -> 0x41, '5' -> 0x35, 'f3' -> 0x72, 'space' -> 0x20. None if unknown."""
    n = (name or "").strip().lower()
    if n in _NAMED_VK:
        return _NAMED_VK[n]
    if len(n) == 1 and (n.isalpha() and n.isascii() or n.isdigit()):
        return ord(n.upper())
    if n[:1] == "f" and n[1:].isdigit() and 1 <= int(n[1:]) <= 12:
        return 0x70 + int(n[1:]) - 1
    return None


@dataclass
class Step:
    kind: str = "click"
    x: Optional[int] = None      # click: target in virtual-screen pixels; None = where the cursor is
    y: Optional[int] = None
    button: str = "left"         # click
    key: str = ""                # key / hold
    ms: int = 0                  # hold: how long · wait: how long
    steps: int = 1               # scroll: notches (negative = down)

    def validate(self, label: str) -> list[str]:
        errs: list[str] = []
        if self.kind not in STEP_KINDS:
            return [f"{label}: ชนิดท่าไม่รู้จัก ({self.kind})"]
        if self.kind == "click":
            if (self.x is None) != (self.y is None):
                errs.append(f"{label}: ต้องใส่ทั้ง x และ y หรือเว้นว่างทั้งคู่")
            if self.button not in BUTTONS:
                errs.append(f"{label}: ปุ่มเมาส์ต้องเป็น left / right / middle")
        if self.kind in ("key", "hold") and key_to_vk(self.key) is None:
            errs.append(f"{label}: ไม่รู้จักปุ่ม '{self.key}'")
        if self.kind in ("hold", "wait") and not (1 <= self.ms <= 600_000):
            errs.append(f"{label}: เวลาต้องอยู่ระหว่าง 1–600000 ms")
        if self.kind == "scroll" and (self.steps == 0 or abs(self.steps) > 50):
            errs.append(f"{label}: จำนวนขั้นล้อต้องไม่ใช่ 0 และไม่เกิน ±50")
        return errs

    def describe(self) -> str:
        if self.kind == "click":
            where = f"({self.x},{self.y})" if self.x is not None else "ตำแหน่งปัจจุบัน"
            thai = {"left": "ซ้าย", "right": "ขวา", "middle": "กลาง"}.get(self.button, self.button)
            return f"คลิก{thai} {where}"
        if self.kind == "key":
            return f"กด {self.key}"
        if self.kind == "hold":
            return f"กดค้าง {self.key} {self.ms} ms"
        if self.kind == "wait":
            return f"พัก {self.ms} ms"
        return f"เลื่อนล้อ {self.steps:+d}"


@dataclass
class Plan:
    steps: list[Step] = field(default_factory=list)
    interval_ms: int = 200        # time between round starts (or between bursts)
    burst_count: int = 1          # rounds fired back-to-back before waiting `interval_ms`
    burst_gap_ms: int = 0         # gap between rounds inside a burst
    jitter_pct: int = 0           # +-% random on every delay
    pauses_enabled: bool = False
    short_every: tuple[int, int] = (2, 4)      # rounds between short pauses
    short_ms: tuple[int, int] = (150, 500)
    long_every: tuple[int, int] = (25, 40)     # rounds between long pauses
    long_s: tuple[int, int] = (2, 5)

    def validate(self) -> list[str]:
        errs: list[str] = []
        if not self.steps:
            errs.append("ยังไม่มีท่าในลำดับ — เพิ่มอย่างน้อย 1 ท่า")
        for i, s in enumerate(self.steps, 1):
            errs += s.validate(f"ท่าที่ {i}")
        if not (1 <= self.interval_ms <= 3_600_000):
            errs.append("ช่วงห่างต้องอยู่ระหว่าง 1–3600000 ms")
        if not (1 <= self.burst_count <= 1000):
            errs.append("จำนวนรัวต่อชุดต้องอยู่ระหว่าง 1–1000")
        if not (0 <= self.burst_gap_ms <= 60_000):
            errs.append("ช่องว่างระหว่างรัวต้องอยู่ระหว่าง 0–60000 ms")
        if not (0 <= self.jitter_pct <= 100):
            errs.append("ความสุ่ม (jitter) ต้องอยู่ระหว่าง 0–100%")
        for name, (lo, hi), floor in (("พักสั้น: ทุกกี่รอบ", self.short_every, 1),
                                      ("พักสั้น: ระยะเวลา", self.short_ms, 1),
                                      ("พักยาว: ทุกกี่รอบ", self.long_every, 1),
                                      ("พักยาว: ระยะเวลา", self.long_s, 1)):
            if lo < floor or hi < lo:
                errs.append(f"{name}: ช่วงไม่ถูกต้อง (ต่ำ ≤ สูง และ ≥ {floor})")
        return errs

    def to_dict(self) -> dict[str, Any]:
        d = {f.name: getattr(self, f.name) for f in fields(self) if f.name != "steps"}
        for k in ("short_every", "short_ms", "long_every", "long_s"):
            d[k] = list(d[k])
        d["steps"] = [{f.name: getattr(s, f.name) for f in fields(s)} for s in self.steps]
        return d

    @classmethod
    def from_dict(cls, data: dict[str, Any]) -> "Plan":
        """Tolerant loader: unknown keys are ignored, missing keys take defaults, bad types fall back."""
        base = cls()
        plan = cls()
        step_names = {f.name for f in fields(Step)}
        plan.steps = [Step(**{k: v for k, v in (s or {}).items() if k in step_names})
                      for s in data.get("steps", []) if isinstance(s, dict)]
        for f in fields(cls):
            if f.name == "steps" or f.name not in data:
                continue
            v, default = data[f.name], getattr(base, f.name)
            if isinstance(default, tuple):
                if isinstance(v, (list, tuple)) and len(v) == 2 and all(isinstance(i, int) for i in v):
                    setattr(plan, f.name, (v[0], v[1]))
            elif isinstance(default, bool):
                if isinstance(v, bool):
                    setattr(plan, f.name, v)
            elif isinstance(v, int) and not isinstance(v, bool):
                setattr(plan, f.name, v)
        return plan
