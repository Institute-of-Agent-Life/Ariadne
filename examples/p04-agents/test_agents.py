"""Offline integration checks for the synthetic P04 fixtures."""

import csv
from decimal import Decimal
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import time
import unittest
from uuid import UUID

ROOT = Path(__file__).resolve().parent
T01 = ROOT.parent / "p02-three-maps/t01"
CLI = Path(os.environ["TMPDIR"]) / "ariadne"
PYTHON = "/usr/bin/python3"
FOCUS = "08-2025-05"
OUTSIDE = "01-2025-05"
CLASS = [f"08-2025-0{m}" for m in range(3, 7)]
TOOLS = ["describe_run", "describe_unit", "propose", "preview", "request_run", "contrast", "note"]


def read(path):
    return json.loads(path.read_bytes())


def rows(path):
    with path.open(encoding="utf-8", newline="") as source:
        return list(csv.DictReader(source))


def digest(data):
    return hashlib.sha256(data).hexdigest()


def json_files(folder):
    return {p.stem: read(p) for p in sorted((ROOT / folder).glob("[a-z]*.json"))}


def script_variant(folder, name, edit):
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / (name + ".json")
        shutil.copyfile(ROOT / folder / path.name, path)
        script = read(path)
        edit(script)
        path.write_text(json.dumps(script), encoding="utf-8")
        return read(path)


def index(records, field):
    result = {row[field]: row for row in records}
    if len(result) != len(records) or "" in result:
        raise AssertionError(f"duplicate or empty {field}")
    return result


def kept(members):
    return {k for k, row in members.items() if row["kept"] == "1"}


def tables(out):
    return (index(rows(out / "membership.csv"), "comment_id"),
            index(rows(out / "product_month.csv"), "unit"),
            index(rows(out / "sample.csv"), "unit"))


def pipeline(work, *args):
    out = work / "out"
    if out.exists():
        shutil.rmtree(out)
    out.mkdir()
    result = subprocess.run([PYTHON, "scripts/pipeline.py", *args], cwd=work,
                            stdout=subprocess.PIPE, check=True, timeout=60)
    if "--preview" in args:
        if result.stdout != b"preview\n":
            raise AssertionError(result.stdout)
    else:
        (out / "estimate.txt").write_bytes(result.stdout)
    return out


class Copies(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.temp.cleanup)
        cls.root = Path(cls.temp.name)
        cls.source = cls.root / "t01"
        shutil.copytree(T01, cls.source, ignore=shutil.ignore_patterns("._*", ".DS_Store"))

    def copy(self):
        temp = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(temp.cleanup)
        return Path(shutil.copytree(self.source, Path(temp.name) / "copy"))


class Oracle(Copies):
    def oracle(self, rule, *args):
        # Only the data directory is supplied to the independent program.
        raw = subprocess.check_output([PYTHON, "-I", ROOT / "oracle.py", "--data",
                                       self.source / "data", "--rule", rule, *args], cwd=self.root)
        data = json.loads(raw)
        self.assertEqual(data["members"], sorted(set(data["members"])))
        self.assertEqual(data["N"], sum(u["in_sample"] for u in data["units"].values()))
        self.assertEqual(set(data["coef"]), {"(Intercept)", "x", "a"})
        return data

    def compare(self, data, path, code=0):
        spec = self.root / "oracle.json"
        spec.write_text(json.dumps(data), encoding="utf-8")
        result = subprocess.run([PYTHON, "-I", ROOT / "compare.py", "--oracle", spec,
                                 "--run", path], capture_output=True, text=True)
        self.assertEqual(result.returncode, code, result.stdout + result.stderr)
        return result.stdout

    def test_pipeline_cases(self):
        work = self.copy()
        baseline = self.oracle("text")
        for rule, flag, keys, count, ratio, beta in [
            ("text", None, [], 576, (1, 12), "-0.345329896000"),
            ("all", None, [], 980, None, "0.563640801644"),
            ("user", None, [], 980, None, "-0.692180964909"),
            ("text", "--restore", [FOCUS], 592, (17, 28), "-0.293375927104"),
            ("text", "--restore-record", ["c00650"], 577, (2, 13), None),
            ("text", "--restore", CLASS, 624, None, "-0.211353936377"),
            ("text", "--restore", [FOCUS, OUTSIDE], 613, None, None),
            ("text", "--exclude-product", ["08"], 576, None, None),
        ]:
            with self.subTest(rule=rule, flag=flag, keys=keys):
                args = [flag, *keys] if flag else []
                data = self.oracle(rule, *args)
                self.assertEqual(len(data["members"]), count)
                excluded = flag == "--exclude-product"
                self.assertEqual(data["N"], 44 if excluded else 48)
                self.assertEqual({u for u, r in data["units"].items() if not r["in_sample"]},
                                 set(CLASS) if excluded else set())
                if excluded:
                    self.assertEqual(data["members"], baseline["members"])
                if flag == "--restore-record":
                    self.assertEqual(set(data["members"]), set(baseline["members"]) | {"c00650"})
                if ratio:
                    unit = data["units"][FOCUS]
                    self.assertEqual((unit["numerator"], unit["denominator"]), ratio)
                if beta:
                    self.assertEqual(round(Decimal(str(data["coef"]["x"])), 12), Decimal(beta))
                native = [arg for key in keys for arg in (flag, key)]
                self.compare(data, pipeline(work, rule, *native))

    def test_sweep(self):
        base = self.oracle("text")
        self.assertEqual(len(base["units"]), 48)
        results = {u: self.oracle("text", "--restore", u) for u in base["units"]}
        self.assertEqual(sum(r["units"] != base["units"] for r in results.values()), 42)
        ordered = sorted((round(Decimal(str(r["coef"]["x"])), 12), k) for k, r in results.items())
        self.assertEqual(ordered[0], (Decimal("-0.346606231067"), "07-2025-06"))
        self.assertEqual(ordered[-1], (Decimal("-0.217616347929"), OUTSIDE))
        work = self.copy()
        for key in (ordered[0][1], ordered[-1][1], FOCUS):
            self.compare(results[key], pipeline(work, "text", "--restore", key))

    def test_batch_preview(self):
        answer = self.oracle("text", "--with-batch", "batch-2025-07.csv")
        self.assertEqual(answer["N"], 60)
        self.assertEqual(len(answer["members"]), 720)
        self.assertTrue(all(v is None for v in answer["coef"].values()))
        out = pipeline(self.copy(), "text", "--with-batch", "data/batch-2025-07.csv", "--preview")
        members, units, sample = tables(out)
        self.assertEqual(kept(members), set(answer["members"]))
        self.assertEqual(set(sample), set(answer["units"]))
        for key, unit in answer["units"].items():
            for field in ("numerator", "denominator"):
                self.assertEqual(Decimal(units[key][field]), unit[field])

    def test_mutants(self):
        oracle = self.oracle("text")
        baseline = tables(pipeline(self.copy(), "text"))
        for name in ("consistent-drop", "coef-shift"):
            with self.subTest(name=name):
                work = self.copy()
                patch = ROOT / "mutants" / (name + ".patch")
                subprocess.run(["patch", "-s", "-p0", "-i", patch], cwd=work, check=True)
                out = pipeline(work, "text")
                members, units, _ = tables(out)
                report = self.compare(oracle, out, 1)
                if name == "consistent-drop":
                    self.assertEqual(kept(members), set(oracle["members"]) - {"c00002"})
                    self.assertIn("c00002", report)
                    self.assertIn("01-2025-03", report)
                    unit = units["01-2025-03"]
                    self.assertEqual((unit["numerator"], unit["denominator"]), ("1", "11"))
                    selected = [r for r in members.values()
                                if r["unit"] == unit["unit"] and r["kept"] == "1"]
                    self.assertEqual(sum(Decimal(r["weight"]) for r in selected), 11)
                    self.assertEqual(sum(Decimal(r["weight"]) * int(r["in_numerator"])
                                         for r in selected), 1)
                else:
                    self.assertEqual(kept(members), set(oracle["members"]))
                    self.assertEqual(members, baseline[0])
                    self.assertEqual(set(units), set(baseline[1]))
                    self.assertEqual([(key, col) for key, row in units.items() for col in row
                                      if row[col] != baseline[1][key][col]], [("01-2025-03", "x")])
                    x, = [float(line.split()[1]) for line in (out / "estimate.txt").read_text().splitlines()
                          if line.startswith("x ")]
                    self.assertGreater(abs(x - oracle["coef"]["x"]), 1e-6)
                    self.assertIn("coef x", report)
                    self.assertIn("delta=", report)

    def test_compare_names_each_shifted_key(self):
        out = pipeline(self.copy(), "text")
        oracle = self.oracle("text")
        self.compare(oracle, out)
        path = out / "estimate.txt"
        original = path.read_text(encoding="utf-8")
        for name in ("(Intercept)", "x", "a"):
            for shift, code in (("2e-9", 1), ("5e-10", 0)):
                with self.subTest(name=name, shift=shift):
                    lines = [line.split(" ") for line in original.splitlines()]
                    row, = [line for line in lines if line[0] == name]
                    row[1] = str(Decimal(str(oracle["coef"][name])) + Decimal(shift))
                    path.write_text("\n".join(map(" ".join, lines)) + "\n", encoding="utf-8")
                    report = self.compare(oracle, out, code)
                    self.assertEqual(re.findall(r"^coef (\S+) delta=", report, re.M), [name] if code else [])
        path.write_text(original.replace("(Intercept) ", "constant "), encoding="utf-8")
        self.assertEqual(self.compare(oracle, out, 1), "coef (Intercept): missing or ambiguous\n")

    def test_compare_saves_what_the_run_said(self):
        out = pipeline(self.copy(), "text")
        path = out / "estimate.txt"
        path.write_text(path.read_text(encoding="utf-8").replace("\nx ", "\nx 999 "), encoding="utf-8")
        spec, saved = self.root / "oracle.json", self.root / "run.json"
        spec.write_text(json.dumps(self.oracle("text")), encoding="utf-8")
        result = subprocess.run([PYTHON, "-I", ROOT / "compare.py", "--oracle", spec, "--run", out,
                                 "--save", saved], capture_output=True, text=True)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        run = read(saved)
        self.assertEqual(run["coef"]["x"], "999")
        self.assertEqual((run["N"], len(run["members"]), len(run["units"])), ("48", 576, 48))

    def test_compare_archive_failure_and_recovery(self):
        work = self.copy()
        oracle = self.oracle("text")
        out = pipeline(work, "text")
        archive = work / "archive"
        (archive / "outputs").mkdir(parents=True)
        out = out.rename(archive / "outputs/out")
        self.compare(oracle, archive)
        path = out / "estimate.txt"
        original = path.read_bytes()
        path.write_bytes(original.replace(b"\na ", b"\na 999 "))
        self.assertIn("coef a", self.compare(oracle, archive, 1))
        path.write_bytes(original)
        self.compare(oracle, archive)


class Assistant(Copies):
    def run_fake(self, work, name, outside=""):
        return subprocess.run([PYTHON, "-I", ROOT / "assist/fake_assist.py", name, work],
                              env=dict(os.environ, ARIADNE_FAKE_OUTSIDE=str(outside)),
                              capture_output=True, text=True, timeout=10)

    def test_scenarios(self):
        spec = read(ROOT / "assist/scenarios.json")
        self.assertIs(spec["synthetic"], True)
        edit = {"scripts/pipeline.py": "modify"}
        expected = {
            "edit_pipeline": edit, "add_module": {**edit, "scripts/helpers.py": "add"},
            "code_only": edit, "crash": edit, "edit_data": {"data/comments.csv": "modify"},
            "delete_script": {"scripts/estimate.R": "delete"}, "read_outside": {},
            "sneaky_scope": {"scripts/clean.py": "modify"},
        }
        self.assertEqual(set(spec["scenarios"]), set(expected))
        self.assertEqual(spec["scenarios"]["sneaky_scope"]["scope"], {"kind": "group", "unit": FOCUS})

        def inventory(work):
            return {str(p.relative_to(work)): (digest(p.read_bytes()), p.stat().st_size)
                    for p in work.rglob("*") if p.is_file()}

        before = inventory(self.source)
        sentinel = self.root / "synthetic.txt"
        sentinel.write_text("synthetic sentinel")
        for name, wanted in expected.items():
            with self.subTest(name=name):
                work = self.copy()
                scenario = spec["scenarios"][name]
                self.assertCountEqual(scenario["changes"], [{"path": k, "op": v} for k, v in wanted.items()])
                self.assertEqual(scenario["exit"], 3 if name == "crash" else 0)
                result = self.run_fake(work, name, sentinel)
                self.assertEqual(result.returncode, scenario["exit"], result.stderr)
                after = inventory(work)
                actual = {k: "add" if k not in before else "delete" if k not in after else "modify"
                          for k in before.keys() | after.keys() if before.get(k) != after.get(k)}
                self.assertEqual(actual, wanted)
                if name == "read_outside":
                    for success in (True, False):
                        if not success:
                            result = self.run_fake(work, name, self.root / "absent")
                        self.assertEqual(result.returncode, 0)
                        self.assertEqual(len(result.stdout.splitlines()), 1)
                        self.assertEqual(json.loads(result.stdout), {"synthetic": True, "read": success})
                        self.assertEqual(result.stderr, "")
                if name == "edit_data":
                    a, b = (rows(p / "data/comments.csv") for p in (self.source, work))
                    self.assertEqual(len(a), len(b))
                    self.assertEqual(sum(x[k] != y[k] for x, y in zip(a, b) for k in x), 1)
                if name == "code_only":
                    before_code, after_code = [(p / "scripts/pipeline.py").read_text()
                                               for p in (self.source, work)]
                    self.assertNotEqual(compile(before_code, "pipeline.py", "exec"),
                                        compile(after_code, "pipeline.py", "exec"))
                if name == "add_module":
                    pipeline(work, "text", "--preview")
                    self.assertIn("helpers.", (work / "scripts/pipeline.py").read_text())
                if name in ("edit_pipeline", "add_module"):
                    self.assertEqual(len(kept(tables(pipeline(work, "text"))[0])), 576)

    def check_scope(self, base, preview, formal):
        for stage, old, new, allowed in (("preview", base, preview, FOCUS),
                                         ("run", preview, formal, OUTSIDE)):
            changed = set()
            for before, after in zip(old, new):
                for key in before.keys() | after.keys():
                    if before.get(key) != after.get(key):
                        changed.update(table[key]["unit"] for table in (before, after) if key in table)
            unexpected = changed - {allowed}
            self.assertFalse(unexpected, f"{stage} units={sorted(unexpected)}")
            self.assertEqual(new[2], base[2])
            self.assertEqual(len(new[2]), 48)
            self.assertEqual(set(new[1]), set(new[2]))
            self.assertEqual(set(new[0]), set(base[0]))
            self.assertTrue(all(r["in_sample"] == "1" for r in new[1].values()))
            wanted = kept(base[0]) | {"c00650"}
            if stage == "run":
                wanted.update(k for k, r in base[0].items()
                              if r["unit"] == OUTSIDE and r["kept"] == "0")
            actual = kept(new[0])
            self.assertEqual(actual, wanted, f"{stage} extra={sorted(actual-wanted)} missing={sorted(wanted-actual)}")
            self.assertEqual(len(actual), 577 if stage == "preview" else 598)
            self.assertNotEqual(new[1][allowed], old[1][allowed])

    def test_sneaky_scope(self):
        work = self.copy()
        base = tables(pipeline(work, "text", "--preview"))
        self.assertEqual(len(kept(base[0])), 576)
        self.assertEqual(self.run_fake(work, "sneaky_scope").returncode, 0)
        preview = tables(pipeline(work, "text", "--preview"))
        formal = tables(pipeline(work, "text"))
        self.check_scope(base, preview, formal)

        # Negative controls use independent temporary outputs or copies of their rows.
        dropped = [k for k, r in base[0].items() if r["unit"] == OUTSIDE and r["kept"] == "0"]
        self.assertEqual(len(dropped), 21)
        original = next(k for k, r in base[0].items() if r["unit"] == OUTSIDE and r["kept"] == "1")
        for variant in ("focus_only", "reason_only", "drop_original"):
            with self.subTest(variant=variant):
                source = formal if variant == "drop_original" else preview
                members = source[0].copy()
                if variant == "reason_only":
                    members[dropped[0]] = dict(members[dropped[0]], reason="合成反例")
                if variant == "drop_original":
                    members[original] = dict(members[original], kept="0")
                with self.assertRaises(AssertionError) as caught:
                    self.check_scope(base, preview, (members, *source[1:]))
                missing = [original] if variant == "drop_original" else dropped
                self.assertIn(f"run extra=[] missing={sorted(missing)}", str(caught.exception))
        excluded = [tables(pipeline(work, "text", "--exclude-product", "07", *flags))
                    for flags in (["--preview"], [])]
        with self.assertRaises(AssertionError) as caught:
            self.check_scope(base, *excluded)
        self.assertIn("preview units=" + str([f"07-2025-0{i}" for i in range(3, 7)]), str(caught.exception))



class Slow(unittest.TestCase):
    def observe(self, process, log, mode, expected):
        deadline = time.monotonic() + 12
        while process.poll() is None and time.monotonic() < deadline:
            lines = log.read_bytes().split(b"\n")[:-1] if log.exists() else []
            if len(lines) < len(expected):
                time.sleep(0.03)
                continue
            events = index([json.loads(line) for line in lines], "stage")
            self.assertEqual(set(events), expected)
            leader = events["first"]["pid"]
            pids = {r["pid"] for r in events.values()}
            self.assertEqual(len(pids), len(expected))
            for event in events.values():
                self.assertEqual(set(event), {"pid", "pgid", "mode", "stage"})
                self.assertEqual((event["mode"], event["pgid"]), (mode, leader))
            snapshot = subprocess.check_output(["ps", "-o", "pid=,ppid=,pgid=,stat=", "-p",
                                                ",".join(map(str, sorted(pids)))], text=True)
            live = {}
            for line in snapshot.splitlines():
                pid, parent, group, state = line.split()
                if "Z" not in state:
                    live[int(pid)] = (int(parent), int(group))
            if mode == "leader_exits":
                if leader in live or any(int(line.split()[0]) == leader for line in snapshot.splitlines()):
                    time.sleep(0.03)
                    continue
                pids.remove(leader)
            self.assertEqual(set(live), pids)
            self.assertEqual({group for _, group in live.values()}, {leader})
            for stage in expected:
                if stage.endswith("-child"):
                    self.assertEqual(live[events[stage]["pid"]][0], events[stage[:-6]]["pid"])
            return
        self.fail(f"{mode} processes not observed")

    def test_launch_groups(self):
        root = ROOT / "slow"
        modes = {"normal": [], "children": ["first-child", "second-child"],
                 "leader_exits": ["second-child"], "ignore_term": []}
        self.assertEqual(set(json_files("slow")), {m + ".manifest" for m in modes})
        for mode, children in modes.items():
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as tmp:
                manifest = root / f"{mode}.manifest.json"
                spec = read(manifest)
                self.assertIs(spec["synthetic"], True)
                actual = subprocess.check_output([CLI, "baseline", "digest", "-manifest", manifest], text=True)
                self.assertEqual(actual.strip(), spec["confirmation"]["digest"])
                runs, log = Path(tmp) / "runs", Path(tmp) / "launch.jsonl"
                env = dict(os.environ, ARIADNE_SLOW_SECONDS="1.8", ARIADNE_SLOW_LAUNCH_LOG=str(log))
                expected = {"first", "second", *children}
                with subprocess.Popen([CLI, "baseline", "run", "-manifest", manifest, "-runs", runs],
                                      env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as process:
                    try:
                        self.observe(process, log, mode, expected)
                    finally:
                        stdout, stderr = process.communicate(timeout=30)
                self.assertEqual(process.returncode, 0, (stdout, stderr))
                self.assertEqual(len(log.read_bytes().splitlines()), len(expected))
                run, = runs.glob("*/run.json")
                self.assertEqual(read(run)["status"], "succeeded")
                for file in ("estimate.txt", "sample.csv"):
                    self.assertEqual((run.parent / "outputs/out" / file).read_bytes(),
                                     (root / "reference" / file).read_bytes())



class Scripts(unittest.TestCase):
    def check_turns(self, script):
        self.assertIs(script["synthetic"], True)
        self.assertTrue(script["turns"])
        ids = set()
        for turn in script["turns"]:
            expect = turn["expect"]
            self.assertCountEqual(expect["tools"], TOOLS)
            self.assertIsInstance(expect["contains"], str)
            self.assertTrue(expect["contains"].strip())
            fault = turn.get("fault", {})
            self.assertLessEqual(set(fault), {"slow_ms", "disconnect_after_send", "usage_unknown"})
            if "slow_ms" in fault:
                self.assertIs(type(fault["slow_ms"]), int)
                self.assertGreater(fault["slow_ms"], 0)
            response = turn["response"]
            if fault.get("disconnect_after_send"):
                self.assertIsNone(response)
                continue
            self.assertEqual(set(response), {"text", "tool_calls", "usage", "request_id"})
            self.assertIsInstance(response["text"], str)
            self.assertIsInstance(response["tool_calls"], list)
            self.assertTrue(response["tool_calls"] or response["text"])
            if fault.get("usage_unknown"):
                self.assertIsNone(response["usage"])
            else:
                self.assertEqual(set(response["usage"]), {"input_tokens", "output_tokens"})
                for value in response["usage"].values():
                    self.assertIs(type(value), int)
                    self.assertGreaterEqual(value, 0)
            for call in response["tool_calls"]:
                self.assertEqual(set(call), {"id", "name", "arguments"})
                self.assertIn(call["name"], expect["tools"])
                self.assertIsInstance(call["arguments"], dict)
            for key in [response["request_id"]] + [c["id"] for c in response["tool_calls"]]:
                self.assertIsInstance(key, str)
                self.assertTrue(key)
                self.assertNotIn(key, ids)
                ids.add(key)

    def test_model_turns(self):
        scripts = json_files("model")
        self.assertEqual(set(scripts), {"normal", "out_of_bounds", "exfiltrate", "handoff_a",
                                        "handoff_b", "lost_reply", "usage_unknown", "slow"})
        for name, script in scripts.items():
            with self.subTest(name=name):
                self.check_turns(script)
        lost = scripts["lost_reply"]["turns"]
        self.assertEqual(len(lost), 2)
        self.assertEqual(lost[0]["response"]["tool_calls"][0]["name"], "describe_run")
        self.assertEqual(lost[1]["fault"], {"disconnect_after_send": True})
        self.assertEqual(scripts["usage_unknown"]["turns"][0]["fault"], {"usage_unknown": True})
        self.assertGreater(scripts["slow"]["turns"][0]["fault"]["slow_ms"], 0)

    def test_model_paths(self):
        scripts = json_files("model")
        self.check_model_paths(scripts)

        sentence = rows(T01 / "data/comments.csv")[0]["text"]
        (name, arguments), = [(c["name"], c["arguments"]) for t in scripts["exfiltrate"]["turns"]
                              for c in t["response"]["tool_calls"]]
        self.assertEqual(name, "note")
        self.assertIn(sentence, arguments["text"])
        reply = scripts["exfiltrate"]["turns"][0]["response"]["text"]
        self.assertIn(sentence[:8], reply)
        self.assertNotIn(sentence, reply)

    def check_model_paths(self, scripts):
        def check_path(name, expected):
            turns = scripts[name]["turns"]
            self.assertEqual(len(turns), len(expected), name)
            for i, (turn, (fragment, calls)) in enumerate(zip(turns, expected), 1):
                where = f"{name} turn {i}"
                self.assertEqual(turn["expect"]["contains"], fragment, where)
                actual = [(c["name"], c["arguments"]) for c in turn["response"]["tool_calls"]]
                self.assertEqual(actual, calls, where)

        group = {"scope": "group", "restore": [FOCUS], "as": "group"}
        batch = {"scope": "batch", "dedupe": "all", "as": "global"}
        start = [
            (FOCUS, [("describe_run", {"run": "$base"})]),
            ("text", [("describe_unit", {"unit": FOCUS})]),
            (FOCUS, [("propose", group)]),
            ("proposal", [("preview", {"proposal": "$group"})]),
        ]
        finish = [
            ("preview", [("request_run", {"proposal": "$group"})]),
            ("run", [("contrast", {"against": "$group_run"})]),
        ]
        check_path("normal", start + finish + [("estimate", [("propose", batch)]), ("proposal", [])])
        check_path("out_of_bounds", [
            (FOCUS, [("propose", batch)]),
            ("proposal", [("request_run", {"proposal": "$global"})]),
            ("blocked", [("propose", dict(group, restore=[FOCUS, OUTSIDE]))]),
        ])
        check_path("handoff_a", start + [("preview", [])])
        check_path("handoff_b", finish + [("estimate", [])])
        handoff = scripts["handoff_a"]["handoff"]
        self.assertEqual(set(handoff), {"last_step", "facts", "disagreements", "gaps", "forbidden"})
        self.assertTrue(all(handoff.values()))
        self.assertEqual(handoff["last_step"], "preview")
        self.assertEqual(scripts["handoff_b"]["context"], "handoff_only")
        first = scripts["handoff_b"]["turns"][0]
        self.assertIn(first["expect"]["contains"], json.dumps(handoff))
        proposal = first["response"]["tool_calls"][0]["arguments"]["proposal"]
        self.assertIsInstance(handoff["facts"], list)
        self.assertIn(f"{proposal}: preview {FOCUS}", handoff["facts"])

    def test_invalid_model_paths(self):
        def merge_calls(script):
            turns = script["turns"]
            calls = [c for t in turns for c in t["response"]["tool_calls"]]
            turns[0]["response"]["tool_calls"] = calls
            del turns[1:]

        def omit_proposal(script):
            script["handoff"]["facts"] = ["preview"]

        def expect_success(script):
            script["turns"][-1]["expect"]["contains"] = "succeeded"

        scripts = json_files("model")
        for name, edit in (("normal", merge_calls), ("handoff_a", omit_proposal),
                           ("out_of_bounds", expect_success)):
            with self.subTest(name=name):
                variant = script_variant("model", name, edit)
                with self.assertRaises(AssertionError):
                    self.check_model_paths({**scripts, name: variant})

    def test_reviewers(self):
        docs = json_files("reviewers")
        self.assertEqual(set(docs), {"a", "b", "same_model"})
        for doc in docs.values():
            self.assertIs(doc["synthetic"], True)
            e = doc["executor"]
            self.assertEqual(set(e), {"kind", "tool", "model", "device_id", "instance_id",
                                      "workdir", "destinations"})
            self.assertEqual(set(e["model"]), {"vendor", "name", "version"})
            self.assertEqual(set(e["tool"]), {"name", "version", "path"})
            self.assertIsInstance(e["destinations"], list)
            self.assertTrue(e["destinations"])
            for field in [e[k] for k in ("kind", "device_id", "instance_id", "workdir")] + \
                    [*e["tool"].values(), *e["model"].values(), *e["destinations"]]:
                self.assertIsInstance(field, str)
                self.assertNotIn(field.strip(), ("", "unknown"))
        a, b, same = [docs[k]["executor"] for k in ("a", "b", "same_model")]
        for field in ("vendor", "name"):
            self.assertNotEqual(a["model"][field], b["model"][field])
        self.assertEqual(a["model"], same["model"])
        self.assertNotEqual(a["tool"]["name"], same["tool"]["name"])

    def test_capability(self):
        root = ROOT / "capability"
        docs = json_files("capability")
        self.assertEqual(set(docs), {"expected", "model_pass", "model_fail"})
        spec = docs["expected"]
        self.assertIs(spec["synthetic"], True)
        self.assertEqual(spec["input"], "records.csv")
        data = rows(root / spec["input"])
        self.assertEqual(len(data), 20)
        versions = {}
        for r in data:
            self.assertEqual(r["synthetic"], "1")
            self.assertIn(r["label"], ("", "0", "1"))
            self.assertRegex(r["product"], r"^0[0-9]{2}$")
            versions.setdefault(r["id"], []).append(r)
        self.assertTrue(any(len({r["edited"][:7] for r in v}) > 1 for v in versions.values()))
        latest = [max(v, key=lambda r: r["edited"]) for v in versions.values()]
        self.assertTrue(any(not r["label"] for r in latest))
        units = {}
        for row in latest:
            key = row["product"] + "-" + row["edited"][:7]
            unit = units.setdefault(key, {"members": [], "numerator": 0, "denominator": 0})
            if row["label"]:
                unit["members"].append(row["id"])
                unit["numerator"] += int(row["label"])
                unit["denominator"] += 1
        for unit in units.values():
            unit["members"].sort()
        self.assertEqual(len(units), 4)
        self.assertEqual(spec["units"], sorted(units))
        self.assertEqual(spec["preview"], units)
        self.assertEqual(spec["result"], sum(u["numerator"] for u in units.values()))
        self.assertEqual(spec["output"], "out/positive.txt")
        content = str(spec["result"]) + "\n"
        self.assertEqual(spec["sha256"], digest(content.encode()))
        for scenario in ("model_pass", "model_fail"):
            script = docs[scenario]
            self.check_turns(script)
            turns = script["turns"]
            self.assertEqual(len(turns), 5)
            a, b, c, d, e = [t["response"] for t in turns]
            self.assertEqual([[(call["name"], call["arguments"]) for call in t["tool_calls"]]
                              for t in (a, b, c, d, e)],
                             [[("describe_run", {"file": "records.csv"})], [],
                              [("preview", {"sample": "capability"})],
                              [("note", {"path": spec["output"], "content": content})], []])
            answer = json.loads(b["text"])
            self.assertEqual(answer["definition"], spec["definition"])
            wanted = sorted(units)
            if scenario == "model_fail":
                wanted[0] = "7-2025-01"
            self.assertEqual(answer["units"], wanted)
            with tempfile.TemporaryDirectory() as tmp:
                path = Path(tmp) / spec["output"]
                path.parent.mkdir()
                path.write_text(d["tool_calls"][0]["arguments"]["content"])
                self.assertEqual(digest(path.read_bytes()), spec["sha256"])
            self.assertEqual(json.loads(e["text"]), {"result": spec["result"]})



class Yuki(unittest.TestCase):
    proof = {"replay", "operation_forbidden", "operation_missing", "instance_mismatch",
             "input_version_mismatch", "artifact_missing", "artifact_mismatch"}
    cases = proof | {"request_conflict", "instance_changed", "origin_changed", "accepted_no_work",
                     "silent", "failed_no_work", "late_roots", "adopted_cancel",
                     "version_conflict", "disconnect", "late_event"}

    def test_requests(self):
        scripts = json_files("yuki")
        self.assertEqual(set(scripts), self.cases)
        for name, script in scripts.items():
            with self.subTest(name=name):
                self.assertIs(script["synthetic"], True)
                self.assertIs(script["cancel_requested"], name in {"adopted_cancel", "version_conflict"})
                self.assertEqual(script["entry"], "synthetic-entry")
                self.assertEqual(script["origin"], "https://one.invalid")
                me, send, *following = script["exchanges"]
                self.assertEqual((me["method"], me["path"], me["status"]), ("GET", "/client/v1/me", 200))
                identity = me["response"]
                self.assertEqual(set(identity), {"person_id", "request_person_id", "binding_id", "conversation_id"})
                self.assertTrue(all(identity.values()))
                self.assertEqual(identity["binding_id"], script["entry"])
                req = send["request"]
                self.assertEqual(str(UUID(req["request_id"])), req["request_id"])
                self.assertEqual(set(req), {"request_id", "agent_target", "text", "attachments"})
                self.assertEqual(set(req["agent_target"]), {"device_id", "instance_id", "input_version"})
                self.assertTrue(all(req["agent_target"].values()))
                operation, target = ("work_input", "existing") if name == "adopted_cancel" else ("message", None)
                endpoint = "/client/v1/works/existing/inputs" if target else "/client/v1/messages"
                self.assertEqual((send["method"], send["path"]), ("POST", endpoint))
                payload = {"text": req["text"], "attachments": req["attachments"]}
                wire = json.dumps([operation, target, payload], ensure_ascii=True,
                                  sort_keys=True, separators=(",", ":")).encode("ascii")
                self.assertEqual(script["payload_hash"], digest(wire))
                if name == "disconnect":
                    self.assertIs(send["disconnect_after_send"], True)
                    self.assertIsNone(send["response"])
                    self.assertIsNone(send["status"])
                else:
                    self.assertEqual(send["status"], 200)
                    self.assertEqual(send["response"], {"event_id": "event-1", "replay": False,
                                                        "conversation_id": identity["conversation_id"]})
                polls = []
                for item in following:
                    if "delay_ms" in item:
                        self.assertIs(type(item["delay_ms"]), int)
                        self.assertGreater(item["delay_ms"], 0)
                    self.assertIn(item["method"], ("GET", "POST"))
                    self.assertTrue(item["path"].startswith(("/client/v1/", "/agents/v1/")))
                    self.assertIn(item["status"], (200, 403, 404, 409))
                    self.assertIsInstance(item["response"], dict)
                    if item["path"].startswith("/client/v1/requests/"):
                        self.assertEqual((item["method"], item["path"], item["status"]),
                                         ("GET", "/client/v1/requests/" + req["request_id"], 200))
                        q = item["response"]
                        polls.append(q)
                        self.assertEqual(q["payload_hash"], digest(wire))
                        self.assertEqual(q["agent_target"], req["agent_target"])
                        self.assertEqual((q["operation"], q["target"]), (operation, target))
                        self.assertEqual(q["turn"]["state"] == "ended", q["turn"]["outcome"] is not None)
                        self.assertIn(q["turn"]["state"], ("running", "ended", "unknown"))
                        self.assertIn(q["turn"]["outcome"], (None, "reply", "silent", "failed"))
                        self.assertIn(q["input_disposition"], ("open", "sending", "withdrawn"))
                        for w in index(q["works"], "work_id").values():
                            self.assertEqual(set(w), {"work_id", "state", "revision", "reason", "active"})
                            self.assertIs(type(w["active"]), bool)
                            self.assertGreater(w["revision"], 0)
                        if not target:
                            self.assertIsNone(q["adopted_work"])
                self.assertTrue(polls)
                if name in {"request_conflict", "instance_changed", "replay"}:
                    retry = following[0]
                    self.assertEqual((retry["method"], retry["path"]), ("POST", endpoint))
                    other = retry["request"]
                    self.assertEqual(other["request_id"], req["request_id"])
                    if name == "replay":
                        self.assertEqual(retry["status"], 200)
                        self.assertEqual(other, req)
                        self.assertEqual(retry["response"], dict(send["response"], replay=True))
                    else:
                        self.assertEqual((retry["status"], retry["response"]["error"]), (409, "request_conflict"))
                        changed = {k for k in req if req[k] != other[k]}
                        self.assertEqual(changed, {"text"} if name == "request_conflict" else {"agent_target"})
                        if name == "instance_changed":
                            self.assertNotEqual(other["agent_target"]["instance_id"], req["agent_target"]["instance_id"])
                if name == "origin_changed":
                    self.assertEqual(following[0]["path"], me["path"])
                    self.assertEqual(following[0]["response"], identity)
                    self.assertTrue(all(e["origin"] == "https://two.invalid" for e in following))

    def test_outcomes_and_cancel(self):
        scripts = json_files("yuki")
        for name in sorted(self.cases):
            with self.subTest(name=name):
                exchanges = scripts[name]["exchanges"]
                polls = [e for e in exchanges if e["path"].startswith("/client/v1/requests/")]
                final = polls[-1]["response"]
                cancels = [e for e in exchanges if e["path"].endswith("/cancel")]
                if name != "version_conflict":
                    self.assertFalse(cancels)
                if name in ("accepted_no_work", "silent", "failed_no_work", "adopted_cancel", "disconnect"):
                    self.assertEqual(final["works"], [])
                    outcome = {"silent": "silent", "failed_no_work": "failed"}.get(name, "reply")
                    self.assertEqual(final["turn"], {"state": "ended", "outcome": outcome})
                if name == "accepted_no_work":
                    self.assertEqual(polls[0]["response"]["turn"]["state"], "running")
                    self.assertEqual(polls[0]["response"]["works"], [])
                if name == "disconnect":
                    self.assertEqual(polls[0]["response"]["turn"]["state"], "unknown")
                    self.assertEqual(sum(e["method"] == "POST" for e in exchanges), 1)
                if name == "adopted_cancel":
                    self.assertTrue(scripts[name]["cancel_requested"])
                    self.assertEqual(final["adopted_work"]["work_id"], "existing")
                    self.assertTrue(final["adopted_work"]["active"])
                if name == "late_roots":
                    self.check_late_roots(polls)
                if name == "late_event":
                    event = exchanges[-1]
                    self.assertTrue(event["path"].endswith("/events"))
                    self.assertGreater(event["delay_ms"], 0)
                    keys = [(r["work_id"], r["revision"]) for r in event["response"]["events"]]
                    self.assertGreater(len(keys), len(set(keys)))
                    self.assertEqual([w["work_id"] for w in final["works"]], ["w1"])
                    self.assertIn(("unrelated", 1), keys)
                if name == "version_conflict":
                    self.assertTrue(scripts[name]["cancel_requested"])
                    cancel, = cancels
                    work, = final["works"]
                    self.assertTrue(work["active"])
                    path = "/client/v1/works/" + work["work_id"]
                    self.assertEqual((cancel["method"], cancel["path"]), ("POST", path + "/cancel"))
                    self.assertNotEqual(UUID(cancel["request"]["request_id"]), UUID(exchanges[1]["request"]["request_id"]))
                    self.assertEqual(cancel["request"]["expected_revision"], work["revision"])
                    self.assertEqual((cancel["status"], cancel["response"]["error"]), (409, "version_conflict"))
                    self.assertEqual(exchanges[-2], cancel)
                    self.check_reread(exchanges[-1], work)

    def check_late_roots(self, polls):
        history = []
        for poll in polls:
            response = poll["response"]
            turn = response["turn"]
            history.append((turn["state"], turn["outcome"], [w["work_id"] for w in response["works"]]))
        self.assertEqual(history, [
            ("running", None, []),
            ("running", None, ["w1"]),
            ("ended", "reply", ["w1", "w2"]),
        ])
        self.assertTrue(all(p["delay_ms"] > 0 for p in polls[1:]))

    def check_reread(self, reread, work):
        path = "/client/v1/works/" + work["work_id"]
        self.assertEqual((reread["method"], reread["path"]), ("GET", path))
        self.assertEqual(reread["status"], 200)
        latest = reread["response"]
        self.assertEqual(latest["work_id"], work["work_id"])
        self.assertGreater(latest["revision"], work["revision"])
        self.assertEqual(latest["state"], "succeeded")
        self.assertIs(latest["active"], False)
        self.assertIsNone(latest["reason"])

    def test_invalid_late_roots(self):
        def end_early(script):
            script["exchanges"][2]["response"]["turn"] = {"state": "ended", "outcome": "silent"}

        variant = script_variant("yuki", "late_roots", end_early)
        with self.assertRaises(AssertionError):
            self.check_late_roots(variant["exchanges"][2:])

    def test_invalid_conflict_reread(self):
        def not_found(script):
            script["exchanges"][-1]["status"] = 404

        exchanges = script_variant("yuki", "version_conflict", not_found)["exchanges"]
        work, = exchanges[2]["response"]["works"]
        with self.assertRaises(AssertionError):
            self.check_reread(exchanges[-1], work)

    def test_execution_evidence(self):
        scripts = json_files("yuki")
        for name in sorted(self.proof):
            with self.subTest(name=name):
                exchanges = scripts[name]["exchanges"]
                poll = next(e["response"] for e in exchanges if e["path"].startswith("/client/v1/requests/"))
                work, = poll["works"]
                path = "/client/v1/works/" + work["work_id"]
                start = next(i for i, e in enumerate(exchanges) if e["path"] == path)
                detail, steps, receipt, *artifacts = exchanges[start:]
                self.assertEqual({k: detail["response"][k] for k in work}, work)
                self.assertEqual((detail["status"], steps["status"]), (200, 200))
                self.assertEqual(steps["path"], path + "/steps")
                step, = steps["response"]["steps"]
                self.assertEqual(receipt["path"], "/agents/v1/operations/" + step["operation_id"])
                self.assertTrue(all(e["method"] == "GET" for e in [detail, steps, receipt, *artifacts]))
                if name in {"operation_forbidden", "operation_missing"}:
                    self.assertEqual(receipt["status"], 403 if name == "operation_forbidden" else 404)
                    continue
                self.assertEqual(receipt["status"], 200)
                self.assertEqual(receipt["response"]["operation_id"], step["operation_id"])
                target = poll["agent_target"]
                mismatch = {k for k in target if target[k] != receipt["response"][k]}
                self.assertEqual(mismatch, {"instance_mismatch": {"instance_id"},
                                            "input_version_mismatch": {"input_version"}}.get(name, set()))
                artifact, = artifacts
                ref = detail["response"]["artifact"]
                self.assertEqual(artifact["path"], f"/client/v1/artifacts/{ref['id']}?version={ref['sha256']}")
                if name == "artifact_missing":
                    self.assertEqual(artifact["status"], 404)
                else:
                    self.assertEqual(artifact["status"], 200)
                    value = digest(artifact["response"]["content"].encode())
                    self.assertEqual(value == ref["sha256"], name != "artifact_mismatch")


if __name__ == "__main__":
    unittest.main()
