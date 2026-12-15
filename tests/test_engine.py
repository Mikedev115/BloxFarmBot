import random
import threading
import time
import unittest

from bloxfarmbot.engine import Engine, Hotkeys, Pacer, RunOptions, STOPPED, dry_run
from bloxfarmbot.plan import Plan, Step


class FakeIO:
    def __init__(self):
        self.log = []

    def move(self, x, y): self.log.append(("move", x, y))
    def mouse_button(self, b, down): self.log.append(("btn", b, down))
    def key_down(self, vk): self.log.append(("kd", vk))
    def key_up(self, vk): self.log.append(("ku", vk))
    def wheel(self, n): self.log.append(("wheel", n))


def click_plan(**kw):
    return Plan(steps=[Step("click", 100, 100)], **kw)


class DryRunTests(unittest.TestCase):
    def test_interval_timeline(self):
        ev = dry_run(click_plan(interval_ms=200), rounds=5, rng=random.Random(1))
        downs = [e[0] for e in ev if e[1] == "mouse_down"]
        self.assertEqual(len(downs), 5)
        gaps = [round(b - a) for a, b in zip(downs, downs[1:])]
        self.assertEqual(gaps, [200] * 4)

    def test_burst_then_interval(self):
        ev = dry_run(click_plan(interval_ms=500, burst_count=3, burst_gap_ms=40), rounds=6, rng=random.Random(1))
        downs = [e[0] for e in ev if e[1] == "mouse_down"]
        gaps = [round(b - a) for a, b in zip(downs, downs[1:])]
        self.assertEqual(gaps, [40, 40, 500, 40, 40])

    def test_jitter_bounds_and_determinism(self):
        p = click_plan(interval_ms=1000, jitter_pct=20)
        a = dry_run(p, 30, rng=random.Random(7))
        b = dry_run(p, 30, rng=random.Random(7))
        self.assertEqual(a, b)
        downs = [e[0] for e in a if e[1] == "mouse_down"]
        gaps = [y - x for x, y in zip(downs, downs[1:])]
        self.assertTrue(all(800 - 1 <= g <= 1200 + 1 for g in gaps))
        self.assertGreater(max(gaps) - min(gaps), 50)

    def test_pauses_appear(self):
        p = click_plan(interval_ms=100, pauses_enabled=True, short_every=(2, 2), short_ms=(300, 300),
                       long_every=(10, 10), long_s=(2, 2))
        ev = dry_run(p, 12, rng=random.Random(3))
        downs = [e[0] for e in ev if e[1] == "mouse_down"]
        gaps = [round(y - x) for x, y in zip(downs, downs[1:])]
        self.assertIn(400, gaps)       # 100 + 300 short pause
        self.assertIn(2100, gaps)      # 100 + 2000 long pause


class EngineTests(unittest.TestCase):
    def make(self, plan, fg=lambda: "Roblox", **opt):
        io = FakeIO()
        e = Engine(plan, RunOptions(**opt), io=io, foreground=fg,
                   monitor_rects=lambda: [(0, 0, 1000, 1000)], rng=random.Random(1))
        return e, io

    def wait_until(self, cond, timeout=3.0):
        t = time.time()
        while time.time() - t < timeout:
            if cond():
                return True
            time.sleep(0.01)
        return False

    def test_runs_counts_and_stops(self):
        e, io = self.make(click_plan(interval_ms=20))
        self.assertTrue(e.start())
        self.assertTrue(self.wait_until(lambda: e.clicks >= 5))
        e.stop()
        self.assertEqual(e.state, STOPPED)
        n = e.clicks
        time.sleep(0.1)
        self.assertEqual(e.clicks, n)
        self.assertGreaterEqual(e.snapshot()["active_s"], 0.05)

    def test_out_of_bounds_click_skipped(self):
        p = Plan(steps=[Step("click", 5000, 5000), Step("click", 10, 10)], interval_ms=10)
        e, io = self.make(p)
        e.start()
        self.assertTrue(self.wait_until(lambda: e.clicks >= 3))
        e.stop()
        self.assertGreaterEqual(e.skipped, 3)
        self.assertNotIn(("move", 5000, 5000), io.log)

    def test_guard_blocks_then_resumes(self):
        title = {"v": "Notepad"}
        e, io = self.make(click_plan(interval_ms=10), fg=lambda: title["v"])
        e.start()
        time.sleep(0.2)
        self.assertEqual(io.log, [])                 # zero input while the window is wrong
        self.assertEqual(e.snapshot()["state"], "waiting_window")
        title["v"] = "Roblox"
        self.assertTrue(self.wait_until(lambda: e.clicks >= 3))
        self.assertEqual(e.snapshot()["state"], "running")
        title["v"] = "Chrome"                        # leave mid-run
        time.sleep(0.1)
        n = e.clicks
        time.sleep(0.2)
        self.assertEqual(e.clicks, n)
        e.stop()

    def test_stop_during_hold_releases_key(self):
        p = Plan(steps=[Step("hold", key="w", ms=5000)], interval_ms=10)
        e, io = self.make(p)
        e.start()
        self.assertTrue(self.wait_until(lambda: ("kd", 0x57) in io.log))
        t = time.time()
        e.stop()
        self.assertLess(time.time() - t, 1.0)        # did not wait the full 5 s
        self.assertEqual(io.log.count(("kd", 0x57)), io.log.count(("ku", 0x57)))
        self.assertEqual(e.state, STOPPED)

    def test_io_error_releases_and_reports(self):
        class Boom(FakeIO):
            def mouse_button(self, b, down):
                super().mouse_button(b, down)
                if not down:
                    raise OSError("boom")

        io = Boom()
        e = Engine(click_plan(interval_ms=10), RunOptions(guard=False), io=io,
                   monitor_rects=lambda: [(0, 0, 1000, 1000)])
        e.start()
        self.assertTrue(self.wait_until(lambda: e.state == STOPPED and e.last_error))
        self.assertIn("boom", e.last_error)

    def test_on_action_reports_clicks_and_survives_broken_observer(self):
        seen = []
        p = Plan(steps=[Step("click", 10, 20, button="right"), Step("key", key="w")], interval_ms=10)
        e, io = self.make(p, guard=False)
        e.on_action = lambda *a: seen.append(a)
        e.start()
        self.assertTrue(self.wait_until(lambda: len(seen) >= 4))
        e.stop()
        self.assertEqual(seen[0], ("click", 10, 20, "คลิกขวา", "right"))    # FakeIO has no cursor_pos -> target
        self.assertEqual(seen[1][:2], ("key", None))
        e2, _ = self.make(click_plan(interval_ms=10), guard=False)
        e2.on_action = lambda *a: 1 / 0
        e2.start()
        self.assertTrue(self.wait_until(lambda: e2.clicks >= 3))             # clicking continues
        e2.stop()

    def test_invalid_plan_does_not_start(self):
        e, _ = self.make(Plan())
        self.assertFalse(e.start())
        self.assertIn("ท่า", e.last_error)

    def test_real_rate_close_to_target(self):
        e, _ = self.make(click_plan(interval_ms=20), guard=False)
        e.start()
        time.sleep(1.5)
        e.stop()
        snap = e.snapshot()
        self.assertAlmostEqual(snap["cps_avg"], 50, delta=7.5)


class HotkeyTests(unittest.TestCase):
    def test_edge_triggered(self):
        state = {0x77: False}
        hits = []
        hk = Hotkeys(keystate=lambda vk: state[vk])
        hk.bind(0x77, lambda: hits.append(1))
        hk.poll_once()
        state[0x77] = True
        hk.poll_once(); hk.poll_once()
        self.assertEqual(len(hits), 1)               # held key fires once
        state[0x77] = False
        hk.poll_once()
        state[0x77] = True
        hk.poll_once()
        self.assertEqual(len(hits), 2)

    def test_already_held_at_bind_does_not_fire(self):
        hits = []
        hk = Hotkeys(keystate=lambda vk: True)
        hk.bind(0x77, lambda: hits.append(1))
        hk.poll_once()
        self.assertEqual(hits, [])


if __name__ == "__main__":
    unittest.main()
