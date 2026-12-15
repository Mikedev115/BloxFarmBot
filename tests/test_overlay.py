import unittest

from bloxfarmbot.overlay import lerp_color


class OverlayMathTests(unittest.TestCase):
    def test_lerp_color_ends_and_middle(self):
        self.assertEqual(lerp_color("#000000", "#ffffff", 0), "#000000")
        self.assertEqual(lerp_color("#000000", "#ffffff", 1), "#ffffff")
        self.assertEqual(lerp_color("#000000", "#ffffff", 0.5), "#808080")

    def test_lerp_color_clamps(self):
        self.assertEqual(lerp_color("#102030", "#405060", 5), "#405060")
        self.assertEqual(lerp_color("#102030", "#405060", -5), "#102030")


if __name__ == "__main__":
    unittest.main()
