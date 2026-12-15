import json
import os
import tempfile
import unittest

from bloxfarmbot import config
from bloxfarmbot.plan import Step


class ConfigTests(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.TemporaryDirectory()
        self.path = os.path.join(self.dir.name, "sub", "config.json")

    def tearDown(self):
        self.dir.cleanup()

    def test_missing_file_gives_defaults(self):
        s, notes = config.load(self.path)
        self.assertEqual(s, config.Settings())
        self.assertEqual(notes, [])
        self.assertEqual(s.validate(), [])       # default plan is runnable out of the box

    def test_roundtrip(self):
        s = config.Settings(monitor_index=1, humanness=0.4, window_title="Foo")
        s.plan.steps = [Step("click", -100, 50), Step("key", key="f5")]
        config.save(s, self.path)
        self.assertEqual(config.load(self.path)[0], s)

    def test_partial_file_filled_with_defaults(self):
        os.makedirs(os.path.dirname(self.path))
        with open(self.path, "w", encoding="utf-8") as f:
            json.dump({"speed": 2, "monitor_index": "bad", "plan": {"interval_ms": 50}}, f)
        s, _ = config.load(self.path)
        self.assertEqual(s.speed, 2.0)
        self.assertEqual(s.monitor_index, 0)
        self.assertEqual(s.plan.interval_ms, 50)
        self.assertEqual(s.hotkey_toggle, "f8")

    def test_bak_created_and_used_when_main_corrupt(self):
        a = config.Settings(window_title="first")
        b = config.Settings(window_title="second")
        config.save(a, self.path)
        config.save(b, self.path)
        self.assertEqual(config.load(self.path)[0].window_title, "second")
        with open(self.path, "w") as f:
            f.write("{not json")
        s, notes = config.load(self.path)
        self.assertEqual(s.window_title, "first")
        self.assertTrue(notes)
        config.save(b, self.path)                 # saving over a corrupt file must keep the good .bak
        with open(self.path + ".bak", encoding="utf-8") as f:
            self.assertEqual(json.load(f)["window_title"], "first")

    def test_validate(self):
        self.assertTrue(config.Settings(speed=9).validate())
        self.assertTrue(config.Settings(hotkey_exit="f8").validate())      # duplicate
        self.assertTrue(config.Settings(hotkey_pick="a").validate())       # not an F key
        self.assertTrue(config.Settings(window_title=" ").validate())
        self.assertEqual(config.Settings(window_title=" ", guard=False).validate(), [])


if __name__ == "__main__":
    unittest.main()
