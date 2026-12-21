"""Synthetic P10 counterexamples. Mutations run only in private copies."""
import csv
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def files(root):
    return {str(p.relative_to(root)): digest(p) for p in root.rglob("*")
            if p.is_file() and not p.name.startswith(".") and "__pycache__" not in p.parts}


class Fixture(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)
        self.root = shutil.copytree(ROOT, self.tmp/"study", ignore=shutil.ignore_patterns("._*", "__pycache__"))

    def check(self, reason=None):
        p = subprocess.run([sys.executable, "-I", self.root/"check.py"], capture_output=True, text=True)
        self.assertEqual(p.returncode, int(bool(reason)), p.stdout+p.stderr)
        if reason:
            self.assertIn(reason, p.stderr)
            self.assertNotIn("Traceback", p.stderr)

    def change(self, name, edit, reason):
        with self.subTest(name=name, reason=reason):
            path = self.root/name
            raw = path.read_bytes()
            try:
                obj = json.loads(raw)
                edit(obj)
                path.write_text(json.dumps(obj, ensure_ascii=False))
                self.assertNotEqual(obj, json.loads(raw))
                self.check(reason)
            finally:
                path.write_bytes(raw)

    def test_generation(self):
        before = files(self.root)
        subprocess.run([sys.executable, "-I", self.root/"generate.py"], check=True)
        self.assertEqual(before, files(self.root))
        self.check()

    def test_runs(self):
        import live
        live.verify(ROOT, self.tmp)

    def test_literature(self):
        for v in ("0.21", "-0.21"):
            self.change("literature.json", lambda x: x["stat"].update(value=v), "value_mismatch")
        self.change("literature.json", lambda x: x["stat"]["interval"].reverse(), "value_mismatch")
        self.change("literature.json", lambda x: x["cell"].update(row=2), "row_header")
        self.change("literature.json", lambda x: x["quotes"]["scan"].update(quote="9"), "quote_mismatch")
        self.change("expected.json", lambda x: x["literature"].update(independent=8), "independent")
        self.change("expected.json", lambda x: x["literature"]["impact"].pop(), "impact")
        self.change("literature.json", lambda x: x["reviews"].reverse(), "settles")
        self.change("expected.json", lambda x: x["story"].update(autonomy="supported"), "autonomy")

    def test_model(self):
        for k, field, value in [
                ("drop_target", "proposal", "ready"), ("joint", "proposal", "ready"),
                ("uncontrol", "readmitted", []), ("reverse", "pending", []),
                ("cycle", "blocked", []), ("linear", "blocked", []),
                ("early", "blocked", []), ("converted", "added", []),
                ("restored", "roles", {}), ("parallel", "equations", {}),
                ("serial_a", "retime", []), ("serial_b", "retime", [])]:
            self.change("expected.json", lambda x: x["models"][k].update({field:value}), k)
        self.change("expected.json", lambda x: x["match"]["missing"].update(state="match"), "missing")
        for k in ("copy", "shuffled", "linear"):
            self.change("expected.json", lambda x: x["independent"].update({k:"yes"}), k)
        self.change("graph.json", lambda x: x["steps"].reverse(), "parent")
        self.change("graph.json", lambda x: x["time"].update(resp=True), "integer")
        self.change("graph.json", lambda x: x["time"].update(resp=1.0), "integer")

    def test_story(self):
        for field in ("starts", "search", "groups", "missing", "candidates", "timing", "preview", "direction"):
            self.change("expected.json", lambda x: x["story"].update({field:None}), field)
        self.change("story.json", lambda x: x["draft"].update(n=x["display_n"]), "sample.n")
        self.change("story.json", lambda x: x["searches"][0].update(reply="2025-01-01T00:00:00Z"), "reply")
        self.change("story.json", lambda x: x["searches"][0].update(reply="2026-10-01T12:01:00+00:00"), "UTC")
        self.change("story.json", lambda x: x["people"]["author"].update(role="assistant"), "researcher")
        self.change("expected.json", lambda x: x["story"]["timing"].update(tree="before"), "tree")
        self.check()

    def test_bound_inputs(self):
        # Rebind all copies of changed support/input files before checking semantics.
        tests = [
            ("audit.json", lambda x:x["frame"].update(key="person"), "frame key"),
            ("model.json", lambda x:x["variables"]["trust"].update(column="speed"), "measurement source"),
            ("levers.json", lambda x:x["levers"][0].update(kind="enum"), "model lever"),
            ("t05.lineage.json",lambda x:x["theory"]["edges"][-1].update(to="resp-warmth"),"match"),
            ("reduced.lineage.json",lambda x:x["theory"]["edges"][-1].update(to="resp-warmth"),"match"),
            ("data/shuffled.csv",lambda x:x[-1].update(copy="99"),"shuffled copy"),
            ("data/panel.csv",lambda x:x[2].update(linear="31"),"linear dependence"),
            ("data/panel.csv",lambda x:x[4].update(inside="2"),"inside missing"),
            ("data/products.csv",lambda x:x[-1].update(included="1"),"outside missing"),
        ]
        for filename,edit,why in tests:
            with self.subTest(file=filename,reason=why):
                path = self.root/filename
                manifests = list(self.root.glob("*.manifest.json"))
                try:
                    if path.suffix==".json":
                        obj = json.loads(path.read_bytes())
                        edit(obj)
                        path.write_text(json.dumps(obj))
                    else:
                        with path.open() as f:
                            obj = list(csv.DictReader(f))
                        edit(obj)
                        with path.open("w",newline="") as f:
                            writer = csv.DictWriter(f,obj[0].keys())
                            writer.writeheader()
                            writer.writerows(obj)
                    for manifest in manifests:
                        m = json.loads(manifest.read_bytes())
                        for entry in m["files"]:
                            if entry["path"]==filename:
                                entry["sha256"] = digest(path)
                                m["reference"]["file_sha256"][filename] = digest(path)
                        manifest.write_text(json.dumps(m))
                    self.check(why)
                finally:
                    for p in [path]+manifests:
                        shutil.copyfile(ROOT/p.relative_to(self.root),p)
        self.check()

    def test_context(self):
        self.change("expected.json", lambda x:x["layout"].update(runs=["new"]), "layout")
        for key in ("blank","scale","drop_other","outside","inside","keep","one","full"):
            self.change("expected.json",lambda x:x["models"][key]["added"].append("bad"),key)
        for key in ("survey","coef","order","interview"):
            self.change("literature.json",lambda x:x["quotes"][key].update(quote="誤引"),"quote_mismatch")
        self.change("literature.json",lambda x:x["interview"]["statistics"].append("share"),"interview")
        self.change("literature.json",lambda x:x["links"].pop(),"independent")
        self.change("literature.json",lambda x:x["reviews"][1].update(keep=["scale"]),"keep affected")
        for i in range(5):
            self.change("expected.json",lambda x:x["story"]["search"].__setitem__(i,"invalid"),"search")
        for k in ("coefficient","before","late","gap"):
            self.change("expected.json",lambda x:x["story"]["timing"].update({k:"invalid"}),k)
        self.change("story.json",lambda x:x["events"]["tree"].reverse(),"link")
        self.change("story.json",lambda x:x["draft"]["order_conditions"].pop(),"order_conditions")
        self.change("story.json",lambda x:x["draft"]["planned_contrasts"][0].update(failure=""),"failure")
        self.change("story.json",lambda x:x["candidates"][3].update(expected="+"),"candidates")
        self.change("story.json",lambda x:x["direction"]["predictions"]["恢復選擇後抱怨減少"].reverse(),
                    "direction_sha256")
        self.change("story.json",lambda x:x["people"]["author"].update(participates=False),"researcher")
        self.change("story.json",lambda x:x["searches"][3].update(reply="2026-10-01T12:01:00Z"),
                    "unsupported recovery")
        self.change("story.json",lambda x:x["searches"][1].update(access=["full"]),"denied search")
        self.change("expected.json",lambda x:x["story"].update(assistant="accepted"),"assistant")
        self.change("expected.json",lambda x:x["story"].update(clues=[]),"clues")
        self.check()


if __name__ == "__main__":
    unittest.main()
