"""Offline tests for the synthetic P05 scenarios, CLI and immutable run evidence."""

import csv
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
CLI = Path(os.environ["TMPDIR"]) / "ariadne"
PYTHON = "/usr/bin/python3"


def read(path):
    return json.loads(path.read_bytes())


def write(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def archived(run):
    decl, = (run / "evidence/files").glob("*.lineage.json")
    with (run / read(decl)["levels"]["record"]["file"]).open(encoding="utf-8", newline="") as src:
        rows = list(csv.DictReader(src))
    result = {r["comment_id"]: r for r in rows}
    if len(result) != len(rows):
        raise AssertionError("duplicate comment_id")
    return result


class Resume(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.temp = Path(temp.name)
        cls.copy = cls.temp / "examples" / ROOT.name
        for folder in (ROOT, ROOT.parent / "p02-three-maps/t01"):
            shutil.copytree(folder, cls.copy.parent / folder.relative_to(ROOT.parent),
                            ignore=shutil.ignore_patterns("._*", ".DS_Store", "__pycache__"))

    def setUp(self):
        self.doc = read(ROOT / "scenarios.json")
        self.path = self.copy / "scenarios.json"
        write(self.path, self.doc)

    def check(self, *args, error=None):
        result = subprocess.run([PYTHON, "-I", self.copy / "check.py", *args],
                                capture_output=True, text=True, timeout=180)
        out = result.stdout + result.stderr
        if error is None:
            self.assertEqual(result.returncode, 0, out)
            self.assertIn("PASS", out)
        else:
            self.assertNotEqual(result.returncode, 0, out)
            self.assertIn(error, out)
            self.assertNotIn("Traceback", out)
        return out

    def resolve(self, error=None):
        runs = Path(tempfile.mkdtemp(dir=self.temp))
        output = self.check("--resolve", CLI, runs, error=error)
        return runs, output

    def test_example_and_coverage(self):
        self.check("--scenario", "v327-browse-twice")
        self.check()
        example = self.doc["scenarios"][0]
        self.assertEqual(example["id"], "v327-browse-twice")
        self.assertEqual(example["rules"], ["V327", "R01.24"])
        self.assertEqual([s["op"] for s in example["steps"]],
                         ["edit", "mark_set", "edit", "close", "reopen", "view",
                          "close", "reopen", "view", "close", "reopen"])
        self.assertEqual(example["expect"][0]["after"], 11)
        self.doc["scenarios"] = [example]
        self.doc["setup"] = self.doc["setup"][:1]
        self.doc["places"] = {k: self.doc["places"][k] for k in "BCA"}
        write(self.path, self.doc)
        self.check("--scenario", example["id"])
        self.check(error="覆蓋")

    def test_extra_coverage(self):
        self.doc["scenarios"] = [case for case in self.doc["scenarios"] if case["id"] != "input-after-mark"]
        write(self.path, self.doc)
        self.check(error="input-after-mark")

    def test_invalid_references(self):
        for name, reason in [
            ("no_run", "缺少 run"), ("bad_run", "未知運行"), ("bad_setup", "未知產物"),
            ("kind", "物件類型"), ("breakpoint", "未宣告斷點"), ("after", "步驟序號"),
            ("branch_map", "未知運行"), ("unique_rule", "R01.24"),
            ("bad_message", "未知發言"), ("bad_map", "地圖類型"), ("empty_expect", "缺少預期"),
        ]:
            with self.subTest(case=name):
                doc = read(ROOT / "scenarios.json")
                b = doc["places"]["B"]
                example = doc["scenarios"][0]
                if name == "no_run":
                    del b["run"]
                elif name == "bad_run":
                    b["run"] = "missing"
                elif name == "bad_setup":
                    next(s for s in doc["setup"] if s["op"] == "preview")["proposal"] = "missing"
                elif name == "kind":
                    b["object"]["kind"] = "unit"
                elif name == "breakpoint":
                    example["steps"][0]["breakpoint"] = "ghost"
                elif name == "after":
                    example["expect"][0]["after"] = 12
                elif name == "branch_map":
                    doc["setup"] = [s for s in doc["setup"] if s["op"] != "run"]
                elif name == "bad_message":
                    next(t for case in doc["scenarios"] for t in case["steps"]
                         if t["op"] == "discuss_read")["message_id"] = "never-sent"
                elif name == "bad_map":
                    b["map"] = "unknown"
                elif name == "empty_expect":
                    example["expect"] = [{"after": 1}]
                elif name == "unique_rule":
                    self.assertEqual(sum("R01.24" in s["rules"] for s in doc["scenarios"]), 1)
                    doc["scenarios"].remove(example)
                write(self.path, doc)
                self.check(error=reason)
        write(self.path, self.doc)
        self.check()

    def test_branch_mismatch_and_recovery(self):
        place = self.doc["places"]["resultA"]
        self.assertEqual(place["run"], "t01-all")
        self.assertEqual(place["object"], {"kind": "coefficient", "id": "x"})
        place["branch"] = "base"
        write(self.path, self.doc)
        self.check(error="分支錯配")
        runs, output = self.resolve("分支錯配")
        self.assertIn("prop-", output)
        self.assertTrue(any(read(p).get("derivation") for p in runs.glob("*/run.json")))
        write(self.path, read(ROOT / "scenarios.json"))
        self.check()
        self.resolve()

    def test_unknown_object(self):
        self.doc["places"]["B"]["object"]["id"] = "c99999"
        write(self.path, self.doc)
        self.resolve("locate B record:c99999 HTTP 404")

    def test_resolve_and_anchor_forms(self):
        runs, output = self.resolve()
        for name in self.doc["places"]:
            self.assertIn("locate " + name + " ", output)
        data = {}
        for path in runs.glob("*/run.json"):
            run = path.parent
            self.assertEqual(read(path)["status"], "succeeded")
            decl, = (run / "evidence/files").glob("*.lineage.json")
            branch = read(decl)["branch"]["id"]
            if branch.startswith("long-"):
                data[branch] = archived(run)
                evidence = run / "evidence/files/support/excerpt.txt"
                self.assertIn("合成", evidence.read_text())
                self.assertTrue(any(f["role"] == "support" and f["path"] == "support/excerpt.txt"
                                    for f in read(run / "manifest.json")["files"]))
        self.assertEqual(set(data), {"long-base", "long-split", "long-across", "long-rewritten", "long-ambiguous"})
        anchor = read(ROOT / "anchors/anchor.json")
        key, start, end, caret = (anchor[k] for k in ("record", "start", "end", "caret"))
        original = data["long-base"][key]["text"]
        text = original[start:end]
        self.assertGreaterEqual(len(text), 60)
        self.assertEqual(sha(original.encode()), anchor["record_sha256"])
        self.assertEqual(text, anchor["text"])
        for name, records in data.items():
            hits = {k: r["text"].count(text) for k, r in records.items() if text in r["text"]}
            if name == "long-base":
                self.assertEqual(hits, {key: 1})
            elif name == "long-ambiguous":
                self.assertTrue(key not in records or sha(records[key]["text"].encode()) != anchor["record_sha256"])
                self.assertEqual(hits, {"c00982": 1, "c00983": 1})
                for k in hits:
                    offset = records[k]["text"].index(text)
                    self.assertIn(f"{k}[{offset},{offset + len(text)})", output)
            else:
                self.assertFalse(hits)
        left, right = text[:caret], text[caret:]
        self.assertTrue(left and right)
        self.assertIn(left + "。" + right, data["long-split"][key]["text"])
        pair = data["long-across"]
        self.assertTrue(pair[key]["text"].endswith(left))
        self.assertTrue(pair["c00982"]["text"].startswith(right))
        self.assertEqual(int(pair["c00982"]["seq"]), int(pair[key]["seq"]) + 1)
        changed = data["long-rewritten"][key]["text"][start:end]
        prefix = len(os.path.commonprefix([text, changed]))
        suffix = len(os.path.commonprefix([text[::-1], changed[::-1]]))
        self.assertGreaterEqual(min(prefix, suffix), 4)
        self.assertGreaterEqual(5 * (prefix + suffix), 3 * len(text))
        self.assertLess(prefix, caret)
        self.assertLess(caret, len(text) - suffix)

    def test_ambiguous_must_not_be_exact(self):
        # Rebuild a disposable input with R unchanged and two additional matching records.
        folder = self.copy / "anchors"
        manifest = folder / "ambiguous.manifest.json"
        src = folder / "data/ambiguous.csv"
        saved = src.read_bytes(), manifest.read_bytes()
        try:
            with src.open(encoding="utf-8", newline="") as stream:
                rows = list(csv.DictReader(stream))
            anchor = read(folder / "anchor.json")
            record, = [r for r in rows if r["comment_id"] == anchor["record"]]
            record["text"] = anchor["before"] + anchor["text"] + anchor["after"]
            with src.open("w", encoding="utf-8", newline="") as stream:
                writer = csv.DictWriter(stream, fieldnames=rows[0], lineterminator="\n")
                writer.writeheader()
                writer.writerows(rows)
            spec = read(manifest)
            item, = [f for f in spec["files"] if f["path"] == "data/ambiguous.csv"]
            item["sha256"] = sha(src.read_bytes())
            spec["reference"]["file_sha256"][item["path"]] = item["sha256"]
            write(manifest, spec)
            runs, _ = self.resolve("exact")
            run, = [p.parents[2] for p in runs.glob("*/evidence/files/ambiguous.lineage.json")]
            records = archived(run)
            self.assertEqual(sha(records[anchor["record"]]["text"].encode()), anchor["record_sha256"])
            self.assertEqual([records[k]["text"].count(anchor["text"]) for k in ("c00982", "c00983")],
                             [1, 1])
        finally:
            src.write_bytes(saved[0])
            manifest.write_bytes(saved[1])

    def test_archive_damage_and_recovery(self):
        # Only test P01 integrity here. The P05 anchor endpoint is not part of this fixture.
        runs = Path(tempfile.mkdtemp(dir=self.temp))
        subprocess.run([CLI, "baseline", "run", "-manifest", ROOT / "anchors/base.manifest.json",
                        "-runs", runs], check=True, capture_output=True, timeout=90)
        run, = [p.parent for p in runs.glob("*/run.json")]
        record = run / "evidence/files/data/base.csv"
        clean = record.read_bytes()
        mode = record.stat().st_mode & 0o777

        def compare(code):
            result = subprocess.run([CLI, "baseline", "compare", run], capture_output=True, text=True, timeout=30)
            self.assertEqual(result.returncode, code, result.stdout + result.stderr)
            if code == 0:
                self.assertIn("reproduced true", result.stdout)

        compare(0)
        moved = run.rename(runs / "moved")
        try:
            compare(2)
        finally:
            moved.rename(run)
        compare(0)
        record.chmod(0)
        try:
            compare(2)
        finally:
            record.chmod(mode)
        compare(0)
        record.write_bytes(clean.replace(b"c00981", b"c00999"))
        try:
            compare(2)
        finally:
            record.write_bytes(clean)
        compare(0)

    def test_model_script(self):
        script = read(ROOT / "model/discussion.json")
        self.assertIs(script["synthetic"], True)
        tools = "describe_run describe_unit propose preview request_run contrast note suggest".split()
        replies, calls, ids = [], [], set()
        for turn in script["turns"]:
            self.assertCountEqual(turn["expect"]["tools"], tools)
            self.assertTrue(turn["expect"]["contains"].strip())
            response = turn["response"]
            self.assertEqual(set(response), {"request_id", "text", "tool_calls", "usage"})
            self.assertEqual(set(response["usage"]), {"input_tokens", "output_tokens"})
            self.assertTrue(all(type(v) is int and v >= 0 for v in response["usage"].values()))
            self.assertTrue(response["request_id"])
            self.assertNotIn(response["request_id"], ids)
            ids.add(response["request_id"])
            replies.append(response["text"])
            calls.extend(response["tool_calls"])
        self.assertTrue(replies[0])
        self.assertEqual(replies[0], replies[1])
        call, = calls
        self.assertEqual(set(call), {"id", "name", "arguments"})
        self.assertTrue(call["id"])
        self.assertEqual(call["name"], "suggest")
        self.assertEqual(set(call["arguments"]), {"place", "question", "reason"})
        self.assertTrue(all(call["arguments"].values()))
        self.assertIn(call["arguments"]["place"], self.doc["places"])
        self.assertGreater(script["turns"][-1]["fault"]["slow_ms"], 0)
        self.assertTrue(replies[-1])

    def test_ui_steps(self):
        ui = read(ROOT / "ui-steps.json")
        self.assertIs(ui["synthetic"], True)
        self.assertEqual(set(ui["ops"]), set(("edit discuss_draft discuss_send discuss_read cursor view "
            "decide run_request open_study switch leave mark_set mark_change mark_cancel todo_create "
            "todo_done classes_set close reopen wait external assert").split()))
        for action in ui["ops"].values():
            self.assertTrue(action["action"])
            self.assertRegex(action["testid"], r"^(session|breakpoint|mark|position|hint|discussion|note|anchor|decision|history|changes)-")


if __name__ == "__main__":
    unittest.main()
