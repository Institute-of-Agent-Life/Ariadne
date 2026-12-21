"""Synthetic P09. Real baseline archives, hand-built desktop/core evidence only."""
from copy import deepcopy
from datetime import datetime, timedelta, timezone
import csv
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parent
BRANCHES = ("jia/a", "jia/b", "yi/a")
IGNORE = shutil.ignore_patterns("._*", ".DS_Store", "__pycache__")


def read(path):
    return json.loads(path.read_bytes())


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, ensure_ascii=False) + "\n", encoding="utf8")


def rows(path):
    return [json.loads(line) for line in path.read_bytes().splitlines()]


def lines(path, items):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("".join(json.dumps(x, ensure_ascii=False) + "\n" for x in items), encoding="utf8")


def sha(data):
    return hashlib.sha256(data).hexdigest()


def canonical(obj):
    return json.dumps(obj, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()


def invoke(script, *args, errors=()):
    p = subprocess.run([sys.executable, "-I", script, *args], capture_output=True, text=True, timeout=60)
    output = p.stdout + p.stderr
    if "Traceback" in output or (errors and (not p.returncode or any(e not in output for e in errors))):
        raise AssertionError(f"expected refusal {errors}, got {p.returncode}: {output}")
    if not errors and (p.returncode or "PASS" not in output):
        raise AssertionError(output)
    return output


class Timed(unittest.TestCase):
    def run(self, result=None):
        start = time.monotonic()
        super().run(result)
        print(f"  {self._testMethodName} {time.monotonic() - start:.3f}s", file=sys.stderr)


class Fixtures(Timed):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.copy = Path(tmp.name) / "examples/p09-layout"
        shutil.copytree(ROOT, self.copy, ignore=IGNORE)

    def test_self_test_and_recovery(self):
        script = self.copy / "check.py"
        invoke(script, "--self-test")
        for file, change, error in (
            ("expected/V332.json", lambda d: d["steps"][1]["trace"]["owner"].update(epoch=98), "epoch"),
            ("scenarios.json", lambda d: d["cases"][0]["steps"].pop(), "V330"),
            ("model/one.json", lambda d: d["turns"][0]["expect"].update(contains="missing"), "contains"),
            ("screens/dual.json", lambda d: d["displays"][1].update(scale=True), "scale"),
            ("strings.json", lambda d: d["strings"]["swapped"].update(at=0), "swapped"),
            ("strings.json", lambda d: d["strings"]["first"].update(text="\U00020000"), "UTF-16"),
        ):
            path = self.copy / file
            obj = read(path)
            change(obj)
            write(path, obj)
            invoke(script, "--self-test", errors=(error,))
            shutil.copyfile(ROOT / file, path)
            invoke(script, "--self-test")

    def test_strings_and_order(self):
        strings = read(self.copy / "strings.json")["strings"]
        for key, item in strings.items():
            text = item["text"]
            self.assertTrue(all(ord(c) <= 65535 for c in text))
            self.assertEqual(len(text.encode("utf-16-le")), len(text) * 2)
            if item["kind"] == "derived":
                old = strings[item["base"]]["text"]
                i = item["at"]
                self.assertEqual(text, old[:i] + strings[item["insert"]]["text"] + old[i:], key)
        path = self.copy / "scenarios.json"
        for invalid in ("unknown-key", strings["first"]["text"], True, "each"):
            doc = read(ROOT / path.name)
            step = next(s for c in doc["cases"] for s in c["steps"] if s.get("insert") == "first")
            step["insert"] = invalid
            write(path, doc)
            invoke(self.copy / "check.py", "--self-test", errors=(step["step"], "insert"))

    def test_acceptance_scope_final_and_evidence(self):
        folder = self.copy / "acceptance"
        check = folder / "check.py"
        path = folder / "p09.json"
        original = read(path)
        items = original["items"]
        self.assertEqual(len(items), 55)
        self.assertEqual(sum(x["scope"] == "in_round" for x in items), 53)
        self.assertTrue(all(x["synthetic"] == "pending" for x in items if x["scope"] == "in_round"))
        invoke(check)
        for mutate, error in (
            (lambda d: d["items"].pop(), "q-followups"),
            (lambda d: d["items"].append(d["items"][0]), "R01.13"),
            (lambda d: d["items"][0].update(scope="deferred"), "scope"),
            (lambda d: d["items"][0].update(synthetic="fail"), "fail"),
            (lambda d: d["items"][-1].update(synthetic="pending"), "deferred"),
            (lambda d: d["items"][0].update(synthetic="pass"), "evidence"),
            (lambda d: d["items"][0].update(synthetic="pass", evidence=["test_nonexistent"]), "test_nonexistent"),
            (lambda d: d.update(final=True), "final"),
            (lambda d: d.update(final=1), "final"),
        ):
            doc = deepcopy(original)
            mutate(doc)
            write(path, doc)
            invoke(check, errors=(error,))
        doc = deepcopy(original)
        doc["final"] = True
        for row in doc["items"]:
            if row["scope"] == "in_round":
                row.update(synthetic="pass", evidence=["test_strings_and_order", "run-synthetic", 5])
        write(path, doc)
        invoke(check)
        scope = read(folder / "scope.json")
        del scope["rules"]["R01.13"]
        doc["items"].pop(0)
        write(path, doc)
        write(folder / "scope.json", scope)
        invoke(check, errors=("R01.13",))


class Evidence(Timed):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.base = Path(temp.name)
        cli = cls.base / "ariadne"
        env = dict(os.environ, TMPDIR=temp.name, GOTOOLCHAIN="local", GOPROXY="off",
                   GIT_OPTIONAL_LOCKS="0", TEST_TELEMETRY_DIR=tempfile.mkdtemp(dir=temp.name))
        subprocess.run(["go", "build", "-o", cli, "./cmd/ariadne"], check=True,
                       cwd=ROOT.parents[1], env=env, timeout=120)
        runs = cls.base / "runs"
        runs.mkdir()
        cls.bindings = {}
        for branch in BRANCHES:
            manifest = ROOT / "baseline" / (branch.replace("/", "-") + ".manifest.json")
            result = subprocess.check_output([cli, "baseline", "run", "-manifest", manifest, "-runs", runs],
                                             text=True, timeout=60)
            label, rid, key, digest = result.splitlines()[-1].split()
            archive = runs / rid
            subprocess.run([cli, "baseline", "compare", archive], check=True, capture_output=True, timeout=60)
            if ((label, key) != ("run", "sha256") or sha((archive / "run.json").read_bytes()) != digest
                    or read(archive / "run.json")["status"] != "succeeded"
                    or read(archive / "comparison.json")["reproduced"] is not True):
                raise AssertionError(branch)
            cls.bindings["$run:" + branch] = rid
        write(cls.base / "bindings.json", dict(synthetic=True, ids=cls.bindings))
        cls.doc = read(ROOT / "scenarios.json")
        cls.cases = {case["id"]: case for case in cls.doc["cases"]}

    def test_archives_and_cross_binding(self):
        invoke(ROOT / "check.py", "--bindings", self.base)
        path = self.base / "bindings.json"
        for other in ("$run:yi/a", "$run:jia/a"):
            bindings = self.bindings.copy()
            bindings["$run:jia/b"], bindings[other] = bindings[other], bindings["$run:jia/b"]
            write(path, dict(synthetic=True, ids=bindings))
            invoke(ROOT / "check.py", "--bindings", self.base, errors=("bindings", "run"))
        write(path, dict(synthetic=True, ids=self.bindings))
        invoke(ROOT / "check.py", "--bindings", self.base)

    def fixture(self, name):
        tmp = tempfile.TemporaryDirectory(dir=self.base)
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        shutil.copytree(self.base / "runs", root / "runs")
        assemble(root, self.doc, self.cases[name], self.bindings.copy())
        return root

    def check(self, root, *errors):
        invoke(ROOT / "check.py", "--trace", root, errors=errors)

    def test_each_step_and_recovery(self):
        for name, case in self.cases.items():
            root = self.fixture(name)
            path = root / "trace.jsonl"
            data = rows(path)
            self.check(root)
            for i, step in enumerate(case["steps"]):
                with self.subTest(step=step["step"]):
                    broken = deepcopy(data)
                    frame, op = broken[i], step["op"]
                    if op in ("tree", "model", "data", "evidence", "discussion"):
                        frame["canvas"]["depth"] += 1
                        field = "canvas.depth"
                    elif op in ("type", "apply", "reopen"):
                        frame["discussion"]["input"]["text"] += "!"
                        field = "input.text"
                    elif op in ("plug", "unplug", "resize", "right", "node", "bottom", "window",
                                "float", "lab", "meeting", "yi", "ignore") or op.startswith("save-"):
                        frame["windows"][0]["container"] = "other"
                        field = "container"
                    elif op in ("preview", "dismiss", "wait", "near", "expire", "tick", "saved", "pause"):
                        frame["preview"]["visible"] = not frame["preview"]["visible"]
                        field = "preview.visible"
                    elif op in ("retry", "suggest", "quiet", "repeat", "browse", "decide", "widen"):
                        frame["advice"]["visible"] = not frame["advice"]["visible"]
                        field = "advice.visible"
                    elif op in ("all", "text", "narrow", "view-a"):
                        frame["canvas"]["table"]["visible"] = not frame["canvas"]["table"]["visible"]
                        field = "table.visible"
                    elif op in ("send", "reply"):
                        frame["discussion"]["messages"].pop()
                        field = "discussion.messages"
                    else:
                        frame["focus"]["testid"] = "preview-search"
                        field = "focus.testid"
                    lines(path, broken)
                    self.check(root, step["step"], field)
            lines(path, data)
            self.check(root)

    def trace_changes(self, name, changes):
        root = self.fixture(name)
        path = root / "trace.jsonl"
        data = rows(path)
        for index, key, value in changes:
            with self.subTest(case=name, index=index, field=key):
                bad = deepcopy(data)
                target = bad[index]
                parts = key.split(".")
                for component in parts[:-1]:
                    target = target[int(component) if component.isdigit() else component]
                target[parts[-1]] = value
                lines(path, bad)
                self.check(root, data[index]["step"], parts[-1])
        lines(path, data)
        self.check(root)

    def test_rendered_identity_and_visibility(self):
        self.trace_changes("V332-read", [
            (-1, "discussion.node.branch", "a"), (-1, "discussion.rendered_task_id", "other"),
            (-1, "discussion.header", "A"), (-1, "discussion.messages", []),
            (-1, "discussion.citations.0.version", "stale"), (-1, "discussion.read_scroll.offset", 1),
            (-1, "canvas.table.visible", False), (-1, "panels.0.rect", [80, 70, 490, 410]),
            (-1, "canvas.object.id", "other"), (-1, "canvas.viewport.x", 0),
            (-1, "canvas.selection", {}), (-1, "canvas.branch", "b"), (-1, "focus.surface", "discussion"),
            (-1, "study.synthetic", 1), (-1, "windows.0.bounds", [1, 2, 3, 4]),
            (0, "windows.1.display", False), (0, "windows.1.geometry", "unknown"),
        ])

    def test_input_preview_and_ignored(self):
        strings = read(ROOT / "strings.json")["strings"]
        old = strings["base"]["text"]
        twice = old[:2] + 2 * strings["first"]["text"] + old[2:]
        self.trace_changes("V332", [
            (2, "discussion.input.text", twice), (2, "discussion.input.caret", 4),
            (2, "discussion.input.selection", [2, 2]), (3, "preview.options", []),
            (3, "windows.0.container", "bottom"), (3, "focus_events", [{"cause": "blur"}]),
            (1, "owner.epoch", 1.0), (1, "owner.window", "discussion"),
            (2, "focus.testid", "preview-search"), (1, "focus_events.0.cause", "user"),
        ])
        self.trace_changes("order-swapped", [(4, "discussion.input.text", old)])
        self.trace_changes("V331", [(-4, "windows.0.container", "right"), (-4, "advice.visible", True)])
        self.trace_changes("V330", [(1, "canvas.depth", True), (2, "logs.breakpoint.version", 1.0)])

    def test_clock_and_timer(self):
        self.trace_changes("V333-idle", [(2, "at", "2026-06-01T00:00:00+01:00"),
                                         (2, "at", "2026-02-30T00:00:00Z"),
                                         (2, "at", "2020-02-01T00:00:00Z"),
                                         (-2, "preview.auto_opened", True), (-1, "preview.visible", False)])
        root = self.fixture("V333-idle")
        path = root / "trace.jsonl"
        data = rows(path)
        data[-1]["at"] = data[-2]["at"]
        lines(path, data)
        self.check(root, data[-1]["step"], "at")

    def test_log_gap_start_and_end(self):
        for rel in ("events.jsonl", "sessions/jia@synthetic/activity.jsonl", "layouts/jia@synthetic/events.jsonl"):
            root = self.fixture("V332")
            path = root / rel
            data = rows(path)
            data[-1]["seq"] += 1
            lines(path, data)
            self.check(root, "seq", rel)
        root = self.fixture("V332")
        for edge in ("start", "end"):
            path = root / (edge + ".json")
            obj = read(path)
            broken = deepcopy(obj)
            broken["p04_seq"] -= 1
            write(path, broken)
            self.check(root, edge, "p04_seq")
            write(path, obj)
            self.check(root)

    def test_extra_job_or_send(self):
        root = self.fixture("V333-send")
        for rel, field in (("events.jsonl", "p04_seq"), ("sessions/jia@synthetic/activity.jsonl", "p05_seq")):
            path = root / rel
            data = rows(path)
            extra = deepcopy(next(x for x in data if x["type"] in ("registered", "discuss_send")))
            extra.update(seq=len(data)+1, at=data[-1]["at"])
            if field == "p04_seq":
                extra["job_id"] = "extra-job"
            else:
                extra["request_id"] = "extra-send"
            lines(path, data + [extra])
            edge = read(root / "end.json")
            bad = deepcopy(edge)
            if field == "p04_seq":
                bad[field] += 1
            else:
                bad["studies"]["jia@synthetic"][field] += 1
            write(root / "end.json", bad)
            self.check(root, "end", field)
            lines(path, data)
            write(root / "end.json", edge)
            self.check(root)

    def test_wrong_step_and_bound_identity(self):
        root = self.fixture("V333-send")
        path = root / "trace.jsonl"
        trace = rows(path)
        # Claim the later send and its three jobs in the previous reply step.
        for key in ("p04_seq", "p05_seq"):
            changed = deepcopy(trace)
            changed[5]["logs"][key] = changed[6]["logs"][key]
            lines(path, changed)
            self.check(root, trace[5]["step"], key)
        lines(path, trace)
        path = root / "bindings.json"
        original = read(path)
        for key, error in (("$task:jia/b/1", "task_id"), ("$job:v333/one", "messages"),
                           ("$msg:v333/1", "messages")):
            changed = deepcopy(original)
            changed["ids"][key] = "wrong-identity"
            write(path, changed)
            self.check(root, error)
        write(path, original)
        self.check(root)

    def test_authoritative_events_and_recovery(self):
        for name, rel, kind, field, value, reason in (
            ("V333-send", "events.jsonl", "registered", "kind", "run", "kind"),
            ("V333-send", "events.jsonl", "settled", "executor", "other", "executor"),
            ("V334", "layouts/jia@synthetic/events.jsonl", "suggested", "targets", [], "targets"),
            ("V332", "layouts/jia@synthetic/events.jsonl", "handoff", "epoch", False, "epoch"),
        ):
            root = self.fixture(name)
            path = root / rel
            original = rows(path)
            changed = deepcopy(original)
            next(x for x in reversed(changed) if x["type"] == kind)["data"][field] = value
            lines(path, changed)
            self.check(root, reason)
            lines(path, original)
            self.check(root)
        root = self.fixture("V334")
        path = root / "layouts/jia@synthetic/feedback.jsonl"
        data = rows(path)
        lines(path, data[2:])
        self.check(root, "start", "feedback")
        lines(path, data)
        self.check(root)

    def test_orphan_request_only(self):
        root = self.fixture("V333-send")
        for rel in ("requests", "task-jia/messages", "unknown/messages"):
            file = root / "discussions" / rel / "extra.json"
            write(file, {"request_id": "extra"})
            edge = read(root / "end.json")
            broken = deepcopy(edge)
            broken["requests"][str(file.relative_to(root))] = sha(file.read_bytes())
            write(root / "end.json", broken)
            self.check(root, "end", "requests")
            file.unlink()
            write(root / "end.json", edge)
            self.check(root)

    def test_materials_breakpoint_and_layout(self):
        root = self.fixture("V332")
        for rel, key, value, error in (
            ("discussions/task-jia/materials/v1.json", "run", self.bindings["$run:jia/a"], "run"),
            ("sessions/jia@synthetic/breakpoints/bp-jia/v2.json", "editor", {}, "editor"),
            ("layouts/jia@synthetic/envs/*/v1.json", "focus_mode", True, "focus_mode"),
            ("layouts/jia@synthetic/envs/*/v1.json", "draft", "hidden", "draft"),
        ):
            path = next(root.glob(rel))
            original = read(path)
            bad = deepcopy(original)
            (bad[0] if isinstance(bad, list) else bad)[key] = value
            write(path, bad)
            self.check(root, error)
            write(path, original)
            self.check(root)

    def test_saved_layout_without_event(self):
        for name in ("V331", "V332"):
            root = self.fixture(name)
            path = next((root / "layouts/jia@synthetic/envs").glob("*/v1.json"))
            hidden = path.with_name("v99.json")
            write(hidden, dict(read(path), base_version=98))
            self.check(root, "end", "layout.versions")
            hidden.unlink()
            self.check(root)

    def test_request_content_and_start_digest(self):
        root = self.fixture("V333-send")
        for rel, field, error in (("requests/question-jia.json", "question", "start.requests"),
                                   ("task-jia/messages/send-1.json", "text", "requests.text")):
            path = root / "discussions" / rel
            body = read(path)
            original = path.read_bytes()
            boundary = read(root / "end.json")
            changed = deepcopy(boundary)
            del body["request_sha256"]
            body[field] += "!"
            write(path, dict(body, request_sha256=sha(canonical(body))))
            changed["requests"][str(path.relative_to(root))] = sha(path.read_bytes())
            write(root / "end.json", changed)
            self.check(root, error)
            path.write_bytes(original)
            write(root / "end.json", boundary)
            self.check(root)


# Synthetic evidence writer. No imports from check.py or generate.py, no expected files.
class Session:
    def __init__(self, root, doc, sid, initial, ids, clock, late=False):
        self.root, self.doc, self.sid, self.ids, self.clock = root, doc, sid, ids, clock
        self.dir = root / "sessions" / (sid+"@synthetic")
        self.layout_dir = root / "layouts" / (sid+"@synthetic")
        self.geometry = doc["geometry"]
        self.study = {"id": sid, "synthetic": True}
        self.info = next(s for s in doc["studies"] if s["id"] == sid)
        self.key = sid + "/" + self.info["discussion"]
        self.task = ids[f"$task:{self.key}/1"] = "task-" + sid
        self.bp = ids["$bp:"+sid] = "bp-" + sid
        self.first = ids[f"$msg:{self.key}/1"] = "question-" + sid
        self.messages = [self.first]
        self.run = ids["$run:"+self.key]
        self.digest = sha((root / "runs" / self.run / "run.json").read_bytes())
        self.strings = read(ROOT / "strings.json")["strings"]
        self.draft = self.strings[initial["draft"]]["text"] if initial["draft"] else ""
        self.caret = initial["caret"]
        self.mode = initial["mode"]
        self.focus = initial["focus"]
        self.screen, self.kind = initial["screen"], initial["container"]
        self.float_box = self.geometry["float"]
        self.epoch, self.version = 1, 1
        self.activity, self.log, self.feedback = [], [], []
        if clock.compare and sid == "jia":
            history = doc["prior_feedback"]
            self.feedback = [
                dict(type="shown", suggestion_id="prior", at=clock.at, scenario=history["scenario"],
                     round_id=dict(study=self.study, decision_seq=0,
                                   node=dict(branch="b", object=dict(kind="flow_node", id="f-clean"))),
                     layout_id=canonical(dict(container="right", display=0)).decode(), reason="synthetic"),
                dict(type="response", suggestion_id="prior", at=clock.at, response=history["response"]),
            ]
        self.versions, self.memory = {}, {}
        self.depth, self.table, self.tree = 0, "all", self.kind == "node"
        self.narrow, self.quiet, self.preview, self.auto = False, False, False, False
        self.advice = None
        self.materials = []
        with (ROOT / "baseline" / (sid+".csv")).open(encoding="utf8", newline="") as src:
            for record in list(csv.DictReader(src))[:2]:
                self.materials.append(dict(kind="record", run=self.run, run_sha256=self.digest,
                    id=record["comment_id"], version="v1", sha256=sha(record["text"].encode()),
                    start=0, end=len(record["text"]), label="synthetic"))
        self.selection = dict(id="selection-"+sid, sha256=sha(canonical(self.materials)))
        write(root / "discussions" / self.task / "materials/v1.json", self.materials)
        self.request(self.first, self.strings["base"]["text"], True)
        self.job("task", "", dict(task_id=self.task, study=self.study, branch=self.key[-1],
                                 selection=self.selection["id"], channel="mock", goal=self.strings["base"]["text"]))
        for actor in doc["assistants"]:
            self.turn(actor, self.first, "begin" if late and actor == "three" else "full")
        self.event("open_study")
        self.event("discuss_send", self.first)
        if self.draft:
            self.event("discuss_draft")
        self.event("discuss_read", self.first)
        self.event("view")
        self.checkpoint()
        if self.kind != "node":
            self.save("used")

    def job(self, kind, job, data):
        self.clock.jobs.append(dict(seq=len(self.clock.jobs)+1, at=self.clock.at, type=kind,
                                    task_id=self.task, job_id=job, data=data))

    def turn(self, actor, message, phase="full"):
        key = self.key if message == self.first else "v333"
        prompt = self.strings["base"]["text"] if message == self.first else self.draft
        turn = read(ROOT / "model" / (actor+".json"))["turns"][int(message != self.first)]
        if turn["expect"]["contains"] not in prompt or turn["response"]["tool_calls"]:
            raise AssertionError("unmatched synthetic model turn")
        rid = message + "-" + actor
        job = self.ids[f"$job:{key}/{actor}"] = "job-"+sha(rid.encode())[:32]
        stages = ["registered", "reserved", "intent", "started", "exited", "settled"]
        for stage in stages[:4] if phase == "begin" else stages[4:] if phase == "end" else stages:
            done = stage in ("exited", "settled")
            data = dict(kind="model_turn", job_id=job, request_id=rid, task_id=self.task,
                        executor=actor, step_key=message, outcome="succeeded" if done else "pending")
            if done:
                data.update(usage=turn["response"]["usage"], note=turn["response"]["text"])
            self.job(stage, job, data)
        if phase != "begin":
            self.messages.append(job)

    def request(self, mid, text, first=False):
        data = dict(task_id=self.task, request_id=mid, message_id=mid, channel="mock",
                    executor_sha256=sha(canonical(self.doc["assistants"])), selection=self.selection,
                    materials=self.materials)
        if first:
            folder = self.root / "discussions/requests"
            data["question"] = text
        else:
            folder = self.root / "discussions" / self.task / "messages"
            data.update(text=text, pos=self.pos(mid))
        write(folder / (mid+".json"), dict(data, request_sha256=sha(canonical(data))))

    def pos(self, mid=None):
        place = dict(branch=self.key[-1], run=self.run, run_sha256=self.digest, map="flow",
                     object=dict(kind="flow_node", id="f-clean", version="v1"), context=self.study)
        return dict(place=place, viewport=dict(map="flow", x=0, y=0, zoom=1), filters={},
                    breakpoint=self.bp, version=self.version,
                    discussion=dict(task_id=self.task, message_id=mid, start=self.caret, end=self.caret))

    def canvas(self):
        branch = "b" if self.tree else "a"
        run = self.ids[f"$run:{self.sid}/{branch}"]
        obj = dict(kind="flow_node", id="f-clean") if self.tree else dict(kind="run", id=run)
        table = None if self.tree else dict(table_id=self.table, row_key="x",
                     col_key="N" if self.clock.compare else "coefficient", visible=not self.narrow)
        return dict(branch=branch, object=dict(obj, version="v1"), depth=self.depth, table=table,
            viewport=dict(map="tree", x=24, y=40, zoom=1+self.depth),
            selection=dict(pieces=[dict(run=run, record=self.sid+"1", start=0, end=2)]))

    def event(self, kind, mid=None):
        seq = len(self.activity)+1
        item = dict(seq=seq, at=self.clock.at, type=kind, actor="researcher",
                    request_id=mid if kind == "discuss_send" else self.sid+"-act-"+str(seq))
        if kind.startswith("discuss"):
            item["pos"] = self.pos(mid)
            if kind == "discuss_read":
                item["pos"]["discussion"].update(scroll=dict(message_id=mid, offset=12))
        if kind in ("view", "decide"):
            c = self.canvas()
            run = c["selection"]["pieces"][0]["run"]
            place = dict(branch=c["branch"], run=run, map="tree", object=c["object"], context=self.study,
                         run_sha256=sha((self.root / "runs" / run / "run.json").read_bytes()))
            if kind == "view":
                item["pos"] = dict(place=place, viewport=c["viewport"], filters={}, breakpoint=None, version=None,
                    discussion=None, depth=c["depth"], selection=c["selection"],
                    table=dict({k: v for k, v in c["table"].items() if k != "visible"}, scroll=[0, 0])
                    if c["table"] else None)
            else:
                item.update(place=place, ref="synthetic-decision")
        if kind == "leave":
            item["events_seq"] = len(self.clock.jobs)
        self.activity.append(item)

    def checkpoint(self):
        pos = self.pos()
        content = dict(kind="discussion", place=pos["place"], viewport=pos["viewport"], selection=self.selection,
                       editor=dict(surface="discussion", target=self.task, fields=dict(draft=self.draft),
                                   focus=dict(field="draft", start=self.caret, end=self.caret, direction="none")),
                       anchors=[], events_seq=len(self.clock.jobs))
        write(self.dir / "breakpoints" / self.bp / f"v{self.version}.json",
              dict(**content, request_id=self.bp+"-"+str(self.version), sha256=sha(canonical(content))))

    def displays(self):
        return read(ROOT / "screens" / (self.screen+".json"))["displays"]

    def env(self):
        data = self.displays()
        for d in data:
            del d["work_area"]
        return sha(canonical(data))[:16]

    def panel(self, kind):
        if kind == "float":
            return self.float_box
        return self.geometry["local" if kind == "window" and self.screen == "single" else kind]

    def layout_event(self, kind, actor="system", **data):
        seq = len(self.log)+1
        self.log.append(dict(type=kind, seq=seq, at=self.clock.at, actor=actor, data=data,
                             env=self.env(), request_id=self.sid+"-layout-"+str(seq)))

    def save(self, source):
        version = self.versions.get(self.env(), 0)+1
        self.versions[self.env()] = version
        self.layout_event("applied", "researcher", version=version, source=source)
        def box(key):
            return dict(zip("xywh", self.panel(key)))
        value = dict(schema="ariadne.layout/v1", study=self.study, env=self.env(), displays=self.displays(),
                     main=dict(box("main"), display=0, maximized=False), focus_mode=False, source=source,
                     discussion=dict(container=self.kind, right=dict(width=380), bottom=dict(height=280),
                                     window=dict(box("window"), display=int(self.screen == "dual")),
                                     **{"float": box("float")}), at=self.clock.at,
                     request_id=self.log[-1]["request_id"], base_version=version-1)
        write(self.layout_dir / "envs" / self.env() / f"v{version}.json", value)
        self.memory[self.screen] = value

    def move(self, op):
        old, previous_env = self.kind, self.env()
        switching = op in ("plug", "unplug")
        if switching:
            self.screen = "dual" if op == "plug" else "single"
            self.layout_event("env_changed", old=previous_env, new=self.env(), displays=self.displays())
            if self.screen in self.memory:
                self.kind = self.memory[self.screen]["discussion"]["container"]
            else:
                self.kind = "float"
                self.layout_event("fit", container=self.kind, activity="read" if self.focus == "table" else "type")
            self.layout_event("window", windows=self.windows())
            self.auto = self.preview = self.mode == "immediate"
        else:
            self.kind = {"resize":"float", "lab":"window", "meeting":"bottom", "apply":"bottom"}.get(op, op)
            if op == "resize":
                self.float_box = self.geometry["resized"]
            self.preview = self.auto = False
        if (old == "window") != (self.kind == "window"):
            self.layout_event("handoff", state="start", epoch=self.epoch, version=self.version)
            self.epoch += 1
            self.layout_event("handoff", state="done", epoch=self.epoch, version=self.version)
            if self.focus == "discussion":
                self.change(self.focus, "handoff")
        if not switching:
            source = "used"
            if op in ("lab", "meeting"):
                self.layout_event("preset_applied", "researcher", name=op)
                source = "preset:"+op
            self.save(source)

    def windows(self):
        data = [dict(role="main", display=0, bounds=self.geometry["main"], container=self.kind, geometry="simulated")]
        if self.kind == "window":
            data.append(dict(role="discussion", display=int(self.screen == "dual"), bounds=self.panel("window"),
                             container="window", geometry="simulated"))
        return data

    def change(self, focus, cause="user"):
        if cause == "handoff" or self.focus != focus:
            self.changes.append({"at": self.clock.at, "from": self.focus+"-input", "to": focus+"-input", "cause": cause})
        self.focus = focus

    def advance(self, step):
        self.changes = []
        op = step["op"]
        if op in ("node", "float", "bottom", "right", "window", "resize", "apply", "lab", "meeting", "plug", "unplug"):
            self.move(op)
        elif op.startswith("save-"):
            write(self.layout_dir / "presets" / op[5:] / "v1.json", [self.memory[self.screen]])
        elif op in ("tree", "model", "data", "evidence", "discussion"):
            self.depth = ["tree", "model", "data", "evidence", "discussion"].index(op)
            self.event("view")
        elif op in ("all", "text", "view-a"):
            self.change("table")
            self.tree, self.depth, self.table = False, 0, "all" if op == "view-a" else op
            self.event("view")
        elif op in ("yi", "reopen"):
            self.focus = "discussion"
            self.event("open_study")
        elif op in ("decide", "leave"):
            self.event(op)
        elif op == "type":
            word = self.strings[step["insert"]]["text"]
            self.change("discussion")
            self.draft = self.draft[:self.caret] + word + self.draft[self.caret:]
            self.caret += len(word)
            self.version += 1
            self.checkpoint()
            self.event("discuss_draft")
        elif op == "send":
            msg = self.ids["$msg:v333/1"] = "send-1"
            self.request(msg, self.draft)
            self.event("discuss_send", msg)
            self.messages.append(msg)
            for actor in self.doc["assistants"]:
                self.turn(actor, msg)
            self.draft, self.caret, self.preview, self.auto = "", 0, True, True
        elif op == "reply":
            self.turn("three", self.first, "end")
        elif op == "narrow":
            self.narrow = True
        elif op == "quiet":
            self.quiet = True
        elif op in ("suggest", "retry") and not self.quiet:
            self.advice = self.ids["$suggestion:"+step["step"]] = "suggest-"+step["step"]
            self.layout_event("suggested", suggestion_id=self.advice, container="bottom",
                              targets=[dict(id=t+"/"+c, visible=True) for t in self.doc["tables"] for c in self.doc["targets"]])
            self.feedback.append(dict(type="shown", suggestion_id=self.advice, at=self.clock.at,
                 round_id=dict(study=self.study, node=dict(branch="a", object=dict(kind="run", id=self.ids["$run:jia/a"])),
                               decision_seq=0), scenario="compare_tables/difficulty" if self.narrow else "write_draft/after_decision",
                 layout_id=canonical(dict(container="bottom", display=0)).decode(), reason="synthetic"))
        elif op == "ignore":
            self.layout_event("feedback", suggestion_id=self.advice, response="ignored")
            self.feedback.append(dict(type="response", suggestion_id=self.advice, response="ignored", at=self.clock.at))
            self.advice = None
        elif op in ("preview", "expire", "dismiss"):
            self.preview, self.auto = op != "dismiss", op == "expire"

    def edge(self):
        return dict(p05_seq=len(self.activity), layout_seq=len(self.log), breakpoint=dict(id=self.bp, version=self.version),
                    epoch=self.epoch, versions=self.versions.copy())

    def snapshot(self, step):
        options = ["node", "float", "right", "bottom"]
        if self.screen == "dual":
            options.append("window")
        who = "discussion" if self.kind == "window" else "main"
        talk = dict(rendered_task_id=self.task, node=dict(branch=self.key[-1], object=dict(kind="flow_node", id="f-clean")),
                    header=f"{self.info['label']} / {self.key[-1].upper()} / f-clean", messages=list(self.messages),
                    citations=[dict(id=m["id"], version=m["version"]) for m in self.materials],
                    input=dict(text=self.draft, caret=self.caret, selection=[self.caret]*2),
                    read_scroll=dict(message_id=self.first, offset=12))
        return dict(step=step, at=self.clock.at, study=self.study, windows=self.windows(), canvas=self.canvas(),
                    discussion=talk, panels=[dict(container=self.kind, window=who, rect=self.panel(self.kind),
                    visible=not (self.tree and self.kind == "node" and self.depth < 4))],
                    preview=dict(visible=self.preview, auto_opened=self.auto, options=options if self.preview else []),
                    advice=dict(visible=bool(self.advice), suggestion_id=self.advice),
                    focus=dict(testid=self.focus+"-input", surface=self.focus), focus_events=self.changes,
                    owner=dict(window=who, epoch=self.epoch),
                    logs=dict(p05_seq=len(self.activity), p04_seq=len(self.clock.jobs), layout_seq=len(self.log),
                              breakpoint=dict(id=self.bp, version=self.version)))


def assemble(root, doc, case, ids):
    class Clock:
        jobs = []
        compare = case["id"] == "V334"
        at = "2026-06-01T00:00:00Z"
    sessions = {"jia": Session(root, doc, "jia", case["initial"], ids, Clock, case["id"] == "V333-send"),
                "yi": Session(root, doc, "yi", dict(screen="single", container="right", focus="discussion",
                              mode="icon", draft=None, caret=0), ids, Clock)}

    def edge():
        requests = {}
        for pattern in ("requests/*.json", "*/messages/*.json"):
            for path in (root / "discussions").glob(pattern):
                requests[str(path.relative_to(root))] = sha(path.read_bytes())
        return dict(synthetic=True, case=case["id"], studies={k+"@synthetic": v.edge() for k, v in sessions.items()},
                    p04_seq=len(Clock.jobs), requests=requests)

    write(root / "start.json", edge())
    current, trace = sessions["jia"], []
    now = datetime(2026, 6, 1, tzinfo=timezone.utc)
    for step in case["steps"]:
        op = step["op"]
        now += timedelta(seconds=step.get("seconds", 0.2 if op == "type" else 1))
        Clock.at = now.isoformat().replace("+00:00", "Z")
        if op in ("yi", "reopen"):
            current = sessions["yi" if op == "yi" else "jia"]
        current.advance(step)
        trace.append(current.snapshot(step["step"]))
    for session in sessions.values():
        lines(session.dir / "activity.jsonl", session.activity)
        lines(session.layout_dir / "events.jsonl", session.log)
        lines(session.layout_dir / "feedback.jsonl", session.feedback)
    lines(root / "events.jsonl", Clock.jobs)
    lines(root / "trace.jsonl", trace)
    write(root / "bindings.json", dict(synthetic=True, ids=ids))
    write(root / "end.json", edge())


if __name__ == "__main__":
    unittest.main()
