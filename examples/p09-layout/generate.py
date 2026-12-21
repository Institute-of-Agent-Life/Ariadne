"""Regenerate synthetic P09 manifests and symbolic expectations. No replay."""
from copy import deepcopy
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent


def read(path):
    return json.loads(path.read_bytes())


def save(path, data):
    raw = (json.dumps(data, ensure_ascii=False, indent=2) + "\n").encode()
    if not path.exists() or path.read_bytes() != raw:
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(raw)


def manifest(key):
    folder = ROOT / "baseline"
    study, branch = key.split("/")
    prefix = f"{study}-{branch}"
    decl = read(folder / (prefix + ".lineage.json"))
    rule, = decl["rules"]
    files = []
    for path, role in [(study + ".csv", "input"), ("estimate.py", "script"),
                       (prefix + ".lineage.json", "support")]:
        files.append(dict(path=path, role=role, sha256=hashlib.sha256((folder / path).read_bytes()).hexdigest()))
    files[0]["rows"] = dict(format="csv")
    commands = dict(workdir=".", pipeline=[["/usr/bin/python3", "-I", "estimate.py", study + ".csv", rule]])
    spec = dict(sample="五个合成单位", model="y ~ x", parameters=rule)
    step = dict(name="estimate", role="original", stdout="out/estimate.txt", timeout_seconds=30,
                outputs=["out/sample.csv", "out/units.csv", "out/membership.csv", "out/tables.csv"], **commands)
    probe = dict(name="python", argv=["/usr/bin/python3", "-V"], timeout_seconds=10)
    doc = dict(schema="ariadne.baseline/v1", study=decl["study"]["question"], synthetic=True,
               confirmation=None, target=decl["coefficient"], spec=spec, files=files, env_probes=[probe], steps=[step],
               extract=dict(block=dict(file=step["stdout"], start="^N= ", start_occurrence=1, end="^END MODEL$",
                                       require=["^term estimate se$", r"^x\s"]),
                            estimate=dict(occurrence=1, term_field=1, estimate_field=2, se_field=3),
                            n=dict(line="^N= ", occurrence=1, field=2), fit=[],
                            sample=dict(file="out/sample.csv", key_cols=["unit"])),
               tolerance=dict(estimate_abs="1e-9", se_abs="1e-9", block_abs="1e-9"),
               reference=dict(kind="output", files={step["stdout"]: rule + ".txt"},
                              sample_file=study + "-sample.csv", spec=spec, commands={"estimate": commands},
                              file_sha256={f["path"]: f["sha256"] for f in files},
                              env=dict(python=subprocess.check_output(probe["argv"], text=True).strip()),
                              values=None, image=None))
    with tempfile.TemporaryDirectory() as tmp:
        draft = Path(tmp) / "manifest.json"
        save(draft, doc)
        cli = Path(os.environ["TMPDIR"]) / "ariadne"
        digest = subprocess.check_output([cli, "baseline", "digest", "-manifest", draft], text=True).strip()
    doc["confirmation"] = dict(by="synthetic-fixture", digest=digest)
    save(folder / (prefix + ".manifest.json"), doc)


def expected(doc, case, strings):
    initial = case["initial"]
    actors = doc["assistants"]
    geometry = doc["geometry"]
    states = {}
    for study, branch in (("jia", "b"), ("yi", "a")):
        key = study + "/" + branch
        messages = [f"$msg:{key}/1"] + [f"$job:{key}/{a}" for a in actors]
        if study == "jia" and case["id"] == "V333-send":
            messages.pop()
        states[study] = dict(messages=messages, container="right", focus="discussion", screen="single",
                             caret=0, draft=None, depth=0, epoch=0, bp=0, p05=0, layout=0,
                             table="all", narrow=False, resized=False, used={}, memory={})
    states["jia"].update(initial)
    on_tree = case["id"] == "V330"
    p04 = 0
    preview = "none"
    suggestion = None
    study = "jia"
    frames = []
    for action in case["steps"]:
        step, op = action["step"], action["op"]
        if op in ("yi", "reopen"):
            study = "yi" if op == "yi" else "jia"
        state = states[study]
        prior = state["container"]
        before = state["focus"]
        layout, activity, jobs, sent = [], [], [], []
        if op in ("tree", "model", "data", "evidence", "discussion"):
            state["depth"] = ["tree", "model", "data", "evidence", "discussion"].index(op)
            activity.append("view")
        if op in ("view-a", "all", "text"):
            on_tree = False
            state.update(focus="table", depth=0, table="text" if op == "text" else "all")
            activity.append("view")
        if op == "source":
            state.update(focus="source", reading=True)
            activity.append("view")
        if op.startswith("focus-"):
            state["focus"] = op[6:]
        settings = []
        if op == "quiet":
            state["quiet"] = action["when"]
            settings.append(dict(target="study", set=dict(quiet=[action["when"]])))
        if op == "narrow":
            state["narrow"] = True
        if op == "type":
            state["reading"] = False
            fragment = strings[action["insert"]]["text"]
            old = strings[state["draft"]]["text"] if state["draft"] else ""
            i = state["caret"]
            text = old[:i] + fragment + old[i:]
            state.update(draft=next(k for k, entry in strings.items() if entry["text"] == text),
                         caret=i+len(fragment), focus="discussion")
            state["bp"] += 1
            activity.append("discuss_draft")
        if op in ("yi", "reopen"):
            activity.append("open_study")
            state["focus"] = "discussion"
        if op in ("leave", "decide"):
            activity.append(op)
        if op in ("plug", "unplug"):
            screen = "dual" if op == "plug" else "single"
            state["screen"] = screen
            layout.append("env_changed")
            saved = state["memory"].get(screen, "window" if screen == "dual" else None)
            if saved is None:
                layout.append("fit")
            state["container"] = saved or "float"
            layout.append("window")
            preview = "auto" if initial["mode"] == "immediate" else "none"
        screen = state["screen"]
        if op in ("node", "float", "window", "right", "bottom", "apply", "resize", "meeting", "lab"):
            state["container"] = {"apply": "bottom", "resize": "float", "lab": "window",
                                  "meeting": "bottom"}.get(op, op)
            state["memory"][screen] = state["container"]
            state["used"][screen] = state["used"].get(screen, 0) + 1
            state["resized"] |= op == "resize"
            if op in ("lab", "meeting"):
                layout.append("preset_applied")
            layout.append("applied")
            preview = "none"
        container = state["container"]
        floating = container == "window"
        owner = "discussion" if floating else "main"
        events = []
        if floating != (prior == "window"):
            state["epoch"] += 1
            index = 0 if "applied" in layout else len(layout)
            layout[index:index] = ["handoff", "handoff"]
            if before == "discussion":
                events.append(dict(at="$utc", **{"from": "discussion-input", "to": "discussion-input"}, cause="handoff"))
        elif state["focus"] != before and op != "reopen":
            events.append(dict(at="$utc", **{"from": before + "-input", "to": state["focus"] + "-input"}, cause="user"))
        context = dict(ctx_seq="$monotone", compare=None, visibility=None)
        activity_now = None
        if case["id"] == "V334":
            context["compare"] = doc["compare"]
            context["visibility"] = dict(compare_id=doc["compare"]["compare_id"], targets=[
                dict(id=t["table_id"]+"/"+t["col_key"], visible=not state["narrow"] or t["col_key"] != "N")
                for t in doc["compare"]["targets"]])
            if state["focus"] == "table":
                activity_now = dict(surface="table", activity="compare")
        if state["focus"] == "source" and state.get("reading"):
            activity_now = dict(surface="source", activity="read")
        blocked = activity_now is not None and activity_now == state.get("quiet")
        if op in ("suggest", "retry", "repeat") and not blocked:
            suggestion = "$suggestion:" + step
            layout.append("suggested")
        if op == "ignore":
            suggestion = None
            layout.append("feedback")
        if op == "preview":
            preview = "manual"
        if op == "dismiss":
            preview = "none"
        if op == "expire":
            preview = "auto"
        if op == "reply":
            state["messages"].append("$job:jia/b/three")
            jobs.append(dict(job="$job:jia/b/three", phases=["exited", "settled"]))
        if op == "send":
            sent.append("$msg:v333/1")
            state["messages"].extend(sent)
            for a in actors:
                token = "$job:v333/" + a
                state["messages"].append(token)
                jobs.append(dict(job=token, phases="registered reserved intent started exited settled".split()))
            activity.append("discuss_send")
            preview = "auto"
            state.update(draft=None, caret=0)
        p04 += sum(len(item["phases"]) for item in jobs)
        state["p05"] += len(activity)
        state["layout"] += len(layout)
        info = next(item for item in doc["studies"] if item["id"] == study)
        branch = info["discussion"]
        key = study + "/" + branch
        table = None if on_tree else dict(table_id=state["table"], row_key="x",
                                         col_key="N" if case["id"] == "V334" else "coefficient",
                                         visible=not state["narrow"])
        obj = dict(kind="flow_node", id="f-clean") if on_tree else dict(kind="run", id="$run:" + study + "/a")
        rect = geometry["local" if floating and screen == "single" else
                        "resized" if container == "float" and state["resized"] else container]
        windows = [dict(role="main", display=0, bounds=geometry["main"], container=container, geometry="simulated")]
        if floating:
            windows.append(dict(role=owner, display=int(screen == "dual"), bounds=rect,
                                container=container, geometry="simulated"))
        caret = state["caret"]
        choices = ["node", "float", "right", "bottom"] + (["window"] if screen == "dual" else [])
        trace = dict(step=step, at="$utc", context=context, study=dict(id=study, synthetic=True), windows=windows,
                     canvas=dict(branch="b" if on_tree else "a", object=dict(obj, version="v1"),
                                 viewport=dict(map="tree", x=24, y=40, zoom=1+state["depth"]),
                                 selection=dict(pieces=[dict(run="$run:"+study+("/b" if on_tree else "/a"),
                                                             record=info["records"][0], start=0, end=2)]),
                                 depth=state["depth"] if on_tree else 0, table=table),
                     discussion=dict(rendered_task_id="$task:"+key+"/1",
                                     node=dict(branch=branch, object=dict(kind="flow_node", id="f-clean")),
                                     header=info["label"]+" / "+branch.upper()+" / f-clean",
                                     messages=state["messages"],
                                     citations=[dict(id=k, version="v1") for k in info["records"]],
                                     input=dict(text="$str:"+state["draft"] if state["draft"] else "",
                                                caret=caret, selection=[caret, caret]),
                                     read_scroll=dict(message_id=state["messages"][0], offset=12)),
                     panels=[dict(container=container, window=owner, rect=rect,
                                  visible=not on_tree or container != "node" or state["depth"] == 4)],
                     preview=dict(visible=preview != "none", auto_opened=preview == "auto",
                                  options=choices if preview != "none" else []),
                     advice=dict(visible=bool(suggestion), suggestion_id=suggestion),
                     focus=dict(testid=state["focus"]+"-input", surface=state["focus"]), focus_events=events,
                     owner=dict(window=owner, epoch="+"+str(state["epoch"])),
                     logs=dict(p05_seq="+"+str(state["p05"]), p04_seq="+"+str(p04),
                               layout_seq="+"+str(state["layout"]),
                               breakpoint=dict(id="$bp:"+study, version="+"+str(state["bp"]))))
        delta = dict(settings=settings, p05=activity, messages=sent, p04=jobs, layout=layout,
                     used="+"+str(state["used"].get(screen, 0)))
        frames.append(deepcopy(dict(op=op, screen=screen, trace=trace, delta=delta)))
    return dict(synthetic=True, case=case["id"], steps=frames)


if __name__ == "__main__":
    script = read(ROOT / "scenarios.json")
    strings = read(ROOT / "strings.json")["strings"]
    for info in script["studies"]:
        for branch in info["branches"]:
            manifest(info["id"] + "/" + branch)
    for case in script["cases"]:
        save(ROOT / "expected" / (case["id"] + ".json"), expected(script, case, strings))
    print("PASS synthetic P09 generated", len(script["cases"]), "cases")
