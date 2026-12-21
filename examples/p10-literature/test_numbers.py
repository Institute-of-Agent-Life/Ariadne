"""Synthetic quote and statistic controls."""
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
from numbers_check import matches


class Numbers(unittest.TestCase):
    def test_sign(self):
        text = "β = −0.21，95% CI [−0.37, −0.05]"
        stat = dict(value="−0.21", unit="raw", value_span=[4, 9],
                    interval=["−0.37", "−0.05"], interval_span=[17, len(text)])
        self.assertTrue(matches(text, stat))
        for v in ("0.21", "-0.21", "−0.2"):
            self.assertFalse(matches(text, dict(stat, value=v)))
        self.assertFalse(matches(text, dict(stat, value="0.21", value_span=[5, 9])))
        self.assertFalse(matches(text, dict(stat, interval=stat["interval"][::-1])))

    def test_tokens(self):
        for token in ("＋1,234.50%", "+2%", "-0.07%", "0%"):
            s = dict(value=token[:-1], value_span=[0, len(token)], unit="percent", interval=None)
            self.assertTrue(matches(token, s))
            self.assertFalse(matches(token, dict(s, unit="raw")))
            self.assertFalse(matches("a"+token, dict(s, value_span=[1, len(token)+1])))


if __name__ == "__main__":
    unittest.main()
