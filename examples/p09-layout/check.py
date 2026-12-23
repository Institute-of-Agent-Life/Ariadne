"""Independent offline verifier for synthetic P09 scripts, bindings and traces."""
import argparse
from collections import Counter
from copy import deepcopy
import csv
from datetime import datetime, timezone
from fractions import Fraction
import hashlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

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
            "node right float decide suggest ignore plug meeting lab",
    "V332": "start unplug +first preview apply +each plug unplug",
    "V332-read": "start unplug",
    "order-swapped": "start unplug preview +each apply +first plug unplug",
    "V333": "start unplug pause wait +then source decide suggest ignore quiet decide repeat preview dismiss",
    "V333-elsewhere": "start unplug pause wait +then source decide suggest ignore quiet decide "
                      "focus-discussion repeat ignore preview dismiss",
    "V333-typed": "start unplug pause wait +then source decide suggest ignore quiet decide "
                  "+first focus-source repeat ignore preview dismiss",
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
           "typed": ("conditional", "first", 12), "conditional": ("if", "then", 6), "idleEdit": ("if", "first", 6)}
TYPED = {(None, "base"): "base", ("base", "order"): "middle", ("base", "first"): "early",
         ("base", "each"): "eachFirst", ("eachFirst", "first"): "swapped", ("early", "each"): "complete",
         ("conditional", "first"): "typed",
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
        rule = "V331" if key == "middle" else "V333" if base in ("if", "conditional") else "V332"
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
    quiet = []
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
        if op in ("source", "focus-source", "focus-discussion"):
            focus = op.split("-")[-1]
        if op in DEPTH or op in ("view-a", "text", "all", "source"):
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
        settings = []
        if op == "quiet":
            quiet = [action["when"]]
            settings = [dict(target="study", set=dict(quiet=quiet))]
        recent = next((x for x in reversed(ops) if x in ("source", "type", "text", "all")), None)
        active = None
        if focus == "source" and recent == "source":
            active = dict(surface="source", activity="read")
        if focus == "table" and recent in ("text", "all"):
            active = dict(surface="table", activity="compare")
        if op in ("suggest", "repeat", "retry") and active not in quiet:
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
        delta = dict(settings=settings, layout=events, p05=activities, messages=messages, p04=jobs, used=f"+{counts[screen]}")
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
        group = visibility = None
        if name == "V334":
            group = comparison_group()
            visibility = dict(compare_id="pair", targets=[
                dict(id=t+"/"+c, visible=c == "coefficient" or "narrow" not in ops)
                for t in ("all", "text") for c in ("coefficient", "N")])
        context = dict(ctx_seq="$monotone", compare=group, visibility=visibility)
        trace = dict(step=step, at="$utc", context=context, study=study(sid), windows=windows, canvas=canvas, discussion=discussion,
                     panels=[dict(container=kind, window=owner, rect=rect, visible=not tree or depth == 4 or kind != "node")],
                     preview=dict(visible=bool(options), auto_opened=auto, options=options),
                     advice=dict(visible=advice is not None, suggestion_id=advice),
                     focus=dict(testid=focus+"-input", surface=focus), focus_events=changes,
                     owner=dict(window=owner, epoch=f"+{counts['epoch']}"),
                     logs=dict(p04_seq=f"+{total}", p05_seq=f"+{counts['p05']}", layout_seq=f"+{counts['layout']}",
                               breakpoint=dict(id="$bp:"+sid, version=f"+{ops.count('type')}")))
        result.append(dict(trace=trace, delta=delta, op=op, screen=screen))
    return result


def comparison_group():
    return dict(compare_id="pair", targets=[
        dict(table_id=t, row_key="x", col_key=c) for t in ("all", "text") for c in ("coefficient", "N")])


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
    equal(doc["compare"], comparison_group(), "compare")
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
            for job in stored["delta"]["p04"]:
                if "registered" in job["phases"]:
                    context = "$msg:"+job["job"][5:].rsplit("/", 1)[0]+"/1"
                    replay_context(context, stored["delta"]["messages"][0], step)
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
    print("V334 prior_feedback 預置，觸發依據未核對")


# This cache lives only for one verifier process. Re-read every byte before a hit.
COMPARED = set()


def compare_copy(folder, ledger, label):
    binary = os.environ.get("ARIADNE_BIN")
    if not binary:
        require(os.environ.get("TMPDIR"), label+".TMPDIR/ariadne missing")
        binary = str(Path(os.environ["TMPDIR"])/"ariadne")
    require(Path(binary).is_file() and os.access(binary, os.X_OK), label+".ariadne executable missing")
    files = {}
    for file in folder.rglob("*"):
        require(not file.is_symlink(), label+" symlink "+file.name)
        if file.is_file():
            files[file.relative_to(folder)] = file.read_bytes()
    fingerprint = (binary, folder.name, sha(ledger), tuple(sorted((str(p), sha(b)) for p, b in files.items())))
    if fingerprint in COMPARED:
        return
    with tempfile.TemporaryDirectory() as tmp:
        copy = Path(tmp)/folder.name
        (copy.parent/"RECEIPTS.jsonl").write_bytes(ledger)
        for path, raw in files.items():
            if path != Path("comparison.json"):
                (copy/path).parent.mkdir(parents=True, exist_ok=True)
                (copy/path).write_bytes(raw)
        result = subprocess.run([binary, "baseline", "compare", copy], capture_output=True, text=True, timeout=30)
        require(result.returncode == 0, label+".RECEIPTS.jsonl/compare "+result.stderr.strip())
        fresh = (copy/"comparison.json").read_bytes()
        report = parse(fresh, label+".comparison")
        require(report["reproduced"] is True, label+".comparison.reproduced "+str(report["gaps"]))
        stored = files[Path("comparison.json")]
        if fresh != stored:
            actual = parse(stored, label)
            for key in report:
                require(key in actual, label+".comparison."+key)
            for name in ("numeric_details", "membership_details"):
                for field in report[name]:
                    require(field in actual.get(name, {}), label+"."+name+"."+field)
            equal(actual, report, label+".comparison")
            raise ValueError(label+".comparison.json bytes")
    COMPARED.add(fingerprint)


def regression(records, rule):
    # Independent sufficient statistics, using exact rational percentage values.
    first, groups, members = {}, {}, []
    for row in records:
        unit, key = row["unit"], row["comment_id"]
        rep = first.setdefault((unit, row["text"]), key)
        kept = rule == "all" or rep == key
        groups.setdefault(unit, []).append((row, kept))
        flag = str(int(kept))
        members.append([key, unit, flag, "kept" if kept else "duplicate_text",
                        "合成保留" if kept else "合成同文", flag, row["label"], rep, rep,
                        rule, rule+"/v1", "synthetic/v1"])
    units, xs, ys = [], [], []
    for key, group in groups.items():
        votes = [int(r["label"]) for r, keep in group if keep]
        yes, total = sum(votes), len(votes)
        x, y = Fraction(100*yes, total), int(group[0][0]["y"])
        xs.append(x)
        ys.append(y)
        units.append([key, key, "2026-01", str(float(x)), str(yes), str(total), "computable", "1", str(y)])
    n = len(xs)
    xx = sum(x*x for x in xs) - sum(xs)**2/n
    xy = sum(x*y for x, y in zip(xs, ys)) - sum(xs)*sum(ys)/n
    yy = sum(y*y for y in ys) - Fraction(sum(ys)**2, n)
    slope = xy/xx
    se = math.sqrt((yy-xy*slope)/(n-2)/xx)
    return members, units, (float(slope), se, n)


def verify_outputs(folder, manifest, decl, label):
    sid = decl["study"]["id"]
    rule, = decl["rules"]
    with (folder/"evidence/files"/(sid+".csv")).open(encoding="utf8", newline="") as src:
        records = list(csv.DictReader(src))
    fit = {name: regression(records, name) for name in ("all", "text")}
    members, units, (beta, se, n) = fit[rule]
    reference = manifest["reference"]
    step, = manifest["steps"]
    ref = "evidence/reference/"+reference["files"][step["stdout"]]
    out = "outputs/out/"
    tables = [[name, "x", f"{result[2][0]:.10f}", str(n), "1"] for name, result in fit.items()]
    samples = [[u[0]] for u in units]
    for path, header, data in (
            (out+"membership.csv", "comment_id unit kept reason_code reason weight in_numerator group "
             "representative rule rule_version label_version", members),
            (out+"units.csv", "unit product month x numerator denominator status in_sample y", units),
            (out+"tables.csv", "table_id row_key coefficient N synthetic", tables),
            (out+"sample.csv", "unit", samples),
            ("evidence/reference/"+reference["sample_file"], "unit", samples)):
        with (folder/path).open(encoding="utf8", newline="") as src:
            equal(list(csv.reader(src)), [header.split()]+data, label+"."+path)
    for path in (ref, "outputs/"+step["stdout"]):
        where = label+"."+path
        data = (folder/path).read_text(encoding="utf8").splitlines()
        require(len(data) == 4 and data[1] == "term estimate se" and data[-1] == "END MODEL", where+".block")
        equal(data[0], f"N= {n}", where+".N")
        fields = data[2].split()
        require(len(fields) == 3 and fields[0] == decl["coefficient"]["term"], where+".term")
        if path == ref:
            reference_coefficient = fields[1]
        for metric, value, actual in (("estimate", beta, fields[1]), ("se", se, fields[2])):
            tolerance = float(manifest["tolerance"][metric+"_abs"])
            require(abs(float(actual)-value) <= tolerance, where+"."+metric)
    return reference_coefficient, {row[0]: row[2] for row in tables}


def file_metadata(folder, manifest, record, label):
    registered = {item["path"]:item for item in manifest["files"]}
    heads = set()
    for item in record["files"]:
        name = item["path"]
        spec = registered[name]
        where = label+".files."+name
        equal(item.get("role"), spec["role"], where+".role")
        require("rows" in item, where+".rows")
        if "rows" in spec:
            with (folder/"evidence/files"/name).open(encoding="utf8", newline="") as src:
                reader = csv.reader(src, strict=True)
                require(next(reader, None), where+".rows header")
                equal(item["rows"], sum(1 for row in reader if row), where+".rows")
            require("rows_reason" not in item, where+".rows_reason")
        else:
            equal(item["rows"], None, where+".rows")
            equal(item.get("rows_reason"), "輸入行數未登記", where+".rows_reason")
        state = item.get("git")
        require(state in ("tracked_clean", "tracked_modified", "untracked", "ignored", "not_in_repo"), where+".git")
        head = item.get("head")
        if state == "not_in_repo":
            require(head is None, where+".head")
        else:
            require(isinstance(head, str) and re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", head), where+".head")
        heads.add(head)
        require(len(heads) == 1, where+".head inconsistent")


def check_stage(stage, argv, prefix, inventory, where, step_ms=None):
    equal(stage.get("argv"), argv, where+".argv")
    equal(stage.get("program"), argv[0], where+".program")
    equal(stage.get("exit_code"), 0, where+".exit_code")
    equal(stage.get("error", ""), "", where+".error")
    elapsed = stage.get("duration_ms")
    require(type(elapsed) is int and elapsed >= 0, where+".duration_ms")
    if step_ms is not None:
        require(elapsed <= step_ms, where+".duration_ms exceeds step.duration_ms")
        require("stdout" not in stage, where+".stdout")
    for stream in (("stderr",) if step_ms is not None else ("stderr", "stdout")):
        equal(stage.get(stream), prefix+"."+stream, where+"."+stream)
        require(stage[stream] in inventory, where+".inventory."+stream)
    for name in ("pid", "pgid"):
        if name in stage:
            require(type(stage[name]) is int and stage[name] > 0, where+"."+name)
    if "started_at" in stage:
        utc(stage["started_at"], where+".started_at")


def archives(root, bindings, only=False):
    runs = root / "runs"
    if only:
        require(set(bindings) == {"$run:"+key for key in BRANCHES}, "bindings run keys")
    receipts = runs/"RECEIPTS.jsonl"
    require(receipts.is_file() and not receipts.is_symlink(), "bindings runs/RECEIPTS.jsonl missing")
    ledger = receipts.read_bytes()
    require(ledger, "bindings runs/RECEIPTS.jsonl empty")
    digests, references, tables = {}, {}, {}
    for key in BRANCHES:
        label = "bindings $run:" + key
        rid = safe(bindings["$run:"+key], label)
        folder = runs / rid
        record = read(folder / "run.json")
        comparison = read(folder / "comparison.json")
        equal(record.get("schema"), "ariadne.run/v1", label+".run.schema")
        for field in ("derivation", "root", "refusal"):
            require(field in record, label+".run."+field)
        require(record["root"] and record["refusal"] is None and record["derivation"] is None, label+".run")
        for field in ("host", "environment"):
            require(isinstance(record.get(field), dict) and record[field], label+".run."+field)
        for field in ("os", "arch", "ariadne"):
            require(isinstance(record["host"].get(field), str) and record["host"][field], label+".host."+field)
        for field in ("originals_unchanged", "evidence_changed", "undeclared_files"):
            equal(record.get(field), [], label+".run."+field)
        digest = sha((folder / "run.json").read_bytes())
        require(record["run_id"] == rid and record["status"] == "succeeded", label+".run_id/status")
        require(comparison["reproduced"] is True and comparison["run_json_sha256"] == digest,
                label+".reproduced/run_json_sha256")
        gaps = comparison.get("gaps")
        require(gaps == [], label+".comparison.gaps "+str(gaps))
        equal(record.get("errors", []), [], label+".errors")
        require(utc(record.get("started_at"), label+".started_at") <=
                utc(record.get("ended_at"), label+".ended_at"), label+".ended_at")
        same_fields(record["environment"], "PATH LANG LC_ALL R_LIBS R_LIBS_USER PYTHONPATH", label+".environment")
        for var, value in record["environment"].items():
            require(isinstance(value, str), label+".environment."+var)
        source = ROOT / "baseline" / (key.replace("/", "-") + ".manifest.json")
        equal((folder / "manifest.json").read_bytes(), source.read_bytes(), label+".manifest")
        require(record["manifest_sha256"] == comparison["manifest_sha256"] == sha(source.read_bytes()),
                label+".manifest_sha256")
        manifest = read(folder / "manifest.json")
        inventory = {item["path"]: item["sha256"] for item in record["inventory"]}
        require(not ({"run.json", "comparison.json", "acceptance.json"} & inventory.keys()), label+".inventory")
        require(len(inventory) == len(record["inventory"]), label+".inventory")
        equal(inventory.get("manifest.json"), record["manifest_sha256"], label+".inventory.manifest.json")
        step, = manifest["steps"]
        reference = manifest["reference"]
        required = {"files": ("evidence/files/", [f["path"] for f in manifest["files"]]),
                    "reference_files": ("evidence/reference/", [*reference["files"].values(), reference["sample_file"]]),
                    "outputs": ("outputs/", [step["stdout"], *step["outputs"]])}
        for field, (prefix, paths) in required.items():
            entries = {item["path"]: item for item in record[field]}
            for path in paths:
                name = prefix+path
                require(name in inventory and path in entries and (folder/name).is_file(), label+".missing "+name)
                equal(entries[path]["sha256"], inventory[name], label+"."+name+".sha256")
                equal(entries[path]["size"], (folder/name).stat().st_size, label+"."+name+".size")
            equal(len(record[field]), len(paths), label+"."+field)
        for item in manifest["files"]:
            equal(inventory["evidence/files/"+item["path"]], item["sha256"], label+".files")
        file_metadata(folder, manifest, record, label)
        actual, = record["steps"]
        for key_field in ("name", "role", "workdir"):
            equal(actual.get(key_field), step[key_field], label+".steps."+key_field)
        equal(actual["timed_out"], False, label+".steps.timed_out")
        for field in ("before", "after", "undeclared_files"):
            equal(actual.get(field), [], label+".steps."+field)
        step_ms = actual.get("duration_ms")
        require(type(step_ms) is int and step_ms >= 0, label+".steps.duration_ms")
        equal(actual.get("error", ""), "", label+".steps.error")
        equal(actual.get("previous", ""), step.get("previous", ""), label+".steps.previous")
        for owner, outputs in (("outputs", record["outputs"]), ("steps.outputs", actual["outputs"])):
            for output in outputs:
                where = label+"."+owner+"."+output["path"]
                equal(output.get("step"), step["name"], where+".step")
                equal(output.get("error", ""), "", where+".error")
        equal(actual["outputs"], record["outputs"], label+".steps.outputs")
        equal(len(actual["stages"]), len(step["pipeline"]), label+".steps.stages")
        for i, stage in enumerate(actual["stages"]):
            check_stage(stage, step["pipeline"][i], f'logs/step.{step["name"]}.{i}', inventory,
                        f"{label}.steps.stages[{i}]", step_ms)
        equal(len(record["env_probes"]), len(manifest["env_probes"]), label+".env_probes")
        for probe, spec in zip(record["env_probes"], manifest["env_probes"]):
            where = label+".env_probes."+spec["name"]
            equal(probe.get("name"), spec["name"], where+".name")
            equal(probe.get("timed_out"), False, where+".timed_out")
            check_stage(probe, spec["argv"], "logs/probe."+spec["name"], inventory, where)
        present = {p.relative_to(folder).as_posix() for p in folder.rglob("*") if p.is_file()}
        require(present - {"run.json", "comparison.json", "acceptance.json"} == inventory.keys(),
                label+".inventory files")
        for path, checksum in inventory.items():
            equal(sha((folder / path).read_bytes()), checksum, label+"."+path)
        decl = read(folder / "evidence/files" / (key.replace("/", "-") + ".lineage.json"))
        require(decl["synthetic"] is True and decl["study"]["id"]+"/"+decl["branch"]["id"] == key,
                label+".lineage")
        value, tables[key] = verify_outputs(folder, manifest, decl, label)
        ref = reference["files"][step["stdout"]]
        equal(value, references.setdefault(Path(ref).stem, value), label+".reference.coefficient")
        compare_copy(folder, ledger, label)
        digests[key] = digest
    for key in BRANCHES:
        equal(tables[key], references, "bindings $run:"+key+".tables")
        if only:
            print("PASS synthetic bindings", key, bindings["$run:"+key], "succeeded reproduced=true")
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
    if isinstance(value, str) and value.startswith("$") and value not in ("$utc", "$monotone"):
        return text[value[5:]] if value.startswith("$str:") else ids[value]
    return value


def walk_paths(directory, patterns):
    return {p for pat in patterns for p in directory.glob(pat) if not p.name.startswith("._")}


def request_hashes(root):
    return {str(p.relative_to(root)): sha(p.read_bytes())
            for p in walk_paths(root / "discussions", ("requests/*.json", "*/messages/*.json"))}


def material_list(archive, sid, rid, digest):
    with (archive / "evidence/files" / (sid+".csv")).open(encoding="utf8", newline="") as src:
        records = list(csv.DictReader(src))
    return [dict(kind="record", id=r["comment_id"], run=rid, run_sha256=digest, version="v1",
                 sha256=sha(r["text"].encode()), start=0, end=len(r["text"]), label="synthetic")
            for r in records[:2]]


READING = {"view", "discuss_draft", "discuss_send", "discuss_read", "leave", "open_study"}


def reading_state(activity, trace):
    """Only a relevant activity can start or interrupt reading."""
    last = next((r for r in reversed(activity) if r["type"] in READING), None)
    if not last or last["type"] != "view":
        return None
    pos = last["pos"]
    obj = pos["place"]["object"]
    focus = trace["focus"]["surface"]
    if focus == "source" and obj["kind"] == "record" and obj["id"] == "jia1":
        return dict(surface="source", activity="read")
    if (focus == "table" and (pos.get("table") or {}).get("table_id") in ("all", "text")
            and trace["context"]["compare"] == comparison_group()):
        return dict(surface="table", activity="compare")
    return None


class Settings:
    def __init__(self, root, case, delay, start):
        self.folder = root/"layouts"
        self.paths = set()
        self.layers = {}
        self.versions = Counter()
        self.requests = set()
        self.apply("_researcher", dict(target="researcher", set=dict(preview=case["initial"]["mode"],
                   idle_seconds=delay)), -10**30, start, "start")

    def apply(self, layer, delta, since, until, step):
        version = self.versions[layer] + 1
        path = self.folder/layer/"settings"/f"v{version}.json"
        where = f"{step}.{layer}.settings.v{version}"
        require(path.is_file(), where+" missing")
        entry = read(path)
        request = safe(entry["request_id"], where+".request_id")
        require((layer, request) not in self.requests, where+".request_id duplicate")
        self.requests.add((layer, request))
        require(since <= utc(entry["at"], where) <= until, where+".at")
        expected = dict(delta, base_version=version-1, request_id=request, at=entry["at"], remove=[])
        if layer != "_researcher":
            expected["study"] = study(layer.split("@")[0])
        equal(entry, expected, where)
        self.layers.setdefault(layer, {}).update(entry["set"])
        self.versions[layer] = version
        self.paths.add(path)

    def effective(self, layer):
        return {**self.layers["_researcher"], **self.layers.get(layer, {})}

    def finish(self):
        actual = walk_paths(self.folder, ("*/settings/*.json",))
        equal(sorted(map(str, actual)), sorted(map(str, self.paths)), "end.settings.versions")


def intersects(rect, panel):
    x, y, w, h = rect
    a, b, c, d = panel
    return a+c > x and x+w > a and b+d > y and y+h > b


def context_check(row, expected, previous, geom, width):
    ctx = row["context"]
    seq = ctx["ctx_seq"]
    require(type(seq) is int and seq >= previous, "context.ctx_seq")
    # Order is immaterial. Keep duplicate targets so that the list comparison rejects them.
    for key in ("compare", "visibility"):
        if ctx[key] is not None and expected[key] is not None:
            order = {canonical(t): i for i, t in enumerate(expected[key]["targets"])}
            ctx[key]["targets"].sort(key=lambda t: order.get(canonical(t), len(order)))
    equal(ctx["compare"], expected["compare"], "context.compare")
    if ctx["compare"]:
        # Both comparison tables have the same header-inclusive geometry.
        x = geom["right"][0] - width
        _, y, w, h = geom["target"]
        left, top, mw, mh = row["windows"][0]["bounds"]
        covers = [p["rect"] for p in row["panels"] if p["visible"] and p["window"] == "main"]
        targets = []
        for t in ctx["compare"]["targets"]:
            span = w if t["col_key"] == "N" else 200
            box = [x, y, span, h]
            inside = left <= x and x+span <= left+mw and top <= y and y+h <= top+mh
            visible = inside and not any(intersects(box, rect) for rect in covers)
            targets.append(dict(id=t["table_id"]+"/"+t["col_key"], visible=visible))
        equal(ctx["visibility"], dict(compare_id=ctx["compare"]["compare_id"], targets=targets),
              "context.visibility vs panels.rect")
    return seq


def verify_advice(logs, row, op, settings, history, now):
    active = reading_state(logs.activity[:logs.edge["p05_seq"]], row)
    blocked = active in settings.get("quiet", [])
    if op in ("suggest", "repeat", "retry"):
        if op == "retry":
            require(active == dict(surface="table", activity="compare") and
                    any(not t["visible"] for t in row["context"]["visibility"]["targets"]),
                    "context.visibility difficulty")
        else:
            require(logs.decision_seq > logs.last_trigger, "after_decision.decision_seq")
            logs.last_trigger = logs.decision_seq
        reason = "免打擾條件成立" if blocked else "免打擾條件不成立"
        require(row["advice"]["visible"] is (not blocked), "advice.visible "+reason)
    mode = settings["preview"]
    auto = False
    if "unplug" in history:
        if mode == "immediate":
            auto = True
        elif mode == "after_idle":
            last = max(history["unplug"], history.get("type", 0))
            auto = now-last >= settings["idle_seconds"] * 10**9
        elif mode == "after_send":
            auto = "send" in history
    equal(row["preview"]["auto_opened"], auto and not blocked, "preview.auto_opened")



def verify_time(op, at, previous, history, where):
    second = 10**9
    if previous is not None:
        require(at >= previous, where+".at order")
    if op in ("wait", "near", "pause"):
        elapsed = at - previous
        lo, hi = {"wait": (5, None), "near": (4, 5), "pause": (0, 5)}[op]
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
    wanted["context"]["ctx_seq"] = row["context"]["ctx_seq"]
    if frame["op"] == "ignore" and row["focus_events"]:
        # A user can visit a different surface and return before the snapshot.
        origin = wanted["focus"]["testid"]
        away = row["focus_events"][0]["to"]
        require(away != origin and away in ("source-input", "table-input", "discussion-input"), step+".focus_events.to")
        wanted["focus_events"] = [{"from":origin, "to":away, "cause":"user"},
                                  {"from":away, "to":origin, "cause":"user"}]
    for actual, event in zip(row["focus_events"], wanted["focus_events"]):
        when = utc(actual["at"], step+".focus_events")
        require((previous is None or when >= previous) and when <= now, step+".focus_events.at")
        previous = when
        event["at"] = actual["at"]
    if row["canvas"]["table"] and row["canvas"]["table"]["visible"] is True:
        for panel in row["panels"]:
            if panel["visible"] and panel["window"] == "main" and panel["container"] == "float":
                require(not intersects(geom["target"], panel["rect"]), step+".panels.rect covers canvas.table")
    equal(row, wanted, step)


class Logs:
    """Consume every journal exactly once. Prefix and tail are checked separately."""
    def __init__(self, root, sid, ids, hashes, text, screens_by_name, geometry, start, frames, cutoff):
        self.root, self.sid, self.ids, self.hashes, self.text = root, sid, ids, hashes, text
        self.screens, self.geom = screens_by_name, geometry
        self.name = sid+"@synthetic"
        self.folder = root / "layouts" / self.name
        self.session = root / "sessions" / self.name
        self.key = TALKS[sid]
        self.bp = ids["$bp:"+sid]
        self.task = ids["$task:"+self.key+"/1"]
        self.first = ids["$msg:"+self.key+"/1"]
        self.bp_requests, self.sends, self.decision_seq = {}, {}, 0
        self.drafts, self.watermarks, self.saved = {}, {}, {}
        self.archive = root / "runs" / ids["$run:"+self.key]
        self.materials = material_list(self.archive, sid, ids["$run:"+self.key], hashes[self.key])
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
        self.last_trigger = self.ctx_seq = 0
        self.shown, self.responses, self.scenarios = {}, {}, {}
        self.response_counts = Counter()
        self.edge = deepcopy(start)
        self.triggers = set()
        self.cutoff = cutoff
        self.has_preset = sid == "jia" and frames[0]["trace"]["step"] == "v334-01"
        self.presets = set()
        self.float_rect = geometry["float"]
        self.screen = "single"
        for label, items in (("activity", self.activity), ("layout", self.layout)):
            keys = set()
            for item in items:
                key = safe(item["request_id"], label+".request_id")
                require(key not in keys, label+".request_id duplicate")
                keys.add(key)
        for item in self.activity:
            equal(item.get("study"), study(sid), "activity."+str(item["seq"])+".study")
        self.latest = {}
        self.last_advice = None

    def historical_feedback(self, cutoff, preset):
        prior = None
        for entry in self.feedback:
            at = utc(entry["at"], "start.feedback")
            if at >= cutoff:
                break
            self.feedback_index += 1
            self.feedback_event(entry, "start")
            if entry["type"] != "shown":
                continue
            node = entry["round_id"]["node"]
            scenario = entry["scenario"]
            if preset and prior is None and scenario == "compare_tables/difficulty":
                equal(node, dict(branch="b", object=dict(kind="flow_node", id="f-clean")),
                      "start.feedback.round_id.node")
                prior = entry["suggestion_id"]
                continue
            task, trigger = scenario.split("/")
            require(trigger == "after_decision", "start.feedback.scenario trigger evidence missing")
            evidence = next((e for e in reversed(self.activity[:self.edge["p05_seq"]])
                             if e["type"] in READING and utc(e["at"], "start.feedback") < at), None)
            where = "start.feedback."+scenario
            require(evidence and "pos" in evidence, where+" missing activity")
            pos = evidence["pos"]
            if evidence["type"] == "view":
                actual = ("read_source" if pos["place"]["object"]["kind"] == "record"
                          else "compare_tables" if pos.get("table") else "browse")
            else:
                actual = "write_draft" if evidence["type"] == "discuss_draft" else "discuss"
            equal(actual, task, where+".activity")
            place = pos["place"]
            equal(node, dict(branch=place["branch"], object=place["context"]["object"]), where+".node")
        if preset:
            require(prior and self.responses.get(prior) == "accepted", "start.feedback.at accepted history")

    def validate_place(self, place, where):
        require(isinstance(place, dict), where+".place")
        branch = place.get("branch")
        key = self.sid+"/"+str(branch)
        require(key in self.hashes, where+".place.branch")
        run = self.ids["$run:"+key]
        folder = self.root/"runs"/run
        obj = place["object"]
        kind, ident = obj["kind"], obj["id"]
        decl = read(folder/"evidence/files"/(key.replace("/", "-")+".lineage.json"))
        with (folder/"evidence/files"/(self.sid+".csv")).open(encoding="utf8", newline="") as src:
            records = {r["comment_id"]:r["text"] for r in csv.DictReader(src)}
        objects = {"run":{run}, "record":records, "coefficient":{decl["coefficient"]["term"]},
                   "flow_node":{n["id"] for n in decl["flow"]["nodes"]},
                   "theory_node":{n["id"] for n in decl["theory"]["nodes"]},
                   "theory_edge":{e["id"] for e in decl["theory"]["edges"]}}
        require(kind in objects and ident in objects[kind], where+".place.object.id")
        expected = self.place(dict(branch=branch, object=dict(kind=kind, id=ident, version="v1")))
        if kind.startswith("theory_"):
            expected["map"] = expected["context"]["map"] = "theory"
        elif kind == "flow_node" and place.get("map") == "flow":
            expected["map"] = expected["context"]["map"] = "flow"
        equal(place, expected, where+".place")
        return folder, records

    def validate_view(self, pos, where):
        folder, records = self.validate_place(pos.get("place"), where)
        place = pos["place"]
        self.viewport(pos["viewport"], place["map"], where+".viewport")
        require(isinstance(pos["filters"], dict), where+".filters")
        for field in ("breakpoint", "version", "discussion"):
            equal(pos[field], None, where+"."+field)
        depth = pos.get("depth", 0)
        require(type(depth) is int and 0 <= depth <= 4, where+".depth")
        selection = pos.get("selection")
        if selection and "pieces" in selection:
            require(selection["pieces"], where+".selection.pieces")
            for piece in selection["pieces"]:
                equal(piece["run"], place["run"], where+".selection.run")
                rid = piece["record"]
                require(rid in records, where+".selection.record")
                if place["object"]["kind"] == "record":
                    equal(rid, place["object"]["id"], where+".selection.record")
                a, b = piece["start"], piece["end"]
                require(type(a) is int and type(b) is int and 0 <= a < b <= len(records[rid]),
                        where+".selection.start/end")
        if pos.get("table") is not None:
            table = pos["table"]
            same_fields(table, "table_id row_key col_key scroll", where+".table")
            require(len(table["scroll"]) == 2 and all(type(x) is int and x >= 0 for x in table["scroll"]),
                    where+".table.scroll")
            equal(place["object"]["kind"], "run", where+".table.object")
            with (folder/"outputs/out/tables.csv").open(encoding="utf8", newline="") as src:
                require(any(r["table_id"] == table["table_id"] and r["row_key"] == table["row_key"]
                            and table["col_key"] in ("coefficient", "N") for r in csv.DictReader(src)),
                        where+".table.table_id/row_key/col_key")

    def decision(self, row, where, expected=None):
        equal(row.get("actor"), "researcher", where+".actor")
        safe(row.get("ref"), where+".ref")
        if expected is None:
            self.validate_place(row.get("place"), where)
        else:
            equal(row.get("place"), expected, where+".place")
        self.decision_seq = row["seq"]

    def feedback_event(self, entry, where, focus_events=()):
        label = where+".feedback"
        kind = entry["type"]
        ident = safe(entry["suggestion_id"], label+".suggestion_id")
        at = utc(entry["at"], label)
        if kind == "shown":
            require("response" not in entry, label+".shown.response")
            require(ident not in self.shown, label+".suggestion_id duplicate shown")
            self.shown[ident] = at
            self.scenarios[ident] = entry["scenario"]
            round_id = entry["round_id"]
            equal(round_id["study"], study(self.sid), label+".round_id.study")
            latest = next((e for e in reversed(self.activity[:self.edge["p05_seq"]])
                           if e["type"] in ("decide", "run_request") and utc(e["at"], label) < at), None)
            equal(round_id["decision_seq"], latest["seq"] if latest else 0, label+".round_id.decision_seq")
            key = (entry["scenario"], canonical(round_id["node"]), round_id["decision_seq"])
            require(key not in self.triggers, label+".round_id trigger already consumed")
            self.triggers.add(key)
            task, trigger = entry["scenario"].split("/")
            require(task in ("compare_tables", "read_source", "write_draft", "discuss", "browse"),
                    label+".scenario")
            if trigger == "after_decision":
                require(latest and latest["actor"] == "researcher" and latest["ref"],
                        label+".scenario.after_decision missing decision")
            require(isinstance(entry["reason"], str) and entry["reason"].strip(), label+".reason")
            layout = parse(entry["layout_id"], label+".layout_id")
            require(layout["container"] in CONTAINERS and type(layout["display"]) is int and
                    layout["display"] >= 0 and canonical(layout).decode() == entry["layout_id"], label+".layout_id")
        elif kind == "response":
            require(ident in self.shown and ident not in self.responses, label+".suggestion_id terminal")
            response = entry["response"]
            require(response in ("accepted", "ignored", "closed", "rejected"), label+".response")
            shown = self.shown[ident]
            require(at >= shown, label+".response.at")
            if response == "ignored":
                changed = any(shown <= utc(e["at"], label) <= at for e in focus_events)
                require(at-shown >= 60*10**9 or changed, label+".ignored.at")
            self.responses[ident] = response
            self.response_counts[self.scenarios[ident], response] += 1
        else:
            require(kind == "reason" and ident in self.shown, label+".suggestion_id reason")
            require("response" not in entry and entry.get("text"), label+".reason.response")

    def request(self, mid, message, where, create=False):
        path = "requests" if create else self.task + "/messages"
        row = read(self.root / "discussions" / path / (mid+".json"))
        label = where+".requests"
        checksum = row.pop("request_sha256")
        equal(checksum, sha(canonical(row)), label+".request_sha256")
        if create:
            self.selection_check(row["selection"], label+".selection")
        else:
            equal(row["selection"], self.selection, label+".selection")
        for k, v in dict(task_id=self.task, message_id=mid, request_id=mid, materials=self.materials,
                         executor_sha256=sha(canonical(ACTORS)), channel="mock",
                         **{"question" if create else "text": message}).items():
            equal(row[k], v, label+"."+k)
        return row

    def selection_check(self, ref, where, branch=None):
        key = branch or self.key
        identifier = safe(ref["id"], where+".id")
        raw = (self.root/"selections"/identifier/"selection.json").read_bytes()
        saved = parse(raw, where)
        equal(ref["sha256"], sha(raw), where+".sha256")
        equal(saved["schema"], "ariadne.selection/v1", where+".schema")
        equal(saved["synthetic"], True, where+".synthetic")
        run = self.ids["$run:"+key]
        archive = self.root/"runs"/run
        context = dict(self.place()["context"], branch=key[-1], run=run)
        equal(saved["context"], context, where+".context")
        require(re.fullmatch("[a-fA-F0-9]{32}", saved["request_id"]), where+".request_id")
        expected = "sel-"+sha((run+"\n"+saved["request_id"]).encode())[:32]
        require(identifier == saved["id"] == expected, where+".id")
        utc(saved["created_at"], where+".created_at")
        decl = read(archive/"evidence/files"/(key.replace("/", "-")+".lineage.json"))
        equal(saved.get("question"), decl["study"]["question"], where+".question")
        require(saved["question"] and 1 <= len(saved["items"]) <= 20, where+".items")
        equal(len(saved["items"]), len(self.materials), where+".items")
        with (archive/"evidence/files"/(self.sid+".csv")).open(encoding="utf8", newline="") as src:
            records = {item["comment_id"]:item for item in csv.DictReader(src)}
        with (archive/"outputs/out/membership.csv").open(encoding="utf8", newline="") as src:
            members = {item["comment_id"]:item for item in csv.DictReader(src)}
        for item, material in zip(saved["items"], self.materials):
            rid = material["id"]
            source, member = records[rid], members[rid]
            text = source["text"]
            label = where+"."+rid
            for field, value in dict(record=rid, run=run, unit=source["unit"], source=source["source_batch"],
                                     rule_version=member["rule_version"], label_version=member["label_version"],
                                     start=0, end=len(text), text=text, record_sha256=sha(text.encode())).items():
                equal(item.get(field), value, label+"."+field)
            for field in ("verified", "saved_path_up"):
                require(item.get(field) is None, label+"."+field)
            path = item["path_up"]
            require(isinstance(path, list) and 1 <= len(path) <= 4, label+".path_up")
            excluded = member["kept"] == "0"
            levels = [("record", rid, "原始记录"), ("membership", rid, "清洗成员"),
                      ("unit", source["unit"], "单位"),
                      ("coefficient", decl["coefficient"]["term"], decl["coefficient"]["label"])]
            for link, (level, identity, title) in zip(path, levels):
                point = label+".path_up."+level
                equal(link["level"], level, point+".level")
                equal(link["id"], identity, point+".id")
                if excluded:
                    title += "（未参与估计）"
                equal(link.get("label"), title, point+".label"+(".excluded" if excluded else ""))
            stop = item.get("stop")
            if item["state"] == "path_blocked":
                require(stop and len(path) < 4, label+".stop")
                equal(stop["at"], dict(level=path[-1]["level"], id=path[-1]["id"]), label+".stop.at")
                require(isinstance(stop["keys"], list) and stop["keys"] and
                        all(isinstance(stop[k], str) and stop[k] for k in ("level", "detail")), label+".stop")
                require(stop["reason"] in ("missing_level", "missing_column", "invalid_value",
                                           "unresolved_key", "conflict"), label+".stop.reason")
            # The API can persist a blocked path. The percentage fixture requires a complete one.
            equal(item["state"], "ok", label+".state")
            require(stop is None and len(path) == 4, label+".path_up/stop")
        equal(saved["status"], "ok", where+".status")


    def place(self, canvas=None):
        branch = canvas["branch"] if canvas else self.key[-1]
        key = self.sid+"/"+branch
        run = self.ids["$run:"+key]
        obj = canvas["object"] if canvas else dict(kind="flow_node", id="f-clean", version="v1")
        map_name = "tree" if canvas and obj["kind"] != "record" else "flow"
        context = dict(study=self.sid, branch=branch, run=run, map=map_name,
                       object=dict(kind=obj["kind"], id=obj["id"]), anchor=None, sample=[], time=None)
        return dict(run=run, run_sha256=self.hashes[key], branch=branch, map=map_name, context=context, object=obj)

    def checkpoint(self, draft, caret, where, p04, version=None):
        version = version or self.edge["breakpoint"]["version"]
        path = self.session / "breakpoints" / self.bp / f"v{version}.json"
        row = read(path)
        label = where+f".breakpoint.v{version}"
        checksum = row.pop("sha256")
        request = safe(row.pop("request_id"), label+".request_id")
        actual = sha(canonical(row))
        equal(actual, self.bp_requests.setdefault(request, actual), label+".request_id")
        intermediate = draft is None
        if intermediate:
            draft = row["editor"]["fields"]["draft"]
            caret = row["editor"]["focus"]["start"]
        require(isinstance(draft, str) and type(caret) is int and 0 <= caret <= len(draft), label+".editor.focus")
        end = row["editor"]["focus"]["end"] if intermediate else caret
        direction = row["editor"]["focus"]["direction"] if intermediate else "none"
        require(type(end) is int and caret <= end <= len(draft) and direction in ("none", "forward", "backward"),
                label+".editor.focus")
        equal(row["editor"], dict(surface="discussion", target=self.task, fields=dict(draft=draft),
                                  focus=dict(field="draft", start=caret, end=end, direction=direction)),
              label+".editor")
        equal(row["place"], self.place(), label+".place")
        equal(row["selection"], self.selection, label+".selection")
        self.viewport(row["viewport"], "flow", label+".viewport")
        self.saved[version] = row
        equal(row["anchors"], [], label+".anchors")
        equal(row["kind"], "discussion", label+".kind")
        require(type(row["events_seq"]) is int and 0 <= row["events_seq"] <= p04, label+".events_seq vs p04_seq")
        equal(checksum, actual, label+".sha256")
        self.watermarks[version] = row["events_seq"]
        self.drafts[version] = draft
        return caret

    @staticmethod
    def viewport(view, map_name, where):
        same_fields(view, "map x y zoom", where)
        equal(view["map"], map_name, where+".map")
        for name in ("x", "y", "zoom"):
            require(type(view[name]) in (int, float) and math.isfinite(view[name]), where+"."+name)
        require(view["zoom"] > 0, where+".zoom")

    def position(self, pos, mid, caret, where, version=None):
        version = version or self.edge["breakpoint"]["version"]
        state = self.saved[version]
        equal(pos, dict(place=self.place(), viewport=state["viewport"], filters=state.get("filters", {}),
                        breakpoint=self.bp, version=version,
                        discussion=dict(task_id=self.task, message_id=mid, start=caret, end=caret)), where+".pos")

    def discussion_position(self, row, history_jobs, latest, label):
        pos = row["pos"]
        version = pos["version"]
        op = row["type"]
        stamp = utc(row["at"], label)
        equal(pos.get("place"), self.place(), label+".place")
        self.viewport(pos["viewport"], "flow", label+".viewport")
        require(isinstance(pos.get("filters"), dict), label+".filters")
        state = self.saved[version]
        if op in ("cursor", "discuss_draft") or (op == "discuss_send" and latest == 0):
            # Filters normally live only in the event. If the snapshot also
            # records them, both sources must describe the same save.
            state.setdefault("filters", pos["filters"])
        equal(pos["viewport"], state["viewport"], label+".viewport")
        equal(pos["filters"], state.get("filters", {}), label+".filters")
        discussion = pos["discussion"]
        equal(discussion["task_id"], self.task, label+".task_id")
        start, end = discussion["start"], discussion["end"]
        require(type(start) is int and type(end) is int and 0 <= start <= end, label+".start/end")
        if op in ("cursor", "discuss_draft"):
            focus = state["editor"]["focus"]
            equal([start, end], [focus["start"], focus["end"]], label+".focus")
            equal(discussion["message_id"], None, label+".message_id")

        def existing(mid, where):
            safe(mid, where)
            # P05 sends enter self.sends in journal order, including ties.
            if mid in self.sends:
                return
            require(any(e["task_id"] == self.task and e["job_id"] == mid and
                        e["type"] in ("exited", "resolved", "reused") and
                        e["data"]["kind"] == "model_turn" and e["data"]["outcome"] == "succeeded" and
                        utc(e["at"], where) < stamp for e in history_jobs), where+" unknown or future")

        if op not in ("cursor", "discuss_draft", "discuss_send"):
            existing(discussion["message_id"], label+".message_id")
        if "scroll" in discussion:
            scroll = discussion["scroll"]
            existing(scroll["message_id"], label+".scroll.message_id")
            require(type(scroll["offset"]) is int and scroll["offset"] >= 0, label+".scroll.offset")
        return dict(pos, discussion={k:v for k,v in discussion.items() if k != "scroll"})

    def view(self, pos, canvas, where):
        table = deepcopy(canvas["table"])
        if table:
            table.pop("visible")
            table["scroll"] = [0, 0]
        equal(pos, dict(place=self.place(canvas), viewport=canvas["viewport"], filters={}, breakpoint=None,
                        version=None, discussion=None, table=table, depth=canvas["depth"], selection=canvas["selection"]),
              where+".view.pos")

    def prefix(self, draft, caret, screen, kind, p04, canvas, jobs):
        where = "start."+self.name
        self.screen = screen
        same_fields(self.edge, "p05_seq layout_seq breakpoint epoch versions", where)
        for field, stream in (("p05_seq", self.activity), ("layout_seq", self.layout)):
            n = self.edge[field]
            require(type(n) is int and 0 <= n <= len(stream), where+"."+field)
        bp = self.edge["breakpoint"]
        equal(bp["id"], self.bp, where+".breakpoint.id")
        n = bp["version"]
        require(type(n) is int and 1 <= n and (not draft or n > 1), where+".breakpoint.version")
        require(type(self.edge["epoch"]) is int and self.edge["epoch"] >= 0, where+".epoch")
        positions = {}
        for version in range(1, n+1):
            body, point = (draft, caret) if version == n else (("", 0) if version == 1 else (None, None))
            positions[version] = self.checkpoint(body, point, where, p04, version)
        history = self.activity[:self.edge["p05_seq"]]
        view = last_read = scroll = None
        latest = 0
        for row in history:
            op = row["type"]
            label = where+".activity."+str(row["seq"])
            equal(row["actor"], "researcher", label+".actor")
            require(op in ("open_study", "switch", "leave", "view", "cursor", "edit", "decide", "run_request",
                           "mark_set", "mark_change", "mark_cancel", "todo_create", "todo_done", "classes_set",
                           "discuss_send", "discuss_draft", "discuss_read"), label+".type")
            if op == "view":
                if view:
                    self.validate_view(view["pos"], where+".activity."+str(view["seq"]))
                view = row
            if op in ("decide", "run_request"):
                self.decision(row, label+"."+op)
            pos = row.get("pos")
            if op.startswith("discuss_") or (pos and pos.get("discussion") is not None):
                require(isinstance(pos, dict) and isinstance(pos.get("discussion"), dict), label+".pos.discussion")
                equal(pos.get("breakpoint"), self.bp, label+".breakpoint")
            if not pos or pos.get("breakpoint") != self.bp:
                continue
            version = pos["version"]
            require(type(version) is int and version in positions, label+".pos.version")
            mark = self.watermarks[version]
            if mark:
                require(utc(jobs[mark-1]["at"], label) <= utc(row["at"], label), label+".events_seq")
            if op not in ("discuss_send", "discuss_draft", "cursor"):
                require(1 <= version <= latest, label+"."+op+".unsaved version")
            if op in ("cursor", "discuss_draft"):
                require(latest and version == latest+1, label+"."+op+".version")
                if op == "cursor":
                    equal(self.drafts[version], self.drafts[latest], label+".cursor.draft")
            pos = self.discussion_position(row, jobs[:p04], latest, label)
            if op in ("cursor", "discuss_read") and "scroll" in row["pos"]["discussion"]:
                scroll = row["pos"]["discussion"]["scroll"]
            if op == "discuss_send":
                mid = safe(row["request_id"], label+".request_id")
                equal(pos["discussion"]["message_id"], mid, label+".request.message_id")
                if mid == self.first:
                    require(latest == 0 and version == 1, label+".creation.version")
                    self.position(pos, mid, 0, label, 1)
                    latest = 1
                else:
                    # A send references a saved version. It never creates a new one.
                    path = self.root/"discussions"/self.task/"messages"/(mid+".json")
                    require(path.is_file(), label+".request missing "+mid)
                    require(1 <= version <= latest, label+".request.version")
                    self.position(pos, mid, positions[version], label, version)
                    request = self.request(mid, self.drafts[version], label)
                    equal(request["pos"], row["pos"], label+".request.pos")
                self.sends[mid] = utc(row["at"], label)
            elif op in ("discuss_draft", "cursor"):
                latest = version
            elif op == "discuss_read":
                last_read = pos
        require(latest == n, where+".breakpoint.version missing save")
        require(view and last_read, where+".p05_seq/position")

        equal(self.saved[n]["viewport"], dict(map="flow", x=0, y=0, zoom=1), where+".viewport")
        equal(scroll, dict(message_id=self.first, offset=12), where+".scroll")
        read_version = last_read["version"]
        self.position(last_read, self.first, positions[read_version], where, read_version)
        self.view(view["pos"], canvas, where)
        self.historical_feedback(self.cutoff, self.has_preset)
        env = self.screens[screen][0]
        counts = Counter()
        for event in self.layout[:self.edge["layout_seq"]]:
            if event["type"] == "applied":
                counts[event["env"]] += 1
                equal(event["data"]["version"], counts[event["env"]], where+".applied.version")
        equal(self.edge["versions"], dict(counts), where+".versions")
        require(bool(counts[env]) == (kind != "node"), where+".layout_seq")
        if counts[env]:
            last = next(e for e in reversed(self.layout[:self.edge["layout_seq"]])
                        if e["type"] == "applied" and e["env"] == env)
            self.applied(last, kind, last["data"]["source"], where)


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
        extra = {"leave":"events_seq", "open_study":"", "decide":"place ref", "run_request":"place ref"}.get(kind, "pos")
        equal(row["type"], kind, step+".activity.type expected "+kind)
        same_fields(row, "seq at actor type request_id study "+extra, step+".activity")
        equal(row["actor"], "researcher", step+".actor")
        if kind in ("view", "decide", "run_request"):
            canvas = trace["canvas"]
            if trace["focus"]["surface"] == "source":
                first = self.materials[0]
                piece = dict(run=first["run"], record=first["id"], start=first["start"], end=first["end"])
                canvas = dict(branch=self.key[-1], object=dict(kind="record", id=first["id"], version=first["version"]),
                              viewport=dict(map="flow", x=0, y=0, zoom=1), selection=dict(pieces=[piece]),
                              depth=0, table=None)
            place = self.place(canvas)
            if kind in ("decide", "run_request"):
                self.decision(row, step+"."+kind, place)
            else:
                self.view(row["pos"], canvas, step)
        elif kind == "discuss_send":
            mid = self.ids["$msg:v333/1"]
            equal(row["request_id"], mid, step+".request_id")
            self.position(row["pos"], mid, previous["caret"], step)
            self.sends[mid] = utc(row["at"], step)
            request = self.request(mid, previous["text"], step)
            equal(request["pos"], row["pos"], step+".requests.pos")
        elif kind == "discuss_draft":
            current = trace["discussion"]["input"]
            self.edge["breakpoint"]["version"] += 1
            self.checkpoint(current["text"], current["caret"], step, trace["logs"]["p04_seq"])
            self.position(row["pos"], None, current["caret"], step)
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
            require(self.feedback_index < len(self.feedback), step+".feedback missing")
            actual = self.feedback[self.feedback_index]
            self.feedback_event(actual, step, trace["focus_events"])
            self.feedback_index += 1
            if kind == "suggested":
                self.last_advice = trace["advice"]["suggestion_id"]
                equal(data["container"], "bottom", step+".suggested.container")
                if op == "retry":
                    equal(data["targets"], [dict(id=k+"/"+field, visible=True)
                          for k in ("all", "text") for field in ("coefficient", "N")], step+".suggested.targets")
                equal(actual["type"], "shown", step+".feedback.type")
                if op == "retry":
                    place = self.place(trace["canvas"])
                    scenario = "compare_tables/difficulty"
                else:
                    decision = self.activity[self.decision_seq-1]
                    require(decision["type"] in ("decide", "run_request") and
                            utc(decision["at"], step) <= utc(actual["at"], step), step+".decision_seq")
                    place = decision["place"]
                    task = "read_source" if trace["focus"]["surface"] == "source" else "write_draft"
                    scenario = task+"/after_decision"
                node = dict(branch=place["branch"], object=place["context"]["object"])
                equal(actual["round_id"], dict(study=study(self.sid), decision_seq=self.decision_seq,
                      node=node), step+".feedback.round_id")
                equal(actual["scenario"], scenario, step+".feedback.scenario")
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
        for entry in self.feedback[self.feedback_index:]:
            self.feedback_event(entry, where)
            raise ValueError(where+".feedback trigger evidence missing")
        equal(len(self.feedback), self.feedback_index, where+".feedback")
        equal(end, self.edge, where)
        files = {self.folder/"envs"/env/f"v{i}.json" for env, n in self.edge["versions"].items() for i in range(1,n+1)}
        require(walk_paths(self.folder, ("envs/*/*.json", "presets/*/*.json")) == files | self.presets,
                where+".layout.versions")
        files = {self.session/"breakpoints"/self.bp/f"v{i}.json" for i in range(1,self.edge["breakpoint"]["version"]+1)}
        require(walk_paths(self.session, ("breakpoints/*/v*.json",)) == files, where+".breakpoint.version")


def replay_context(context, message, where):
    # Only this synthetic writer chooses message IDs as its opaque context IDs.
    equal(context, message, where+".context_id")


# Store.save emits full snapshots. Other P04 event payloads are not Jobs.
JOB_EVENTS = set(PHASES) | {"reused", "blocked", "waiting", "unverified", "resolved", "abandoned",
                            "stop_requested", "paused", "resumed", "usage_conflict"}
BINDING_FIELDS = ("request_id kind task_id parent step_key origin_step executor grant_ids grant_nonce_sha256 policy_version "
                  "conditions reuse_from rerun required continues proposal content_sha256 code_change "
                  "context_id context_sha256 tool arguments_sha256 call_id copy_sha256 instruction_sha256 "
                  "yuki args").split()


def resolution_check(stage, data, prior, recorded, label):
    """Check the journal-visible conditions of jobs.Store.Resolve."""
    outcome, r = data["outcome"], data.get("resolution")
    script = data["kind"] in ("run", "preview")
    require(outcome in ("abandoned", "succeeded", "stopped", "failed"), label+".outcome")
    require(isinstance(r, dict), label+".resolution")
    key = label+".resolution."
    equal(r.get("outcome"), outcome, key+"outcome")
    for name in ("exit_evidence", "artifact", "provider_id", "reason"):
        require(isinstance(r.get(name), str), key+name)
    for flag in ("accept_risk", "not_found", "confirm_usage", "accept_unknown_cost"):
        default = False if flag in ("confirm_usage", "accept_unknown_cost") else None
        require(type(r.get(flag, default)) is bool, key+flag)
    require("usage" in r, key+"usage")
    amount, provider = r["usage"], r["provider_id"]
    if prior["exec"] == "registered" and prior["waiting"] == "budget_confirm":
        require(stage == outcome == "abandoned" and not recorded, label+".budget_confirm")
        require(r["reason"].strip(), key+"reason")
        require(amount is None and not provider, key+"usage")
        return
    equal(prior["exec"], "unverified", label+".resolution prior")
    require(not r["accept_risk"] or r["reason"].strip(), key+"reason")
    if amount is not None or provider:
        require(not script and outcome != "abandoned" and type(amount) is int and 0 <= amount < 2**63,
                key+"usage")
        require(provider.strip() and provider == prior.get("accepted"), key+"provider_id")
        if prior.get("usage"):
            equal(prior["usage"], {provider: amount}, key+"usage")
            equal(prior["cost"], amount, key+"usage.cost")
        else:
            require(r.get("confirm_usage"), key+"confirm_usage")
    if r["not_found"]:
        require(data["kind"] == "yuki" and outcome == "abandoned", key+"not_found")

    # jobs.go:730-749,782-788. Verified script evidence goes through finish
    # (exited + receipt), never through the resolved/abandoned projection.
    for field in ("exit_evidence", "artifact"):
        if r[field]:
            require(script and stage == "exited", key+field)
    if stage == "exited":
        require(r["exit_evidence"] or r["artifact"], key+"proof")
        if r["exit_evidence"]:
            equal(r["exit_evidence"], "jobs/"+data["job_id"]+"/receipt.json", key+"exit_evidence")
        if r["artifact"]:
            require(data["kind"] == "run" and r["artifact"] == data["receipt"].get("run"), key+"artifact")
        return

    if outcome == "abandoned":
        require(not script or not recorded, label+".executionRecorded")
        hold = not prior.get("grant_nonce_sha256") if script else recorded
        # jobs.go:720-729,751-774. A negative lookup is optional and cannot
        # release an already executed external job's reservation.
        if hold:
            require(r.get("accept_unknown_cost"), key+"accept_unknown_cost")
        equal(stage, "resolved" if hold else "abandoned", label+".abandoned phase")
    else:
        require(stage == "resolved", label+".outcome")
        # jobs.go:775-780. External failure/stop needs no additional proof.
        require(amount is not None or r["accept_risk"] or (not script and outcome in ("failed", "stopped")),
                key+"proof")


def settlement_check(data, prior, label):
    # jobs.go:596-628,789-798. One new charge per event, even after recovery.
    require(prior["exec"] in ("exited", "unverified"), label+".settled prior")
    for field in ("exec", "outcome", "resolution", "receipt"):
        equal(data.get(field), prior.get(field), label+"."+field)
    old, usage = prior.get("usage", {}), data.get("usage")
    require(isinstance(usage, dict) and len(usage) == len(old)+1, label+".usage")
    for name, amount in old.items():
        equal(usage.get(name), amount, label+".usage."+name)
    for name, amount in usage.items():
        require(name and type(amount) is int and 0 <= amount < 2**63, label+".usage."+name)
    r = prior.get("resolution")
    if r and r["usage"] is not None:
        equal(usage, {r["provider_id"]: r["usage"]}, label+".usage")
    equal(data.get("cost"), sum(usage.values()), label+".cost")


class Registrations:
    def __init__(self, replay):
        self.replay = replay
        self.steps, self.owners, self.registered, self.previous = {}, {}, {}, {}
        self.begun = {}
        self.bindings = {}
        self.stages, self.executions = {}, set()

    def register(self, job, data, label):
        task, kind, parent = data["task_id"], data["kind"], data["parent"]
        require(kind in ("run", "preview", "model_turn", "tool_call", "assist", "yuki"), label+".kind")
        for field in ("step_key", "origin_step"):
            require(isinstance(data.get(field), str) and data[field], label+"."+field)
        key = task, parent, data["step_key"]
        require(key not in self.steps, label+".step_key conflicts with "+self.steps.get(key, ""))
        require(job not in self.registered, label+".job_id duplicate")
        if parent or kind == "tool_call":
            prior = self.registered.get(parent)
            require(prior and prior["task_id"] == task, label+".parent missing, later or different task_id")
            required = {"tool_call":"model_turn", "run":"tool_call", "preview":"tool_call"}.get(kind)
            if required:
                equal(prior["kind"], required, label+".parent.kind")
        if data.get("continues"):
            prior = self.registered.get(data["continues"])
            require(prior and prior["origin_step"] == data["origin_step"], label+".continues.origin_step")
        context = data.get("context_id")
        digest = data.get("context_sha256")
        if kind == "model_turn" or context is not None or digest is not None:
            require(isinstance(context, str) and context.strip(), label+".context_id")
            require(isinstance(digest, str) and re.fullmatch("[0-9a-fA-F]{64}", digest),
                    label+".context_sha256")
            equal(task, self.owners.setdefault(context, task), label+".context_id task_id")
        self.steps[key] = job
        self.registered[job] = data

    def observe(self, row, where):
        job, data, stage = row["job_id"], row["data"], row["type"]
        snapshot = isinstance(data, dict) and (data.get("schema") == "ariadne.job/v1" or
                                              {"job_id", "request_id", "exec"} <= data.keys())
        if stage not in JOB_EVENTS and not snapshot:
            return
        label = where+".p04."+safe(job, where+".job_id")
        require(stage in JOB_EVENTS, label+".type unknown "+str(stage))
        equal(data.get("schema"), "ariadne.job/v1", label+".schema")
        equal(data.get("task_id"), row["task_id"], label+".task_id")
        equal(data.get("job_id"), job, label+".job_id")
        if stage == "registered":
            self.register(job, data, label)
            request = safe(data["request_id"], label+".request_id")
            equal(job, "job-"+sha(request.encode())[:32], label+".request_id")
        else:
            require(job in self.registered, label+".job_id missing registered")
            binding = self.registered[job]
            for field in BINDING_FIELDS:
                equal(data.get(field), binding.get(field), label+"."+field)
        self.progress(stage, data, self.previous.get(job), label)
        self.times(stage, data, self.previous.get(job), row["at"], label)
        executed = (job in self.executions or bool(data.get("accepted") or data.get("usage"))
                    or data["exec"] == "started" or data.get("cost_state") == "committed")
        if "executed" in data or self.replay:
            equal(data.get("executed", False), executed, label+".executed")
        if executed or stage in ("started", "settled"):
            self.executions.add(job)
        self.stages.setdefault(job, set()).add(stage)
        self.previous[job] = data

    def check_replay_history(self, where):
        # Only the offline history probe promises a lookup and a settled turn.
        for job, binding in self.registered.items():
            label = where+".p04."+job
            last = self.previous[job]
            if binding["request_id"] == "past-lost":
                require("abandoned" in self.stages[job] and last.get("resolution", {}).get("not_found"),
                        label+".resolution.not_found")
            if binding["request_id"] == "past-turn":
                require({"resolved", "settled"} <= self.stages[job] and last["outcome"] == "succeeded"
                        and last.get("resolution", {}).get("confirm_usage"), label+".resolution.confirm_usage")

    def times(self, stage, data, prior, at, label):
        # Wall time is charged from these two marks. An earlier version wrote
        # neither, and a settlement then fills in what the journal knows.
        prior, job, now = prior or {}, data["job_id"], utc(at, label)
        if stage in ("intent", "started"):
            self.begun.setdefault(job, {}).setdefault(stage, at)
        begun, marks = self.begun.get(job, {}), {}
        for field, first in (("began_at", ("started", "settled")),
                             ("ended_at", ("unverified", "exited", "settled"))):
            where = label+"."+field
            if field not in data:
                require(field not in prior, where+" dropped")
                continue
            marks[field] = utc(data[field], where)
            require(marks[field] <= now, where+" after the event")
            require("intent" not in begun or marks[field] >= utc(begun["intent"], where), where+" before the grant")
            if field not in prior:
                require(stage in first, where+" at "+stage)
        written = stage == "started" and "began_at" not in prior
        if not written and data.get("began_at") != prior.get("began_at"):
            # A settlement fills in a start, or replaces one after the end. It
            # takes the first time in the journal that is not after the end.
            end = marks.get("ended_at", now)
            require(stage == "settled" and ("began_at" not in prior or utc(prior["began_at"], label) > end),
                    label+".began_at changed")
            known = [begun[k] for k in ("started", "intent") if k in begun and utc(begun[k], label) <= end]
            equal(data["began_at"], known[0] if known else None, label+".began_at")
        if "ended_at" in prior:
            equal(data["ended_at"], prior["ended_at"], label+".ended_at")
        # A recovered reply ends the work when it was saved. Its acceptance can
        # have been recorded later. No other work ends before it began.
        digest = (data.get("receipt") or {}).get("reply_sha256")
        reply = data.get("kind") == "model_turn" and isinstance(digest, str) and re.fullmatch("[0-9a-f]{64}", digest)
        if len(marks) == 2 and not reply:
            require(marks["began_at"] <= marks["ended_at"], label+".ended_at before began_at")

    def progress(self, stage, data, prior, label):
        # Check what this event establishes. An unrelated history need not be
        # complete, and recovery is not a six-stage scripted model turn.
        if prior and stage in ("unverified", "exited", "abandoned"):
            require(prior["exec"] != data["exec"], label+".duplicate "+stage)
        if stage in ("reserved", "intent", "started"):
            previous = {"reserved":"registered", "intent":"reserved", "started":"intent"}[stage]
            equal(prior["exec"], previous, label+".phase."+stage)
        if stage in ("registered", "reserved", "intent", "started", "unverified", "abandoned"):
            equal(data.get("exec"), stage, label+".exec")
        if stage in ("registered", "reserved", "intent", "started", "unverified"):
            equal(data.get("outcome"), "", label+".outcome")
        if stage in ("exited", "resolved", "blocked", "reused"):
            equal(data.get("exec"), "exited", label+".exec")
        if stage in ("exited", "reused"):
            require(data.get("receipt"), label+".receipt")
        if "receipt" in data:
            for field in ("job_id", "outcome"):
                equal(data["receipt"].get(field), data[field], label+".receipt."+field)
        require(type(data.get("usage_conflict", False)) is bool, label+".usage_conflict")
        if stage in ("resolved", "abandoned", "settled") or (stage == "exited" and "resolution" in data):
            # jobs.go:596-602,659-666,679-681. A conflict blocks both actions.
            require(not prior.get("usage_conflict") and not data.get("usage_conflict"), label+".usage_conflict")
            bound = prior.get("resolution")
            if bound and bound.get("usage") is not None and (prior.get("usage") or prior["cost_state"] == "settled"):
                equal(prior.get("usage"), {bound["provider_id"]: bound["usage"]}, label+".usage_conflict")
                equal(prior["cost"], bound["usage"], label+".usage_conflict.cost")
        if stage == "settled":
            settlement_check(data, prior, label)
        elif prior:
            equal(data.get("usage"), prior.get("usage"), label+".usage")
        else:
            require(not data.get("usage"), label+".usage")
        resolving = stage == "resolved" or (stage == "exited" and "resolution" in data)
        if stage == "abandoned":
            equal(data["outcome"], "abandoned", label+".outcome")
            resolving = ("resolution" in data or prior["exec"] == "unverified"
                         or prior.get("waiting") == "budget_confirm")
        if resolving or stage == "abandoned":
            job = data["job_id"]
            # jobs.go:633-657. A missing tail cannot prove non-execution.
            recorded = (job in self.executions or prior["exec"] not in self.stages[job]
                        or prior.get("note") == "事件日誌缺漏，保留原投影")
            if resolving:
                resolution_check(stage, data, prior, recorded, label)
            else:
                require(not recorded, label+".executionRecorded")
        if prior and stage != "started":
            equal(data.get("accepted"), prior.get("accepted"), label+".accepted")
        if stage in ("registered", "reserved", "intent", "started", "unverified", "resolved",
                     "abandoned", "exited", "settled"):
            script = data["kind"] in ("run", "preview")
            state = {"registered":"", "reserved":"reserved", "intent":"reserved",
                     "started":"reserved" if script else "committed", "unverified":"unknown",
                     "exited":"reserved" if script else "unknown", "abandoned":"settled", "settled":"settled"}
            if stage == "resolved":
                state[stage] = prior["cost_state"]
            equal(data.get("cost_state"), state[stage], label+".cost_state")
            if stage != "settled":
                equal(data.get("cost"), prior["cost"] if prior else 0, label+".cost")
            if "stop_requested" in data:
                equal(data["stop_requested"], False if not prior or stage == "resolved" else prior["stop_requested"],
                      label+".stop_requested")
            if "waiting" in data and not script:
                equal(data["waiting"], None, label+".waiting")
            if "evidence" in data:
                evidence = dict(plan="present", command="missing", execution="missing", artifacts="missing",
                                review="missing", adoption="missing") if not prior else prior["evidence"].copy()
                if stage == "started" and script:
                    evidence["command"] = "present"
                if stage == "exited":
                    evidence["execution"] = "present"
                    if data["outcome"] == "succeeded":
                        evidence["artifacts"] = "present"
                for k, v in evidence.items():
                    equal(data["evidence"].get(k), v, label+".evidence."+k)


def jobs_check(items, expected, ids, where, since, until, sessions, registry, prefix=False):
    """Check per-job progress, including jobs that cross the start boundary."""
    bindings = registry.bindings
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
        stamp = utc(row["at"], where)
        require(since <= stamp <= until, where+".p04.at")
        job, data = row["job_id"], row["data"]
        if prefix and row["type"] == "task" and row["task_id"] in sessions:
            require(row["task_id"] not in tasks and not job, where+".task_id")
            session = sessions[row["task_id"]]
            tasks.add(session.task)
            for k, v in dict(study=session.sid, synthetic=True, branch=session.key[-1], task_id=session.task,
                             channel="mock", selection=session.selection["id"], goal=session.text["base"]).items():
                equal(data[k], v, where+".task."+k)
            continue
        registry.observe(row, where)
        if prefix and job not in by_id:
            # Unrelated historical jobs must not consume a scripted future binding.
            require(not job or job not in ids.values(), where+".p04_seq.future job_id")
            continue
        require(job in by_id, where+".p04.job_id")
        task, mid, actor, phases, response = by_id[job]
        label = where+".p04."+actor
        require(not prefix or task in tasks, label+".task_id order")
        equal(row["task_id"], task, label+".task_id")
        stage = row["type"]
        equal(stage, phases[len(seen[job])] if len(seen[job]) < len(phases) else None, label+".phase")
        for k, v in dict(schema="ariadne.job/v1", task_id=task, job_id=job, parent="", step_key=mid+"/"+actor,
                         kind="model_turn", executor=actor, exec="exited" if stage == "settled" else stage,
                         outcome="succeeded" if stage in ("exited", "settled") else "").items():
            equal(data.get(k), v, label+"."+k)
        if registry.replay:
            replay_context(data["context_id"], mid, label+"."+job)
        require(isinstance(data["origin_step"], str) and data["origin_step"].strip(), label+".origin_step")
        binding = {k: data[k] for k in ("request_id", "task_id", "step_key", "origin_step", "executor",
                                         "context_id", "context_sha256")}
        for field in ("grant_ids", "policy_version"):
            if field in data:
                binding[field] = data[field]
        if stage == "registered":
            require(job not in bindings and all(b["origin_step"] != binding["origin_step"]
                    for b in bindings.values() if b["task_id"] == task), label+".origin_step")
            sent = sessions[task].sends.get(mid)
            require(sent is not None and stamp >= sent, label+".registered.at before discuss_send")
            bindings[job] = binding
        equal(binding, bindings[job], label)
        if stage == "settled":
            tokens = sum(response["usage"].values())
            equal(data["usage"], dict(tokens=tokens), label+".usage")
            if "cost" in data:
                equal(data["cost"], tokens, label+".cost")
        if "accepted" in data:
            equal(data["accepted"], response["request_id"], label+".accepted")
        seen[job].append(stage)
    if prefix:
        require(tasks == set(sessions), where+".tasks")
        if registry.replay:
            registry.check_replay_history(where)
    for job, (_, _, _, phases, _) in by_id.items():
        equal(seen[job], phases, where+".p04.phases")


def trace_check(root, replay=False):
    doc, text, displays = sources()
    start, end = read(root / "start.json"), read(root / "end.json")
    name = start["case"]
    require(name in PROGRAMS, "start.case")
    for boundary, edge in (("start", start), ("end", end)):
        same_fields(edge, "synthetic at case studies p04_seq requests", boundary)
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
    require(required <= ids.keys(), f"bindings {sorted(required - ids.keys())}")
    requests = request_hashes(root)
    old = {"discussions/requests/"+ids["$msg:"+key+"/1"]+".json" for key in TALKS.values()}
    require(old <= start["requests"].keys() <= requests.keys(), "start.requests")
    old = set(start["requests"])
    for path in sorted(old):
        equal(read(root/path)["request_id"], Path(path).stem, "start.requests.request_id")
    if "$msg:v333/1" in ids:
        require(f"discussions/{ids['$task:jia/b/1']}/messages/{ids['$msg:v333/1']}.json" not in old,
                "start.requests future message")
    equal(start["requests"], {path: requests[path] for path in old}, "start.requests")
    equal(end["requests"], requests, "end.requests")
    cursor = start["p04_seq"]
    require(type(cursor) is int and cursor >= 0, "start.p04_seq")
    limits = [(cursor, "start")] + [(cursor+int(f["trace"]["logs"]["p04_seq"]), f["trace"]["step"])
                                    for f in frames]
    all_jobs = journal(root, "events.jsonl", steps=limits)
    equal(end["p04_seq"], len(all_jobs), "end.p04_seq")
    cutoff = utc(start["at"], "start")
    require(cutoff <= utc(rows[0]["at"], "first"), "start.at")
    require(utc(rows[-1]["at"], "last") <= utc(end["at"], "end"), "end.at")
    settings = Settings(root, case, doc["idle_seconds"], cutoff)
    sessions = {}
    for sid in TALKS:
        initial = start["studies"][sid+"@synthetic"]
        logs = Logs(root, sid, ids, hashes, text, displays, doc["geometry"], initial, frames, cutoff)
        setup = case["initial"] if sid == "jia" else dict(draft=None, caret=0, screen="single", container="right")
        canvas = resolve(frames[0]["trace"]["canvas"], ids, text) if sid == "jia" else dict(
            branch="a", object=dict(kind="run", id=ids["$run:yi/a"], version="v1"),
            viewport=dict(map="tree", x=24, y=40, zoom=1), depth=0,
            selection=dict(pieces=[dict(run=ids["$run:yi/a"], record="yi1", start=0, end=2)]),
            table=dict(table_id="all", row_key="x", col_key="coefficient", visible=True))
        logs.prefix(text.get(setup["draft"], ""), setup["caret"], setup["screen"], setup["container"], cursor, canvas, all_jobs)
        sessions[sid] = logs
    # The canvas branch has a real selection too, without a discussion request.
    canvas_run = ids["$run:jia/a"]
    canvas_selections = []
    for path in (root/"selections").glob("*/selection.json"):
        selection = read(path)
        equal(selection["id"], path.parent.name, "start.selection.id")
        if selection["context"]["run"] == canvas_run:
            canvas_selections.append(path)
    require(canvas_selections, "start.selection jia/a missing")
    for path in canvas_selections:
        sessions["jia"].selection_check(dict(id=path.parent.name, sha256=sha(path.read_bytes())),
                                        "start.selection.jia/a", "jia/a")
    for logs in sessions.values():
        for stream, field in ((logs.activity, "p05_seq"), (logs.layout, "layout_seq")):
            for entry in stream[:logs.edge[field]]:
                require(utc(entry["at"], "start") <= cutoff, "start."+field+".at")
    tasks, registry = {s.task:s for s in sessions.values()}, Registrations(replay)
    jobs_check(all_jobs[:cursor], initial_jobs, ids, "start.p04_seq", -10**30, cutoff, tasks, registry, True)
    previous, input_state, history = cutoff, {}, {}
    width = doc["geometry"]["target"][2]
    for frame, row, action in zip(frames, rows, case["steps"]):
        step = frame["trace"]["step"]
        sid = frame["trace"]["study"]["id"]
        logs = sessions[sid]
        initial = start["studies"][logs.name]
        try:
            now = utc(row["at"], step)
            verify_time(frame["op"], now, previous, history, step)
            for change in frame["delta"]["settings"]:
                settings.apply(logs.name, change, previous, now, step)
            width = action.get("clip_width", width)
            logs.ctx_seq = context_check(row, frame["trace"]["context"], logs.ctx_seq, doc["geometry"], width)
            verify_advice(logs, row, frame["op"], settings.effective(logs.name), history, now)
            # Diagnose suppression from actual context before looking for the missing binding.
            suggestion = frame["trace"]["advice"]["suggestion_id"]
            if suggestion:
                require(suggestion in ids, "advice.suggestion_id binding")
                required.add(suggestion)
            compare_trace(row, frame, dict(initial, p04_seq=start["p04_seq"]), ids, text, previous, doc["geometry"])
            since = previous
            logs.consume(frame, row, input_state.get(sid), since)
            env = displays[frame["screen"]][0]
            equal(logs.edge["versions"].get(env, 0) - initial["versions"].get(env, 0),
                  int(frame["delta"]["used"]), step+".layout.version")
            jobs = {item["job"]:item["phases"] for item in frame["delta"]["p04"]}
            stop = row["logs"]["p04_seq"]
            jobs_check(all_jobs[cursor:stop], jobs, ids, step, since, now, tasks, registry)
            cursor = stop
            for msg in frame["delta"]["messages"]:
                old.add(f"discussions/{logs.task}/messages/{ids[msg]}.json")
            previous = now
            input_state[sid] = row["discussion"]["input"]
        except (ValueError, KeyError, IndexError, TypeError, OSError) as exc:
            raise ValueError(f"{step} {exc}") from exc
    equal(cursor, len(all_jobs), "end.p04_seq")
    require(ids.keys() == required, f"bindings {sorted(ids.keys() ^ required)}")
    settings.finish()
    require(set(requests) == old, f"end.requests {sorted(old ^ requests.keys())}")
    for session in sessions.values():
        session.finish(end["studies"][session.name])
    for folder, file in (("sessions", "activity.jsonl"), ("layouts", "events.jsonl")):
        require({p.parent.name for p in (root / folder).glob("*/"+file)} == set(end["studies"]), "end."+folder)
    if name == "V334":
        print("V334 prior_feedback 預置，觸發依據未核對")
    print("PASS synthetic trace", name, len(rows), "steps")
    return {sid: logs.response_counts for sid, logs in sessions.items()}


def main(argv=None, replay=False):
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--self-test", action="store_true")
    mode.add_argument("--trace", type=Path)
    mode.add_argument("--bindings", type=Path)
    args = parser.parse_args(argv)
    if args.self_test:
        self_test()
    elif args.bindings:
        sources()
        archives(args.bindings, load_ids(args.bindings), True)
    else:
        trace_check(args.trace, replay)


def cli(argv=None, replay=False):
    try:
        main(argv, replay)
    except (ValueError, KeyError, IndexError, TypeError, AttributeError, OSError, OverflowError, subprocess.SubprocessError) as exc:
        sys.exit(f"FAIL {exc}")


if __name__ == "__main__":
    cli()
