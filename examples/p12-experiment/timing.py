"""Per-test elapsed time for standalone synthetic P12 checks."""
import time
import unittest


class Timed(unittest.TextTestResult):
    def startTest(self,test):
        self.start = time.monotonic()
        super().startTest(test)

    def stopTest(self,test):
        super().stopTest(test)
        self.stream.writeln("elapsed "+test.id()+" %.3fs"%(time.monotonic()-self.start))


class Runner(unittest.TextTestRunner):
    resultclass = Timed


def main():
    unittest.main(testRunner=Runner)
