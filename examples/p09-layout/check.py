"""Independent offline verifier for synthetic P09 scripts, bindings and traces."""
import argparse
from collections import Counter
from copy import deepcopy
import csv
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent
BRANCHES = ("jia/a", "jia/b", "yi/a")
TALKS = {"jia": "jia/b", "yi": "yi/a"}
ACTORS = ["one", "two", "three"]
PHASES = "registered reserved intent started exited settled".split()
CONTAINERS = ["node", "float", "right", "bottom", "window"]
CHOICES = dict(zip(CONTAINERS, CONTAINERS), resize="float", apply="bottom", meeting="bottom", lab="window")
DEPTH = "tree model data evidence discussion".split()
# Mandatory actions are checked even if someone regenerated expectations after a deletion.
PROGRAMS = {
    "V330": "tree model data evidence discussion evidence data model tree model data evidence discussion "
            "float resize +base view-a leave yi bottom leave reopen right bottom window node leave yi",
    "V331": "start save-lab bottom save-meeting lab unplug right save-dorm plug unplug +order "
            "node right float suggest ignore plug meeting lab",
    "V332": "start unplug +first preview apply +each plug unplug",
    "V332-read": "start unplug",
    "order-swapped": "start unplug preview +each apply +first plug unplug",
    "V333": "start unplug pause wait +then suggest ignore quiet repeat preview dismiss",
    "V333-immediate": "start unplug +then",
    "V333-idle": "start unplug near +first tick expire",
    "V333-send": "start unplug wait +then saved reply send +first",
    "V334": "start all text all text narrow all text all text widen retry ignore browse decide quiet "
            "narrow all text all text widen retry preview dismiss",
}
SOURCES = dict(base="V332", order="V331", first="V332", each="V332", complete="V332",
               **{"if": "V333", "then": "V333"})
DERIVED = {"middle": ("base", "order", 2), "early": ("base", "first", 2),
           "eachFirst": ("base", "each", 2), "swapped": ("eachFirst", "first", 4),
           "conditional": ("if", "then", 6), "idleEdit": ("if", "first", 6)}
TYPED = {(None, "base"): "base", ("base", "order"): "middle", ("base", "first"): "early",
         ("base", "each"): "eachFirst", ("eachFirst", "first"): "swapped", ("early", "each"): "complete",
         ("if", "then"): "conditional", ("if", "first"): "idleEdit", (None, "first"): "first"}


def require(ok, where):
    if not ok:
        raise ValueError(where)


def equal(actual, wanted, where):
    require(type(actual) is type(wanted), f"{where} type")
    if isinstance(wanted, dict):
        require(actual.keys() == wanted.keys(), f"{where} fields {sorted(actual.keys() ^ wanted.keys())}")
        for key, value in wanted.items():
            equal(actual[key], value, f"{where}.{key}")
    elif isinstance(wanted, list):
        require(len(actual) == len(wanted), f"{where} count {len(actual)} != {len(wanted)}")
        for i, value in enumerate(wanted):
            equal(actual[i], value, f"{where}[{i}]")
    else:
        require(actual == wanted, f"{where} mismatch")


def unique(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, f"duplicate {key}")
        result[key] = value
    return result


def parse(raw, where):
    try:
        return json.loads(raw, object_pairs_hook=unique, parse_constant=lambda x: int(x))
    except ValueError as exc:
        raise ValueError(f"{where} JSON {exc}") from exc


def read(path):
    return parse(path.read_bytes(), path.name)


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def canonical(value):
    return json.dumps(value, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode()


def safe(value, where):
    require(isinstance(value, str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,199}", value), where)
    return value


def utc(value, where):
    match = isinstance(value, str) and re.fullmatch(
        r"([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z", value)
    require(match, where + ".at UTC")
    try:
        seconds = datetime.strptime(match[1], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=timezone.utc)
    except ValueError as exc:
        raise ValueError(where + ".at UTC") from exc
    return int(seconds.timestamp()) * 10**9 + int((match[2] or "").ljust(9, "0"))


def study(sid):
    return dict(id=sid, synthetic=True)


def screens():
    one = dict(size=[1512, 982], work_area=[0, 25, 1512, 957], scale=2, internal=True, origin=[0, 0])
    two = dict(size=[2560, 1440], work_area=[1512, 0, 2560, 1440], scale=1, internal=False, origin=[1512, 0])
    result = {}
    for name, displays in (("single", [one]), ("dual", [one, two])):
        equal(read(ROOT / "screens" / (name + ".json")),
              dict(synthetic=True, schema="ariadne.screenenv/v1", displays=displays), name)
        desc = [{k: v for k, v in d.items() if k != "work_area"} for d in displays]
        result[name] = (sha(canonical(desc))[:16], displays)
    equal(read(ROOT / "screens/hotplug.json"),
          dict(synthetic=True, sequence=["dual.json", "single.json"] * 2), "hotplug")
    return result


def strings():
    data = read(ROOT / "strings.json")
    values = data["strings"]
    require(data["synthetic"] is True and values.keys() == SOURCES.keys() | DERIVED.keys(), "strings keys")
    text = {}
    for key, entry in values.items():
        value = entry["text"]
        require(isinstance(value, str) and value and all(ord(ch) <= 65535 and not 0xd800 <= ord(ch) <= 0xdfff
                                                        for ch in value), f"{key} UTF-16")
        text[key] = value
    require(len(set(text.values())) == len(values), "duplicate strings")
    for key, rule in SOURCES.items():
        equal(values[key], dict(kind="source", rule=rule, text=text[key]), key)
    for key, (base, insert, at) in DERIVED.items():
        composed = text[base][:at] + text[insert] + text[base][at:]
        rule = "V331" if key == "middle" else "V333" if base == "if" else "V332"
        entry = dict(kind="derived", rule=rule, text=composed, base=base, insert=insert, at=at)
        if key in ("eachFirst", "swapped"):
            entry["variant"] = "order-swapped"
        equal(values[key], entry, key)
    return text


def models(text):
    ids = set()
    tools = "describe_run describe_unit propose preview request_run contrast note suggest".split()
    for actor in ACTORS:
        script = read(ROOT / "model" / (actor + ".json"))
        require(script["synthetic"] is True and len(script["turns"]) == 2, actor)
        for turn, prompt in zip(script["turns"], (text["base"], text["conditional"])):
            spec, response = turn["expect"], turn["response"]
            equal(sorted(spec["tools"]), sorted(tools), actor + ".tools")
            require(spec["contains"] and spec["contains"] in prompt, actor + ".contains")
            rid = safe(response["request_id"], actor + ".request_id")
            require(rid not in ids and response["text"].strip() and response["tool_calls"] == [], actor + ".response")
            ids.add(rid)
            for name in ("input_tokens", "output_tokens"):
                n = response["usage"][name]
                require(type(n) is int and n >= 0, actor + ".usage")


def validate_case(case):
    name = case["id"]
    draft, caret = ("if", 6) if name.startswith("V333") else ("base", 2)
    focus = "table" if name in ("V332-read", "V334") else "discussion"
    mode = {"V333-immediate": "immediate", "V333-send": "after_send", "V333-idle": "after_idle"}.get(name, "icon")
    if name == "V330":
        draft, caret, focus = None, 0, "canvas"
    equal(case["initial"], dict(screen="single" if name in ("V330", "V334") else "dual",
                                container={"V330": "node", "V334": "right"}.get(name, "window"),
                                draft=draft, caret=caret, focus=focus, mode=mode), name + ".initial")
    equal({k: v for k, v in case.items() if k not in ("steps", "initial")},
          dict(id=name, variant=name) if name == "order-swapped" else dict(id=name), name)
    tokens = PROGRAMS[name].split()
    require(len(case["steps"]) == len(tokens), name + ".steps")
    for i, token in enumerate(tokens, 1):
        step = f"{name.lower()}-{i:02}"
        action = dict(op="type", insert=token[1:]) if token.startswith("+") else dict(op=token)
        if token == "quiet":
            action["when"] = (dict(surface="table", activity="compare") if name == "V334" else
                              dict(surface="source", activity="read"))
        if token in ("near", "tick", "expire", "pause", "wait", "ignore"):
            action["seconds"] = dict(near=4, tick=1, expire=4, pause=1, wait=12, ignore=61)[token]
        if token in ("narrow", "widen", "retry"):
            action["clip_width"] = dict(narrow=200, widen=240, retry=300)[token]
        equal(case["steps"][i-1], dict(step=step, **action), step)


def infer(case, text, geom):
    """Derive each frame from action history, without importing the generator."""
    name = case["id"]
    init = case["initial"]
    sid = "jia"
    history = {"jia": [], "yi": []}
    counters = {key: Counter() for key in history}
    screen = init["screen"]
    current = {"jia": init["container"], "yi": "right"}
    saved = {("jia", "dual"): "window"}
    drafts = {"jia": (init["draft"], init["caret"]), "yi": (None, 0)}
    focus = init["focus"]
    advice = None
    total = 0
    result = []
    for action in case["steps"]:
        op, step = action["op"], action["step"]
        if op in ("reopen", "yi"):
            sid = "jia" if op == "reopen" else "yi"
            focus = "discussion"
        counts, ops = counters[sid], history[sid]
        ops.append(op)
        events, activities, messages, jobs = [], [], [], []
        original = current[sid]
        if op in CHOICES:
            saved[sid, screen] = current[sid] = CHOICES[op]
            counts[screen] += 1
            events = (["preset_applied"] if op in ("lab", "meeting") else []) + ["applied"]
        if op in ("unplug", "plug"):
            screen = "single" if op == "unplug" else "dual"
            current[sid] = saved.get((sid, screen), "float")
            events = ["env_changed"] + ([] if (sid, screen) in saved else ["fit"]) + ["window"]
        kind = current[sid]
        external = kind == "window"
        handoff = external != (original == "window")
        if handoff:
            counts["epoch"] += 1
            pair = ["handoff"] * 2
            events = pair + events if op in CHOICES else events + pair
        old_focus = focus
        if op in ("view-a", "text", "all"):
            focus = "table"
        if op in DEPTH or op in ("view-a", "text", "all"):
            activities = ["view"]
        elif op in ("reopen", "yi"):
            activities = ["open_study"]
        elif op in ("leave", "decide"):
            activities = [op]
        elif op == "type":
            focus = "discussion"
            base, point = drafts[sid]
            before = text.get(base, "")
            fragment = action["insert"]
            key = TYPED[base, fragment]
            equal(before[:point] + text[fragment] + before[point:], text[key], step + ".insert")
            drafts[sid] = key, point + len(text[fragment])
            activities = ["discuss_draft"]
        elif op == "reply":
            jobs = [dict(job="$job:jia/b/three", phases=PHASES[-2:])]
        elif op == "send":
            equal(drafts[sid][0], "conditional", step + ".draft")
            drafts[sid] = None, 0
            jobs = [dict(job="$job:v333/" + a, phases=PHASES) for a in ACTORS]
            messages = ["$msg:v333/1"]
            activities = ["discuss_send"]
        if op == "suggest" or (op == "retry" and "quiet" not in ops):
            advice = "$suggestion:" + step
            events = ["suggested"]
        if op == "ignore":
            advice = None
            events = ["feedback"]
        changes = []
        if focus != old_focus or (handoff and focus == "discussion"):
            changes = [{"at": "$utc", "from": old_focus+"-input", "to": focus+"-input",
                        "cause": "handoff" if handoff else "user"}]
        total += sum(len(job["phases"]) for job in jobs)
        counts.update(p05=len(activities), layout=len(events))
        delta = dict(layout=events, p05=activities, messages=messages, p04=jobs, used=f"+{counts[screen]}")
        owner = "discussion" if external else "main"
        rect_key = "resized" if kind == "float" and "resize" in ops else kind
        rect = geom["local" if external and screen == "single" else rect_key]
        windows = [dict(bounds=geom["main"], display=0, role="main", container=kind, geometry="simulated")]
        if external:
            windows.append(dict(bounds=rect, display=int(screen == "dual"), role=owner, container=kind, geometry="simulated"))
        tree = name == "V330" and "view-a" not in history["jia"]
        depth = next((DEPTH.index(x) for x in reversed(ops) if tree and x in DEPTH), 0)
        branch = "b" if tree else "a"
        run = "$run:" + sid + "/" + branch
        target = dict(kind="flow_node", id="f-clean") if tree else dict(kind="run", id=run)
        table_id = next((x for x in reversed(ops) if x in ("text", "all")), "all")
        canvas = dict(branch=branch, object=dict(target, version="v1"), depth=depth,
                      viewport=dict(map="tree", x=24, y=40, zoom=1+depth),
                      selection=dict(pieces=[dict(run=run, record=sid+"1", start=0, end=2)]),
                      table=None if tree else dict(table_id=table_id, row_key="x",
                          col_key="N" if name == "V334" else "coefficient", visible="narrow" not in ops))
        key = TALKS[sid]
        msg = "$msg:" + key + "/1"
        participants = ACTORS[:2] if name == "V333-send" and "reply" not in ops else ACTORS
        rendered = [msg] + [f"$job:{key}/{a}" for a in participants]
        if "send" in ops:
            rendered.extend(["$msg:v333/1"] + ["$job:v333/" + a for a in ACTORS])
        draft, pos = drafts[sid]
        discussion = dict(rendered_task_id="$task:"+key+"/1", node=dict(branch=key[-1],
                          object=dict(kind="flow_node", id="f-clean")),
                          header=("甲 / B" if sid == "jia" else "乙 / A") + " / f-clean",
                          messages=rendered, citations=[dict(id=sid+i, version="v1") for i in "12"],
                          input=dict(text="$str:"+draft if draft else "", caret=pos, selection=[pos, pos]),
                          read_scroll=dict(message_id=msg, offset=12))
        manual = ops.count("preview") > ops.count("dismiss") + ops.count("apply")
        auto = "expire" in ops or "send" in ops or (init["mode"] == "immediate" and "unplug" in ops)
        options = CONTAINERS[:4 if screen == "single" else 5] if manual or auto else []
        trace = dict(step=step, at="$utc", study=study(sid), windows=windows, canvas=canvas, discussion=discussion,
                     panels=[dict(container=kind, window=owner, rect=rect, visible=not tree or depth == 4 or kind != "node")],
                     preview=dict(visible=bool(options), auto_opened=auto, options=options),
                     advice=dict(visible=advice is not None, suggestion_id=advice),
                     focus=dict(testid=focus+"-input", surface=focus), focus_events=changes,
                     owner=dict(window=owner, epoch=f"+{counts['epoch']}"),
                     logs=dict(p04_seq=f"+{total}", p05_seq=f"+{counts['p05']}", layout_seq=f"+{counts['layout']}",
                               breakpoint=dict(id="$bp:"+sid, version=f"+{ops.count('type')}")))
        result.append(dict(trace=trace, delta=delta, op=op, screen=screen))
    return result


def sources():
    doc = read(ROOT / "scenarios.json")
    same_fields(doc, "synthetic studies assistants tables targets idle_seconds geometry presets compare prior_feedback cases",
                "scenarios")
    require(doc["synthetic"] is True, "synthetic")
    equal(doc["studies"], [dict(**study("jia"), label="甲", branches=dict(a="A", b="B"),
                                 discussion="b", records=["jia1", "jia2"]),
                           dict(**study("yi"), label="乙", branches=dict(a="A"),
                                discussion="a", records=["yi1", "yi2"])], "studies")
    equal(doc["assistants"], ACTORS, "assistants")
    equal(doc["tables"], ["all", "text"], "tables")
    equal(doc["targets"], ["coefficient", "N"], "targets")
    equal(doc["prior_feedback"], dict(scenario="compare_tables/difficulty", response="accepted"), "prior_feedback")
    equal(doc["compare"], dict(compare_id="pair", targets=[
        dict(table_id=t, row_key="x", col_key=c) for t in ("all", "text") for c in ("coefficient", "N")
    ]), "compare")
    equal(doc["presets"], dict(lab="实验室", meeting="组会", dorm="宿舍"), "presets")
    equal(doc["idle_seconds"], 5, "idle_seconds")
    for k, v in doc["geometry"].items():
        require(len(v) == 4 and all(type(n) is int for n in v) and min(v[2:]) > 0, "geometry."+k)
    require(300 < doc["geometry"]["target"][2] <= doc["geometry"]["main"][2], "geometry.target")
    equal([x["id"] for x in doc["cases"]], list(PROGRAMS), "cases")
    text = strings()
    models(text)
    for branch in BRANCHES:
        folder = ROOT / "baseline"
        stem = branch.replace("/", "-")
        manifest = read(folder / (stem + ".manifest.json"))
        lineage = read(folder / (stem + ".lineage.json"))
        require(manifest["synthetic"] is True and lineage["synthetic"] is True and
                lineage["study"]["id"] + "/" + lineage["branch"]["id"] == branch, stem + " lineage")
        require(any(n["id"] == "f-clean" and n["kind"] == "cleaning" for n in lineage["flow"]["nodes"]),
                stem + ".flow_node")
        equal([x["path"] for x in manifest["files"]], [branch.split("/")[0]+".csv", "estimate.py",
                                                       stem+".lineage.json"], stem+".files")
        for item in manifest["files"]:
            equal(sha((folder / item["path"]).read_bytes()), item["sha256"], stem+"."+item["path"])
    return doc, text, screens()


def self_test():
    doc, text, _ = sources()
    paths = {p.stem for p in (ROOT / "expected").glob("*.json") if not p.name.startswith("._")}
    require(paths == set(PROGRAMS), f"expected files {sorted(paths ^ PROGRAMS.keys())}")
    count = 0
    for case in doc["cases"]:
        name = case["id"]
        validate_case(case)
        frames = infer(case, text, doc["geometry"])
        data = read(ROOT / "expected" / (name + ".json"))
        same_fields(data, "synthetic case steps", "expected/"+name)
        require(data["synthetic"] is True and data["case"] == name and len(data["steps"]) == len(frames),
                "expected/"+name+".steps")
        for frame, stored in zip(frames, data["steps"]):
            step = frame["trace"]["step"]
            equal(stored, frame, "expected/"+step)
            bad = deepcopy(frame)
            bad["trace"]["discussion"]["node"]["branch"] = "wrong"
            try:
                equal(bad, frame, step)
            except ValueError as exc:
                require(step+".trace.discussion.node.branch" in str(exc), step+" counterexample")
            else:
                raise ValueError(step+" missed counterexample")
            count += 1
    print(f"PASS synthetic P09 {len(PROGRAMS)} cases, {count} steps, {count} counterexamples")


def archives(root, bindings, only=False):
    runs = root / "runs"
    if only:
        require(set(bindings) == {"$run:"+key for key in BRANCHES}, "bindings run keys")
    digests = {}
    for key in BRANCHES:
        label = "bindings $run:" + key
        rid = safe(bindings["$run:"+key], label)
        folder = runs / rid
        record = read(folder / "run.json")
        comparison = read(folder / "comparison.json")
        digest = sha((folder / "run.json").read_bytes())
        require(record["run_id"] == rid and record["status"] == "succeeded", label+".run_id/status")
        require(comparison["reproduced"] is True and comparison["run_json_sha256"] == digest,
                label+".reproduced/run_json_sha256")
        source = ROOT / "baseline" / (key.replace("/", "-") + ".manifest.json")
        equal((folder / "manifest.json").read_bytes(), source.read_bytes(), label+".manifest")
        require(record["manifest_sha256"] == comparison["manifest_sha256"] == sha(source.read_bytes()),
                label+".manifest_sha256")
        inventory = {item["path"]: item["sha256"] for item in record["inventory"]}
        require(len(inventory) == len(record["inventory"]), label+".inventory")
        for path, checksum in inventory.items():
            require(not Path(path).is_absolute() and ".." not in Path(path).parts, label+".inventory.path")
            equal(sha((folder / path).read_bytes()), checksum, label+"."+path)
        for item in read(source)["files"]:
            equal(inventory["evidence/files/"+item["path"]], item["sha256"], label+".files")
        decl = read(folder / "evidence/files" / (key.replace("/", "-") + ".lineage.json"))
        require(decl["synthetic"] is True and decl["study"]["id"]+"/"+decl["branch"]["id"] == key,
                label+".lineage")
        require("outputs/out/tables.csv" in inventory, label+".tables")
        with (folder / "outputs/out/tables.csv").open(encoding="utf8", newline="") as src:
            rows = list(csv.DictReader(src))
        equal([(r["table_id"], r["row_key"], r["N"], r["synthetic"]) for r in rows],
              [("all", "x", "5", "1"), ("text", "x", "5", "1")], label+".tables")
        for row in rows:
            reference = (ROOT / "baseline" / (row["table_id"]+".txt")).read_text(encoding="utf8")
            equal(row["coefficient"], reference.splitlines()[2].split()[1], label+".coefficient")
        digests[key] = digest
        if only:
            print("PASS synthetic bindings", key, rid, "succeeded reproduced=true")
    return digests


def load_ids(root):
    data = read(root / "bindings.json")
    require(data["synthetic"] is True, "bindings.synthetic")
    ids = data["ids"]
    for name, value in ids.items():
        safe(value, f"bindings {name}")
    require(len(set(ids.values())) == len(ids), "bindings duplicate identity")
    return ids


def journal(root, path, seq=True, steps=()):
    raw = (root / path).read_bytes()
    require(not raw or raw.endswith(b"\n"), path+" truncated")
    result = []
    last = None
    for i, line in enumerate(raw.splitlines(), 1):
        where = f"{next((step for limit, step in steps if i <= limit), 'end')} {path} line {i}"
        item = parse(line, where)
        if seq:
            equal(item["seq"], i, where+".seq")
        now = utc(item["at"], where+" "+str(item.get("step", "")))
        require(last is None or now >= last, where+" "+str(item.get("step", ""))+".at order")
        last = now
        result.append(item)
    return result


def same_fields(row, fields, where):
    equal(sorted(row), sorted(fields.split()), where+".fields")


def resolve(value, ids, text):
    if isinstance(value, list):
        return [resolve(v, ids, text) for v in value]
    if isinstance(value, dict):
        return {k: resolve(v, ids, text) for k, v in value.items()}
    if isinstance(value, str) and value.startswith("$") and value != "$utc":
        return text[value[5:]] if value.startswith("$str:") else ids[value]
    return value


def walk_paths(directory, patterns):
    return {p for pat in patterns for p in directory.glob(pat) if not p.name.startswith("._")}


def request_hashes(root):
    return {str(p.relative_to(root)): sha(p.read_bytes())
            for p in walk_paths(root / "discussions", ("requests/*.json", "*/messages/*.json"))}


def material_list(sid, rid, digest):
    with (ROOT / "baseline" / (sid+".csv")).open(encoding="utf8", newline="") as src:
        records = list(csv.DictReader(src))
    return [dict(kind="record", id=r["comment_id"], run=rid, run_sha256=digest, version="v1",
                 sha256=sha(r["text"].encode()), start=0, end=len(r["text"]), label="synthetic")
            for r in records[:2]]


def verify_time(op, at, previous, history, where):
    second = 10**9
    if previous is not None:
        require(at >= previous, where+".at order")
    if op in ("wait", "ignore", "near", "pause"):
        elapsed = at - previous
        lo, hi = {"wait": (5, None), "ignore": (60, None), "near": (4, 5), "pause": (0, 5)}[op]
        require(elapsed >= lo*second and (hi is None or elapsed < hi*second), where+".at interval")
    if op == "tick":
        require(at-history["unplug"] >= 5*second > at-history["type"] and
                history["type"]-history["unplug"] < 5*second, where+".at reset")
    if op == "expire":
        require(at-history["type"] >= 5*second, where+".at idle")
    history[op] = at


def compare_trace(row, frame, initial, ids, text, previous, geom):
    step = frame["trace"]["step"]
    wanted = resolve(frame["trace"], ids, text)
    now = utc(row["at"], step)
    wanted["at"] = row["at"]
    for field in ("p05_seq", "layout_seq", "p04_seq"):
        wanted["logs"][field] = initial[field] + int(wanted["logs"][field])
    wanted["logs"]["breakpoint"]["version"] = (initial["breakpoint"]["version"]
                                               + int(wanted["logs"]["breakpoint"]["version"]))
    wanted["owner"]["epoch"] = initial["epoch"] + int(wanted["owner"]["epoch"])
    for actual, event in zip(row["focus_events"], wanted["focus_events"]):
        when = utc(actual["at"], step+".focus_events")
        require((previous is None or when >= previous) and when <= now, step+".focus_events.at")
        event["at"] = actual["at"]
    if row["canvas"]["table"] and row["canvas"]["table"]["visible"] is True:
        x, y, w, h = geom["target"]
        for panel in row["panels"]:
            if panel["visible"] and panel["window"] == "main" and panel["container"] == "float":
                a, b, c, d = panel["rect"]
                require(a+c <= x or x+w <= a or b+d <= y or y+h <= b, step+".panels.rect covers canvas.table")
    equal(row, wanted, step)


class Logs:
    """Consume every journal exactly once. Prefix and tail are checked separately."""
    def __init__(self, root, sid, ids, hashes, text, screens_by_name, geometry, start, frames):
        self.root, self.sid, self.ids, self.hashes, self.text = root, sid, ids, hashes, text
        self.screens, self.geom = screens_by_name, geometry
        self.name = sid+"@synthetic"
        self.folder = root / "layouts" / self.name
        self.session = root / "sessions" / self.name
        self.key = TALKS[sid]
        self.bp = ids["$bp:"+sid]
        self.task = ids["$task:"+self.key+"/1"]
        self.first = ids["$msg:"+self.key+"/1"]
        self.materials = material_list(sid, ids["$run:"+self.key], hashes[self.key])
        self.selection = self.request(self.first, text["base"], "start", create=True)["selection"]
        equal(read(root / "discussions" / self.task / "materials/v1.json"), self.materials,
              "start."+self.name+".materials")
        def limits(key):
            return [(start[key], "start")] + [
                (start[key]+int(f["trace"]["logs"][key]), f["trace"]["step"])
                for f in frames if f["trace"]["study"]["id"] == sid]

        self.activity = journal(root, f"sessions/{self.name}/activity.jsonl", steps=limits("p05_seq"))
        self.layout = journal(root, f"layouts/{self.name}/events.jsonl", steps=limits("layout_seq"))
        self.feedback = journal(root, f"layouts/{self.name}/feedback.jsonl", False) if (self.folder/"feedback.jsonl").exists() else []
        self.feedback_index = 0
        if sid == "jia" and frames[0]["trace"]["step"] == "v334-01":
            require(len(self.feedback) >= 2, "start.feedback")
            shown, response = self.feedback[:2]
            require(shown["type"] == "shown" and shown["scenario"] == "compare_tables/difficulty" and
                    response["type"] == "response" and response["response"] == "accepted" and
                    shown["suggestion_id"] == response["suggestion_id"], "start.feedback history")
            equal(shown["round_id"], dict(study=study(sid), decision_seq=0, node=dict(
                branch="b", object=dict(kind="flow_node", id="f-clean"))), "start.feedback.round_id")
            self.feedback_index = 2
        self.edge = deepcopy(start)
        self.presets = set()
        self.float_rect = geometry["float"]
        self.screen = "single"
        for label, items in (("activity", self.activity), ("layout", self.layout)):
            keys = set()
            for item in items:
                key = safe(item["request_id"], label+".request_id")
                require(key not in keys, label+".request_id duplicate")
                keys.add(key)
        self.latest = {}
        self.last_advice = None

    def request(self, mid, message, where, create=False):
        path = "requests" if create else self.task + "/messages"
        row = read(self.root / "discussions" / path / (mid+".json"))
        label = where+".requests"
        checksum = row.pop("request_sha256")
        equal(checksum, sha(canonical(row)), label+".request_sha256")
        equal(row["selection"]["sha256"], sha(canonical(self.materials)), label+".selection.sha256")
        safe(row["selection"]["id"], label+".selection.id")
        if not create:
            equal(row["selection"], self.selection, label+".selection")
        for k, v in dict(task_id=self.task, message_id=mid, request_id=mid, materials=self.materials,
                         executor_sha256=sha(canonical(ACTORS)), channel="mock",
                         **{"question" if create else "text": message}).items():
            equal(row[k], v, label+"."+k)
        return row

    def place(self, canvas=None):
        branch = canvas["branch"] if canvas else self.key[-1]
        key = self.sid+"/"+branch
        return dict(run=self.ids["$run:"+key], run_sha256=self.hashes[key], branch=branch,
                    map="tree" if canvas else "flow", context=study(self.sid),
                    object=canvas["object"] if canvas else dict(kind="flow_node", id="f-clean", version="v1"))

    def checkpoint(self, draft, caret, where, p04):
        bp = self.edge["breakpoint"]
        path = self.session / "breakpoints" / self.bp / f"v{bp['version']}.json"
        row = read(path)
        checksum = row.pop("sha256")
        safe(row.pop("request_id"), where+".breakpoint.request_id")
        equal(row["editor"], dict(surface="discussion", target=self.task, fields=dict(draft=draft),
                                  focus=dict(field="draft", start=caret, end=caret, direction="none")),
              where+".breakpoint.editor")
        equal(row["place"], self.place(), where+".breakpoint.place")
        equal(row["selection"], self.selection, where+".breakpoint.selection")
        equal(row["viewport"], dict(map="flow", x=0, y=0, zoom=1), where+".breakpoint.viewport")
        equal(row["anchors"], [], where+".breakpoint.anchors")
        equal(row["kind"], "discussion", where+".breakpoint.kind")
        require(type(row["events_seq"]) is int and 0 <= row["events_seq"] <= p04, where+".breakpoint.events_seq")
        equal(checksum, sha(canonical(row)), where+".breakpoint.sha256")

    def position(self, pos, mid, caret, where):
        equal(pos, dict(place=self.place(), viewport=dict(map="flow", x=0, y=0, zoom=1),
                        filters={}, breakpoint=self.bp, version=self.edge["breakpoint"]["version"],
                        discussion=dict(task_id=self.task, message_id=mid, start=caret, end=caret)), where+".pos")

    def prefix(self, draft, caret, screen, kind, p04):
        where = "start."+self.name
        self.screen = screen
        types = ["open_study", "discuss_send"] + (["discuss_draft"] if draft else []) + ["discuss_read", "view"]
        same_fields(self.edge, "p05_seq layout_seq breakpoint epoch versions", where)
        equal(self.edge["p05_seq"], len(types), where+".p05_seq")
        equal(self.edge["breakpoint"], dict(id=self.bp, version=1), where+".breakpoint")
        require(type(self.edge["epoch"]) is int and self.edge["epoch"] >= 0, where+".epoch")
        for i, expected in enumerate(types):
            row = self.activity[i]
            equal(row["type"], expected, where+".activity.type")
            equal(row["actor"], "researcher", where+".actor")
            if expected == "discuss_send":
                equal(row["request_id"], self.first, where+".request_id")
                self.position(row["pos"], self.first, caret, where)
            if expected == "discuss_draft":
                self.position(row["pos"], None, caret, where)
            if expected == "discuss_read":
                pos = deepcopy(row["pos"])
                equal(pos["discussion"].pop("scroll"), dict(message_id=self.first, offset=12), where+".scroll")
                self.position(pos, self.first, caret, where)
            if expected == "view":
                canvas = dict(branch="b" if kind == "node" else "a",
                              object=dict(kind="flow_node", id="f-clean", version="v1") if kind == "node" else
                              dict(kind="run", id=self.ids["$run:"+self.sid+"/a"], version="v1"))
                equal(row["pos"]["place"], self.place(canvas), where+".view.place")
        self.checkpoint(draft, caret, where, p04)
        env = self.screens[screen][0]
        versions = {} if kind == "node" else {env: 1}
        equal(self.edge["versions"], versions, where+".versions")
        equal(self.edge["layout_seq"], len(versions), where+".layout_seq")
        if versions:
            self.applied(self.layout[0], kind, "used", where)

    def applied(self, event, container, source, where):
        env, displays = self.screens[self.screen]
        version = self.edge["versions"][env]
        equal(event["type"], "applied", where+".layout.type")
        equal(event["actor"], "researcher", where+".layout.actor")
        equal(event["env"], env, where+".layout.env")
        equal(event["data"], dict(version=version, source=source), where+".applied.data")
        path = self.folder / "envs" / env / f"v{version}.json"
        data = read(path)
        win = self.geom["window" if self.screen == "dual" else "local"]
        wanted = dict(schema="ariadne.layout/v1", study=study(self.sid), env=env, displays=displays,
                      discussion=dict(container=container, right=dict(width=self.geom["right"][2]),
                         bottom=dict(height=self.geom["bottom"][3]),
                         window=dict(zip("xywh", win), display=int(self.screen == "dual")),
                         **{"float": dict(zip("xywh", self.float_rect))}),
                      main=dict(zip("xywh", self.geom["main"]), display=0, maximized=False),
                      focus_mode=False, source=source, request_id=event["request_id"],
                      at=event["at"], base_version=version-1)
        equal(data, wanted, where+".layout.v"+str(version))
        self.latest[env] = data

    def consume_activity(self, row, kind, trace, previous, step):
        extra = {"leave":"events_seq", "open_study":"", "decide":"place ref"}.get(kind, "pos")
        same_fields(row, "seq at actor type request_id "+extra, step+".activity")
        equal(row["actor"], "researcher", step+".actor")
        equal(row["type"], kind, step+".activity.type")
        if kind in ("view", "decide"):
            canvas = trace["canvas"]
            place = self.place(canvas)
            if kind == "decide":
                equal(row["place"], place, step+".decide.place")
                safe(row["ref"], step+".ref")
            else:
                table = deepcopy(canvas["table"])
                if table:
                    table.pop("visible")
                    table["scroll"] = [0, 0]
                equal(row["pos"], dict(place=place, viewport=canvas["viewport"], filters={}, breakpoint=None,
                      version=None, discussion=None, table=table, depth=canvas["depth"], selection=canvas["selection"]),
                      step+".view.pos")
        elif kind == "discuss_send":
            mid = self.ids["$msg:v333/1"]
            equal(row["request_id"], mid, step+".request_id")
            self.position(row["pos"], mid, previous["caret"], step)
            request = self.request(mid, previous["text"], step)
            equal(request["pos"], row["pos"], step+".requests.pos")
        elif kind == "discuss_draft":
            current = trace["discussion"]["input"]
            self.edge["breakpoint"]["version"] += 1
            self.position(row["pos"], None, current["caret"], step)
            self.checkpoint(current["text"], current["caret"], step, trace["logs"]["p04_seq"])
        elif kind == "leave":
            equal(row["events_seq"], trace["logs"]["p04_seq"], step+".leave.events_seq")

    def consume_layout(self, event, kind, trace, op, old_env, step, prior):
        env, displays = self.screens[self.screen]
        same_fields(event, "seq at request_id type env actor data", step+".layout")
        equal(event["type"], kind, step+".layout.type")
        equal(event["env"], env, step+".layout.env")
        equal(event["actor"], "researcher" if kind in ("applied", "preset_applied") else "system", step+".layout.actor")
        data = event["data"]
        if kind == "applied":
            self.edge["versions"][env] = self.edge["versions"].get(env, 0)+1
            source = "preset:"+op if op in ("lab", "meeting") else "used"
            self.applied(event, trace["panels"][0]["container"], source, step)
        elif kind == "preset_applied":
            equal(data, dict(name=op), step+".preset")
        elif kind == "env_changed":
            equal(data, dict(old=old_env, new=env, displays=displays), step+".env_changed")
        elif kind == "window":
            equal(data["windows"], trace["windows"], step+".window")
        elif kind == "fit":
            equal(data, dict(container=trace["panels"][0]["container"],
                             activity="read" if trace["focus"]["surface"] == "table" else "type"), step+".fit")
        elif kind == "handoff":
            state = "done" if "handoff" in prior else "start"
            if state == "done":
                self.edge["epoch"] += 1
            equal(data, dict(state=state, epoch=self.edge["epoch"], version=self.edge["breakpoint"]["version"]),
                  step+".handoff")
        elif kind in ("suggested", "feedback"):
            actual = self.feedback[self.feedback_index]
            self.feedback_index += 1
            if kind == "suggested":
                self.last_advice = trace["advice"]["suggestion_id"]
                equal(data["container"], "bottom", step+".suggested.container")
                if op == "retry":
                    equal(data["targets"], [dict(id=k+"/"+field, visible=True)
                          for k in ("all", "text") for field in ("coefficient", "N")], step+".suggested.targets")
                equal(actual["type"], "shown", step+".feedback.type")
                equal(actual["round_id"], dict(study=study(self.sid), decision_seq=0,
                      node=dict(branch="a", object=dict(kind="run", id=self.ids["$run:jia/a"]))), step+".round_id")
                equal(actual["scenario"], "compare_tables/difficulty" if op == "retry"
                      else "write_draft/after_decision", step+".feedback.scenario")
                equal(actual["layout_id"], canonical(dict(container="bottom", display=0)).decode(), step+".layout_id")
                require(actual["reason"].strip(), step+".reason")
            else:
                equal(actual["type"], "response", step+".feedback.type")
                equal(actual["response"], "ignored", step+".feedback.response")
                equal(data["response"], "ignored", step+".feedback.response")
            equal(data["suggestion_id"], self.last_advice, step+".suggestion_id")
            equal(actual["suggestion_id"], self.last_advice, step+".feedback.suggestion_id")
            equal(actual["at"], event["at"], step+".feedback.at")

    def consume(self, frame, trace, previous, since):
        step, op, delta = trace["step"], frame["op"], frame["delta"]
        old_env = self.screens[self.screen][0]
        self.screen = frame["screen"]
        env = self.screens[self.screen][0]
        if op == "resize":
            self.float_rect = self.geom["resized"]
        if op.startswith("save-"):
            path = self.folder / "presets" / op[5:] / "v1.json"
            self.presets.add(path)
            equal(read(path), [self.latest[env]], step+".preset")
        for label, items, field in (("p05", self.activity, "p05_seq"), ("layout", self.layout, "layout_seq")):
            first = self.edge[field]
            for i, kind in enumerate(delta[label], first):
                require(i < len(items), step+"."+field+" missing "+kind)
                item = items[i]
                require(since <= utc(item["at"], step) <= utc(trace["at"], step), step+"."+field+".at")
                if label == "p05":
                    self.consume_activity(item, kind, trace, previous, step)
                else:
                    self.consume_layout(item, kind, trace, op, old_env, step, delta[label][:i-first])
                self.edge[field] += 1
            equal(self.edge[field], trace["logs"][field], step+"."+field)
        equal(self.edge["epoch"], trace["owner"]["epoch"], step+".epoch")

    def finish(self, end):
        where = "end."+self.name
        equal(len(self.activity), self.edge["p05_seq"], where+".p05_seq")
        equal(len(self.layout), self.edge["layout_seq"], where+".layout_seq")
        equal(len(self.feedback), self.feedback_index, where+".feedback")
        equal(end, self.edge, where)
        files = {self.folder/"envs"/env/f"v{i}.json" for env, n in self.edge["versions"].items() for i in range(1,n+1)}
        require(walk_paths(self.folder, ("envs/*/*.json", "presets/*/*.json")) == files | self.presets,
                where+".layout.versions")
        files = {self.session/"breakpoints"/self.bp/f"v{i}.json" for i in range(1,self.edge["breakpoint"]["version"]+1)}
        require(walk_paths(self.session, ("breakpoints/*/v*.json",)) == files, where+".breakpoint.version")


def jobs_check(items, expected, ids, where, since, until, prefix=None):
    # Jobs may interleave. Require all phases in order within each job.
    by_id = {}
    for symbol, phases in expected.items():
        key, actor = symbol[5:].rsplit("/", 1)
        mid = ids["$msg:"+key+"/1"]
        task = ids["$task:"+("jia/b" if key == "v333" else key)+"/1"]
        turn = read(ROOT / "model" / (actor+".json"))["turns"][int(key == "v333")]
        by_id[ids[symbol]] = (task, mid, actor, phases, turn["response"])
    seen = {job: [] for job in by_id}
    tasks = set()
    for row in items:
        same_fields(row, "seq at task_id job_id type data", where+".p04")
        require(since <= utc(row["at"], where) <= until, where+".p04.at")
        job, data = row["job_id"], row["data"]
        if prefix and row["type"] == "task":
            require(row["task_id"] in prefix and row["task_id"] not in tasks and not job, where+".task_id")
            session = prefix[row["task_id"]]
            tasks.add(session.task)
            for k, v in dict(study=study(session.sid), branch=session.key[-1], task_id=session.task,
                             channel="mock", selection=session.selection["id"], goal=session.text["base"]).items():
                equal(data[k], v, where+".task."+k)
            continue
        require(job in by_id, where+".p04.job_id")
        task, mid, actor, phases, response = by_id[job]
        equal(row["task_id"], task, where+".p04.task_id")
        for k, v in dict(task_id=task, job_id=job, step_key=mid, kind="model_turn", executor=actor).items():
            equal(data[k], v, where+".p04."+k)
        safe(data["request_id"], where+".p04.request_id")
        if row["type"] in ("exited", "settled"):
            equal(data["outcome"], "succeeded", where+".p04.outcome")
            equal(data["usage"], response["usage"], where+".p04.usage")
            equal(data["note"], response["text"], where+".p04.note")
        seen[job].append(row["type"])
    if prefix:
        require(tasks == set(prefix), where+".tasks")
    for job, (_, _, _, phases, _) in by_id.items():
        equal(seen[job], phases, where+".p04.phases")


def trace_check(root):
    doc, text, displays = sources()
    start, end = read(root / "start.json"), read(root / "end.json")
    name = start["case"]
    require(name in PROGRAMS, "start.case")
    for boundary, edge in (("start", start), ("end", end)):
        same_fields(edge, "synthetic case studies p04_seq requests", boundary)
        require(edge["synthetic"] is True and edge["case"] == name, boundary+".case")
        equal(sorted(edge["studies"]), ["jia@synthetic", "yi@synthetic"], boundary+".studies")
    case = next(c for c in doc["cases"] if c["id"] == name)
    validate_case(case)
    frames = infer(case, text, doc["geometry"])
    equal(read(ROOT / "expected" / (name+".json")), dict(synthetic=True, case=name, steps=frames), "expected/"+name)
    rows = journal(root, "trace.jsonl", False)
    equal(len(rows), len(frames), name+".trace.steps")
    ids = load_ids(root)
    hashes = archives(root, ids)
    required = {"$run:"+k for k in BRANCHES}
    initial_jobs = {}
    for sid, key in TALKS.items():
        required.update(["$task:"+key+"/1", "$msg:"+key+"/1", "$bp:"+sid])
        for actor in ACTORS:
            symbol = f"$job:{key}/{actor}"
            initial_jobs[symbol] = PHASES[:4] if name == "V333-send" and symbol == "$job:jia/b/three" else PHASES
    required.update(initial_jobs)
    for frame in frames:
        delta = frame["delta"]
        required.update(delta["messages"])
        required.update(job["job"] for job in delta["p04"])
        if frame["trace"]["advice"]["visible"]:
            required.add(frame["trace"]["advice"]["suggestion_id"])
    require(ids.keys() == required, f"bindings {sorted(ids.keys() ^ required)}")
    requests = request_hashes(root)
    old = {"discussions/requests/"+ids["$msg:"+key+"/1"]+".json" for key in TALKS.values()}
    require(set(start["requests"]) == old and old <= requests.keys(), "start.requests")
    equal(start["requests"], {path: requests[path] for path in old}, "start.requests")
    equal(end["requests"], requests, "end.requests")
    cursor = 2 + sum(len(phases) for phases in initial_jobs.values())
    equal(start["p04_seq"], cursor, "start.p04_seq")
    limits = [(cursor, "start")] + [(cursor+int(f["trace"]["logs"]["p04_seq"]), f["trace"]["step"])
                                    for f in frames]
    all_jobs = journal(root, "events.jsonl", steps=limits)
    equal(end["p04_seq"], len(all_jobs), "end.p04_seq")
    sessions = {}
    for sid in TALKS:
        initial = start["studies"][sid+"@synthetic"]
        logs = Logs(root, sid, ids, hashes, text, displays, doc["geometry"], initial, frames)
        setup = case["initial"] if sid == "jia" else dict(draft=None, caret=0, screen="single", container="right")
        logs.prefix(text.get(setup["draft"], ""), setup["caret"], setup["screen"], setup["container"], cursor)
        sessions[sid] = logs
    first_at = utc(rows[0]["at"], frames[0]["trace"]["step"])
    for logs in sessions.values():
        for stream, field in ((logs.activity, "p05_seq"), (logs.layout, "layout_seq")):
            for entry in stream[:logs.edge[field]]:
                require(utc(entry["at"], "start") <= first_at, "start."+field+".at")
    jobs_check(all_jobs[:cursor], initial_jobs, ids, "start.p04_seq", -10**30, first_at,
               {s.task:s for s in sessions.values()})
    previous, input_state, history = None, {}, {}
    for frame, row in zip(frames, rows):
        step = frame["trace"]["step"]
        sid = frame["trace"]["study"]["id"]
        logs = sessions[sid]
        initial = start["studies"][logs.name]
        try:
            now = utc(row["at"], step)
            verify_time(frame["op"], now, previous, history, step)
            compare_trace(row, frame, dict(initial, p04_seq=start["p04_seq"]), ids, text, previous, doc["geometry"])
            since = previous if previous is not None else -10**30
            logs.consume(frame, row, input_state.get(sid), since)
            env = displays[frame["screen"]][0]
            equal(logs.edge["versions"].get(env, 0) - initial["versions"].get(env, 0),
                  int(frame["delta"]["used"]), step+".layout.version")
            jobs = {item["job"]:item["phases"] for item in frame["delta"]["p04"]}
            stop = row["logs"]["p04_seq"]
            jobs_check(all_jobs[cursor:stop], jobs, ids, step, since, now)
            cursor = stop
            for msg in frame["delta"]["messages"]:
                old.add(f"discussions/{logs.task}/messages/{ids[msg]}.json")
            previous = now
            input_state[sid] = row["discussion"]["input"]
        except (ValueError, KeyError, IndexError, TypeError, OSError) as exc:
            raise ValueError(f"{step} {exc}") from exc
    equal(cursor, len(all_jobs), "end.p04_seq")
    require(set(requests) == old, f"end.requests {sorted(old ^ requests.keys())}")
    for session in sessions.values():
        session.finish(end["studies"][session.name])
    for folder, file in (("sessions", "activity.jsonl"), ("layouts", "events.jsonl")):
        require({p.parent.name for p in (root / folder).glob("*/"+file)} == set(end["studies"]), "end."+folder)
    print("PASS synthetic trace", name, len(rows), "steps")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--self-test", action="store_true")
    mode.add_argument("--trace", type=Path)
    mode.add_argument("--bindings", type=Path)
    args = parser.parse_args()
    if args.self_test:
        self_test()
    elif args.bindings:
        sources()
        archives(args.bindings, load_ids(args.bindings), True)
    else:
        trace_check(args.trace)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, KeyError, IndexError, TypeError, AttributeError, OSError, OverflowError) as exc:
        sys.exit(f"FAIL {exc}")
