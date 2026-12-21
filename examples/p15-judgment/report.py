"""Timed execution of a single synthetic P15 unittest script."""
import json
from pathlib import Path
import sys
import time
import unittest


def run():
    if "--json" not in sys.argv:
        unittest.main()
        return
    i=sys.argv.index("--json")
    path=Path(sys.argv[i+1])
    del sys.argv[i:i+2]
    tests=[]

    class Timed(unittest.TextTestResult):
        def startTest(self,test):
            self.started=time.perf_counter()
            super().startTest(test)

        def stopTest(self,test):
            elapsed=time.perf_counter()-self.started
            outcome="passed"
            for entries,value in [(self.skipped,"skipped"),(self.expectedFailures,"expected_failure"),
                                  (self.failures,"failed"),(self.errors,"error")]:
                if any(t is test or getattr(t,"test_case",None) is test for t,_ in entries):
                    outcome=value
            if test in self.unexpectedSuccesses:
                outcome="unexpected_success"
            tests.append(dict(name=type(test).__name__+"."+test._testMethodName,outcome=outcome,
                              seconds=format(elapsed,".6f")))
            super().stopTest(test)

    class Runner(unittest.TextTestRunner):
        resultclass=Timed

    program=unittest.main(testRunner=Runner,exit=False)
    path.write_text(json.dumps(dict(kind="python",file="examples/p15-judgment/"+Path(sys.argv[0]).name,
                                    tests=tests),ensure_ascii=False))
    sys.exit(0 if tests and program.result.wasSuccessful() else 1)
