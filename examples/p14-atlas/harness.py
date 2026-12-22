"""Infrastructure for synthetic tests. CI collects each locally defined method."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parent


class Timed(unittest.TextTestResult):
    def startTest(self,test):
        self.started=time.monotonic()
        super().startTest(test)

    def stopTest(self,test):
        bad = self.failures+self.errors+self.skipped+self.expectedFailures
        passed = test not in self.unexpectedSuccesses and not any(t==test or getattr(t,"test_case",None)==test
                                                                  for t,_ in bad)
        self.stream.writeln("%s %s.%s %.3fs"%("PASS" if passed else "FAIL",type(test).__name__,
                                              test._testMethodName,time.monotonic()-self.started))
        super().stopTest(test)


def main():
    unittest.main(testRunner=unittest.TextTestRunner(verbosity=2,resultclass=Timed))


class Isolated:
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.temp.cleanup)
        cls.path = Path(cls.temp.name)
        for file in ROOT.glob("[!._]*.json"):
            shutil.copyfile(file,cls.path/file.name)
        cls.run_checker()

    @classmethod
    def run_checker(cls,*words):
        p = subprocess.run([sys.executable,"-I",ROOT/"check.py","--root",cls.path],capture_output=True,text=True)
        if p.returncode!=int(bool(words)) or any(w not in p.stderr for w in words):
            raise AssertionError((words,p.returncode,p.stdout,p.stderr))

    def mutate(self,name,path,value,*words):
        file = self.path/(name+".json")
        original = file.read_bytes()
        obj = json.loads(original)
        parent = obj
        for key in path[:-1]:
            parent=parent[key]
        if callable(value):
            value(parent,path[-1])
        else:
            self.assertNotEqual(parent[path[-1]],value)
            parent[path[-1]]=value
        try:
            file.write_text(json.dumps(obj,ensure_ascii=False))
            self.run_checker(name+".json",*words)
        finally:
            file.write_bytes(original)

    def answer_fault(self,path,value):
        self.mutate("expected",path.split("."),value,path)
