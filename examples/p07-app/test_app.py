"""Synthetic P07 regressions. All negative controls live in temporary copies."""
import csv
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import time

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def run_check(folder):
    return subprocess.run([sys.executable, "-I", folder/"check.py"], text=True,
                          capture_output=True, timeout=60)


class App(unittest.TestCase):
    def test_design(self):
        result = run_check(ROOT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("PASS", result.stdout)

    def setUp(self):
        started = time.monotonic()
        self.addCleanup(lambda: print(f"{self.id()} {time.monotonic()-started:.3f}s"))
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)

    def test_negative_design(self):
        root = shutil.copytree(ROOT, self.tmp/"study", ignore=shutil.ignore_patterns("._*", "scripts", "__pycache__"))
        def change(file, edit, reason):
            with self.subTest(file=file, reason=reason):
                path = root/file
                original = path.read_bytes()
                try:
                    if path.suffix==".csv":
                        with path.open() as f:
                            reader = csv.DictReader(f)
                            data = list(reader)
                        edit(data)
                        with path.open("w") as f:
                            w = csv.DictWriter(f, reader.fieldnames)
                            w.writeheader()
                            w.writerows(data)
                    else:
                        data = json.loads(original)
                        edit(data)
                        path.write_text(json.dumps(data))
                    result = run_check(root)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(reason, result.stderr)
                    self.assertNotIn("Traceback", result.stderr)
                finally:
                    path.write_bytes(original)
        change("data/products.csv", lambda d:d.pop(), "12 apps")
        change("data/products.csv", lambda d:d[0].update(developer="dev3"), "developers")
        change("data/panel.csv", lambda d:d.pop(), "missing unit")
        change("data/panel.csv", lambda d:next(r for r in d if r["app"]=="a06").update(y="1.23"), "a06")
        change("data/panel.csv", lambda d:[r.update(y=str(-float(r["y"]))) for r in d], "negative")
        change("model.json", lambda d:d["groupchecks"]["main"]["loo"].append("a12"), "a12")
        change("model.json", lambda d:d["groupchecks"]["main"].update(joint_limit=5), "joint_limit")
        change("model.json", lambda d:d["groupchecks"]["main"]["clean"].update(value="text"), "dedupe")
        change("data/notices.csv", lambda d:d.clear(), "events")
        change("batch2/data/products.csv",lambda d:d[8].update(in_original="1"), "members_absent")
        change("specgrid.json", lambda d:d.pop(), "100 specs")
        change("derived.json", lambda d:d.update(status="succeeded"), "P06-L")
        change("data/panel.csv",lambda d:next(r for r in d if r["unit"]=="a07-2025-01").update(y="11.8"),"single flip")
        def remove_flip(d):
            history = {(r["app"],r["month"]):float(r["x"]) for r in csv.DictReader(
                (root/"data/history.csv").read_text().splitlines())}
            for i,r in enumerate(d):
                r["y"] = str(-2*history[r["app"],r["month"]]+i%7/100)
        change("data/panel.csv",remove_flip,"dev3 joint_only")
        change("data/panel.csv",lambda d:d[0].update(x_dev3="1"),"interaction")
        change("data/activity.csv",lambda d:d.pop(),"activity")
        change("data/history.csv",lambda d:d.pop(),"lag_x")
        change("data/products.csv",lambda d:d[3].update(score="100"),"biased dev2")
        change("data/bulletins.csv",lambda d:[r.update(text=r["notice_id"]) for r in d],"dedupe sensitivity")
        change("model.json",lambda d:d["groupchecks"]["main"]["joint"].pop(),"joint definitions")
        change("model.json",lambda d:d["groupchecks"]["main"]["joint"][-1]["basis"]["researcher"].update(reason=""),"review basis")
        change("model.json",lambda d:d["groupchecks"]["main"].update(joint_limit=4.0),"joint_limit")
        change("data/notices.csv",lambda d:[r.update(notice_date="2025-01-27") for r in d[:2]],"month end")
        change("timing.json",lambda d:d.update(month_end_days=True),"month_end_days")
        change("timing.json",lambda d:d["window"].update(pre=3),"window")
        for key,field in [("a01-2025-01","count"),("a05-2025-08","status"),("a04-2025-04","controls")]:
            change("timing-expected.json",lambda d:d["current"]["events"][key].update({field:None}),key)
        for key in ["a07-2025-02","a12-2025-08","a06-2025-04","a01-2025-02"]:
            change("timing-expected.json",lambda d:d["next"]["cells"][key].append("bad"),key)
        change("batch2/data/panel.csv",lambda d:d.pop(),"missing unit")
        change("batch2/data/products.csv",lambda d:d[2].update(score="1"),"dynamic new")
        change("batch2/data/products.csv",lambda d:d[0].update(score="90"),"persistent")
        change("group.json",lambda d:d["dynamic"]["all"].pop(),"undetermined")
        change("specgrid.json",lambda d:d[4]["versions"][1].update(supersedes=None),"supersedes")
        change("specgrid.json",lambda d:d[1]["estimand"].update(term="lag_x"),"target")
        change("attempts.json",lambda d:d["manifests"].remove("s001.manifest.json"),"spec counts")
        change("attempts.json",lambda d:d["manifests"].remove("broken/s099.manifest.json"),"spec counts")
        change("attempts.json",lambda d:d["manifests"].remove("broken/s005.manifest.json"),"retry")
        change("hypotheses.json",lambda d:d[0].update(registered_at="2025-10-01T12:00:00+08:00"),"UTC")
        change("hypotheses.json",lambda d:d[3].update(timing="ex_ante"),"hypothesis")
        change("hypotheses.json",lambda d:d[2]["prediction"].update(level=.90),"hypotheses.level")
        change("hypotheses.json",lambda d:d[4]["prediction"].update(equivalence=None),"equivalence")
        change("hypotheses.json",lambda d:d[5]["prediction"].update(equivalence=dict(low=-1,high=1)),"hypotheses.invalid")
        change("batch2/data/products.csv",lambda d:d[11].update(score="32"),"undetermined")
        change("broken/data/panel.csv",lambda d:d[1].update(y="1"),"broken input")
        change("levers.json",lambda d:d["levers"][0].update(kind="set"),"dedupe lever")
        change("hypotheses.json",lambda d:d[0]["prediction"].update(direction="negative"),"prediction direction")
        change("retry/crash/table.manifest.json",lambda d:d["steps"].pop(),"two-step")
        change("python/model.json",lambda d:d["base"].update(engine="r"),"group settings")
        self.assertEqual(run_check(root).returncode, 0)

    def test_model_derivation_pending(self):
        record = json.loads((ROOT/"derived.json").read_bytes())
        self.assertEqual((record["requires"],record["status"]),("P06-L","not_attempted"))
        self.assertEqual(json.loads((ROOT/"specgrid.json").read_bytes())[-1]["versions"],[])

    def test_real_runs(self):
        import verify
        self.assertTrue(shutil.which("Rscript"), "Rscript required")
        verify.exercise(self.tmp)

    def test_artifact_corruption(self):
        import verify
        verify.corruptions(self.tmp)


if __name__=="__main__":
    unittest.main()
