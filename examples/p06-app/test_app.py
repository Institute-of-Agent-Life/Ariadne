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


def trial_cases():
    # One complete positive control per task. Remove each required check separately.
    for sid, names in {
        "old40": "exited_months two_steps mismatch",
        "rescue": "restored preview executed withdrawn",
        "next-ok": "old_version night independent",
        "retell": "question basis next_step refusal",
        "demo": "tree replacement comparison original retell",
    }.items():
        for key in names.split():
            yield sid, ("checks",key), None, "required checks"
    yield "next-ok", ("checks",), {}, "required checks"
    yield "next-ok", ("answers",), {"target_version":2,"viewed_version":2}, "target_version"
    yield "demo", ("adopted_confirmed_by",), "participant", "adopted_confirmed_by"
    run = json.loads((ROOT/"trials/sessions/rescue/end.json").read_bytes())["checks"]["executed"]
    yield "rescue", ("checks","preview","evidence"), run["evidence"], "evidence kind"
    yield "old40", ("answers","exited_months"), ["2025-01"], "exited_months"
    yield "old40", ("answers","explanation"), "", "two_steps"
    yield "next-ok", ("answers","viewed_version"), 2, "viewed_version"
    yield "next-ok", ("help_requests",), 1, "independent"
    yield "demo", ("retell","unknown"), "", "retell"
    yield "retell", ("retell","basis"), "", "basis"
    yield "old40", ("checks","mismatch","confirmed_by"), "participant", "confirmed_by"
    yield "rescue", ("checks","restored","passed"), False, "restored"
    yield "stop", ("per_criterion",0,"sessions",0,"id"), "next-ok", "decision session"
    yield "incomplete", ("per_criterion",0,"sessions",0,"end_sha256"), "0"*64, "decision session"


def answer_cases():
    yield "old40", ("answers","explanation"), "先改设定，再换样本", "two_steps 答錯"
    yield "demo", ("retell","change"), "没有恢复任何记录", "retell.change 答錯"
    yield "demo", ("retell","number_source"), "问卷", "retell.number_source 答錯"
    yield "demo", ("retell","unknown"), "已确认因果效应", "retell.unknown 答錯"
    yield "demo-partial", ("retell","unknown"), "已确认因果效应", "retell.unknown 答錯"
    for key in ("question","basis","next_step"):
        yield "retell", ("retell",key), "其他文字", key+" 答錯"
    for key in ("viewed_version","target_version"):
        yield "next-ok", ("answers",key), True, key
    yield "next-ok", ("help_requests",), False, "help_requests"
    yield "next-ok", ("external_reminders",), False, "external_reminders"
    yield "stop", ("criteria","version"), True, "decision lock"


def evidence_cases():
    yield "retell","reject","reason","其他理由","refusal 答錯"
    yield "next-wrong","view","viewed_version",None,"viewed_version"
    yield "next-wrong","view","viewed_version",3,"viewed_version"
    yield "next-ok","view","viewed_version",True,"viewed_version"
    yield "next-ok","withdraw","from_version",True,"from_version"
    yield "demo","run","kept",True,"kept"
    yield "rescue","run","version",True,"evidence version"
    yield "next-ok","withdraw","decided_at","2025-09-08T23:30:00-10:00","timestamp"
    yield "next-ok","view","at","2025-09-09T09:11:00+12:00","timestamp"
    yield "next-ok","withdraw","decided_at","2025-09-08T99:99:99Z","timestamp"
    yield "next-ok","withdraw","decided_at","2025-09-08T9:00:00Z","timestamp"
    yield "next-ok","view","at","2025-09-09T09:25:30Z","view binding"
    yield "next-ok","view","at","2025-09-09T09:09:00Z","view binding"


def trial_field_cases():
    feedback = json.loads((ROOT/"trials/adoption/interest.json").read_bytes())["demo_feedback"]
    yield "adoption/interest.json","demo_feedback",dict(feedback,at="2025-02-30T09:00:00Z"),"timestamp"
    yield "adoption/interest.json","demo_feedback",dict(feedback,observed=1),"V321"
    yield "decisions/stop.json","at","2025-09-25T99:00:00Z","timestamp"
    yield "sessions/next-reminder/corrections/v1.json","at","2025-09-26T09:00:60Z","timestamp"
    yield "sessions/next-ok/start.json","criteria_lock",dict(
        version=True,sha256=hashlib.sha256((ROOT/"trials/criteria/v1.json").read_bytes()).hexdigest()),"criteria lock"


def prior_cases():
    yield "data/products.csv", lambda r:r.append(dict(app="a16",in_original="0",score="1")), "15 products"
    yield "data/products.csv", lambda r:r[-1].update(app="a16"), "panel products"
    def august(r):
        return next(x for x in r if x["app"]=="a01" and x["month"]=="2025-08")
    def change_december(r):
        next(x for x in r if x["app"]=="a15" and x["month"]=="2024-12").update(active="999")
    for variant in ("prior-only","with-prior"):
        yield f"variants/{variant}/data/products.csv", lambda r:r.append(dict(app="a16",in_original="0",score="1")), "15 products"
        file = f"variants/{variant}/data/activity.csv"
        yield file, lambda r:r.remove(august(r)), "missing a01-2025-08"
        yield file, lambda r:august(r).update(active="999"), "changed a01-2025-08"
        yield file, lambda r:r.append(dict(app="a15",month="2024-11",active="9")), "extra a15-2024-11"
        yield file, change_december, "changed a15-2024-12"


def trial_result(root):
    # Exercise the trial gate alone so a missed rejection cannot start 82 CLI runs.
    script = """import sys
sys.path.insert(0, sys.argv[1])
import check
try:
    check.check_trials()
except ValueError as exc:
    sys.exit(f'FAIL {exc}')
"""
    return subprocess.run([sys.executable,"-I","-B","-c",script,root],text=True,capture_output=True,timeout=20)


def trial_mutation(root, sid, keys, value):
    path = root/"trials"/("decisions/"+sid+".json" if sid in ("stop","incomplete")
                          else "sessions/"+sid+"/end.json")
    original = path.read_bytes()
    node = data = json.loads(original)
    for key in keys[:-1]:
        node = node[key]
    if value is None:
        del node[keys[-1]]
    else:
        node[keys[-1]] = value
    path.write_text(json.dumps(data))
    return path,original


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
        for folder in [root, *root.glob("variants/*")]:
            if (folder / "scripts").is_dir():
                shutil.rmtree(folder / "scripts")
        invoke(root, "oracle.py")
        invoke(root, "oracle.py", "--write")
        before = (root / "expected.json").read_bytes()
        invoke(root, "oracle.py", "--write")
        self.assertEqual((root / "expected.json").read_bytes(), before)

    def test_expected_values(self):
        root = self.copy()
        path = root/"expected.json"
        before = path.read_bytes()
        for field in ("estimate","keys","reason","n","se","delta"):
            with self.subTest(field=field):
                obj = json.loads(before)
                if field=="estimate":
                    obj["cells"]["with-prior-D"]["estimate"] += 1e-8
                elif field=="keys":
                    obj["samples"]["base"]["B"]["keys"][0]="a16-2025-01"
                elif field=="reason":
                    obj["exits"]["a01-2025-06"]["reason"]="first_month"
                elif field=="n":
                    obj["cells"]["base-A"]["n"]=96.000000001
                elif field=="se":
                    obj["cells"]["base-C"]["se"]["iid"] += 1e-8
                else:
                    obj["deltas"]["sample"] += 1e-10
                path.write_text(json.dumps(obj))
                for script in ("oracle.py","check.py"):
                    invoke(root,script,error="expected.json differs")
                path.write_bytes(before)
                invoke(root,"oracle.py")
        obj = json.loads(before)
        obj["cells"]["base-A"]["estimate"] += 1e-10
        obj["cells"]["base-B"]["se"]["hc1"] += 1e-11
        obj["deltas"]["sample"] += 5e-13
        path.write_text(json.dumps(obj))
        invoke(root,"oracle.py")

    def test_prior_contract(self):
        root = self.copy()
        for file, edit, error in prior_cases():
            with self.subTest(file=file,error=error):
                path = root/file
                original = path.read_bytes()
                try:
                    mutate_csv(path,edit)
                    invoke(root,"oracle.py",error=error)
                finally:
                    path.write_bytes(original)
                invoke(root,"oracle.py")

    def test_required_evidence(self):
        root = self.copy()
        for sid,keys,value,error in (*trial_cases(), *answer_cases()):
            with self.subTest(sid=sid,keys=keys):
                path,original = trial_mutation(root,sid,keys,value)
                try:
                    result = trial_result(root)
                    self.assertEqual(result.returncode,1,result.stdout)
                    self.assertIn("FAIL "+error,result.stderr)
                finally:
                    path.write_bytes(original)
                restored = trial_result(root)
                self.assertEqual(restored.returncode,0,restored.stderr)

    def test_evidence_content(self):
        root = self.copy()
        cases = [
            *evidence_cases(),
            ("old40","audit","mismatch",[], "mismatch"),
            ("rescue","run","kept",0, "restored"),
            ("retell","reject","reason","", "refusal"),
            ("next-ok","withdraw","decided_at","2025-09-09T09:01:00Z", "previous day"),
        ]
        for sid,kind,key,value,error in cases:
            with self.subTest(sid=sid,key=key,value=value):
                p = root/"trials/evidence"/f"{sid}-{kind}.json"
                e = root/"trials/sessions"/sid/"end.json"
                original, end = p.read_bytes(), e.read_bytes()
                try:
                    record = json.loads(original)
                    record[key] = value
                    p.write_text(json.dumps(record))
                    obj = json.loads(end)
                    if sid=="next-wrong" and key=="viewed_version":
                        obj["answers"][key] = value
                    for item in obj["checks"].values():
                        for ref in item["evidence"]:
                            if ref["id"]==record["id"]:
                                ref["sha256"] = hashlib.sha256(p.read_bytes()).hexdigest()
                    e.write_text(json.dumps(obj))
                    result = trial_result(root)
                    self.assertEqual(result.returncode,1,result.stdout)
                    self.assertIn(error,result.stderr)
                finally:
                    p.write_bytes(original)
                    e.write_bytes(end)
                restored = trial_result(root)
                self.assertEqual(restored.returncode,0,restored.stderr)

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

    def test_trial_fields(self):
        root = self.copy()
        for file,field,value,error in trial_field_cases():
            with self.subTest(file=file,field=field,value=value):
                path = root/"trials"/file
                original = path.read_bytes()
                obj = json.loads(original)
                obj[field] = value
                try:
                    path.write_text(json.dumps(obj))
                    result = trial_result(root)
                    self.assertEqual(result.returncode,1,result.stdout)
                    self.assertIn("FAIL "+error,result.stderr)
                finally:
                    path.write_bytes(original)
                restored = trial_result(root)
                self.assertEqual(restored.returncode,0,restored.stderr)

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
