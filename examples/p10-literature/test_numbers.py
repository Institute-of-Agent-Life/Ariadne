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

    def test_r15_tokens(self):
        for token in ("-1","−1","－1","+1","＋1","1,234.56","－2.5％","+5%"):
            with self.subTest(token=token):
                line = "0 1.96 "+token+"."
                unit = "percent" if token[-1] in "%％" else "raw"
                stat = dict(value=token,unit=unit,value_span=[7,len(line)-1],interval=None)
                self.assertTrue(matches(line,stat))
                if unit=="percent":
                    self.assertFalse(matches(line,dict(stat,unit="raw")))
                    self.assertFalse(matches(line,dict(stat,value=token[:-1]+("%" if token[-1]=="％" else "％"))))
        for line,value in (("x-1,234.56","234.56"),("1.96","96"),("－0.37","0.37"),("1,234.56","234.56")):
            with self.subTest(line=line):
                stat = dict(value=value,unit="raw",value_span=[len(line)-len(value),len(line)],interval=None)
                self.assertFalse(matches(line,stat))
                self.assertFalse(matches(line,dict(stat,value_span=[0,len(value)]),stat["value_span"]))

    def test_tokens(self):
        for token in ("＋1,234.50%", "+2%", "-0.07%", "0%"):
            s = dict(value=token[:-1], value_span=[0, len(token)], unit="percent", interval=None)
            self.assertTrue(matches(token, s))
            self.assertFalse(matches(token, dict(s, unit="raw")))
            self.assertFalse(matches("a"+token, dict(s, value_span=[1, len(token)+1])))


if __name__ == "__main__":
    unittest.main()
