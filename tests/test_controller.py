import time
import unittest
from dataclasses import replace

from bloxfarmbot import winapi
from bloxfarmbot.config import Settings
from bloxfarmbot.controller import Controller
from bloxfarmbot.plan import Plan, Step

M0 = winapi.Monitor(0, 0, 0, 1920, 1080, True)
M1 = winapi.Monitor(1, 1920, 0, 3840, 1080, False)
MLEFT = winapi.Monitor(1, -1280, 0, 0, 720, False)


class FakeIO:
    def __init__(self):
        self.log = []

    def cursor_pos(self): return (0, 0)
    def move(self, x, y): self.log.append(("move", x, y))
    def mouse_button(self, b, down): self.log.append(("btn", b, down))
    def key_down(self, vk): self.log.append(("kd", vk))
    def key_up(self, vk): self.log.append(("ku", vk))
    def wheel(self, n): self.log.append(("wheel", n))


def settings(steps, **kw):
    return Settings(plan=Plan(steps=steps, interval_ms=10), guard=False, humanness=0, **kw)


def wait_until(cond, timeout=3.0):
    t = time.time()
    while time.time() - t < timeout:
        if cond():
            return True
        time.sleep(0.01)
    return False


class ControllerTests(unittest.TestCase):
    def make(self, s, mons):
        io = FakeIO()
        c = Controller(s, io=io, monitors=lambda: mons, start_hotkeys=False)
        self.addCleanup(c.close)
        return c, io

    def test_click_on_second_monitor_moves_there(self):
        c, io = self.make(settings([Step("click", 2500, 500)], monitor_index=1), [M0, M1])
        c.start()
        self.assertTrue(wait_until(lambda: ("move", 2500, 500) in io.log))
        c.stop()

    def test_point_outside_selected_monitor_is_skipped(self):
        c, io = self.make(settings([Step("click", 100, 100)], monitor_index=1), [M0, M1])
        c.start()
        self.assertTrue(wait_until(lambda: c.engine.skipped >= 3))
        c.stop()
        self.assertEqual([e for e in io.log if e[0] == "btn"], [])

    def test_negative_monitor_coordinates(self):
        c, io = self.make(settings([Step("click", -600, 300)], monitor_index=1), [M0, MLEFT])
        c.start()
        self.assertTrue(wait_until(lambda: ("move", -600, 300) in io.log))
        c.stop()

    def test_unplugged_monitor_falls_back_to_primary(self):
        c, io = self.make(settings([Step("click", 100, 100)], monitor_index=5), [M0])
        self.assertEqual(c.selected_monitor().index, 0)
        c.start()
        self.assertTrue(wait_until(lambda: c.engine.clicks >= 2))
        c.stop()
        self.assertTrue(any("ไม่มีแล้ว" in e[2] for e in c.drain_events() if e[0] == "log"))

    def test_apply_while_running_takes_effect(self):
        c, io = self.make(settings([Step("click", 10, 10)]), [M0])
        c.start()
        self.assertTrue(wait_until(lambda: ("move", 10, 10) in io.log))
        c.apply(replace(c.settings, plan=Plan(steps=[Step("click", 20, 20)], interval_ms=10)))
        self.assertTrue(wait_until(lambda: ("move", 20, 20) in io.log))
        c.stop()

    def test_invalid_plan_reports_in_events(self):
        c, _ = self.make(settings([]), [M0])
        self.assertFalse(c.start())
        self.assertTrue(any("เริ่มไม่ได้" in e[2] for e in c.drain_events() if e[0] == "log"))

    def test_snapshot_target_rate(self):
        c, _ = self.make(Settings(plan=Plan(steps=[Step("click", 1, 1)], interval_ms=200, burst_count=1)), [M0])
        self.assertAlmostEqual(c.snapshot()["cps_target"], 5.0)
        c.apply(replace(c.settings, plan=Plan(steps=[Step("click", 1, 1)] * 2, interval_ms=100)))
        self.assertAlmostEqual(c.snapshot()["cps_target"], 20.0)

    def test_hotkeys_toggle_pick_exit(self):
        state = {}
        io = FakeIO()
        s = settings([Step("click", 10, 10)])
        c = Controller(s, io=io, monitors=lambda: [M0], keystate=lambda vk: state.get(vk, False),
                       start_hotkeys=False)
        self.addCleanup(c.close)
        state[0x77] = True                                   # F8
        c.hotkeys.poll_once()
        self.assertTrue(wait_until(c.engine.is_running))
        state[0x77] = False
        c.hotkeys.poll_once()
        state[0x77] = True
        c.hotkeys.poll_once()
        self.assertTrue(wait_until(lambda: not c.engine.is_running()))
        state[0x78] = True                                   # F9
        c.hotkeys.poll_once()
        self.assertIn(("exit",), c.drain_events())

    def test_dry_run_uses_settings(self):
        c, _ = self.make(settings([Step("click", 5, 5)]), [M0])
        ev = c.dry_run(3)
        self.assertEqual(sum(1 for e in ev if e[1] == "mouse_down"), 3)


class CoordTests(unittest.TestCase):
    def test_to_absolute_corners_with_negative_origin(self):
        v = (-1280, 0, 2560, 1600)
        self.assertEqual(winapi.to_absolute(-1280, 0, v), (0, 0))
        self.assertEqual(winapi.to_absolute(2559, 1599, v), (65535, 65535))
        mid = winapi.to_absolute(640, 800, v)
        self.assertAlmostEqual(mid[0] / 65535, (640 + 1280) / 3839, places=3)

    def test_point_in_rect_edges(self):
        r = (0, 0, 100, 50)
        self.assertTrue(winapi.point_in_rect(0, 0, r))
        self.assertTrue(winapi.point_in_rect(99, 49, r))
        self.assertFalse(winapi.point_in_rect(100, 10, r))
        self.assertFalse(winapi.point_in_rect(-1, 10, r))


if __name__ == "__main__":
    unittest.main()
