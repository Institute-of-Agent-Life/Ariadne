"""P11 Python reports. CI normalizes them into the existing collector."""
import argparse
import json
from pathlib import Path
import sys
import time
import unittest


def options():
    p = argparse.ArgumentParser()
    p.add_argument("--json",type=Path)
    p.add_argument("-v",action="store_true")
    return p.parse_args()


def save(output, file, rows):
    if output:
        output.write_text(json.dumps(dict(kind="python",file="examples/p11-coding/"+Path(file).name,
                                          tests=rows),ensure_ascii=False)+"\n")


def tests(file):
    args = options()
    rows = []

    class Result(unittest.TextTestResult):
        def startTest(self, test):
            self.start = time.monotonic()
            super().startTest(test)

        def stopTest(self, test):
            failed = any(t is test or getattr(t, "test_case", None) is test
                         for t,_ in self.failures+self.errors+self.skipped+self.expectedFailures)
            outcome = "failed" if failed or test in self.unexpectedSuccesses else "passed"
            name = type(test).__name__+"."+test._testMethodName
            rows.append(dict(name=name,outcome=outcome))
            if args.v:
                print(f"{name} {outcome.upper()} {time.monotonic()-self.start:.3f}s",flush=True)
            super().stopTest(test)

    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules["__main__"])
    result = unittest.TextTestRunner(resultclass=Result).run(suite)
    save(args.json,file,rows)
    sys.exit(int(not rows or not result.wasSuccessful() or any(r["outcome"]!="passed" for r in rows)))
