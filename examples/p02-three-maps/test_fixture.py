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


def prepare(study, branch, work):
    config = manifest(study, branch)
    step, = config["steps"]
    argv, = step["pipeline"]
    for entry in config["files"]:
        path = entry["path"]
        (work / path).parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(ROOT / study / path, work / path)
    return step, argv


def products(work, step, output):
    tables = {name: rows(work / name) for name in step["outputs"]}
    return output, tables, (work / "out/sample.csv").read_bytes()


@lru_cache(None)
def execute(study, branch):
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        step, argv = prepare(study, branch, work)
        (work / "out").mkdir()
        output = subprocess.check_output(argv, cwd=work / step["workdir"])
        return products(work, step, output)


def coefficients(output):
    lines = output.decode().splitlines()
    return {term: (Decimal(est), Decimal(se)) for term, est, se in
            (line.split() for line in lines[2:-1])}


class ThreeMaps(unittest.TestCase):
    def test_generated_bytes(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / ROOT.name
            work.mkdir()
            script = work / "generate.py"
            shutil.copyfile(ROOT / script.name, script)
            shutil.copytree(ROOT / "templates", work / "templates")
            for study, branches in CASES.items():
                (work / study).mkdir()
                for branch in branches:
                    for ext in ("manifest", "lineage"):
                        name = f"{branch}.{ext}.json"
                        shutil.copyfile(ROOT / study / name, work / study / name)
            subprocess.run([sys.executable, "-I", str(script)], cwd=tmp, check=True)
            actual = {p.relative_to(work) for p in work.glob("*/data/*.csv")}
            expected = {Path(s, "data", f) for s in CASES for f in ("comments.csv", "units.csv")}
            expected.add(Path("t01/data/comments_export.csv"))
            expected.update([Path("t01/data/batch-2025-07.csv"), Path("v86/data/labels-b.csv")])
            self.assertEqual(actual, expected)
            for study, branches in CASES.items():
                expected.update(Path(study, f) for f in ("levers.json", "scripts/clean.py", "scripts/pipeline.py"))
                expected.update(Path(study, f"{b}.manifest.json") for b in branches)
            expected.add(Path("../p03-bounds/t03.json"))
            for p in expected:
                self.assertEqual((work / p).read_bytes(), (ROOT / p).read_bytes(), str(p))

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


class Levers(unittest.TestCase):
    def run_case(self, study, branch, *args, expected=0):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            step, argv = prepare(study, branch, work)
            inputs = {p for p in work.rglob("*") if p.is_file()}
            # Preview must work without an R executable.
            env = {"PATH": ""} if "--preview" in args else None
            result = subprocess.run([*argv, *args], cwd=work, env=env, capture_output=True)
            self.assertEqual(result.returncode, expected, result.stderr.decode())
            files = {p.relative_to(work).as_posix() for p in work.rglob("*")
                     if p.is_file() and p not in inputs}
            if expected:
                self.assertEqual(files, set())
                self.assertEqual(result.stdout, b"")
                return result.stderr.decode().splitlines()[0]
            if "--preview" in args:
                self.assertEqual(result.stdout, b"preview\n")
                declared = load(ROOT / study / "levers.json")["preview"]["outputs"]
                self.assertCountEqual(declared, step["outputs"])
            self.assertEqual(files, set(step["outputs"]))
            return products(work, step, result.stdout)

    def test_levers(self):
        for study, choices in [("t01", {"text": "text", "all": "all", "user": "user"}),
                               ("v86", {"merge": "text", "keep": "all", "exclude": "exclude"})]:
            spec = load(ROOT / study / "levers.json")
            self.assertEqual(spec["schema"], "ariadne.levers/v1")
            self.assertEqual((spec["study"], spec["stage"], spec["gap_exit"]), (study, 0, 3))
            self.assertEqual(spec["preview"]["append"], ["--preview"])
            levers = {l["id"]: l for l in spec["levers"]}
            enums = levers["dedupe"]
            self.assertEqual(enums["position"], 2)
            self.assertEqual({k: v["argv"] for k, v in enums["values"].items()}, choices)
            for name, rule in choices.items():
                source = declaration("base" if name == "text" else name, study)
                self.assertEqual(enums["values"][name]["rule"], source["rules"][rule])
            for branch in CASES[study]:
                m = manifest(study, branch)
                step, = m["steps"]
                self.assertEqual(step["name"], spec["step"])
                self.assertIn(step["pipeline"][0][enums["position"]], choices.values())
                roles = {f["path"]: f["role"] for f in m["files"]}
                self.assertEqual(roles["levers.json"], "support")
                extra = spec["batch"]["file"] if study == "t01" else "data/labels-b.csv"
                self.assertEqual(roles[extra], "input")
            if study == "v86":
                option = levers["definition"]
                self.assertEqual((option["kind"], option["flag"], option["default"]),
                                 ("option", "--definition", "a"))
                self.assertEqual(option["values"]["b"]["membership_columns"], {"label_state": "label_state"})
            else:
                for key, domain in [("restore", "unit"), ("restore_record", "record"),
                                    ("exclude_product", "product")]:
                    lever = levers[key]
                    self.assertEqual((lever["kind"], lever["domain"], lever["flag"]),
                                     ("set", domain, "--" + key.replace("_", "-")))
                self.assertEqual(levers["restore"]["rule"], "all")

    def test_single_unit_sweep(self):
        output, tables, _ = execute("t01", "base")
        self.assertEqual(coefficients(output)["x"][0], Decimal("-0.345329896000"))
        baseline = tables["out/product_month.csv"]
        self.assertEqual(len(baseline), 48)
        estimates, changed = [], 0
        for row in baseline:
            unit = row["unit"]
            out, result, _ = self.run_case("t01", "base", "--restore", unit)
            changed += result["out/product_month.csv"] != baseline
            estimates.append((coefficients(out)["x"][0], unit))
        self.assertEqual(changed, 42)
        self.assertEqual(min(estimates), (Decimal("-0.346606231067"), "07-2025-06"))
        self.assertEqual(max(estimates), (Decimal("-0.217616347929"), "01-2025-05"))
        self.assertTrue(all(x < 0 for x, _ in estimates))

    def checked_members(self, base, result):
        before = base["out/membership.csv"]
        after = result["out/membership.csv"]
        old_keys = [r["comment_id"] for r in before]
        new_keys = [r["comment_id"] for r in after]
        self.assertCountEqual(new_keys, old_keys)
        for keys in (old_keys, new_keys):
            self.assertEqual(len(keys), len(set(keys)))
            self.assertEqual(len(keys), 980)
        return dict(zip(old_keys, before)), dict(zip(new_keys, after))

    def test_restore_record(self):
        base = execute("t01", "base")[1]
        args = ("--restore-record", "c00650")
        _, result, sample = self.run_case("t01", "base", *args)
        _, preview, preview_sample = self.run_case("t01", "base", *args, "--preview")
        self.assertEqual((preview, preview_sample), (result, sample))
        for tables, count, ratio in [(base, 576, ("1", "12")), (result, 577, ("2", "13"))]:
            focus, = [r for r in tables["out/product_month.csv"] if r["unit"] == FOCUS]
            self.assertEqual((focus["numerator"], focus["denominator"]), ratio)
            self.assertEqual(sum(int(r["kept"]) for r in tables["out/membership.csv"]), count)
        old, new = self.checked_members(base, result)
        self.assertEqual(new.keys(), old.keys())
        self.assertEqual([k for k in new if old[k] != new[k]], ["c00650"])
        self.assertEqual(new["c00638"]["kept"], "1")
        r = new["c00650"]
        self.assertEqual((r["rule"], r["kept"], r["weight"], r["reason_code"]),
                         ("text", "1", "1", "exception_restore"))
        self.assertRegex(r["reason"], "恢[复復]")
        self.assertNotEqual(r["reason"], old["c00650"]["reason"])

    def test_class_and_existing_restore(self):
        units = [f"08-2025-0{m}" for m in range(3, 7)]
        args = [arg for unit in units for arg in ("--restore", unit)]
        out, tables, _ = self.run_case("t01", "base", *args)
        members = tables["out/membership.csv"]
        self.assertEqual(sum(int(r["kept"]) for r in members), 624)
        self.assertEqual(coefficients(out)["x"][0], Decimal("-0.211353936377"))
        old, new = self.checked_members(execute("t01", "base")[1], tables)
        changed = [key for key in old if old[key] != new[key]]
        for key in changed:
            self.assertEqual(new[key]["unit"], old[key]["unit"], key)
        self.assertEqual({new[key]["unit"] for key in changed}, set(units))
        _, result, _ = self.run_case("t01", "restore-one", "--restore", "01-2025-05")
        restored = result["out/membership.csv"]
        self.assertEqual(sum(int(r["kept"]) for r in restored), 613)
        self.assertEqual({r["unit"] for r in restored if r["rule"] == "all"}, {FOCUS, "01-2025-05"})

    def test_repeat_flags(self):
        _, tables, _ = self.run_case("t01", "base", "--preview",
                                     "--restore-record", "c00650", "--restore-record", "c00651",
                                     "--exclude-product", "01", "--exclude-product", "02")
        members = tables["out/membership.csv"]
        self.assertEqual({r["comment_id"] for r in members if r["reason_code"] == "exception_restore"},
                         {"c00650", "c00651"})
        self.assertEqual([s for s in execute("t01", "base")[1]["out/sample.csv"]
                          if not s["unit"].startswith(("01-", "02-"))], tables["out/sample.csv"])

    def test_exclude_product(self):
        base = execute("t01", "base")[1]
        out, result, _ = self.run_case("t01", "base", "--exclude-product", "08")
        removed = {f"08-2025-0{m}" for m in range(3, 7)}
        self.assertEqual(out.split()[1], b"44")
        self.assertEqual({u["unit"] for u in result["out/product_month.csv"] if u["in_sample"] == "0"}, removed)
        self.assertEqual(result["out/sample.csv"], [s for s in base["out/sample.csv"] if s["unit"] not in removed])
        self.assertEqual(result["out/membership.csv"], base["out/membership.csv"])

    def test_batch_preview(self):
        batch = load(ROOT / "t01/levers.json")["batch"]
        units = {f"{i:02d}-2025-07" for i in range(1, 13)}
        self.assertEqual(set(batch["units"]), units)
        args = (batch["flag"], batch["file"])
        self.run_case("t01", "base", *args, expected=2)
        data = rows(ROOT / "t01" / batch["file"])
        first = {}
        for r in sorted(data, key=lambda r: int(r["seq"])):
            self.assertIn("synthetic", r["source_batch"])
            key = (r["unit"], r["text"])
            first.setdefault(key, r["comment_id"])
        retained = set(first.values())
        self.assertLess(len(retained), len(data))
        for changes in [(), ("--restore", FOCUS), ("--restore-record", "c00650")]:
            _, result, _ = self.run_case("t01", "base", *changes, *args, "--preview")
            self.assertEqual(len(result["out/sample.csv"]), 60)
            self.assertEqual({r["unit"] for r in result["out/sample.csv"] if r["unit"] in units}, units)
            members = [r for r in result["out/membership.csv"] if r["unit"] in units]
            self.assertCountEqual([r["comment_id"] for r in members], [r["comment_id"] for r in data])
            self.assertEqual({r["rule"] for r in members}, {"text"})
            self.assertEqual({r["comment_id"] for r in members if r["kept"] == "1"}, retained)
            if not changes:
                baseline = members
            else:
                self.assertEqual(members, baseline)

    def test_definition_a(self):
        for branch in CASES["v86"]:
            default = execute("v86", branch)
            self.assertNotIn("label_state", default[1]["out/membership.csv"][0])
            with tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                step, argv = prepare("v86", branch, work)
                self.assertEqual(subprocess.check_output(argv, cwd=work), default[0])
                before = {name: (work / name).read_bytes() for name in step["outputs"]}
                for name in before:
                    (work / name).unlink()
                output = subprocess.check_output([*argv, "--definition", "a"], cwd=work)
                self.assertEqual(output, default[0])
                self.assertEqual({name: (work / name).read_bytes() for name in step["outputs"]}, before)

    def test_definition_b(self):
        labels = rows(ROOT / "v86/data/labels-b.csv")
        comments = rows(ROOT / "v86/data/comments.csv")
        original = {r["comment_id"]: r["label"] for r in comments}
        self.assertEqual(len(original), len(comments))
        self.assertEqual(len(original), 41)
        self.assertEqual(list(labels[0]), ["comment_id", "label_b", "basis", "label_version"])
        self.assertCountEqual([r["comment_id"] for r in labels], list(original))
        self.assertTrue(all(r["label_version"] == "v86/b1" and r["basis"] for r in labels))
        self.assertEqual({r["comment_id"]: r["label_b"] for r in labels
                          if original[r["comment_id"]] != r["label_b"]},
                         {"c00002": "undetermined", "c00003": "0"})
        _, result, sample = self.run_case("v86", "merge", "--definition", "b")
        self.assertEqual(self.run_case("v86", "merge", "--definition", "b", "--preview")[1:],
                         (result, sample))
        members = result["out/membership.csv"]
        self.assertCountEqual([r["comment_id"] for r in members], list(original))
        self.assertEqual({r["label_version"] for r in members}, {"v86/b1"})
        pending, = [r for r in members if r["comment_id"] == "c00002"]
        self.assertEqual((pending["label_state"], pending["kept"], pending["in_numerator"]),
                         ("undetermined", "0", "0"))
        for r in members:
            if r["comment_id"] != "c00002":
                self.assertEqual(r["label_state"], "determined")
        kept = [r for r in members if r["unit"] == "01-2025-03" and r["kept"] == "1"]
        self.assertCountEqual([r["comment_id"] for r in kept], [f"c{i:05d}" for i in (1, 3, 4, 5, 6, 7, 8)])
        self.assertEqual([r["comment_id"] for r in kept if r["in_numerator"] == "1"], ["c00001"])
        focus, = [r for r in result["out/product_month.csv"] if r["unit"] == "01-2025-03"]
        self.assertEqual((focus["numerator"], focus["denominator"]), ("1", "7"))

    def test_definition_gap(self):
        for flags in [(), ("--preview",)]:
            reason = self.run_case("v86", "keep", "--definition", "b", *flags, expected=3)
            self.assertEqual(reason, "缺依據：c00002 在定義 b 下未定")


if __name__ == "__main__":
    unittest.main(verbosity=2)
