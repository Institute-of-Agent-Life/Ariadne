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


# The affected declaration for each derived output. Also mutate this input,
# independently of falsifying the corresponding answer.
INPUTS = {
    "share": {
        "grants":"visible nested denied similar after fields old_only detail announcement",
        "studies":"independent private_equal direct_equal hidden_count",
        "phases":"effects locks","version_events":"new_only","forks":"inherited targets","requests":"requests owner",
        "labels":"other_label","adoptions":"propagation stages summary","edits":"borrow"},
    "atlas": {
        "targets":"states widths","combinations":"coverage partial","cells":"cell",
        "locked":"progress hidden","seeds":"repeat","platforms":"overlap","batches":"threshold_round raw",
        "mapping":"mapped","moderator":"moderator","review":"previous","dispute":"disputed",
        "presets":"presets unchanged","saved":"saved isolated","layers":"layers","incoming":"included",
        "policies":"dynamic","snapshot":"snapshot","history":"at_one changes resume","map_entries":"entries takeover"},
    "explore": {
        "dimensions":"n counts ten","quotas":"allocation","first":"first","discovery":"changed adaptive branch",
        "planned":"retained","seed":"freedom draws equal","candidates":"weights percent uniform pool reads",
        "override":"override","excess":"excess","required":"required","locked":"locked","dropped":"dropped",
        "caps":"cost unknown","actions":"registrations stopped attempts","setup":"setup","attention":"attention scope monthly",
        "challenge":"challenge untestable days back modified draft","permissions":"authorized","report":"report"},
    "retro": {
        "sources":"start at_one late","then":"then saved","now":"now opening","natural":"natural","owners":"foreign protected",
        "expensive":"expensive","paths":"first same_change original trace endings human","units":"counts eligibility",
        "revision":"revision","exposure":"takeover","sample_keys":"matched","logs":"gaps","versions":"time_equal",
        "methods":"method evidence","models":"model","findings":"findings hypothetical",
        "papers":"initial grouped unknown read_later","forecasts":"verdicts branch remaining","sealed":"prediction_first",
        "engine":"isolation","sessions":"modes"},
    "paper": {
        "arms":"groups","feelings":"distinguish","mechanisms":"retained","destinations":"costs destinations",
        "confirmed":"waiting defer","initial":"reviews split_opinions sealed","reply":"reply","absent":"absent",
        "moved":"unsupported stale old","change":"minutes decide_by reuse","goals":"changed","figures":"figures",
        "unit":"units","structures":"leak","reopen":"reopen","placeholder":"placeholder"}}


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

    def fault(self,path,value):
        parts=path.split(".")
        self.mutate("expected",parts,value,path)
        name,field=parts[:2]
        keys=[k for k,fields in INPUTS[name].items() if field in fields.split()]
        self.assertEqual(len(keys),1,field)
        key=keys[0]
        if key=="edits":
            self.mutate(name,[key,parts[2]],"text",key)
            return
        def break_input(row,k):
            v=row[k]
            if isinstance(v,list):
                row[k]=v[:-1] if v else ["other"]
            elif isinstance(v,dict):
                v.pop(next(iter(v)))
            elif isinstance(v,bool):
                row[k]=not v
            elif isinstance(v,str):
                row[k]=v+"x"
            else:
                row[k]=v+1
        self.mutate(name,[key],break_input,key)
