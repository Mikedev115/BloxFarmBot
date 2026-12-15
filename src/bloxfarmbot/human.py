"""Human-like input timing and mouse paths (SPEC §6).

Pure maths + an `rng` that is injected, so tests are repeatable. This is about making automation
feel natural to use and tune — it is not a promise of being undetectable.

`humanness` 0 = machine-exact (fastest), 1 = full spread. `speed` divides every duration.
"""

from __future__ import annotations

import math
import random
from typing import Optional

Point = tuple[int, int]


def _mix(rng: random.Random, lo: float, hi: float, humanness: float) -> float:
    """Random value in [lo, hi], with the spread shrunk toward the midpoint as humanness -> 0."""
    mid = (lo + hi) / 2
    return mid + (rng.uniform(lo, hi) - mid) * humanness


def ease_in_out(t: float) -> float:
    return t * t * (3 - 2 * t)


def step_count(distance: float) -> int:
    return max(10, min(90, int(distance / 12)))


def bezier_points(p0: Point, p3: Point, rng: random.Random, humanness: float = 1.0,
                  steps: Optional[int] = None) -> list[Point]:
    """Cubic Bezier with 2 random control points + ease-in-out timing. Excludes p0, ends exactly on p3."""
    dx, dy = p3[0] - p0[0], p3[1] - p0[1]
    dist = math.hypot(dx, dy)
    if dist < 1:
        return [p3]
    n = steps or step_count(dist)
    nx, ny = -dy / dist, dx / dist            # unit normal: control points bow the path sideways
    spread = dist * 0.22 * humanness

    def ctrl(frac: float) -> tuple[float, float]:
        off = rng.uniform(-1, 1) * spread
        return p0[0] + dx * frac + nx * off, p0[1] + dy * frac + ny * off

    c1, c2 = ctrl(0.33), ctrl(0.66)
    pts: list[Point] = []
    for i in range(1, n + 1):
        t = ease_in_out(i / n)
        u = 1 - t
        x = u**3 * p0[0] + 3 * u * u * t * c1[0] + 3 * u * t * t * c2[0] + t**3 * p3[0]
        y = u**3 * p0[1] + 3 * u * u * t * c1[1] + 3 * u * t * t * c2[1] + t**3 * p3[1]
        pts.append((round(x), round(y)))
    pts[-1] = p3
    return pts


def move_duration_ms(distance: float, rng: random.Random, humanness: float = 1.0, speed: float = 1.0) -> float:
    """Fitts-like: longer moves take longer, with +-15% natural variation."""
    base = 90 + 85 * math.log2(1 + distance / 40)
    return base * _mix(rng, 0.85, 1.15, humanness) / speed


class HumanStyle:
    """Drop-in replacement for engine.DirectStyle with human timing and Bezier mouse paths."""

    NEAR_PX = 5  # already this close to the target -> no travel (keeps rapid re-clicks fast)

    def __init__(self, rng: Optional[random.Random] = None, humanness: float = 1.0, speed: float = 1.0):
        self.rng = rng or random.Random()
        self.h = max(0.0, min(1.0, humanness))
        self.speed = max(0.1, speed)

    # -- timings (ms) ------------------------------------------------------
    def click_hold_ms(self) -> float:
        return _mix(self.rng, 35, 95, self.h) / self.speed

    def pre_click_ms(self) -> float:      # the "wind-up" before pressing
        return _mix(self.rng, 12, 55, self.h) / self.speed

    def key_hold_ms(self) -> float:
        return _mix(self.rng, 45, 110, self.h) / self.speed

    def key_gap_ms(self) -> float:
        return _mix(self.rng, 30, 90, self.h) / self.speed

    def scroll_gap_ms(self) -> float:
        return _mix(self.rng, 40, 160, self.h) / self.speed

    # -- mouse ---------------------------------------------------------------
    def landing(self, target: Point) -> Point:
        """Aim 1-3 px off the exact point (sign random per axis); none when humanness is 0."""
        if self.h <= 0:
            return target
        off = lambda: self.rng.choice((-1, 1)) * self.rng.randint(1, 3)  # noqa: E731
        return (target[0] + off(), target[1] + off())

    def move(self, io, engine, x: int, y: int) -> None:
        cur = io.cursor_pos()
        dist = math.hypot(x - cur[0], y - cur[1])
        if dist <= self.NEAR_PX:
            return
        end = self.landing((x, y))
        path = bezier_points(cur, end, self.rng, self.h)
        per_step = move_duration_ms(dist, self.rng, self.h, self.speed) / len(path)
        for p in path:
            io.move(*p)
            engine._sleep(per_step * _mix(self.rng, 0.7, 1.3, self.h) / 1000)
