import unittest

from bloxfarmbot.plan import Plan, Step, key_to_vk


class PlanTests(unittest.TestCase):
    def test_roundtrip(self):
        p = Plan(steps=[Step("click", 10, 20), Step("key", key="f3"), Step("wait", ms=50)],
                 interval_ms=123, burst_count=3, pauses_enabled=True)
        q = Plan.from_dict(p.to_dict())
        self.assertEqual(p, q)

    def test_from_dict_tolerates_garbage(self):
        q = Plan.from_dict({"interval_ms": "x", "bogus": 1, "steps": [{"kind": "wait", "ms": 5, "zzz": 1}, 7],
                            "short_every": [1]})
        self.assertEqual(q.interval_ms, Plan().interval_ms)
        self.assertEqual(len(q.steps), 1)
        self.assertEqual(q.short_every, Plan().short_every)

    def test_validate_thai_messages(self):
        self.assertTrue(any("ยังไม่มีท่า" in e for e in Plan().validate()))
        p = Plan(steps=[Step("click", 5, None), Step("key", key="??"), Step("hold", key="w", ms=0)],
                 interval_ms=0, jitter_pct=150, short_every=(4, 2))
        errs = p.validate()
        self.assertGreaterEqual(len(errs), 6)
        self.assertEqual(Plan(steps=[Step("click", 1, 1)]).validate(), [])

    def test_key_to_vk(self):
        self.assertEqual(key_to_vk("A"), 0x41)
        self.assertEqual(key_to_vk("f12"), 0x7B)
        self.assertEqual(key_to_vk("space"), 0x20)
        self.assertIsNone(key_to_vk("f13"))
        self.assertIsNone(key_to_vk(""))


if __name__ == "__main__":
    unittest.main()
