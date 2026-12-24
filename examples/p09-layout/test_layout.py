"""Synthetic P09. Real archives, selections and store journal. Simulated desktop, P05 and layout traces."""
from contextlib import redirect_stdout
from copy import deepcopy
import io
from datetime import datetime, timedelta, timezone
import csv
import hashlib
import http.client
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from urllib.parse import urlsplit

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


CHECKER = runpy.run_path(str(ROOT/"check.py"))
study = CHECKER["study"]


def run_checker(args, replay=False):
    # Use exactly the CLI entry point, keeping its content-keyed compare cache for this suite.
    buf = io.StringIO()
    try:
        with redirect_stdout(buf):
            CHECKER["cli"](list(map(str, args)), replay)
    except SystemExit as exc:
        return (exc.code if type(exc.code) is int else 1), buf.getvalue()+str(exc.code)
    return 0, buf.getvalue()


def invoke(script, *args, errors=(), replay=False):
    if script == ROOT/"check.py" and (replay or args[0] == "--bindings"):
        code, output = run_checker(args, replay)
    else:
        proc = subprocess.run([sys.executable, "-I", script, *args], capture_output=True, text=True, timeout=60)
        code, output = proc.returncode, proc.stdout + proc.stderr
    if "Traceback" in output or (errors and (not code or any(e not in output for e in errors))):
        raise AssertionError(f"expected refusal {errors}, got {code}: {output}")
    if not errors and (code or "PASS" not in output):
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


def prepare_selections(cli, base, bindings, branches=BRANCHES, phase="workspace", expected="ok"):
    """Use the loopback API, retaining the exact bytes written by Ariadne."""
    work = base / phase
    work.mkdir()
    with subprocess.Popen([cli, "serve", "-runs", base / "runs", "-workspace", work],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as server:
        try:
            info = json.loads(server.stdout.readline())
            addr = urlsplit(info["url"])
            if addr.scheme != "http" or addr.hostname != "127.0.0.1":
                raise AssertionError("local serve required")
            for key in branches:
                sid, branch = key.split("/")
                rid = bindings["$run:"+key]
                src = base / "runs" / rid / "evidence/files" / (sid+".csv")
                with src.open(encoding="utf8", newline="") as stream:
                    picks = [dict(run=rid, record=r["comment_id"], start=0, end=len(r["text"]))
                             for r in list(csv.DictReader(stream))[:2]]
                ctx = dict(study=sid, branch=branch, run=rid, map="flow",
                           object=dict(kind="flow_node", id="f-clean"), anchor=None, sample=[], time=None)
                data = dict(request_id=sha((rid+"/"+phase).encode())[:32], context=ctx, items=picks, note="synthetic")
                conn = http.client.HTTPConnection(addr.hostname, addr.port, timeout=20)
                try:
                    conn.request("POST", "/v1/selections", json.dumps(data),
                                 {"Content-Type":"application/json", "Authorization":"Bearer "+info["token"]})
                    response = conn.getresponse()
                    result = json.loads(response.read())
                    if response.status not in (200, 201) or result.get("status") != expected:
                        raise AssertionError((key, response.status, result))
                    path = work / "selections" / result["id"] / "selection.json"
                    print(f"  selection {key} HTTP {response.status} {result['status']}", file=sys.stderr)
                    if read(path) != result:
                        raise AssertionError("selection archive differs from response")
                finally:
                    conn.close()
        finally:
            server.stdin.close()
            server.wait(timeout=15)
    if server.returncode:
        raise AssertionError("serve failed")
    return work


def selection_ref(root, run):
    path, = [p for p in (root / "selections").glob("*/selection.json") if read(p)["context"]["run"] == run]
    return dict(id=path.parent.name, sha256=sha(path.read_bytes()))


def probe_jobs(base, ids, mode=None):
    work = base / ("probe-"+mode if mode else "probe")
    work.mkdir()
    tasks = []
    for key in ("jia/b", "yi/a"):
        sid, branch = key.split("/")
        ref = selection_ref(base / "workspace", ids["$run:"+key])
        task = dict(task_id="task-"+sid, study=sid, synthetic=True, branch=branch, selection=ref["id"],
                    channel="mock", goal=read(ROOT / "strings.json")["strings"]["base"]["text"])
        turns = []
        for actor in ("one", "two", "three"):
            response = read(ROOT / "model" / (actor+".json"))["turns"][0]["response"]
            turns.append(dict(actor=actor, provider=response["request_id"], tokens=sum(response["usage"].values())))
        tasks.append(dict(task=task, message="question-"+sid, turns=turns))
    command = [base / "jobs_probe", work] + ([mode] if mode else [])
    subprocess.run(command, input=canonical(tasks), check=True, timeout=30)
    return work / "events.jsonl"


def renumber(root, path, data, field, delta, sid="jia"):
    """Move a history boundary and all subsequent trace counters together."""
    for seq, item in enumerate(data, 1):
        item["seq"] = seq
    lines(path, data)
    for key in ("start", "end"):
        file = root/(key+".json")
        edge = read(file)
        owner = edge if field == "p04_seq" else edge["studies"][sid+"@synthetic"]
        owner[field] += delta
        write(file, edge)
    trace = rows(root/"trace.jsonl")
    for row in trace:
        if field == "p04_seq" or row["study"]["id"] == sid:
            row["logs"][field] += delta
    lines(root/"trace.jsonl", trace)


def alter_history(root, change):
    path = root/"sessions/jia@synthetic/activity.jsonl"
    data = rows(path)
    history = data[:read(root/"start.json")["studies"]["jia@synthetic"]["p05_seq"]]
    drafts = [row for row in history if row["type"] == "discuss_draft"]
    draft = drafts[0]
    if change == "missing":
        data.remove(draft)
        renumber(root, path, data, "p05_seq", -1)
        return
    if change == "shared":
        draft["pos"] = drafts[1]["pos"]
    if change == "cursor":
        draft["type"] = "cursor"
    if change == "read":
        draft["type"] = "discuss_read"
        draft["pos"] = next(row["pos"] for row in history if row["type"] == "discuss_read")
    if change == "send":
        draft["type"] = "discuss_send"
        draft["pos"]["discussion"]["message_id"] = draft["request_id"]
    lines(path, data)


def move_job(data, at, *fields):
    """Move the times that a job reports along with its events."""
    for field in fields:
        if field in data:
            data[field] = at


def append_job(root, duplicate):
    path = root/"events.jsonl"
    data = rows(path)
    request = "extra-historical"
    job = "job-"+sha(request.encode())[:32]
    extra = [deepcopy(r) for r in data if r["job_id"] == data[1]["job_id"]]
    for row in extra:
        row.update(at=data[-1]["at"], job_id=job)
        d = row["data"]
        d.update(request_id=request, job_id=job, origin_step=request)
        move_job(d, row["at"], "began_at", "ended_at")
        if not duplicate:
            d["step_key"] = "another-step"
        if "receipt" in d:
            d["receipt"]["job_id"] = job
    renumber(root, path, data+extra, "p04_seq", len(extra))


def history_feedback(root, change):
    file = root/"layouts/jia@synthetic/feedback.jsonl"
    feedback = rows(file)
    shown, response = feedback[:2]
    if change == "shown":
        shown["response"] = "accepted"
        feedback.pop(1)
    elif change == "reason":
        response.update(type="reason", text="synthetic")
    elif change == "ignored":
        response["response"] = "ignored"
    elif change in ("after_decision", "extra"):
        more = [dict(r, suggestion_id="other") for r in feedback[:2]]
        if change == "after_decision":
            more[0]["scenario"] = "compare_tables/after_decision"
        feedback[2:2] = more
    elif change == "scenario":
        shown["scenario"] = "write_draft/difficulty"
    elif change == "late":
        response["at"] = rows(root/"trace.jsonl")[0]["at"]
    elif change in ("decision", "stale"):
        path = root/"sessions/jia@synthetic/activity.jsonl"
        data = rows(path)
        place = data[1]["pos"]["place"]
        data.insert(1, dict(type="decide", place=place, at=data[0]["at"], actor="researcher", study=study("jia"),
                            request_id="early-decision", ref="decision-2"))
        renumber(root, path, data, "p05_seq", 1)
        shown["at"] = response["at"] = rows(root/"events.jsonl")[1]["at"]
        shown["round_id"]["decision_seq"] = 2 if change == "decision" else 0
        feedback[2]["round_id"]["decision_seq"] = 2
    lines(file, feedback)



def past_readings(root, change=None):
    path = root/"sessions/jia@synthetic/activity.jsonl"
    data = rows(path)
    last = next(r for r in data if r["type"] == "discuss_read")
    earlier = deepcopy(last)
    earlier["request_id"] = "read-earlier"
    pos = earlier["pos"]
    discussion = pos["discussion"]
    if change == "run":
        pos["place"]["run"] = read(root/"bindings.json")["ids"]["$run:yi/a"]
    elif change == "place":
        del pos["place"]
    elif change == "task_id":
        discussion["task_id"] = "task-yi"
    elif change in ("message_id", "future", "unknown"):
        discussion["message_id"] = {"message_id":"question-yi", "unknown":"absent",
                                    "future":rows(root/"events.jsonl")[1]["job_id"]}[change]
    elif change == "scroll":
        discussion["scroll"]["message_id"] = "question-yi"
    elif change == "offset":
        discussion["scroll"]["offset"] = -1
    elif change == "version":
        pos["version"] += 1
    index = data.index(last)
    data[index:index] = [earlier, dict(deepcopy(last), request_id="read-again")]
    renumber(root, path, data, "p05_seq", 2)


def zoom_history(root, change=None):
    path = root/"sessions/jia@synthetic/activity.jsonl"
    data = rows(path)
    event = next(e for e in data if e["type"] == "discuss_draft")
    pos = event["pos"]
    file = path.parent/"breakpoints/bp-jia/v2.json"
    version = read(file)
    if change != "draft":
        event["type"] = "cursor"
        version["editor"]["fields"]["draft"] = ""
        version["editor"]["focus"].update(start=0, end=0)
        pos["discussion"].update(start=0, end=0)
    zoom = 0 if change == "zero" else 2
    pos["viewport"]["zoom"] = zoom
    version["viewport"]["zoom"] = 3 if change == "mismatch" else zoom
    if change == "filters":
        pos["filters"] = {"unit": "a"}
    version["sha256"] = sha(canonical({k:v for k,v in version.items() if k not in ("request_id", "sha256")}))
    write(file, version)
    lines(path, data)


def past_decision(root, kind="decide", change=None):
    path = root/"sessions/jia@synthetic/activity.jsonl"
    data = rows(path)
    ids = read(root/"bindings.json")["ids"]
    clock = rows(root/"events.jsonl")
    stamp = datetime.strptime(clock[0]["at"][:19], "%Y-%m-%dT%H:%M:%S")
    early = (stamp-timedelta(seconds=2)).isoformat()+"Z"
    later = (stamp-timedelta(seconds=1)).isoformat()+"Z"
    place = deepcopy(next(r["pos"]["place"] for r in data if r["type"] == "discuss_send"))
    place["object"] = dict(kind="record", id="jia1", version="v1")
    place["context"]["object"] = dict(kind="record", id="jia1")
    material = read(root/"discussions/task-jia/materials/v1.json")[0]
    piece = {k:material[k] for k in ("run", "start", "end")}
    piece["record"] = material["id"]
    pos = dict(place=deepcopy(place), viewport=dict(map="flow", x=0, y=0, zoom=1), filters={},
               breakpoint=None, version=None, discussion=None, depth=0, table=None, selection=dict(pieces=[piece]))
    view = dict(type="view", actor="researcher", study=study("jia"), at=early, request_id="prior-view", pos=pos)
    event = dict(type=kind, actor="researcher", study=study("jia"), at=early, request_id="prior-decision", place=place,
                 ref="auth-0001" if kind == "run_request" else "decision-2")
    node = dict(branch="b", object=deepcopy(place["context"]["object"]))
    if change in ("study", "view-study"):
        (pos["place"] if change.startswith("view") else place)["context"]["study"] = "yi"
    if change in ("run", "view-run"):
        (pos["place"] if change.startswith("view") else place)["run"] = ids["$run:yi/a"]
    if change == "absent":
        pos["place"]["object"]["id"] = pos["place"]["context"]["object"]["id"] = "absent"
    if change in ("empty", "slash", "boolean"):
        event["ref"] = {"empty":"", "slash":"bad/ref", "boolean":True}[change]
    if change == "no-view":
        view = dict(type="open_study", actor="researcher", study=study("jia"), request_id="prior-open", at=early)
    data.insert(0, view)
    index = 1
    if change == "typed":
        index = next(i for i,r in enumerate(data) if r["type"] == "discuss_read")
        event["at"], later = clock[0]["at"], clock[1]["at"]
        for row in data[index:index+2]:
            row["at"] = clock[2]["at"]
    data.insert(index, event)
    renumber(root, path, data, "p05_seq", 2)
    shown = dict(type="shown", suggestion_id="earlier", at=later, reason="synthetic",
                 scenario="read_source/"+("difficulty" if change == "difficulty" else "after_decision"),
                 layout_id=canonical(dict(container="bottom", display=0)).decode(),
                 round_id=dict(study=dict(id="jia", synthetic=True), node=node, decision_seq=index+1))
    accepted = dict(type="response", suggestion_id="earlier", at=later, response="accepted")
    feedback = [shown, accepted]
    if change in ("duplicate", "other-node"):
        second = deepcopy(shown)
        if change == "other-node":
            second["round_id"]["node"]["object"]["id"] = "jia2"
            other = deepcopy(view)
            other["request_id"] = "other-view"
            q = other["pos"]
            q["place"]["object"]["id"] = q["place"]["context"]["object"]["id"] = "jia2"
            selected = q["selection"]["pieces"][0]
            selected.update(record="jia2", end=read(root/"discussions/task-jia/materials/v1.json")[1]["end"])
            other["at"] = later
            data.insert(2, other)
            renumber(root, path, data, "p05_seq", 1)
            second["at"] = clock[0]["at"]
        feedback.extend([dict(second, suggestion_id="another"),
                         dict(accepted, suggestion_id="another", at=second["at"])])
    lines(root/"layouts/jia@synthetic/feedback.jsonl", feedback)


def change_run(record, field):
    source, script, _ = record["files"]
    step = record["steps"][0]
    stage = step["stages"][0]
    if field == "rows":
        source["rows"] = 999
    elif field == "null":
        source.update(rows=None, rows_reason="missing")
    elif field == "rows_reason":
        del script["rows_reason"]
    elif field == "role":
        del source["role"]
    elif field == "duration_ms":
        del step[field]
    elif field == "short":
        step["duration_ms"] = 0
        stage["duration_ms"] = 1
    elif field == "step":
        for output in (record["outputs"], step["outputs"]):
            output[0]["step"] = "other"
    elif field == "stderr":
        stage["stderr"] = "manifest.json"
    elif field == "alias":
        stage["stderr"] = record["env_probes"][0]["stderr"]
    elif field == "stdout":
        stage["stdout"] = "manifest.json"
    elif field == "errors":
        record["errors"] = ["failure"]
    elif field == "error":
        stage["error"] = "failure"
    else:
        raise AssertionError(field)


def reseal(folder, record, comparison):
    """Update all integrity references after a deliberate change on a private copy."""
    for entry in record["inventory"]:
        name = entry["path"]
        raw = (folder/name).read_bytes()
        entry["sha256"] = sha(raw)
        for prefix, snapshots in (("outputs/", record["outputs"] + record["steps"][0]["outputs"]),
                                  ("evidence/reference/", record["reference_files"])):
            for item in snapshots:
                if prefix+item["path"] == name:
                    item.update(sha256=sha(raw), size=len(raw))
    write(folder/"run.json", record)
    digest = sha((folder/"run.json").read_bytes())
    comparison["run_json_sha256"] = digest
    (folder/"comparison.json").write_text(json.dumps(comparison, ensure_ascii=False, indent=2)+"\n")
    ledger = folder.parent/"RECEIPTS.jsonl"
    entries = [json.loads(line) for line in ledger.read_bytes().splitlines() if line.strip()]
    for entry in entries:
        if entry["run_id"] == folder.name:
            entry["run_json_sha256"] = digest
    lines(ledger, entries)


def regenerate_comparison(cli, folder):
    (folder/"comparison.json").unlink()
    subprocess.run([cli, "baseline", "compare", folder], check=True, capture_output=True, timeout=30)
    return read(folder/"comparison.json")["reproduced"]


def corrupt_archive(cli, folder, field):
    record, comparison = read(folder/"run.json"), read(folder/"comparison.json")
    step = record["steps"][0]
    if field in ("role", "workdir"):
        del step[field]
    elif field == "program":
        del step["stages"][0][field]
    elif field in ("estimate.txt", "sample.csv", "membership.csv", "units.csv", "tables.csv"):
        (folder/"outputs/out"/field).write_bytes(b"")
    elif field == "other-unit":
        path = folder/"outputs/out/units.csv"
        data = list(csv.reader(path.read_text().splitlines()))
        unit = next(row for row in data[2:] if int(row[4]) > 0)
        unit[3] = str(int(unit[4])/int(unit[5]))
        with path.open("w", newline="") as stream:
            csv.writer(stream, lineterminator="\n").writerows(data)
    elif field == "jia-sample.csv":
        (folder/"evidence/reference"/field).write_bytes(b"")
    elif field == "both-se":
        for file in ("outputs/out/estimate.txt", "evidence/reference/text.txt"):
            path = folder/file
            path.write_text(path.read_text().replace(comparison["numeric_details"]["se"]["run"]["raw"], "999"))
    elif field in ("raw", "line", "text"):
        del comparison["numeric_details"]["estimate"]["run"][field]
    elif field == "estimate":
        comparison["numeric_details"]["estimate"]["run"]["raw"] = "999"
    elif field == "added_count":
        comparison["membership_details"]["added_count"] = 1
    else:
        raise AssertionError(field)
    reseal(folder, record, comparison)
    if field in ("both-se", "other-unit") and not regenerate_comparison(cli, folder):
        raise AssertionError("mutated sides must still agree")


ARCHIVE_CASES = ("estimate.txt", "sample.csv", "membership.csv", "units.csv", "tables.csv",
                 "jia-sample.csv", "role", "workdir", "program", "raw", "line", "text",
                 "estimate", "added_count", "both-se", "other-unit")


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
        old_binary = os.environ.get("ARIADNE_BIN")
        os.environ["ARIADNE_BIN"] = str(cli)
        if old_binary is None:
            cls.addClassCleanup(os.environ.pop, "ARIADNE_BIN")
        else:
            cls.addClassCleanup(os.environ.__setitem__, "ARIADNE_BIN", old_binary)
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
        prepare_selections(cli, cls.base, cls.bindings)
        # Only the archive corruption test needs a private writable copy.
        cls.replay_runs = cls.base / "replay-runs"
        shutil.copytree(runs, cls.replay_runs)
        # Keep the file and go.mod under the same spelling of macOS /var or /private/var.
        subprocess.run(["go", "build", "-o", cls.base / "jobs_probe", "./examples/p09-layout/jobs_probe.go"],
                       cwd=ROOT.parents[1], env=env, check=True, timeout=120)
        cls.real_jobs = probe_jobs(cls.base, cls.bindings)
        cls.past_jobs = probe_jobs(cls.base, cls.bindings, "history")
        cls.controls = probe_jobs(cls.base, cls.bindings, "resolution-controls")
        cls.doc = read(ROOT / "scenarios.json")
        cls.cases = {case["id"]: case for case in cls.doc["cases"]}

    def check_history_change(self, stage, field, value):
        root = self.fixture("V332", extended=True)
        path = root/"events.jsonl"
        original = path.read_bytes()
        self.check(root)
        events = rows(path)
        request = "past-lost" if stage == "abandoned" else "past-turn"
        event, = [r for r in events if r["type"] == stage and r["data"]["request_id"] == request]
        target = event["data"]
        *keys, name = field.split(".")
        for key in keys:
            target = target[key]
        self.assertNotEqual(target.get(name), value)
        target[name] = value
        try:
            lines(path, events)
            self.check(root, event["job_id"], field)
        finally:
            path.write_bytes(original)
        self.check(root)

    def test_external_exit_evidence(self):
        self.check_history_change("resolved", "resolution.exit_evidence", "synthetic")

    def test_external_artifact(self):
        self.check_history_change("resolved", "resolution.artifact", "run-1")

    def test_provider_mismatch(self):
        self.check_history_change("resolved", "resolution.provider_id", "different-request")

    def test_unconfirmed_usage(self):
        self.check_history_change("resolved", "resolution.confirm_usage", False)

    def test_negative_usage(self):
        self.check_history_change("resolved", "resolution.usage", -1)

    def test_usage_conflict(self):
        self.check_history_change("resolved", "usage_conflict", True)

    def test_resolution_settlement(self):
        self.check_history_change("settled", "usage.offline-turn", 9)

    def test_history_requires_query(self):
        self.check_history_change("abandoned", "resolution.not_found", False)

    def test_abandon_without_query(self):
        path = probe_jobs(self.base, self.bindings, "history-no-query")
        events = rows(path)
        abandoned, = [r["data"] for r in events if r["type"] == "abandoned"]
        self.assertEqual(abandoned["request_id"], "past-lost")
        self.assertIs(abandoned["resolution"]["not_found"], False)
        self.assertFalse(abandoned.get("executed"))
        self.assertFalse(abandoned.get("accepted"))
        self.assertEqual(abandoned["cost_state"], "settled")
        self.observe_history(events)

    def test_unknown_cost_hold(self):
        events = self.resolution_controls("hold")
        last = events[-1]["data"]
        self.assertEqual((last["exec"], last["outcome"], last["cost_state"]),
                         ("exited", "abandoned", "unknown"))
        last["resolution"]["accept_unknown_cost"] = False
        with self.assertRaisesRegex(ValueError, "resolution.accept_unknown_cost"):
            self.observe_history(events)

    def test_already_settled_usage(self):
        events = self.resolution_controls("charged")
        self.assertEqual([r["type"] for r in events[-2:]], ["settled", "resolved"])
        resolution = events[-1]["data"]["resolution"]
        self.assertNotIn("confirm_usage", resolution)
        resolution["usage"] += 1
        with self.assertRaisesRegex(ValueError, "resolution.usage"):
            self.observe_history(events)

    def test_external_failure_or_stop(self):
        for outcome in ("failed", "stopped"):
            with self.subTest(outcome=outcome):
                events = self.resolution_controls(outcome)
                self.assertEqual(events[-1]["type"], "resolved")
                self.assertEqual(events[-1]["data"]["outcome"], outcome)

    def resolution_controls(self, request):
        events = [r for r in rows(self.controls) if r["data"].get("request_id") == request]
        self.assertTrue(events, request)
        self.observe_history(events)
        return events

    @staticmethod
    def observe_history(events):
        registry = CHECKER["Registrations"](False)
        for event in events:
            registry.observe(event, "history")

    def test_job_recovery_and_ancestry(self):
        root = self.fixture("V332", extended=True)
        path = root/"events.jsonl"
        original = rows(path)
        self.assertEqual([r["type"] for r in original[38:] if r["type"] in ("unverified", "resolved", "abandoned")],
                         ["unverified", "resolved", "unverified", "abandoned"])
        self.check(root)
        by_request = {r["data"]["request_id"]:r["job_id"] for r in original if r["type"] == "registered"}
        # A continuation may cross tasks if its origin matches.
        cross = deepcopy(original)
        other = next(r["data"] for r in original if r["job_id"] == by_request["question-yi-one"])
        for row in cross[38:]:
            if row["data"]["request_id"] == "past-retry":
                row["data"].update(continues=other["job_id"], origin_step=other["origin_step"])
        lines(path, cross)
        self.check(root)
        lines(path, original)
        for change in ("context_id", "context_sha256", "parent-yi", "parent-later", "parent-missing",
                       "tool-parent", "continues", "unknown", "resolved", "abandoned"):
            with self.subTest(change=change):
                data = deepcopy(original)
                target = "past-tool" if change.startswith("parent") else "past-retry"
                for row in data[38:]:
                    d = row["data"]
                    if change.startswith("context") and row["type"] == "unverified" and d["kind"] == "model_turn":
                        d[change] = "question-yi" if change == "context_id" else "g"*64
                    elif change in ("resolved", "abandoned") and row["type"] == change:
                        d["request_id"] = "wrong"
                    elif change == "unknown" and row["type"] == "unverified":
                        row["type"] = "unknown_snapshot"
                    elif d["request_id"] == target:
                        if change.startswith("parent"):
                            d["parent"] = {"parent-yi":by_request["question-yi-one"],
                                           "parent-later":by_request["past-retry"],
                                           "parent-missing":"job-absent"}[change]
                        if change == "tool-parent":
                            d.update(kind="tool_call", parent=by_request["past-tool"], tool="suggest",
                                     call_id="second-call", arguments_sha256="0"*64)
                        if change == "continues":
                            d["continues"] = by_request["past-turn"]
                lines(path, data)
                field = "parent" if "parent" in change else ("request_id" if change in ("resolved", "abandoned") else change)
                try:
                    self.check(root, "job-", "unknown_snapshot" if change == "unknown" else field)
                finally:
                    lines(path, original)
                self.check(root)

    def test_version_viewports_and_earlier_reads(self):
        for change in (None, "draft", "filters", "mismatch", "zero"):
            with self.subTest(viewport=change):
                root = self.fixture("V332", history=True)
                zoom_history(root, change)
                self.check(root, *(("zoom",) if change in ("zero", "mismatch") else ()))
        for change in (None, "message_id", "task_id", "run", "place", "unknown", "future", "scroll", "offset", "version"):
            with self.subTest(earlier=change):
                root = self.fixture("V332")
                past_readings(root, change)
                field = "message_id" if change in ("unknown", "future") else change
                self.check(root, *(("activity", field) if change else ()))
        self.check(self.fixture("V332"))

    def test_decision_authority_and_rounds(self):
        for kind in ("decide", "run_request"):
            for change, field in ((None, None), ("study", "study"), ("run", "run"), ("boolean", "ref"),
                                  ("empty", "ref"), ("slash", "ref"), ("no-view", "read_source"),
                                  ("typed", "read_source"), ("view-study", "study"), ("view-run", "run"),
                                  ("absent", "object"), ("difficulty", "trigger"), ("duplicate", "round"),
                                  ("other-node", None)):
                with self.subTest(kind=kind, change=change):
                    root = self.fixture("V332")
                    past_decision(root, kind, change)
                    self.check(root, *(("start", field) if field else ()))
                    if not field:
                        counts = CHECKER["trace_check"](root, replay=True)
                        self.assertEqual(counts["jia"]["read_source/after_decision", "accepted"],
                                         2 if change == "other-node" else 1)
            self.check(self.fixture("V334"))

    def test_history_activity_scenarios(self):
        for task, kind in (("compare_tables", "view"), ("browse", "view"),
                           ("write_draft", "discuss_draft"), ("discuss", "discuss_read")):
            with self.subTest(task=task):
                root = self.fixture("V332")
                past_decision(root)
                path = root/"sessions/jia@synthetic/activity.jsonl"
                data = rows(path)
                event = next(row for row in data[2:] if row["type"] == kind)
                place = event["pos"]["place"]
                times = rows(root/"events.jsonl")
                if kind == "view":
                    data[0]["pos"] = deepcopy(event["pos"])
                    if task == "browse":
                        data[0]["pos"]["table"] = None
                else:
                    # Put shown after the chosen activity but before the next.
                    for item in data[2:data.index(event)+1]:
                        item["at"] = times[0]["at"]
                    for item in data[data.index(event)+1:read(root/"start.json")["studies"]["jia@synthetic"]["p05_seq"]]:
                        item["at"] = times[2]["at"]
                lines(path, data)
                file = root/"layouts/jia@synthetic/feedback.jsonl"
                shown, response = rows(file)
                if kind != "view":
                    shown["at"] = response["at"] = times[1]["at"]
                shown["scenario"] = task+"/after_decision"
                shown["round_id"]["node"] = dict(branch=place["branch"], object=place["context"]["object"])
                lines(file, [shown, response])
                self.check(root)
                if task == "compare_tables":
                    data[0]["pos"]["table"]["table_id"] = "missing"
                    lines(path, data)
                    self.check(root, "table_id")

    def test_recomputed_run_metadata(self):
        root = Path(tempfile.mkdtemp(dir=self.base))
        shutil.copytree(self.base/"runs", root/"runs")
        shutil.copyfile(self.base/"bindings.json", root/"bindings.json")
        ledger = root/"runs/RECEIPTS.jsonl"
        for branch in BRANCHES:
            folder = root/"runs"/self.bindings["$run:"+branch]
            for field in ("rows", "null", "rows_reason", "role", "duration_ms", "short", "step",
                          "stderr", "alias", "stdout", "errors", "error"):
                with self.subTest(branch=branch, field=field):
                    record = read(folder/"run.json")
                    change_run(record, field)
                    reseal(folder, record, read(folder/"comparison.json"))
                    try:
                        reproduced = regenerate_comparison(self.base/"ariadne", folder)
                        gaps = read(folder/"comparison.json")["gaps"]
                        print(f"  {branch} {field} reproduced={reproduced} gaps={len(gaps)}", file=sys.stderr)
                        if field == "null":
                            self.assertTrue(gaps)
                        error = {"null":"gaps", "short":"duration_ms", "alias":"stderr"}.get(field, field)
                        errors = (error, "rows") if field == "null" else (error,)
                        invoke(ROOT/"check.py", "--bindings", root, errors=errors)
                    finally:
                        for dest in (ledger, folder/"run.json", folder/"comparison.json"):
                            shutil.copyfile(self.base/dest.relative_to(root), dest)
            invoke(ROOT/"check.py", "--bindings", root)

    def test_trace_census(self):
        history = self.fixture("V332", history=True, extended=True)
        zoom_history(history)
        past_readings(history)
        past_decision(history)
        archive = Path(tempfile.mkdtemp(dir=self.base))
        shutil.copytree(self.base/"runs", archive/"runs")
        shutil.copyfile(self.base/"bindings.json", archive/"bindings.json")
        runpy.run_path(str(ROOT/"test_census.py"))["census"](
            {"V332": self.fixture("V332"), "V334": self.fixture("V334"), "history":history},
            lambda root: run_checker(["--trace", root], replay=True),
            archive/"runs"/self.bindings["$run:jia/b"], self.base/"ariadne",
            lambda root: run_checker(["--bindings", root]))

    def test_history_job_registration_and_context(self):
        for duplicate in (False, True):
            root = self.fixture("V332")
            append_job(root, duplicate)
            self.check(root, *(("step_key", "job-") if duplicate else ()))
        for field in ("task_id", "registered", "context_sha256"):
            root = self.fixture("V332")
            append_job(root, False)
            path = root/"events.jsonl"
            data = rows(path)
            if field == "task_id":
                data[-1]["task_id"] = data[-1]["data"]["task_id"] = "task-yi"
            elif field == "registered":
                del data[-6]
            else:
                for row in data[-6:]:
                    row["data"]["context_sha256"] = "g"*64
            renumber(root, path, data, "p04_seq", -1 if field == "registered" else 0)
            self.check(root, "start", field, "job-")
        root = self.fixture("V333-send")
        path = root/"events.jsonl"
        data = rows(path)
        for task in ("task-yi", "task-jia"):
            bad = deepcopy(data)
            old = next(r["data"] for r in data if r["task_id"] == task and r["type"] == "registered")
            for row in bad[-18:]:
                row["data"].update(context_id=old["context_id"], context_sha256=old["context_sha256"])
            lines(path, bad)
            if task == "task-jia":
                # A real context is opaque, even when the same task reuses an ID.
                invoke(ROOT/"check.py", "--trace", root)
            self.check(root, "v333-send-07", "context_id", "job-")
            lines(path, data)
            self.check(root)

    def test_job_times(self):
        early, late = "2000-01-01T00:00:00Z", "2099-01-01T00:00:00Z"
        cases = {
            "began too early": ("began_at", {"exited began_at": early, "started began_at": early, "settled began_at": early}),
            "ended too early": ("ended_at", {"exited ended_at": early, "settled ended_at": early}),
            "ended too late": ("ended_at", {"exited ended_at": late, "settled ended_at": late}),
            "began at intent": ("began_at", {"intent began_at": "started"}),
            "ended at start": ("ended_at", {"started ended_at": "started"}),
            "empty": ("ended_at", {"started ended_at": None}),
            "moved": ("began_at", {"settled began_at": "intent"}),
            "dropped": ("ended_at", {"settled ended_at": ...}),
            "end moved": ("ended_at", {"settled ended_at": "settled"}),
            "began at the end": ("began_at", {"started began_at": ...}),
            "earlier version": (None, {stage+" "+field: ... for stage in ("started", "exited", "settled")
                                       for field in ("began_at", "ended_at")}),
            "filled in": (None, {"started began_at": ..., "exited began_at": ..., "exited ended_at": ...,
                                "settled began_at": "started"}),
            "filled in wrongly": ("began_at", {"started began_at": ..., "exited began_at": ..., "settled began_at": "intent"}),
            "accepted late": (None, {"exited ended_at": "intent", "settled ended_at": "intent"}),
            "corrected": (None, {"exited ended_at": "intent", "settled ended_at": "intent", "settled began_at": "intent"}),
            "corrected wrongly": ("began_at", {"exited ended_at": "started", "settled ended_at": "started",
                                               "settled began_at": "reserved"}),
        }
        for change, (field, edits) in cases.items():
            with self.subTest(change=change):
                root = self.fixture("V332")
                path = root/"events.jsonl"
                data = rows(path)
                job = next(r["job_id"] for r in reversed(data) if r["type"] == "settled" and "ended_at" in r["data"])
                own = {r["type"]: r for r in data if r["job_id"] == job}
                self.assertEqual(own["exited"]["data"]["kind"], "model_turn")
                for stage in ("exited", "settled"):
                    own[stage]["data"]["receipt"]["reply_sha256"] = "0"*64
                for name, value in edits.items():
                    stage, key = name.split()
                    if value is ...:
                        own[stage]["data"].pop(key, None)
                    else:
                        own[stage]["data"][key] = own[value]["at"] if value in own else value
                lines(path, data)
                self.check(root, *(("start", field, "job-") if field else ()))

    def test_ordinary_work_ends_after_it_began(self):
        times = runpy.run_path(str(ROOT/"check.py"))["Registrations"](False).times
        at = ["2026-01-01T00:00:0%dZ" % n for n in range(4)]
        times("intent", dict(job_id="a"), {}, at[0], "a")
        begun = dict(job_id="a", kind="tool_call", began_at=at[2])
        times("started", begun, dict(job_id="a"), at[2], "a")
        with self.assertRaisesRegex(ValueError, "ended_at before began_at"):
            times("exited", dict(begun, ended_at=at[1], receipt={"reply_sha256": "0"*64}), begun, at[3], "a")
        times("exited", dict(begun, ended_at=at[3]), begun, at[3], "a")
        # The state became unknown first, so only the settlement knows the end.
        fixed = dict(begun, began_at=at[0], ended_at=at[1])
        times("settled", fixed, begun, at[3], "a")
        # Only a settlement corrects the start, and only to a recorded time.
        between = "2026-01-01T00:00:00.5Z"
        ended = dict(begun, ended_at=at[1], receipt={"reply_sha256": "0"*64}, kind="model_turn")
        for stage, start in (("resolved", at[0]), ("settled", between)):
            with self.assertRaisesRegex(ValueError, "began_at"):
                times(stage, dict(ended, began_at=start), ended, at[3], "a")
        with self.assertRaisesRegex(ValueError, "began_at changed"):
            times("started", dict(begun, began_at=at[3]), begun, at[3], "a")
        sound = dict(begun, began_at=at[1], ended_at=at[2])
        with self.assertRaisesRegex(ValueError, "began_at changed"):
            times("settled", dict(sound, began_at=at[2]), sound, at[3], "a")
        with self.assertRaisesRegex(ValueError, "ended_at at resolved"):
            times("resolved", dict(begun, ended_at=at[3]), begun, at[3], "a")
        without = {k: v for k, v in ended.items() if k != "began_at"}
        times("settled", dict(ended, began_at=at[0]), without, at[3], "a")
        with self.assertRaisesRegex(ValueError, "began_at"):
            times("settled", ended, without, at[3], "a")
        times("exited", ended, begun, at[3], "a")
        for digest in (True, "x", None):
            with self.assertRaisesRegex(ValueError, "ended_at before began_at"):
                times("exited", dict(ended, receipt={"reply_sha256": digest}), begun, at[3], "a")

    def test_saved_version_activity(self):
        for change, field in (("missing", "version"), ("read", "version"), ("shared", "version"),
                              ("cursor", "cursor"), ("send", "request")):
            with self.subTest(change=change):
                root = self.fixture("V332", history=change == "shared")
                alter_history(root, change)
                self.check(root, "start", field)
        self.check(self.fixture("V332"))

    def test_historical_feedback(self):
        for change, field in (("shown", "response"), ("reason", "response"), ("after_decision", "decision"),
                              ("ignored", "ignored"), ("extra", "trigger"), ("scenario", "scenario"),
                              ("late", "at"), ("stale", "decision_seq"), ("decision", None)):
            with self.subTest(change=change):
                root = self.fixture("V334")
                history_feedback(root, change)
                self.check(root, *(("feedback", field) if field else ()))
        self.check(self.fixture("V334"))


    def test_archive_recomparison_and_receipts(self):
        root = Path(tempfile.mkdtemp(dir=self.base))
        shutil.copytree(self.base/"runs", root/"runs")
        shutil.copyfile(self.base/"bindings.json", root/"bindings.json")
        folder = root/"runs"/self.bindings["$run:jia/b"]
        ledger = root/"runs/RECEIPTS.jsonl"
        invoke(ROOT/"check.py", "--bindings", root)
        for field in ARCHIVE_CASES + ("missing", "mismatch"):
            with self.subTest(field=field):
                if field == "missing":
                    ledger.unlink()
                elif field == "mismatch":
                    ledger.write_bytes(ledger.read_bytes().replace(sha((folder/"run.json").read_bytes()).encode(),
                                                                   b"0"*64))
                else:
                    corrupt_archive(self.base/"ariadne", folder, field)
                error = {"both-se":"se", "estimate":"raw", "other-unit":"units.csv",
                         "missing":"RECEIPTS", "mismatch":"RECEIPTS"}.get(field, field)
                try:
                    invoke(ROOT/"check.py", "--bindings", root, errors=(error,))
                finally:
                    for path in [ledger, folder/"run.json", folder/"comparison.json",
                                 *list((folder/"outputs/out").iterdir()), *list((folder/"evidence/reference").iterdir())]:
                        src = self.base/path.relative_to(root)
                        if not path.exists() or path.read_bytes() != src.read_bytes():
                            shutil.copyfile(src, path)
                invoke(ROOT/"check.py", "--bindings", root)

    def test_percentage_selection_paths(self):
        for key in BRANCHES:
            sid = key.split("/")[0]
            rid = self.bindings["$run:"+key]
            root = Path(tempfile.mkdtemp(dir=self.base))
            shutil.copytree(self.base/"runs", root/"runs")
            shutil.copyfile(self.base/"bindings.json", root/"bindings.json")
            folder = root/"runs"/rid
            units = folder/"outputs/out/units.csv"
            original = units.read_bytes()
            for phase in ("normal", "ratio", "recovered"):
                if phase == "ratio":
                    table = list(csv.reader(original.decode().splitlines()))
                    self.assertEqual(table[1][0], "a" if sid == "jia" else "p")
                    self.assertGreater(int(table[1][4]), 0)
                    table[1][3] = str(int(table[1][4])/int(table[1][5]))
                    with units.open("w", newline="") as stream:
                        csv.writer(stream, lineterminator="\n").writerows(table)
                    reseal(folder, read(folder/"run.json"), read(folder/"comparison.json"))
                    self.assertTrue(regenerate_comparison(self.base/"ariadne", folder))
                elif phase == "recovered":
                    for path in (units, folder/"run.json", folder/"comparison.json", root/"runs/RECEIPTS.jsonl"):
                        shutil.copyfile(self.base/path.relative_to(root), path)
                expected = "path_blocked" if phase == "ratio" else "ok"
                work = prepare_selections(self.base/"ariadne", root, self.bindings, (key,), phase, expected)
                ref = selection_ref(work, rid)
                result = read(work/"selections"/ref["id"]/"selection.json")
                for i, item in enumerate(result["items"]):
                    self.assertEqual(item["state"], expected)
                    if expected == "ok":
                        self.assertEqual([s["level"] for s in item["path_up"]],
                                         ["record", "membership", "unit", "coefficient"])
                        self.assertEqual(item["path_up"][-1]["id"], "x")
                        for node in item["path_up"]:
                            self.assertEqual("未参与估计" in node["label"], key == "jia/b" and i == 1)
                    else:
                        self.assertEqual(item["stop"]["reason"], "conflict")
                invoke(ROOT/"check.py", "--bindings", root, errors=("units.csv",) if phase == "ratio" else ())
                print(f"  {key} {phase} selection={expected} bindings={'rejected' if phase == 'ratio' else 'PASS'}",
                      file=sys.stderr)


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

    def fixture(self, name, history=False, extended=False):
        tmp = tempfile.TemporaryDirectory(dir=self.base)
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        (root / "runs").symlink_to(self.replay_runs, target_is_directory=True)
        shutil.copytree(self.base / "workspace/selections", root / "selections")
        assemble(root, self.doc, self.cases[name], self.bindings.copy(),
                 self.past_jobs if extended else self.real_jobs, history)
        return root

    def check(self, root, *errors):
        invoke(ROOT / "check.py", "--trace", root, errors=errors, replay=True)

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

    def test_activity_names_its_study(self):
        root = self.fixture("V332")
        path = root/"sessions/jia@synthetic/activity.jsonl"
        data = rows(path)
        for at in (0, -1):
            for wrong in (dict(id="jia", synthetic=False), study("yi"), "jia", None):
                bad = deepcopy(data)
                bad[at]["study"] = wrong
                if wrong is None:
                    del bad[at]["study"]
                lines(path, bad)
                self.check(root, "activity."+str(data[at]["seq"]), "study")
        lines(path, data)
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


    def test_store_journal_and_binding(self):
        root = self.fixture("V332")
        # The complete start prefix is the probe's real, unedited journal.
        self.assertEqual((root / "events.jsonl").read_bytes(), self.real_jobs.read_bytes())
        ledger = rows(self.real_jobs)
        self.assertEqual(len(ledger), 38)
        self.assertEqual(len({r["data"]["context_sha256"] for r in ledger if r["type"] == "registered"}), 1)
        trio = [r for r in ledger if r["task_id"] == "task-jia" and r["type"] == "settled"]
        self.assertEqual(len({r["job_id"] for r in trio}), 3)
        self.check(root)
        extra = deepcopy(ledger)
        for r in extra:
            r["data"]["future_metadata"] = "ignored"
        lines(root / "events.jsonl", extra)
        self.check(root)
        for field in ("job_id", "outcome"):
            with self.subTest(receipt=field):
                bad = deepcopy(ledger)
                next(r for r in bad if r["type"] == "exited")["data"]["receipt"][field] = "different"
                lines(root / "events.jsonl", bad)
                self.check(root, "start", "receipt", field)
                lines(root / "events.jsonl", ledger)
                self.check(root)
        for field, value in (("step_key", "question-jia"), ("executor", "two"),
                             ("request_id", "other"), ("context_id", "other"),
                             ("context_sha256", "f"*64), ("origin_step", "other")):
            with self.subTest(field=field):
                bad = deepcopy(ledger)
                for r in bad:
                    if r["task_id"] != "task-jia" or r["type"] == "task":
                        continue
                    if field == "step_key" or (r["type"] == "started" and r["data"]["executor"] == "one"):
                        r["data"][field] = value
                lines(root / "events.jsonl", bad)
                self.check(root, "start", field)
                lines(root / "events.jsonl", ledger)
                self.check(root)

    def test_all_selection_paths(self):
        root = self.fixture("V332")
        corpus = runpy.run_path(str(ROOT/"test_census.py"))["Corpus"](root)
        for key in BRANCHES:
            ref = selection_ref(root, self.bindings["$run:"+key])
            file = Path("selections")/ref["id"]/"selection.json"
            for field, transform in (
                    ("question", lambda d: d.pop("question")),
                    ("label", lambda d: d["items"][0]["path_up"][1].pop("label")),
                    ("coefficient.id", lambda d: d["items"][0]["path_up"][-1].update(id="wrong"))):
                with self.subTest(branch=key, field=field):
                    corpus.exercise(file, None, (), lambda base: self.check(base, "selection", field), transform)
                    self.check(root)

    def test_selection_archive_and_context(self):
        root = self.fixture("V332")
        request = root / "discussions/requests/question-jia.json"
        original = read(request)
        ref = original["selection"]
        archive = root / "selections" / ref["id"] / "selection.json"
        raw = archive.read_bytes()
        self.assertTrue(ref["id"].startswith("sel-"))
        self.assertEqual(ref["sha256"], sha(raw))
        self.check(root)
        snapshots = {f: read(f) for f in (root/"sessions/jia@synthetic/breakpoints/bp-jia").glob("v*.json")}
        for change in ("jia/a", "yi/a", "text", "sha256", "end", "path_up", "status",
                       "question", "label", "coefficient", "reason", "verified", "saved_path_up", "excluded"):
            with self.subTest(field=change):
                altered = deepcopy(original)
                if "/" in change:
                    altered["selection"] = selection_ref(root, self.bindings["$run:"+change])
                elif change == "sha256":
                    altered["selection"]["sha256"] = "0"*64
                else:
                    item = read(archive)
                    first = item["items"][0]
                    if change == "question":
                        del item["question"]
                    elif change == "label":
                        del first["path_up"][0]["label"]
                    elif change == "coefficient":
                        first["path_up"][-1]["id"] = "wrong"
                    elif change == "reason":
                        item["status"] = first["state"] = "path_blocked"
                        first["path_up"] = first["path_up"][:2]
                        first["stop"] = dict(at=dict(level="membership", id=first["record"]), level="unit",
                                             keys=[first["unit"]], reason="bogus", detail="synthetic")
                    elif change in ("verified", "saved_path_up"):
                        first[change] = True if change == "verified" else first["path_up"]
                    elif change == "excluded":
                        item["items"][1]["path_up"][0]["label"] = first["path_up"][0]["label"]
                    elif change == "text":
                        first["text"] = "X"+first["text"][1:]
                    elif change == "path_up":
                        first["path_up"][0]["id"] = "yi1"
                    elif change == "status":
                        item["status"] = "ok" if item["status"] == "path_blocked" else "path_blocked"
                    else:
                        first["end"] -= 1
                    write(archive, item)
                    altered["selection"]["sha256"] = sha(archive.read_bytes())
                del altered["request_sha256"]
                write(request, dict(altered, request_sha256=sha(canonical(altered))))
                self.refresh_hashes(root, request)
                for f, snapshot in snapshots.items():
                    body = dict(snapshot, selection=altered["selection"])
                    body.pop("sha256")
                    write(f, dict(body, sha256=sha(canonical({k:v for k,v in body.items() if k != "request_id"}))))
                try:
                    self.check(root, "start", "selection", "context" if "/" in change else change)
                finally:
                    archive.write_bytes(raw)
                    for f, snapshot in snapshots.items():
                        write(f, snapshot)
                    write(request, original)
                    self.refresh_hashes(root, request)
                self.check(root)
        path = root / "sessions/jia@synthetic/activity.jsonl"
        data = rows(path)
        original_events = deepcopy(data)
        next(r for r in data if r["type"] == "discuss_send")["pos"]["place"]["context"] = dict(id="jia", synthetic=True)
        lines(path, data)
        self.check(root, "start", "context")
        lines(path, original_events)
        self.check(root)

    def refresh_hashes(self, root, file):
        for boundary in ("start", "end"):
            path = root / (boundary+".json")
            data = read(path)
            data["requests"][str(file.relative_to(root))] = sha(file.read_bytes())
            write(path, data)

    def test_history_and_breakpoints(self):
        for extra in (False, True):
            root = self.fixture("V332", history=extra)
            start = read(root / "start.json")["studies"]["jia@synthetic"]
            self.assertEqual(start["breakpoint"]["version"], 3 if extra else 2)
            self.check(root)
        path = root / "sessions/jia@synthetic/activity.jsonl"
        data = rows(path)
        # A cursor can publish a later version of an existing draft, with a reading position.
        cursor = deepcopy(data)
        latest = next(e for e in cursor if e["type"] == "discuss_draft" and e["pos"]["version"] == 3)
        latest["type"] = "cursor"
        latest["pos"]["discussion"]["scroll"] = dict(message_id="question-jia", offset=12)
        v2 = path.parent / "breakpoints/bp-jia/v2.json"
        before = read(v2)
        body = deepcopy(before)
        body["editor"]["fields"] = read(v2.with_name("v3.json"))["editor"]["fields"]
        body["sha256"] = sha(canonical({k:v for k,v in body.items() if k not in ("request_id", "sha256")}))
        write(v2, body)
        lines(path, cursor)
        self.check(root)
        write(v2, before)
        lines(path, data)
        for field in ("viewport", "selection", "row_key", "col_key", "scroll"):
            bad = deepcopy(data)
            pos = next(r["pos"] for r in reversed(bad[:start["p05_seq"]]) if r["type"] == "view")
            if field == "viewport":
                pos.clear()
                pos["place"] = next(r["pos"]["place"] for r in reversed(data) if r["type"] == "view")
            elif field == "selection":
                pos["selection"]["pieces"][0]["run"] = self.bindings["$run:yi/a"]
            else:
                pos["table"][field] = "bad"
            lines(path, bad)
            self.check(root, "start", field)
            lines(path, data)
            self.check(root)
        folder = path.parent / "breakpoints/bp-jia"
        version = folder / "v4.json"
        old = read(version)
        write(version, dict(old, request_id=read(folder/"v3.json")["request_id"]))
        self.check(root, "v332-03", "request_id")
        write(version, old)
        self.check(root)

    def test_send_causality_and_interleaving(self):
        root = self.fixture("V333-send")
        path = root / "events.jsonl"
        data = rows(path)
        last = data[-18:]
        data[-18:] = [last[i+6*j] for i in range(6) for j in range(3)]
        for i, item in enumerate(data, 1):
            item["seq"] = i
        lines(path, data)
        self.check(root)
        for field in ("at", "step_key", "context_id", "request_id"):
            bad = deepcopy(data)
            if field == "at":
                for item in bad[-18:]:
                    item["at"] = rows(root/"trace.jsonl")[5]["at"]
            elif field == "step_key":
                for item in bad[-18:]:
                    item["data"][field] = "question-jia/"+item["data"]["executor"]
            else:
                bad[-4]["data"][field] = "other"
            lines(path, bad)
            self.check(root, "v333-send-07", field)
            lines(path, data)
            self.check(root)

    def test_feedback_authority_and_ignore(self):
        root = self.fixture("V333")
        self.check(root)
        path = root / "sessions/jia@synthetic/activity.jsonl"
        original = rows(path)
        changed = deepcopy(original)
        decision = next(r for r in changed if r["type"] == "decide")
        decision["type"] = "open_study"
        del decision["place"], decision["ref"]
        lines(path, changed)
        self.check(root, "v333-07", "decide")
        lines(path, original)
        self.check(root)
        folder = root / "layouts/jia@synthetic"
        feedback, layout, trace = rows(folder/"feedback.jsonl"), rows(folder/"events.jsonl"), rows(root/"trace.jsonl")
        self.assertEqual(feedback[0]["round_id"]["decision_seq"], next(x["seq"] for x in original if x["type"] == "decide"))
        wrong = deepcopy(feedback)
        wrong[0]["round_id"]["decision_seq"] = 0
        lines(folder/"feedback.jsonl", wrong)
        self.check(root, "v333-08", "round_id", "decision_seq")
        lines(folder/"feedback.jsonl", feedback)
        self.check(root)
        short = (datetime.fromisoformat(feedback[0]["at"].replace("Z", "+00:00")) +
                 timedelta(seconds=1)).isoformat().replace("+00:00", "Z")
        for file, content in ((folder/"feedback.jsonl", feedback), (folder/"events.jsonl", layout)):
            bad = deepcopy(content)
            bad[-1]["at"] = short
            lines(file, bad)
        self.check(root, "v333-09", "ignored")
        trace[8]["focus_events"] = [{"at":short, "from":"source-input", "to":"discussion-input", "cause":"user"},
                                    {"at":short, "from":"discussion-input", "to":"source-input", "cause":"user"}]
        lines(root/"trace.jsonl", trace)
        self.check(root)
        root = self.fixture("V334")
        path = root / "layouts/jia@synthetic/feedback.jsonl"
        data = rows(path)
        lines(path, data + [dict(data[-1], response="accepted")])
        self.check(root, "feedback", "suggestion_id")
        lines(path, data)
        self.check(root)
        for field in ("suggestion_id", "at"):
            bad = deepcopy(data)
            if field == "at":
                bad[1]["at"] = rows(root/"trace.jsonl")[1]["at"]
            else:
                for event in bad[:2]:
                    event[field] = data[2][field]
            lines(path, bad)
            self.check(root, "feedback", field)
            lines(path, data)
            self.check(root)

    def test_settings_evidence(self):
        cases = {}
        for name, layer, field, value in (
            ("V333", "jia@synthetic", "missing", None),
            ("V333", "jia@synthetic", "surface", "table"),
            ("V333", "jia@synthetic", "activity", "type"),
            ("V334", "jia@synthetic", "surface", "source"),
            ("V333-immediate", "_researcher", "preview", "icon"),
            ("V333-send", "_researcher", "preview", "after_idle"),
            ("V333-idle", "_researcher", "idle_seconds", 6),
            ("V333-idle", "_researcher", "idle_seconds", 5.0),
            ("V333", "jia@synthetic", "gap", None),
        ):
            if name not in cases:
                cases[name] = self.fixture(name)
            root = cases[name]
            path = root / "layouts" / layer / "settings/v1.json"
            data = read(path)
            bad = deepcopy(data)
            if field == "missing":
                path.unlink()
            elif field == "gap":
                path.rename(path.with_name("v2.json"))
            else:
                target = bad["set"]["quiet"][0] if field in ("surface","activity") else bad["set"]
                target[field] = value
                write(path, bad)
            self.check(root, "settings", field if value is not None else "v1")
            if field == "gap":
                path.with_name("v2.json").unlink()
            write(path, data)
            self.check(root)

    def test_reading_state_and_focus_only_mutant(self):
        module = runpy.run_path(str(ROOT/"check.py"))
        reading = module["reading_state"]
        def view(key):
            return dict(type="view", pos=dict(place=dict(object=dict(kind="record", id=key))))
        source = dict(surface="source", activity="read")
        trace = dict(focus=dict(surface="source"), context=dict(compare=None))
        for event, want in ((dict(type="decide"), source), (dict(type="run_request"), source),
                            (dict(type="discuss_draft"), None), (view("jia2"), None)):
            self.assertEqual(reading([view("jia1"), event], trace), want)
        trace["focus"]["surface"] = "discussion"
        self.assertIsNone(reading([view("jia1")], trace))
        root = self.fixture("V333-typed")
        self.check(root)
        # A focus-only implementation must reject the valid typed replay.
        fn = module["trace_check"]
        fn.__globals__["reading_state"] = lambda activity, row: source if row["focus"]["surface"] == "source" else None
        with self.assertRaisesRegex(ValueError, "免打擾"):
            fn(root)

    def test_quiet_variants_and_context(self):
        for name in ("V333", "V333-elsewhere", "V333-typed"):
            root = self.fixture(name)
            self.check(root)
            path = root / "trace.jsonl"
            data = rows(path)
            changed = deepcopy(data)
            index = next(i for i,s in enumerate(self.cases[name]["steps"]) if s["op"] == "repeat")
            frame = changed[index]
            if name == "V333":
                frame["focus"]["surface"] = "discussion"
            else:
                self.assertTrue(frame["advice"]["visible"])
                frame["advice"] = dict(visible=False, suggestion_id=None)
            lines(path, changed)
            self.check(root, frame["step"], "advice", "免打擾條件不成立")
            if name != "V333":
                # A suppressed suggestion also lacks its binding and both log entries.
                directory = root/"layouts/jia@synthetic"
                paths = [root/"bindings.json", root/"end.json", directory/"events.jsonl", directory/"feedback.jsonl"]
                saved = [file.read_bytes() for file in paths]
                ids, end = read(paths[0]), read(paths[1])
                ids["ids"].pop("$suggestion:"+frame["step"])
                end["studies"]["jia@synthetic"]["layout_seq"] -= 2
                write(paths[0], ids)
                write(paths[1], end)
                for file in paths[2:]:
                    lines(file, rows(file)[:-2])
                for offset, entry in enumerate(changed[index:], 1):
                    entry["logs"]["layout_seq"] -= min(offset, 2)
                lines(path, changed)
                self.check(root, frame["step"], "advice", "免打擾條件不成立")
                for file, raw in zip(paths, saved):
                    file.write_bytes(raw)
            lines(path, data)
            self.check(root)
        root = self.fixture("V334")
        path = root / "trace.jsonl"
        data = rows(path)
        for field in ("null", "targets", "compare_id", "visibility", "ctx_seq"):
            changed = deepcopy(data)
            ctx = changed[-3]["context"]
            if field == "null":
                ctx["compare"] = None
            elif field == "targets":
                ctx["compare"]["targets"].pop()
            elif field == "compare_id":
                ctx["compare"]["compare_id"] = "other"
            elif field == "ctx_seq":
                ctx["ctx_seq"] = 0
            else:
                for t in ctx["visibility"]["targets"]:
                    t["visible"] = True
            lines(path, changed)
            self.check(root, changed[-3]["step"], "context", "compare" if field == "null" else field)
            lines(path, data)
            self.check(root)

    def test_archive_inventory_and_references(self):
        root = Path(tempfile.mkdtemp(dir=self.base))
        shutil.copytree(self.base/"runs", root/"runs")
        shutil.copyfile(self.base/"bindings.json", root/"bindings.json")
        folder = root/"runs"/self.bindings["$run:jia/b"]
        ledger = root/"runs/RECEIPTS.jsonl"
        for field in ("run.schema", "comparison.schema", "manifest.json", "outputs/out/estimate.txt",
                      "host", "environment", "originals_unchanged", "evidence_changed", "undeclared_files",
                      "gaps", "residual_risks", "numeric_details.estimate", "membership_details.reference",
                      "runs", "numeric", "provenance", "membership", "evidence/reference/text.txt",
                      "evidence/reference/jia-sample.csv"):
            with self.subTest(field=field):
                changed = [folder/"run.json", folder/"comparison.json", ledger]
                record, comp = read(folder/"run.json"), read(folder/"comparison.json")
                if field.endswith(".schema"):
                    del (record if field.startswith("run.") else comp)["schema"]
                elif field in record:
                    del record[field]
                elif field in comp:
                    del comp[field]
                elif "_details." in field:
                    section, key = field.split(".")
                    del comp[section][key]
                else:
                    record["inventory"] = [x for x in record["inventory"] if x["path"] != field]
                    if field != "manifest.json":
                        changed.append(folder/field)
                        (folder/field).unlink()
                write(folder/"run.json", record)
                comp["run_json_sha256"] = sha((folder/"run.json").read_bytes())
                write(folder/"comparison.json", comp)
                entries = [json.loads(x) for x in ledger.read_bytes().splitlines() if x.strip()]
                for item in entries:
                    if item["run_id"] == folder.name:
                        item["run_json_sha256"] = comp["run_json_sha256"]
                lines(ledger, entries)
                try:
                    invoke(ROOT/"check.py", "--bindings", root, errors=("jia/b", field))
                finally:
                    for path in changed:
                        shutil.copyfile(self.base/path.relative_to(root), path)
                invoke(ROOT/"check.py", "--bindings", root)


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
        task = next(r for r in clock.jobs if r["task_id"] == self.task and r["type"] == "task")
        clock.at, self.initial_seq = task["at"], task["seq"]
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
        self.narrow, self.quiet, self.preview, self.auto = False, None, False, False
        self.ctx_seq = 0
        self.reading = False
        self.advice = None
        self.materials = []
        with (ROOT / "baseline" / (sid+".csv")).open(encoding="utf8", newline="") as src:
            for record in list(csv.DictReader(src))[:2]:
                self.materials.append(dict(kind="record", run=self.run, run_sha256=self.digest,
                    id=record["comment_id"], version="v1", sha256=sha(record["text"].encode()),
                    start=0, end=len(record["text"]), label="synthetic"))
        self.selection = selection_ref(root, self.run)
        write(root / "discussions" / self.task / "materials/v1.json", self.materials)
        self.request(self.first, self.strings["base"]["text"], True)
        for actor in doc["assistants"]:
            job = next(e["job_id"] for e in clock.jobs if e["task_id"] == self.task and
                       e["type"] == "registered" and e["data"]["executor"] == actor)
            ids[f"$job:{self.key}/{actor}"] = job
            if not (late and actor == "three"):
                self.messages.append(job)
        self.event("open_study")
        if clock.history:
            self.event("view")
        initial_text, initial_caret = self.draft, self.caret
        self.draft, self.caret = "", 0
        self.checkpoint()
        self.event("discuss_send", self.first)
        if initial_text:
            if clock.history:
                self.version += 1
                self.draft, self.caret = initial_text[:1], 1
                self.checkpoint()
                self.event("discuss_draft")
            self.version += 1
            self.draft, self.caret = initial_text, initial_caret
            self.checkpoint()
            self.event("discuss_draft")
        self.event("discuss_read", self.first)
        self.event("view")
        if self.kind != "node":
            self.save("used")

    def turn(self, actor, message):
        # Delayed completion and the new turns use real event shapes on a synthetic timeline.
        old = self.ids[f"$job:{self.key}/{actor}"]
        delayed = message == self.first
        turn = read(ROOT / "model" / (actor+".json"))["turns"][int(not delayed)]
        rid = message+"-"+actor
        job = "job-"+sha(rid.encode())[:32]
        if not delayed:
            self.ids[f"$job:v333/{actor}"] = job
            if turn["expect"]["contains"] not in self.draft:
                raise AssertionError("unmatched synthetic model turn")
        for entry in self.clock.probe:
            if entry["job_id"] != old or (delayed and entry["type"] not in ("exited", "settled")):
                continue
            row = deepcopy(entry)
            row.update(seq=len(self.clock.jobs)+1, at=self.clock.at, job_id=job)
            move_job(row["data"], self.clock.at, "ended_at", *([] if delayed else ["began_at"]))
            if not delayed:
                data = row["data"]
                step = message+"/"+actor
                data.update(job_id=job, request_id=rid, step_key=step, origin_step=step,
                            context_id=message, context_sha256=sha(self.draft.encode()))
                if "accepted" in data:
                    data["accepted"] = turn["response"]["request_id"]
                if "receipt" in data:
                    data["receipt"]["job_id"] = job
                if row["type"] == "settled":
                    data["usage"]["tokens"] = data["cost"] = sum(turn["response"]["usage"].values())
            self.clock.jobs.append(row)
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

    def context(self, place):
        obj = place["object"]
        return dict(study=self.sid, branch=place["branch"], run=place["run"], map=place["map"],
                    object=dict(kind=obj["kind"], id=obj["id"]), anchor=None, sample=[], time=None)

    def pos(self, mid=None):
        place = dict(branch=self.key[-1], run=self.run, run_sha256=self.digest, map="flow",
                     object=dict(kind="flow_node", id="f-clean", version="v1"))
        place["context"] = self.context(place)
        return dict(place=place, viewport=dict(map="flow", x=0, y=0, zoom=1), filters={},
                    breakpoint=self.bp, version=self.version,
                    discussion=dict(task_id=self.task, message_id=mid, start=self.caret, end=self.caret))

    def canvas(self):
        branch = "b" if self.tree else "a"
        run = self.ids[f"$run:{self.sid}/{branch}"]
        obj = dict(kind="flow_node", id="f-clean") if self.tree else dict(kind="run", id=run)
        table = None if self.tree else dict(table_id=self.table, row_key="x",
                     col_key="N" if self.clock.compare and self.sid == "jia" else "coefficient", visible=not self.narrow)
        return dict(branch=branch, object=dict(obj, version="v1"), depth=self.depth, table=table,
            viewport=dict(map="tree", x=24, y=40, zoom=1+self.depth),
            selection=dict(pieces=[dict(run=run, record=self.sid+"1", start=0, end=2)]))

    def event(self, kind, mid=None):
        seq = len(self.activity)+1
        item = dict(seq=seq, at=self.clock.at, type=kind, actor="researcher", study=study(self.sid),
                    request_id=mid if kind == "discuss_send" else self.sid+"-act-"+str(seq))
        if kind.startswith("discuss"):
            item["pos"] = self.pos(mid)
            if kind == "discuss_read":
                item["pos"]["discussion"].update(scroll=dict(message_id=mid, offset=12))
        if kind in ("view", "decide"):
            c = self.canvas()
            if self.focus == "source":
                record = self.materials[0]
                c = dict(branch=self.key[-1], object=dict(kind="record", id=record["id"], version=record["version"]),
                         viewport=dict(map="flow", x=0, y=0, zoom=1), table=None, depth=0,
                         selection=dict(pieces=[dict(run=self.run, record=record["id"], start=0, end=record["end"])]))
            run = c["selection"]["pieces"][0]["run"]
            place = dict(branch=c["branch"], run=run, map=c["viewport"]["map"], object=c["object"],
                         run_sha256=sha((self.root / "runs" / run / "run.json").read_bytes()))
            place["context"] = self.context(place)
            if kind == "view":
                item["pos"] = dict(place=place, viewport=c["viewport"], filters={}, breakpoint=None, version=None,
                    discussion=None, depth=c["depth"], selection=c["selection"],
                    table=dict({k: v for k, v in c["table"].items() if k != "visible"}, scroll=[0, 0])
                    if c["table"] else None)
            else:
                item.update(place=place, ref="synthetic-decision-"+str(seq))
        if kind == "leave":
            item["events_seq"] = len(self.clock.jobs)
        self.activity.append(item)

    def checkpoint(self):
        pos = self.pos()
        content = dict(kind="discussion", place=pos["place"], viewport=pos["viewport"], selection=self.selection,
                       editor=dict(surface="discussion", target=self.task, fields=dict(draft=self.draft),
                                   focus=dict(field="draft", start=self.caret, end=self.caret, direction="none")),
                       anchors=[], events_seq=self.initial_seq if self.clock.preparing else len(self.clock.jobs))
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
        elif op == "source":
            self.change("source")
            self.reading = True
            self.event("view")
        elif op.startswith("focus-"):
            self.change(op[6:])
        elif op in ("decide", "leave"):
            self.event(op)
        elif op == "type":
            self.reading = False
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
            self.turn("three", self.first)
        elif op == "narrow":
            self.narrow = True
        elif op == "quiet":
            self.quiet = step["when"]
            write(self.layout_dir/"settings/v1.json", dict(request_id="set-quiet", at=self.clock.at,
                  target="study", study=self.study, base_version=0, set=dict(quiet=[self.quiet]), remove=[]))
        elif op in ("suggest", "retry", "repeat"):
            if self.quiet and self.quiet["surface"] == self.focus and (self.reading or self.clock.compare):
                return
            decision = next((r for r in reversed(self.activity) if r["type"] == "decide"), None)
            place = decision["place"] if decision else self.activity[-1]["pos"]["place"]
            task = "read_source" if self.focus == "source" else "write_draft"
            self.advice = self.ids["$suggestion:"+step["step"]] = "suggest-"+step["step"]
            self.layout_event("suggested", suggestion_id=self.advice, container="bottom",
                              targets=[dict(id=t+"/"+c, visible=True) for t in self.doc["tables"] for c in self.doc["targets"]])
            self.feedback.append(dict(type="shown", suggestion_id=self.advice, at=self.clock.at,
                 round_id=dict(study=self.study, node=dict(branch=place["branch"], object=place["context"]["object"]),
                               decision_seq=decision["seq"] if decision else 0),
                 scenario="compare_tables/difficulty" if self.narrow else task+"/after_decision",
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
        self.ctx_seq += 1
        context = dict(ctx_seq=self.ctx_seq, compare=None, visibility=None)
        if self.clock.compare:
            context.update(compare=self.doc["compare"], visibility=dict(compare_id="pair", targets=[
                dict(id=t+"/"+c, visible=not (self.narrow and c == "N"))
                for t in self.doc["tables"] for c in self.doc["targets"]]))
        return dict(step=step, at=self.clock.at, study=self.study, context=context,
                    windows=self.windows(), canvas=self.canvas(),
                    discussion=talk, panels=[dict(container=self.kind, window=who, rect=self.panel(self.kind),
                    visible=not (self.tree and self.kind == "node" and self.depth < 4))],
                    preview=dict(visible=self.preview, auto_opened=self.auto, options=options if self.preview else []),
                    advice=dict(visible=bool(self.advice), suggestion_id=self.advice),
                    focus=dict(testid=self.focus+"-input", surface=self.focus), focus_events=self.changes,
                    owner=dict(window=who, epoch=self.epoch),
                    logs=dict(p05_seq=len(self.activity), p04_seq=len(self.clock.jobs), layout_seq=len(self.log),
                              breakpoint=dict(id=self.bp, version=self.version)))


def assemble(root, doc, case, ids, journal, history=False):
    class Clock:
        jobs = []
        preparing = True
        compare = case["id"] == "V334"
        probe = rows(journal)
        at = probe[0]["at"]
    Clock.history = history
    for event in Clock.probe:
        if (case["id"] == "V333-send" and event["task_id"] == "task-jia" and
                event["type"] in ("exited", "settled") and event["data"]["executor"] == "three"):
            continue
        Clock.jobs.append(dict(event, seq=len(Clock.jobs)+1))
    sessions = {"jia": Session(root, doc, "jia", case["initial"], ids, Clock, case["id"] == "V333-send"),
                "yi": Session(root, doc, "yi", dict(screen="single", container="right", focus="discussion",
                              mode="icon", draft=None, caret=0), ids, Clock)}

    def edge():
        requests = {}
        for pattern in ("requests/*.json", "*/messages/*.json"):
            for path in (root / "discussions").glob(pattern):
                requests[str(path.relative_to(root))] = sha(path.read_bytes())
        return dict(synthetic=True, at=Clock.at, case=case["id"], studies={k+"@synthetic": v.edge() for k, v in sessions.items()},
                    p04_seq=len(Clock.jobs), requests=requests)

    write(root/"layouts/_researcher/settings/v1.json", dict(request_id="set-preview", at=Clock.at,
          target="researcher", base_version=0, set=dict(preview=case["initial"]["mode"],
          idle_seconds=doc["idle_seconds"]), remove=[]))
    Clock.preparing = False
    Clock.at = Clock.probe[-1]["at"]
    write(root / "start.json", edge())
    current, trace = sessions["jia"], []
    now = datetime.strptime(Clock.probe[-1]["at"][:19], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=timezone.utc)
    now += timedelta(seconds=1)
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
    if case["id"] == "V333-send":
        lines(root / "events.jsonl", Clock.jobs)
    else:
        shutil.copyfile(journal, root / "events.jsonl")
    lines(root / "trace.jsonl", trace)
    write(root / "bindings.json", dict(synthetic=True, ids=ids))
    write(root / "end.json", edge())


if __name__ == "__main__":
    unittest.main()
