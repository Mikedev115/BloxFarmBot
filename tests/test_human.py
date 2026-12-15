import math
import random
import statistics
import unittest

from bloxfarmbot.engine import Engine, RunOptions, dry_run
from bloxfarmbot.human import HumanStyle, bezier_points, move_duration_ms, step_count
from bloxfarmbot.plan import Plan, Step


def max_deviation(p0, p3, pts):
    dx, dy = p3[0] - p0[0], p3[1] - p0[1]
    d = math.hypot(dx, dy)
    return max(abs(dx * (p[1] - p0[1]) - dy * (p[0] - p0[0])) / d for p in pts)


class HumanTests(unittest.TestCase):
    def test_path_ends_on_target_and_is_curved(self):
        rng = random.Random(5)
        p0, p3 = (100, 100), (900, 500)
        pts = bezier_points(p0, p3, rng)
        self.assertEqual(pts[-1], p3)
        self.assertGreater(max_deviation(p0, p3, pts), 3)
        self.assertTrue(10 <= len(pts) <= 90)

    def test_humanness_zero_is_nearly_straight(self):
        p0, p3 = (0, 0), (800, 0)
        pts = bezier_points(p0, p3, random.Random(5), humanness=0)
        self.assertLessEqual(max_deviation(p0, p3, pts), 1)

    def test_step_count_bounds(self):
        self.assertEqual(step_count(5), 10)
        self.assertEqual(step_count(100000), 90)

    def test_repeatable_with_seed(self):
        a = bezier_points((0, 0), (300, 200), random.Random(9))
        b = bezier_points((0, 0), (300, 200), random.Random(9))
        self.assertEqual(a, b)

    def test_negative_coordinates(self):
        pts = bezier_points((100, 100), (-1500, 300), random.Random(2))
        self.assertEqual(pts[-1], (-1500, 300))

    def test_click_hold_range_and_spread(self):
        h = HumanStyle(random.Random(1))
        holds = [h.click_hold_ms() for _ in range(400)]
        self.assertTrue(all(35 <= v <= 95 for v in holds))
        self.assertGreater(max(holds) - min(holds), 20)
        pre = [h.pre_click_ms() for _ in range(400)]
        self.assertTrue(all(12 <= v <= 55 for v in pre))

    def test_key_and_scroll_ranges(self):
        h = HumanStyle(random.Random(1))
        self.assertTrue(all(45 <= h.key_hold_ms() <= 110 for _ in range(200)))
        gaps = [h.scroll_gap_ms() for _ in range(200)]
        self.assertTrue(all(40 <= g <= 160 for g in gaps))

    def test_speed_and_humanness_scale(self):
        fast = HumanStyle(random.Random(1), speed=2.0)
        self.assertTrue(all(v <= 95 / 2 for v in (fast.click_hold_ms() for _ in range(100))))
        flat = HumanStyle(random.Random(1), humanness=0)
        self.assertEqual({round(flat.click_hold_ms(), 6) for _ in range(20)}, {65.0})

    def test_landing_offset(self):
        h = HumanStyle(random.Random(3))
        offs = {(h.landing((50, 50))[0] - 50, h.landing((50, 50))[1] - 50) for _ in range(100)}
        self.assertNotIn((0, 0), offs)
        self.assertTrue(all(1 <= abs(a) <= 3 and 1 <= abs(b) <= 3 for a, b in offs))
        self.assertEqual(HumanStyle(humanness=0).landing((7, 8)), (7, 8))

    def test_move_duration_varies_and_grows(self):
        rng = random.Random(4)
        d = [move_duration_ms(500, rng) for _ in range(50)]
        self.assertGreater(statistics.pstdev(d), 0)
        self.assertGreater(move_duration_ms(1500, random.Random(1)), move_duration_ms(100, random.Random(1)))

    def test_dry_run_move_then_click(self):
        plan = Plan(steps=[Step("click", 800, 400)], interval_ms=300)
        ev = dry_run(plan, 3, style=HumanStyle(random.Random(8)), rng=random.Random(8))
        moves = [e for e in ev if e[1] == "move"]
        self.assertGreater(len(moves), 10)                       # travelled along a path
        # after the first click the cursor is within NEAR_PX, so rounds 2 and 3 don't travel again
        first_down = next(i for i, e in enumerate(ev) if e[1] == "mouse_down")
        self.assertTrue(all(e[1] != "move" for e in ev[first_down:]))
        holds = [b[0] - a[0] for a, b in zip(ev, ev[1:]) if a[1] == "mouse_down" and b[1] == "mouse_up"]
        self.assertTrue(all(35 <= h <= 95 for h in holds))


if __name__ == "__main__":
    unittest.main()
