"""Validate synthetic P05 resume scenarios, optionally against a local Ariadne CLI."""

import argparse
from contextlib import contextmanager
import csv
import hashlib
import http.client
import json
import os
from pathlib import Path
import pty
import subprocess
import sys
import tempfile
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
KINDS = {"run", "coefficient", "theory_node", "theory_edge", "flow_node", "record", "selection"}
MAPS = {"tree", "theory", "flow"}
POSITIONS = {"last_edit", "last_discussion", "last_view"}
DISCUSS = {"discuss_send", "discuss_read", "discuss_draft"}
CLASSIFIED = DISCUSS | {"edit", "view", "decide", "run_request"}
OPERATIONS = CLASSIFIED | set(("cursor open_study switch leave mark_set mark_change mark_cancel "
                               "todo_create todo_done classes_set close reopen wait external assert").split())
RULES = {f"R01.{n:02}" for n in (1, 3, 17, 18, *range(20, 36), 38, 39)} | {"V325", "V327", "V329"}
EXTRAS = set(("two-todos-one-breakpoint changed-condition-old-todo flush-before-mark input-after-mark "
              "todo-done-before-rebind rebind-before-todo-done two-windows-one-base zero-base-after-cancel "
              "classes-both-values edit-as-browse-elsewhere draft-preserves-edit reread-keeps-last-discussion "
              "draft-as-research same-text-two-marks cursor-zoom-only hint-keeps-position").split())
VARIANTS = ("base", "split", "across", "rewritten", "ambiguous")
MANIFESTS = {"t01/" + name: ROOT.parent / "p02-three-maps/t01" / (name + ".manifest.json")
             for name in ("base", "user")}
MANIFESTS.update({"anchors/" + name: ROOT / "anchors" / (name + ".manifest.json") for name in VARIANTS})
AUTHOR = "synthetic-p05"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def read(path):
    return json.loads(path.read_bytes())


def sha(data):
    return hashlib.sha256(data).hexdigest()


def named(items, field):
    result = {}
    for item in items:
        name = item[field]
        require(isinstance(name, str) and name.strip() and name not in result, f"空白或重複 {field}: {name}")
        result[name] = item
    return result


def check_setup(steps):
    # Before execution the proposal's symbolic name stands for the derived branch.
    kinds, branches, proposals = {}, {}, {}
    for item in steps:
        op, name = item["op"], item["name"]
        require(name and name not in kinds, f"重複產物 {name}")

        def source(key, allowed):
            ref = item[key]
            require(kinds.get(ref) in allowed, f"{name}.{key} 未知產物 {ref}")
            return ref

        if op == "baseline":
            manifest = item["manifest"]
            require(manifest in MANIFESTS, f"未知合成清單 {manifest}")
            study, branch = manifest.split("/")
            branches[name] = branch if study == "t01" else "long-" + branch
        elif op == "proposal":
            base = source("base", {"baseline"})
            require(branches[base] == "base" and item["scope"] == "batch" and item["reason"]
                    and item["changes"] == [{"lever": "dedupe", "old": "text", "new": "all"}],
                    f"{name} 非合成 T01 對照提案")
        elif op == "preview":
            proposals[name] = source("proposal", {"proposal"})
        elif op == "authorize":
            proposals[name] = proposals[source("preview", {"preview"})]
        elif op == "run":
            prop = source("proposal", {"proposal"})
            require(prop == proposals[source("authorization", {"authorize"})], f"{name} 授權錯配")
            branches[name] = prop
        else:
            raise ValueError(f"未知 setup 操作 {op}")
        kinds[name] = op
    return branches


def check_branch(name, place, actual, aliases):
    if "branch" in place:
        branch = place["branch"]
        expected = aliases.get(branch, branch)
        require(expected == actual, f"{name} 分支錯配: {branch} != {actual}")


def check_case(case, places):
    name = case["id"]
    rules = case["rules"]
    require(isinstance(rules, list) and rules and set(rules) <= RULES, f"{name} 規則編號")
    bps = named(case["breakpoints"], "id")
    for bp in bps.values():
        require(bp["place"] in places, f"{name} 未知位置 {bp['place']}")
        require(bp["kind"] in ("edit", "discussion") and bp["surface"] in
                ("note", "proposal", "judgment", "discussion") and
                (bp["kind"] == "discussion") == (bp["surface"] == "discussion"), f"{name} 斷點格式")
    steps = case["steps"]
    require(steps and case["expect"], f"{name} 缺少步驟或預期")
    marks, todos = set(), set()
    tasks, messages = {}, {}  # task -> discussion breakpoint, message -> owning task

    def message_ref(msg, task, where):
        require(msg in messages, f"{where} 未知發言 {msg}")
        require(messages[msg] == task, f"{where} 跨討論引用 {msg}")

    def breakpoint_ref(key):
        require(key in bps, f"{name} 未宣告斷點 {key}")

    def expectation(item):
        require(item.keys() & {"target", "positions", "mark"}, f"{name} 缺少預期")
        if "target" in item:
            target = item["target"]
            require(target["rule"] in POSITIONS | {"home", "mark"}, f"{name} 目標規則")
            if "breakpoint" in target:
                breakpoint_ref(target["breakpoint"])
            if target.get("message_id") is not None:
                msg = target["message_id"]
                require(msg in messages, f"{name} 未知發言 {msg}")
                require(tasks[messages[msg]] == target.get("breakpoint"), f"{name} 跨討論目標 {msg}")
            if "place" in target:
                require(target["place"] in places, f"{name} 目標位置")
        for pos, key in item.get("positions", {}).items():
            require(pos in POSITIONS and (key is None or key in places or key in bps),
                    f"{name} 未知位置或未宣告斷點 {key}")
        if "mark" in item:
            mark = item["mark"]
            require(mark["id"] in marks and mark["state"] in ("active", "released", "cancelled", "replaced"),
                    f"{name} 標記預期")

    checkpoints = {}
    for item in case["expect"]:
        after = item["after"]
        require(type(after) is int and 1 <= after <= len(steps), f"{name} 步驟序號越界 {after}")
        checkpoints.setdefault(after, []).append(item)
    for i, step in enumerate(steps, 1):
        op = step["op"]
        where = f"{name} 第 {i} 步 {op}"
        require(op in OPERATIONS and step.get("window", "w1") in ("w1", "w2"), where)
        if "expect_error" in step:
            require(step["expect_error"] in (400, 409), where)
        if op in DISCUSS | {"edit", "cursor", "todo_create", "mark_set"} or "breakpoint" in step:
            breakpoint_ref(step["breakpoint"])
        if op in {"view", "decide", "run_request"} or "place" in step:
            require(step["place"] in places, f"{where} 未知位置")
        if op in ("edit", "discuss_send", "discuss_draft") and "text" in step:
            require(isinstance(step["text"], str) and step["text"].strip(), f"{where} 缺少輸入")
        if op in DISCUSS:
            require(bps[step["breakpoint"]]["kind"] == "discussion" and step["task_id"]
                    and (step["message_id"] is None) == (op == "discuss_draft"), where)
            task = step["task_id"]
            require(isinstance(task, str) and task.strip(), f"{where} 討論名稱")
            if op == "discuss_send" and task not in tasks:
                if "expect_error" not in step:
                    require(step["breakpoint"] not in tasks.values(), f"{where} 討論斷點已綁定")
                    tasks[task] = step["breakpoint"]
            else:
                require(task in tasks, f"{where} 未知討論 {task}")
                require(tasks[task] == step["breakpoint"], f"{where} 討論斷點錯配")
            if op == "discuss_read":
                message_ref(step["message_id"], task, where)
            for material in step.get("materials", []):
                require(material in places or material == "excerpt", f"{where} 材料 {material}")
        if op == "switch" and step["to"] not in POSITIONS | {"changes"}:
            breakpoint_ref(step["to"])
        if op == "todo_create":
            require(step["title"] and step["todo_id"] not in todos, where)
            todos.add(step["todo_id"])
        if op == "todo_done":
            require(step["todo_id"] in todos, where)
        if op == "mark_set":
            marks.add(step["mark_id"])
        if op in ("mark_change", "mark_cancel"):
            require(step["mark_id"] in marks, where)
        if op in ("mark_set", "mark_change"):
            cond = step["condition"]
            require(cond["kind"] in ("until_start", "until_todo", "pinned"), where)
            if cond["kind"] == "until_todo":
                require(cond["todo_id"] in todos, where)
        if op == "classes_set":
            require(step["classes"] and all(k in CLASSIFIED and v in ("browse", "research")
                                            for k, v in step["classes"].items()), where)
        if op == "external":
            require(step["kind"] in ("reply", "work_complete", "suggest"), where)
            if step["kind"] == "reply" or "task_id" in step:
                require(step.get("task_id") in tasks, f"{where} 未知討論 {step.get('task_id')}")
        publishes = op == "discuss_send" or (op == "external" and step["kind"] == "reply")
        if publishes and "expect_error" not in step:
            msg = step["message_id"]
            require(isinstance(msg, str) and msg and msg not in messages, f"{where} 發言 id")
            messages[msg] = step["task_id"]
        if op == "wait":
            require(type(step["seconds"]) in (int, float) and step["seconds"] >= 0, where)
        if op == "assert":
            expectation(step)
        for item in checkpoints.get(i, []):
            expectation(item)


# The suite has a fixed replay order. Match the operative fields, not cosmetic
# details such as todo titles. An omitted window means w1, an omitted error success.
def edit(bp, **fields):
    return dict(op="edit", breakpoint=bp, **fields)


def mark(bp, kind="until_start", mid="m1", **fields):
    return dict(op="mark_set", breakpoint=bp, mark_id=mid, condition=dict(kind=kind), **fields)


def switch(to):
    return dict(op="switch", to=to)


def discuss(op, msg, **fields):
    return dict(op=op, breakpoint="talkB", task_id="thread", message_id=msg, **fields)


def reply(msg):
    return dict(op="external", kind="reply", task_id="thread", message_id=msg)


def positions(edit, discussion=None, view=None):
    return dict(last_edit=edit, last_discussion=discussion, last_view=view)


def point(after, rule, bp, state=None, pos=None, mid="m1", **detail):
    result = dict(after=after, target=dict(rule=rule, breakpoint=bp, **detail))
    if state:
        result["mark"] = dict(id=mid, state=state)
    if pos:
        result["positions"] = pos
    return result


def active(after):
    return point(after, "mark", "bpB", "active")


CLOSE, REOPEN = dict(op="close"), dict(op="reopen")
EDIT_B, EDIT_C = edit("bpB"), edit("bpC")
MARK_B, PIN_C = mark("bpB"), mark("bpC", "pinned")
CANCEL = dict(op="mark_cancel", mark_id="m1")
STALE = mark("bpC", mid="m2", mark_base=0, window="w2", expect_error=409)
TODO1, TODO2 = [dict(op="todo_create", breakpoint="bpB", todo_id=t) for t in ("todo1", "todo2")]
DONE1, DONE2 = [dict(op="todo_done", todo_id=t) for t in ("todo1", "todo2")]
BIND = dict(MARK_B, condition=dict(kind="until_todo", todo_id="todo1"))
REBIND = dict(op="mark_change", mark_id="m1", condition=dict(kind="until_todo", todo_id="todo2"))
Q1, Q2 = discuss("discuss_send", "q1"), discuss("discuss_send", "q2")
READ1 = discuss("discuss_read", "a1")
QUESTION = dict(Q1, text="为什么把这两条算成重复？", materials=["firstB", "B"])
MATERIALS = ["firstB", "B", "variableB", "relationB", "C", "excerpt"]
FOCUS = dict(field="text", start=2, end=2, direction="none")
VIEW_A, VIEW_B = dict(op="view", place="resultA"), dict(op="view", place="cleanB")
SWITCH_THREE = [switch("last_edit"), switch("last_view"), switch("last_discussion")]
THREE = positions("bpC", "talkB", "resultA")

# Scenario -> required rules, ordered actions, checkpoints (1-based).
COVERAGE = {
    "v327-browse-twice": (
        "V327 R01.24",
        [EDIT_B, MARK_B, EDIT_C, CLOSE, *([REOPEN, dict(op="view", place="B"), CLOSE] * 2), REOPEN],
        [point(11, "mark", "bpB", "active", positions("bpC", None, "B"))]),
    "v325-edit-browse-hint": (
        "V325 R01.01 R01.03 R01.17 R01.18 R01.21",
        [edit("bpA", text="还需核对", focus=FOCUS, viewport=dict(map="tree", x=20, y=-40, zoom=1.5)),
         VIEW_B, CLOSE, dict(op="external", kind="work_complete", place="resultA"), REOPEN,
         edit("bpA", text="再"), dict(op="external", kind="suggest", place="ideaC"),
         switch("last_view"), switch("changes"), switch("bpA")],
        [point(i, "last_edit", "bpA", pos=positions("bpA", None, "cleanB") if i != 7 else None)
         for i in (5, 7, 10)]),
    "v327-start-edit": (
        "V327 R01.20 R01.25",
        [EDIT_B, MARK_B, EDIT_C, CLOSE, REOPEN, EDIT_B, EDIT_C, CLOSE, REOPEN],
        [active(5), point(6, "last_edit", "bpB", "released"), point(9, "last_edit", "bpC", "released")]),
    "two-todos-one-breakpoint": (
        "V327 R01.26 R01.33",
        [EDIT_B, TODO1, TODO2, BIND, Q1, DONE2, EDIT_C, CLOSE, REOPEN, DONE1, CLOSE, REOPEN],
        [active(5), active(9), point(12, "last_edit", "bpC", "released")]),
    "changed-condition-old-todo": (
        "V327 R01.27 R01.28 R01.33",
        [EDIT_B, TODO1, BIND, dict(op="mark_change", mark_id="m1", condition=dict(kind="pinned")),
         DONE1, Q1, EDIT_C, CLOSE, REOPEN],
        [active(5), active(9)]),
    "cancel-while-editing": (
        "V327 R01.29",
        [EDIT_B, mark("bpB", "pinned"), EDIT_C, CANCEL, CLOSE, REOPEN, switch("bpB")],
        [point(i, "last_edit", "bpC", "cancelled") for i in (4, 6, 7)]),
    "switch-drafts": (
        "R01.22 R01.23",
        [edit("bpA", text="定义"), edit("bpB", text="规则"), edit("bpC", text="想法"),
         switch("bpB"), switch("bpA"), switch("bpC"), switch("bpB"), CLOSE, REOPEN],
        [point(i, "last_edit", "bpC") for i in (7, 9)]),
    "flush-before-mark": (
        "R01.20",
        [edit("bpB", text="先"), dict(op="wait", seconds=1), edit("bpB", text="核"), MARK_B, CLOSE, REOPEN],
        [point(6, "mark", "bpB", "active", positions("bpB"))]),
    "input-after-mark": (
        "R01.25", [EDIT_B, MARK_B, edit("bpB", text="再查"), CLOSE, REOPEN],
        [point(i, "last_edit", "bpB", "released") for i in (3, 5)]),
    "todo-done-before-rebind": (
        "R01.26 R01.28",
        [EDIT_B, TODO1, TODO2, BIND, dict(DONE2, window="w2"), dict(REBIND, expect_error=409),
         EDIT_C, CLOSE, REOPEN],
        [active(6), active(9)]),
    "rebind-before-todo-done": (
        "R01.26 R01.28",
        [EDIT_B, TODO1, TODO2, BIND, REBIND, dict(DONE1, window="w2"), DONE2, EDIT_C, CLOSE, REOPEN],
        [active(6), point(7, "last_edit", "bpB", "released"), point(10, "last_edit", "bpC", "released")]),
    "two-windows-one-base": (
        "R01.20", [EDIT_B, EDIT_C, dict(MARK_B, mark_base=0), STALE, CLOSE, REOPEN],
        [active(4), active(6)]),
    "zero-base-after-cancel": (
        "R01.29", [EDIT_B, EDIT_C, MARK_B, CANCEL, STALE, CLOSE, REOPEN],
        [point(i, "last_edit", "bpC", "cancelled") for i in (5, 7)]),
    "discussion-releases": (
        "R01.30 R01.34",
        [edit("bpB", text="保留原句", focus=FOCUS), MARK_B,
         dict(op="assert", positions=positions("bpB")), QUESTION,
         dict(op="assert", positions=positions("bpB", "talkB")), CLOSE, REOPEN, switch("bpB")],
        [point(i, "last_discussion", "talkB", "released") for i in (4, 7)]
        + [dict(after=8, positions=positions("bpB", "talkB"))]),
    "classes-both-values": (
        "R01.32",
        [EDIT_B, MARK_B, dict(op="classes_set", classes=dict(discuss_send="browse")), Q1,
         dict(op="classes_set", classes=dict(discuss_send="research")), Q2, CLOSE, REOPEN],
        [active(4), active(5), point(8, "last_discussion", "talkB", "released")]),
    "edit-as-browse-elsewhere": (
        "R01.32 R01.21",
        [EDIT_B, dict(op="classes_set", classes=dict(edit="browse")), EDIT_C, CLOSE, REOPEN],
        [point(5, "last_edit", "bpB", pos=positions("bpC"))]),
    "draft-preserves-edit": (
        "R01.21", [Q1, EDIT_C, discuss("discuss_draft", None, text="为什么"), CLOSE, REOPEN],
        [point(5, "last_edit", "bpC", pos=positions("bpC", "talkB"))]),
    "draft-as-research": (
        "R01.32", [Q1, EDIT_C, dict(op="classes_set", classes=dict(discuss_draft="research")),
                   discuss("discuss_draft", None, text="先核"), CLOSE, REOPEN],
        [point(6, "last_discussion", "talkB", pos=positions("bpC", "talkB"), message_id=None)]),
    "reread-other-message": (
        "R01.31 R01.35", [Q1, reply("a1"), mark("talkB"), READ1, CLOSE, REOPEN],
        [point(6, "mark", "talkB", "active", positions(None, "talkB"), message_id="q1")]),
    "same-text-two-marks": (
        "R01.20 R01.31",
        [Q1, reply("a1"), READ1, mark("talkB"), Q2, reply("a2"), discuss("discuss_read", "a2"),
         mark("talkB", mid="m2"), READ1, CLOSE, REOPEN],
        [point(4, "mark", "talkB", "active", message_id="a1"),
         point(11, "mark", "talkB", "active", mid="m2", message_id="a2")]),
    "cursor-zoom-only": (
        "R01.03 R01.21",
        [edit("bpC", text="先核对原文"), dict(op="cursor", breakpoint="bpC", focus=FOCUS,
                                       viewport=dict(map="theory", x=-50, y=25, zoom=1.75)),
         CLOSE, REOPEN, edit("bpC", text="实")],
        [point(i, "last_edit", "bpC") for i in (4, 5)]),
    "v329-discussion-switch": (
        "V329 R01.01 R01.34 R01.35 R01.38 R01.39",
        [edit("bpC", text="理论解释", focus=FOCUS), dict(op="assert", positions=positions("bpC")),
         dict(QUESTION, materials=MATERIALS), dict(op="assert", positions=positions("bpC", "talkB")),
         VIEW_A, CLOSE, REOPEN, *SWITCH_THREE,
         dict(op="external", kind="suggest", task_id="thread", place="resultA"), reply("late"), *SWITCH_THREE],
        [point(i, "last_discussion", "talkB", pos=THREE, message_id="q1") for i in (7, 8, 11, 12, 15)]),
    "v329-pinned-edit": (
        "V329 R01.27 R01.35",
        [EDIT_C, PIN_C, dict(Q1, materials=MATERIALS), VIEW_A, CLOSE, REOPEN, switch("last_discussion")],
        [point(6, "mark", "bpC", "active", THREE), point(7, "mark", "bpC", "active")]),
    "hint-keeps-position": (
        "R01.18 R01.39",
        [EDIT_C, PIN_C, VIEW_B, dict(op="external", kind="suggest", place="resultA"),
         dict(op="assert", target=dict(rule="mark", breakpoint="bpC"), mark=dict(id="m1", state="active")),
         CLOSE, REOPEN],
        [point(4, "mark", "bpC", "active", positions("bpC", None, "cleanB")), point(7, "mark", "bpC", "active")]),
    "reread-keeps-last-discussion": (
        "R01.31 R01.35", [EDIT_C, Q1, reply("a1"), Q2, READ1, CLOSE, REOPEN],
        [point(7, "last_discussion", "talkB", pos=positions("bpC", "talkB"), message_id="q2")]),
}


def check_editor_changes(case):
    # Each breakpoint keeps its own draft and selection across switches and reopens.
    drafts = {}
    for i, step in enumerate(case["steps"], 1):
        op = step["op"]
        if op not in ("edit", "cursor"):
            continue
        bp = step["breakpoint"]
        where = f"{case['id']} 第 {i} 步 {bp}"
        text, start, end, old_zoom = drafts.get(bp, ("", 0, 0, 1))
        zoom = step.get("viewport", {}).get("zoom", 1)
        if op == "edit":
            inserted = step.get("text", "字")
            updated = text[:start] + inserted + text[end:]
            require(updated != text, f"{where} 缺少實際正文變化")
            text = updated
            start = end = start + len(inserted)
        focus = step.get("focus", {"start": start, "end": end})
        selection = focus["start"], focus["end"]
        if op == "cursor":
            unchanged = []
            if selection == (start, end):
                unchanged.append("游標")
            if zoom == old_zoom:
                unchanged.append("縮放")
            require(not unchanged, f"{where} 缺少實際{'與'.join(unchanged)}變化")
        drafts[bp] = (text, *selection, zoom)


def check_coverage(cases):
    for name, (rules, actions, outcomes) in COVERAGE.items():
        require(name in cases, f"覆蓋不足 {name} {rules}")
        case = cases[name]
        require(set(rules.split()) <= set(case["rules"]), f"{name} 缺少規則 {rules}")
        locations = {"bpA": "resultA", "bpB": "pairB", "talkB": "pairB", "bpC": "ideaC"}
        if name == "v327-browse-twice":
            locations.update(bpB="B", bpC="C")
        for bp in case["breakpoints"]:
            if bp["id"] in locations:
                require(bp["place"] == locations[bp["id"]], f"{name} 斷點位置 {bp['id']}")
        for i, (step, pattern) in enumerate(zip(case["steps"], actions), 1):
            where = f"{name} 第 {i} 步缺少 {pattern['op']}"
            require(step["op"] == pattern["op"], f"{where}，實際為 {step['op']}")
            require(step.get("window", "w1") == pattern.get("window", "w1"), f"{where} 窗口")
            require(step.get("expect_error") == pattern.get("expect_error"), f"{where} 拒絕預期")
            if name == "todo-done-before-rebind" and step["op"] == "mark_change":
                # The 409 must come from the completed todo, not a stale mark version.
                require("mark_base" not in step, f"{name} 第 {i} 步改綁基準不符，須省略 mark_base 取當前版本")
            for key, value in pattern.items():
                require(key in step and step[key] == value, f"{where} {key}={value}")
        require(len(case["steps"]) == len(actions), f"{name} 必要步驟數不符")
        check_editor_changes(case)
        for point in outcomes:
            require(any(all(k in row and row[k] == value for k, value in point.items())
                        for row in case["expect"]), f"{name} 缺少第 {point['after']} 步的預期 {point}")


def check_turns(case, script):
    """Feed the next turn only from a successful send or the preceding tool result."""
    name = case["id"]
    turns = read(ROOT / "model" / script)["turns"]
    tools = "describe_run describe_unit propose preview request_run contrast note suggest".split()
    task, pending, index = None, None, 0
    replies = {}
    for step in case["steps"]:
        if "expect_error" in step:
            continue
        if step["op"] == "discuss_send":
            require(pending is None, f"{name} 前一回合尚未消費")
            task = step["task_id"]
            default = {"q1": "为什么算重复？", "q2": "请再核对一次"}
            pending = step.get("text", default.get(step["message_id"]))
        elif step["op"] == "external":
            require(step.get("task_id") == task and pending and index < len(turns), f"{name} 缺少觸發輸入")
            turn = turns[index]
            index += 1
            where = f"{name} 模型第 {index} 回合"
            expect, response = turn["expect"], turn["response"]
            require(sorted(expect["tools"]) == sorted(tools), f"{where} 工具集合")
            fragment = expect["contains"]
            require(isinstance(fragment, str) and fragment.strip() and fragment in pending, f"{where} contains 不匹配")
            calls = response["tool_calls"]
            if step["kind"] == "suggest":
                require(len(calls) == 1 and calls[0]["name"] == "suggest" and
                        calls[0]["arguments"]["place"] == step["place"], f"{where} 提醒錯配")
                # Synthetic success receipt, with the scenario alias for the resolved place.
                pending = json.dumps({"outcome": "succeeded", "place": step["place"]})
            else:
                require(step["kind"] == "reply" and response["text"] and not calls, f"{where} 回覆錯配")
                if step["message_id"] == "late":
                    require(turn.get("fault", {}).get("slow_ms", 0) > 0, f"{where} 缺少遲到回覆延遲")
                replies[step["message_id"]] = response["text"]
                pending = None
    require(index == len(turns) and pending is None, f"{name} 回合未完成")
    if name == "same-text-two-marks":
        require(replies["a1"] == replies["a2"], f"{name} 兩次回覆不同文")


def validate(doc, scenario=None, resolving=False):
    require(doc["schema"] == "ariadne.p05-scenarios/v1", "schema 錯誤")
    branches = check_setup(doc["setup"])
    places = doc["places"]
    require(isinstance(places, dict) and places, "沒有具名位置")
    for name, place in places.items():
        require("run" in place, f"{name} 缺少 run")
        run = place["run"]
        require(run in branches, f"{name} 未知運行 {run}")
        require(place["map"] in MAPS, f"{name} 地圖類型")
        obj = place["object"]
        require(obj["kind"] in KINDS, f"{name} 物件類型 {obj['kind']}")
        require(isinstance(obj["id"], str) and obj["id"].strip(), f"{name} 物件 id")
        if not resolving:
            check_branch(name, place, branches[run], {})
    cases = named(doc["scenarios"], "id")
    if scenario is not None:
        require(scenario in cases, f"未知劇本 {scenario}")
        check_case(cases[scenario], places)
        return
    covered = set()
    for case in cases.values():
        check_case(case, places)
        covered.update(case["rules"])
    missing = (RULES - covered) | (EXTRAS - cases.keys())
    require(not missing, f"覆蓋不足 {sorted(missing)}")
    check_coverage(cases)
    check_turns(cases["v329-discussion-switch"], "discussion.json")
    check_turns(cases["same-text-two-marks"], "repeated.json")


def command(argv, stdin=subprocess.DEVNULL):
    result = subprocess.run(argv, stdin=stdin, capture_output=True, text=True, timeout=90)
    require(result.returncode == 0, f"{argv[1:3]} exit={result.returncode}: "
                                    f"{(result.stderr or result.stdout)[-600:]}")
    return result.stdout


def synthetic_authorization(argv, preview):
    # Exercise the CLI's terminal confirmation only for this isolated, one-use test.
    require(preview["status"] == "succeeded" and preview["in_scope"] is True, "合成預覽未通過")
    master, slave = pty.openpty()
    try:
        os.write(master, "我授权运行这些提案\n".encode())
        result = command([*argv, "-proposal", preview["proposal"], "-preview", str(preview["version"]),
                          "-by", AUTHOR, "-limit", "1"], stdin=slave)
        return json.loads(result)
    finally:
        os.close(slave)
        os.close(master)


def execute_setup(cli, runs, workspace, steps):
    products, archives, aliases = {}, {}, {}
    for step in steps:
        op, name = step["op"], step["name"]
        action = "propose" if op == "proposal" else op
        branch = [cli, "branch", action, "-runs", runs, "-workspace", workspace]
        if op == "baseline":
            source = MANIFESTS[step["manifest"]]
            require(read(source)["synthetic"] is True, "僅允許合成清單")
            output = command([cli, "baseline", "run", "-manifest", source, "-runs", runs])
            tag, run, label, digest = output.splitlines()[-1].split()
            require((tag, label) == ("run", "sha256"), output)
        elif op == "proposal":
            base = archives[step["base"]]
            require(base["branch"] == "base" and base["study"] == "t01", "僅允許合成 T01 基準")
            request = dict(request_id=name, base={"run": base["run"]}, scope=step["scope"],
                           changes=step["changes"], reason=step["reason"], label=name,
                           purpose="合成位置核对", created_by=AUTHOR)
            path = workspace / "synthetic-input.json"
            path.write_text(json.dumps(request), encoding="utf-8")
            result = json.loads(command(branch + ["-in", path]))
            aliases[name] = result["id"]
        elif op == "preview":
            result = json.loads(command(branch + ["-proposal", aliases[step["proposal"]]]))
        elif op == "authorize":
            result = synthetic_authorization(branch, products[step["preview"]])
        elif op == "run":
            result = json.loads(command(branch + ["-proposal", aliases[step["proposal"]],
                                "-authorization", products[step["authorization"]]["id"],
                                "-request-id", name, "-by", AUTHOR]))
            run, digest = result["run"], result["run_sha256"]
        if op in ("baseline", "run"):
            directory = runs / run
            record = directory / "run.json"
            require(sha(record.read_bytes()) == digest and read(record)["status"] == "succeeded",
                    f"{name} 運行失敗 {run}")
            manifest = read(directory / "manifest.json")
            decl, = [f for f in manifest["files"] if f["role"] == "support" and f["path"].endswith(".lineage.json")]
            declaration = read(directory / "evidence/files" / decl["path"])
            require(manifest["synthetic"] is True and declaration["synthetic"] is True, "非合成封存")
            actual = declaration["branch"]["id"]
            if op == "run":
                require(actual == aliases[step["proposal"]], f"{name} 分支錯配 {actual}")
            archives[name] = dict(run=run, run_sha256=digest, study=declaration["study"]["id"],
                                  branch=actual, directory=directory, levels=declaration["levels"])
            print(f"{op} {name} succeeded {run} branch={actual}")
        else:
            products[name] = result
            print(f"{op} {name} OK")
    return archives, aliases


@contextmanager
def serve(cli, runs, workspace):
    with subprocess.Popen([cli, "serve", "-runs", runs, "-workspace", workspace],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as server:
        try:
            info = json.loads(server.stdout.readline())
            url = urlsplit(info["url"])
            require(url.scheme == "http" and url.hostname == "127.0.0.1", "服務非本機迴環位址")

            def post(endpoint, data, label):
                connection = http.client.HTTPConnection(url.hostname, url.port, timeout=30)
                try:
                    connection.request("POST", "/v1/" + endpoint, json.dumps(data),
                                       {"Authorization": "Bearer " + info["token"], "Content-Type": "application/json"})
                    response = connection.getresponse()
                    body = json.loads(response.read())
                    require(response.status in (200, 201), f"{label} HTTP {response.status} {body}")
                    return body
                finally:
                    connection.close()
            yield post
        finally:
            server.stdin.close()
            try:
                server.wait(timeout=10)
            except subprocess.TimeoutExpired:
                server.terminate()
                server.wait()
        require(server.returncode == 0, f"serve exit={server.returncode}")


def resolve_places(places, archives, aliases, post):
    for name, place in places.items():
        archive = archives[place["run"]]
        check_branch(name, place, archive["branch"], aliases)
        obj = place["object"].copy()
        run = archive["run"]
        context = dict(study=archive["study"], branch=archive["branch"], run=run, map=place["map"],
                       object=obj, anchor=None, sample=[], time=None)
        if obj["kind"] == "run" and obj["id"] == place["run"]:
            obj["id"] = run
        if obj["kind"] == "selection" and obj["id"] == "same-text":
            items = [dict(run=run, record=key, start=0, end=8) for key in ("c00638", "c00650")]
            request = dict(request_id=sha((run + "/same-text").encode())[:32], items=items,
                           context=dict(context, object=dict(kind="record", id="c00650")), note="合成同文选区")
            selection = post("selections", request, name)
            require(selection["status"] == "ok", f"{name} 選區不可用")
            obj["id"] = selection["id"]
        label = f"locate {name} {obj['kind']}:{obj['id']}"
        result = post("locate", {"context": context, "to": place["map"]}, label)
        require(result["back"] == context and result["highlight"] and not result["missing"],
                f"{label} 無法定位 {result['missing']}")
        print(label, "OK")


def verify_anchors(archives):
    anchor = read(ROOT / "anchors/anchor.json")
    key, text = anchor["record"], anchor["text"]
    start, end, caret = anchor["start"], anchor["end"], anchor["caret"]
    require(len(text) >= 60 and 0 < caret < len(text), "長句或游標不合規")
    for variant in VARIANTS:
        archive = archives["long-" + variant]
        src = archive["directory"] / archive["levels"]["record"]["file"]
        with src.open(encoding="utf-8", newline="") as stream:
            rows = sorted(csv.DictReader(stream), key=lambda r: int(r["seq"]))
        records = named(rows, "comment_id")
        current = records.get(key, {}).get("text", "")
        exact = sha(current.encode()) == anchor["record_sha256"]
        hits = []
        for r in rows:
            sentence = r["text"]
            offset = sentence.find(text)
            while offset != -1:
                hits.append((r["comment_id"], offset))
                offset = sentence.find(text, offset + 1)
        if variant == "base":
            require(anchor["run"] == "long-base", "原錨點運行不符")
            require(exact and hits == [(key, start)] and current[start:end] == text
                    and current[:start] == anchor["before"] and current[end:] == anchor["after"], "原錨點不唯一")
        elif variant == "ambiguous":
            require(not exact, "ambiguous 仍會先判 exact")
            require(len(hits) >= 2 and len({k for k, _ in hits}) == len(hits) and all(k != key for k, _ in hits),
                    "ambiguous 候選不足或重複")
            for record, offset in hits:
                print(f"candidate {record}[{offset},{offset + len(text)})")
        else:
            require(not exact and not hits, f"{variant} 仍有完整原句")
            left, right = text[:caret], text[caret:]
            if variant == "split":
                require(current == anchor["before"] + left + "。" + right + anchor["after"], "同記錄拆句不符")
            elif variant == "across":
                pairs = [(a["comment_id"], b["comment_id"]) for a, b in zip(rows, rows[1:])
                         if a["text"].endswith(left) and b["text"].startswith(right)]
                require(pairs == [(key, "c00982")], "相鄰記錄拆句不符")
            else:
                candidates = []
                for r in rows:
                    for offset in range(len(r["text"]) - len(text) + 1):
                        changed = r["text"][offset:offset + len(text)]
                        prefix = len(os.path.commonprefix([text, changed]))
                        suffix = len(os.path.commonprefix([text[::-1], changed[::-1]]))
                        if min(prefix, suffix) >= 4 and 5 * (prefix + suffix) >= 3 * len(text):
                            candidates.append((r["comment_id"], offset, prefix, suffix))
                require(len(candidates) == 1, "局部改寫候選不唯一")
                record, offset, prefix, suffix = candidates[0]
                require((record, offset) == (key, start) and prefix < caret < len(text) - suffix,
                        "局部改寫不符")
                print(f"rewrite prefix={prefix} suffix={suffix} length={len(text)}")
        print("anchor", variant, "OK")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--scenario")
    modes.add_argument("--resolve", nargs=2, type=Path, metavar=("ARIADNE", "RUNS"))
    args = parser.parse_args()
    doc = read(ROOT / "scenarios.json")
    validate(doc, args.scenario, bool(args.resolve))
    if args.resolve:
        cli, runs = (p.resolve() for p in args.resolve)
        require(runs.is_dir() and not any(runs.iterdir()), "需要空白臨時 runs 目錄")
        with tempfile.TemporaryDirectory() as tmp:
            workspace = Path(tmp)
            archives, aliases = execute_setup(cli, runs, workspace, doc["setup"])
            with serve(cli, runs, workspace) as post:
                resolve_places(doc["places"], archives, aliases, post)
            verify_anchors(archives)
    print("PASS", args.scenario or f"{len(doc['scenarios'])} scenarios, {len(RULES)} rules, "
          f"{len(EXTRAS)} extra cases, {len(doc['places'])} places")


if __name__ == "__main__":
    try:
        main()
    except (ValueError, TypeError, KeyError, IndexError, OSError, http.client.HTTPException,
            subprocess.SubprocessError) as exc:
        sys.exit(f"FAIL {exc}")
