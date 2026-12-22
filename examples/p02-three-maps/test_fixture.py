"""Verify synthetic studies in temporary copies of the registered evidence."""

from collections import Counter, defaultdict
import csv
from decimal import Decimal
from functools import lru_cache
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
FOCUS = "08-2025-05"
CASES = {
    "t01": ("base", "restore-one", "all", "user", "interaction", "missing-map", "missing-key"),
    "v86": ("merge", "keep", "exclude"),
}


def load(path):
    return json.loads(path.read_text(encoding="utf-8"))


def rows(path):
    with path.open(encoding="utf-8", newline="") as stream:
        return list(csv.DictReader(stream))


def manifest(study, branch):
    return load(ROOT / study / (branch + ".manifest.json"))


def declaration(branch, study="t01"):
    files = manifest(study, branch)["files"]
    support, = [f for f in files if f["role"] == "support" and f["path"].endswith(".lineage.json")]
    path = ROOT / study / support["path"]
    if support["sha256"] != hashlib.sha256(path.read_bytes()).hexdigest():
        raise AssertionError(f"Declaration hash mismatch in {branch}")
    return load(path)


@lru_cache(None)
def execute(study, branch):
    config = manifest(study, branch)
    step, = config["steps"]
    argv, = step["pipeline"]
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        for entry in config["files"]:
            path = entry["path"]
            (work / path).parent.mkdir(exist_ok=True, parents=True)
            shutil.copyfile(ROOT / study / path, work / path)
        (work / "out").mkdir()
        output = subprocess.check_output(argv, cwd=work / step["workdir"])
        tables = {name: rows(work / name) for name in step["outputs"]}
        return output, tables, (work / "out/sample.csv").read_bytes()


def coefficients(output):
    lines = output.decode().splitlines()
    return {term: (Decimal(est), Decimal(se)) for term, est, se in
            (line.split() for line in lines[2:-1])}


class ThreeMaps(unittest.TestCase):
    def test_generated_bytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            script = Path(tmp) / "generate.py"
            shutil.copyfile(ROOT / script.name, script)
            subprocess.run([sys.executable, "-I", str(script)], cwd=tmp, check=True)
            actual = {p.relative_to(tmp) for p in Path(tmp).glob("*/data/*.csv")}
            expected = {Path(s, "data", f) for s in CASES for f in ("comments.csv", "units.csv")}
            expected.add(Path("t01/data/comments_export.csv"))
            self.assertEqual(actual, expected)
            for p in expected:
                self.assertEqual((Path(tmp) / p).read_bytes(), (ROOT / p).read_bytes(), str(p))

    def test_registered_outputs(self):
        for study, branches in CASES.items():
            for branch in branches:
                with self.subTest(study=study, branch=branch):
                    root = ROOT / study
                    config = manifest(study, branch)
                    data = declaration(branch, study)
                    self.assertTrue(data["synthetic"] and config["synthetic"])
                    self.assertEqual(data["branch"]["id"], branch)
                    self.assertEqual(data["coefficient"]["term"], config["target"]["term"])
                    ref = config["reference"]
                    for entry in config["files"]:
                        sha = hashlib.sha256((root / entry["path"]).read_bytes()).hexdigest()
                        self.assertEqual(entry["sha256"], sha)
                        self.assertEqual(ref["file_sha256"][entry["path"]], sha)
                    output, tables, sample_bytes = execute(study, branch)
                    self.assertEqual(output, (root / ref["files"]["out/estimate.txt"]).read_bytes())
                    self.assertEqual(sample_bytes, (root / ref["sample_file"]).read_bytes())
                    sample = tables["out/sample.csv"]
                    units = tables["out/product_month.csv"]
                    n = int(output.split()[1])
                    self.assertEqual(len(sample), n)
                    self.assertEqual(len({r["unit"] for r in sample}), n)
                    self.assertEqual({r["unit"] for r in sample},
                                     {u["unit"] for u in units if u["in_sample"] == "1"})
                    self.assertEqual(n, 48 if study == "t01" else 6)

    def test_member_evidence(self):
        tolerance = Decimal("1e-9")
        for study, branches in CASES.items():
            records = rows(ROOT / study / "data/comments.csv")
            raw = {r["comment_id"]: r for r in records}
            self.assertEqual(len(raw), len(records))
            accounts = Counter((r["unit"], r["account"]) for r in records)
            for branch in branches:
                with self.subTest(study=study, branch=branch):
                    rules = declaration(branch, study)["rules"]
                    tables = execute(study, branch)[1]
                    members = tables["out/membership.csv"]
                    self.assertCountEqual([r["comment_id"] for r in members], list(raw))
                    by_unit = defaultdict(list)
                    for r in members:
                        original = raw[r["comment_id"]]
                        self.assertEqual(r["unit"], original["unit"])
                        self.assertEqual(r["label_version"], original["label_version"])
                        self.assertEqual(r["in_numerator"], original["label"])
                        self.assertIn(r["rule"], rules)
                        self.assertEqual(r["rule_version"], "dedupe-" + r["rule"] + "/v1")
                        expected = Decimal(r["kept"])
                        if r["rule"] == "user":
                            expected = Decimal(1) / accounts[r["unit"], original["account"]]
                        self.assertAlmostEqual(Decimal(r["weight"]), expected, delta=tolerance)
                        by_unit[r["unit"]].append(r)
                    for unit in tables["out/product_month.csv"]:
                        batch = by_unit[unit["unit"]]
                        self.assertEqual(len({r["rule"] for r in batch}), 1)
                        self.assertEqual(len(batch), int(unit["total"]))
                        kept = [r for r in batch if r["kept"] == "1"]
                        self.assertEqual(len(kept), int(unit["kept"]))
                        den = sum(Decimal(r["weight"]) for r in kept)
                        num = sum(Decimal(r["weight"]) for r in kept if r["in_numerator"] == "1")
                        self.assertAlmostEqual(Decimal(unit["denominator"]), den, delta=tolerance)
                        self.assertAlmostEqual(Decimal(unit["numerator"]), num, delta=tolerance)
                        self.assertAlmostEqual(Decimal(unit["x"]), 100 * num / den, delta=tolerance)

    def test_t01_rules(self):
        for branch, count, percent, beta in [
            ("base", 576, "8.333", "-0.34533"), ("restore-one", 592, "60.714", "-0.29338"),
            ("all", 980, "60.714", "0.56364"), ("user", 980, "31.250", "-0.69218"),
        ]:
            with self.subTest(branch=branch):
                output, tables, _ = execute("t01", branch)
                members = tables["out/membership.csv"]
                self.assertEqual(len(members), 980)
                self.assertEqual(sum(int(r["kept"]) for r in members), count)
                focus, = [r for r in tables["out/product_month.csv"] if r["unit"] == FOCUS]
                self.assertEqual(round(Decimal(focus["x"]), 3), Decimal(percent))
                self.assertEqual(round(coefficients(output)["x"][0], 5), Decimal(beta))
                if branch == "restore-one":
                    self.assertEqual({r["unit"] for r in members if r["rule"] == "all"}, {FOCUS})

    def test_interaction(self):
        coefs = coefficients(execute("t01", "interaction")[0])
        self.assertEqual(tuple(round(v, 6) for v in coefs["x:nc"]),
                         (Decimal("0.001073"), Decimal("0.000909")))
        self.assertEqual(round(coefs["x"][0], 6), Decimal("-0.353750"))
        graph = declaration("interaction")
        self.assertEqual(graph["coefficient"]["term"], "x:nc")
        edge, = [e for e in graph["theory"]["edges"] if e.get("term") == "x:nc"]
        self.assertEqual(edge, {"id": "m-n-exy", "kind": "moderation", "term": "x:nc",
                                "from": "n", "to": "e-x-y"})
        self.assertEqual([(b["flow"], b["relation"]) for b in graph["binds"]
                          if b["theory"] == edge["id"]],
                         [("f-cov", "measured_by"), ("f-nc", "transformed_by"),
                          ("f-est", "estimated_by"), ("f-agg", "measured_by")])
        steps = {n["id"]: n for n in graph["flow"]["nodes"]}
        self.assertEqual(steps["f-est"]["terms"], ["(Intercept)", "x", "a", "x:nc"])
        links = {(e["from"], e["to"]) for e in graph["flow"]["edges"]}
        self.assertTrue({("f-cov", "f-nc"), ("f-nc", "f-sample")} <= links)

    def test_focus_and_export(self):
        records = rows(ROOT / "t01/data/comments.csv")
        focus = [r for r in records if r["unit"] == FOCUS]
        self.assertEqual((len(focus), len({r["account"] for r in focus})), (28, 16))
        groups = defaultdict(list)
        for row in focus:
            groups[row["text"]].append(row)
        largest = max(groups.values(), key=len)
        self.assertEqual((len(largest), len({r["account"] for r in largest})), (17, 5))
        members = execute("t01", "base")[1]["out/membership.csv"]
        group = [r for r in members if r["group"] == FOCUS + "/g01"]
        self.assertCountEqual([r["comment_id"] for r in group], [r["comment_id"] for r in largest])
        self.assertEqual({r["representative"] for r in group}, {"c00638"})
        self.assertEqual([r["comment_id"] for r in group if r["kept"] == "1"], ["c00638"])
        missing = sorted(largest, key=lambda r: int(r["seq"]))[1]
        self.assertEqual(missing["comment_id"], "c00650")
        self.assertEqual(missing["account"], FOCUS + "/u13")
        self.assertEqual(sum(r["account"] == missing["account"] for r in focus), 1)
        export = rows(ROOT / "t01/data/comments_export.csv")
        self.assertEqual(export, [r for r in records if r["comment_id"] != "c00650"])
        self.assertTrue(any(r["unit"] == FOCUS and r["text"] == missing["text"]
                            and r["comment_id"] != "c00650" for r in export))

    def test_missing_map(self):
        base = declaration("base")["levels"]
        levels = declaration("missing-map")["levels"]
        self.assertNotIn("record", levels)
        self.assertEqual(levels, {k: v for k, v in base.items() if k != "record"})

    def test_missing_key(self):
        levels = declaration("missing-key")["levels"]
        record, member = levels["record"], levels["membership"]
        self.assertEqual(record["file"], "evidence/files/data/comments_export.csv")
        records = rows(ROOT / "t01" / record["file"].removeprefix("evidence/files/"))
        members = execute("t01", "missing-key")[1][member["file"].removeprefix("outputs/")]
        raw = Counter(r[record["key"]] for r in records)
        keys = Counter(r[member["key"]] for r in members)
        self.assertEqual(len(raw), len(records))
        self.assertEqual(len(keys), len(members))
        self.assertEqual((len(raw), len(keys)), (979, 980))
        self.assertEqual(keys, raw + Counter({"c00650": 1}))

    def test_v86_membership(self):
        keys = [f"c{i:05d}" for i in range(1, 9)]
        for branch, numerator, denominator in [
            ("merge", [1, 3], [1, 3, 4, 5, 6, 7, 8]),
            ("keep", [1, 2, 3], list(range(1, 9))),
            ("exclude", [3], [3, 4, 5, 6, 7, 8]),
        ]:
            with self.subTest(branch=branch):
                _, tables, _ = execute("v86", branch)
                batch = [r for r in tables["out/membership.csv"] if r["unit"] == "01-2025-03"]
                self.assertCountEqual([r["comment_id"] for r in batch], keys)
                kept = [r for r in batch if r["kept"] == "1"]
                self.assertCountEqual([r["comment_id"] for r in kept],
                                      [keys[i-1] for i in denominator])
                self.assertCountEqual([r["comment_id"] for r in kept if r["in_numerator"] == "1"],
                                      [keys[i-1] for i in numerator])
                unit, = [r for r in tables["out/product_month.csv"] if r["unit"] == "01-2025-03"]
                self.assertEqual(Decimal(unit["numerator"]), len(numerator))
                self.assertEqual(Decimal(unit["denominator"]), len(denominator))
                self.assertAlmostEqual(Decimal(unit["x"]), Decimal(100 * len(numerator)) /
                                       len(denominator), delta=Decimal("1e-9"))


if __name__ == "__main__":
    unittest.main(verbosity=2)
