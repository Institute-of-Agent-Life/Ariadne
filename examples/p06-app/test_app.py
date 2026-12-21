"""Offline regressions for synthetic T04. All mutations are in temporary copies."""
import csv
import hashlib
import json
from itertools import product
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent


def snapshot(root):
    return {p.relative_to(root): hashlib.sha256(p.read_bytes()).hexdigest()
            for p in root.rglob("*") if p.is_file() and not p.name.startswith("._")}


def invoke(root, script, *args, error=None):
    p = subprocess.run([sys.executable, "-I", root / script, *args],
                       stdin=subprocess.DEVNULL, text=True, capture_output=True, timeout=1200)
    output = p.stdout + p.stderr
    if error is None:
        if p.returncode or "PASS" not in output:
            raise AssertionError(output)
    elif not p.returncode or error not in output or "Traceback" in output:
        raise AssertionError(f"expected refusal {error}, exit {p.returncode}: {output}")
    return output


def mutate_csv(path, mutate):
    with path.open(encoding="utf8", newline="") as f:
        rows = list(csv.DictReader(f))
    mutate(rows)
    with path.open("w", encoding="utf8", newline="") as f:
        w = csv.DictWriter(f, rows[0], lineterminator="\n")
        w.writeheader()
        w.writerows(rows)


class App(unittest.TestCase):
    def copy(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        return shutil.copytree(ROOT, Path(tmp.name) / "study",
                               ignore=shutil.ignore_patterns("._*", ".DS_Store", "__pycache__"))

    def test_combinations(self):
        combos = []
        for path in ROOT.glob("[A-Za-z]*.manifest.json"):
            if path.name.startswith(("bad-probe.","stage-edit.","joint-")):
                continue
            m = json.loads(path.read_bytes())
            argv = m["steps"][0]["pipeline"][0]
            flags = dict(zip(argv[2::2],argv[3::2]))
            self.assertEqual(len(argv),12)
            combos.append(tuple(flags[k] for k in ("--spec","--sample","--vcov","--engine","--products")))
            self.assertEqual({p["name"] for p in m["env_probes"]},{"r_version","python_version"})
        self.assertCountEqual(combos, product(("old","new"),("original","common_lag"),
                                             ("iid","hc1","cluster_app"),("r","python"),
                                             ("original","reselect")))

    def test_generation(self):
        root = self.copy()
        before = snapshot(root)
        invoke(root, "generate.py")
        self.assertEqual(snapshot(root), before)

    def test_oracle(self):
        root = self.copy()
        before = (root / "expected.json").read_bytes()
        for folder in [root, *root.glob("variants/*")]:
            if (folder / "scripts").is_dir():
                shutil.rmtree(folder / "scripts")
        invoke(root, "oracle.py", "--write")
        self.assertEqual((root / "expected.json").read_bytes(), before)

    def test_design_counterexamples(self):
        root = self.copy()
        def change_y(rows, shock):
            for i, row in enumerate(rows):
                if shock and row["month"] != "2025-01":
                    continue
                row["y"] = str((100 if shock else 1) * ((i * 17) % 19))
        def remove(key):
            return lambda rows: rows.remove(next(r for r in rows if r["unit"] == key))
        def omit(app, month):
            return lambda rows: rows.remove(next(r for r in rows if (r["app"], r["month"]) == (app, month)))
        def empty_y(key):
            return lambda rows: next(r for r in rows if r["unit"] == key).update(y="")
        def move_gap(rows, month):
            next(r for r in rows if (r["app"], r["month"]) == ("a01", month)).update(month="2025-05")
        tests = [
            ("candidates", "data/panel.csv", remove("a15-2025-08"), "120"),
            ("original", "data/products.csv", lambda r: r[0].update(in_original="0"), "12 apps"),
            ("reselect", "data/products.csv", lambda r: r[-1].update(score="-10"), "7/5/3/15"),
            ("A", "data/panel.csv", empty_y("a01-2025-01"), "A=96 excluded=24"),
            ("B", "data/activity.csv", omit("a02", "2025-04"), "B=83 excluded=37"),
            ("C", "data/activity.csv", omit("a03","2025-02"), "C=83 excluded=37"),
            ("exits", "data/activity.csv", omit("a04","2025-06"), "13 exits"),
            ("prior-only", "variants/prior-only/data/activity.csv", omit("a02", "2025-04"), "95"),
            ("with-prior", "variants/with-prior/data/activity.csv", omit("a01", "2025-05"), "96"),
            ("whole", "data/activity.csv", lambda r: r.append(dict(app="a13", month="2024-12", active="50")), "whole January"),
            ("gap", "data/activity.csv", lambda r: move_gap(r, "2025-04"), "partial"),
            ("sign", "data/panel.csv", lambda r: change_y(r, False), "sign"),
            ("ratio", "data/panel.csv", lambda r: change_y(r, True), "one tenth"),
        ]
        for title, file, edit, reason in tests:
            with self.subTest(title=title):
                p = root / file
                initial = p.read_bytes()
                try:
                    mutate_csv(p, edit)
                    invoke(root, "oracle.py", error=reason)
                finally:
                    p.write_bytes(initial)
        invoke(root, "oracle.py")

    def test_declarations(self):
        root = self.copy()
        path = root / "model.json"
        original = path.read_bytes()
        for keys, value, error in [
                (("products","lists","reselect","top"), 9, "10 apps"),
                (("variables","x","scale"), 1, "x scale"),
                (("samples","common_lag","require"), [], "B=83 excluded=37")]:
            with self.subTest(keys=keys):
                model = json.loads(original)
                node = model
                for key in keys[:-1]:
                    node = node[key]
                node[keys[-1]] = value
                path.write_text(json.dumps(model))
                invoke(root, "oracle.py", error=error)
                path.write_bytes(original)
        invoke(root, "oracle.py")

    def test_trial_counterexamples(self):
        root = self.copy()
        for file, field, value, error in [
                ("sessions/new40/end.json","segments", [], "V317"),
                ("sessions/next-wrong/end.json","external_reminders", 1, "wrong version"),
                ("adoption/interest.json","payment", {"observed":True}, "V321"),
                ("decisions/incomplete.json","retest", "new40", "retest_missing")]:
            with self.subTest(file=file):
                p = root/"trials"/file
                original = p.read_bytes()
                obj = json.loads(original)
                obj[field] = value
                p.write_text(json.dumps(obj))
                invoke(root,"check.py",error=error)
                p.write_bytes(original)

    def test_cli_and_variants(self):
        self.assertTrue(shutil.which("Rscript"), "Rscript required")
        output = invoke(ROOT, "check.py")
        print(output, end="")
        for name in ("swap-months swap-values zero-fill zero-fill-silent drop-one-B drop-one-C "
                     "frame-missing frame-dup report-lies engine-default y-edit wrong-product "
                     "fe-smuggle stage-edit cross-study bad-probe repair suffix key_cols product month "
                     "restore_record joint-sample joint-spec engines trials").split():
            with self.subTest(name=name):
                self.assertIn("PASS " + name + " ", output)
        for mode in ("pipe", "wrong", "eof", "correct"):
            with self.subTest(mode=mode):
                self.assertIn("PASS authorize " + mode + " ", output)


if __name__ == "__main__":
    unittest.main()
