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
    marks, todos, messages = set(), set(), set()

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
                require(target["message_id"] in messages, f"{name} 未知發言 {target['message_id']}")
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
        if op in DISCUSS:
            require(bps[step["breakpoint"]]["kind"] == "discussion" and step["task_id"]
                    and (step["message_id"] is None) == (op == "discuss_draft"), where)
            if op == "discuss_read":
                require(step["message_id"] in messages, f"{where} 未知發言 {step['message_id']}")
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
        if op == "discuss_send" or (op == "external" and step["kind"] == "reply"):
            msg = step["message_id"]
            require(isinstance(msg, str) and msg and msg not in messages, f"{where} 發言 id")
            messages.add(msg)
        if op == "wait":
            require(type(step["seconds"]) in (int, float) and step["seconds"] >= 0, where)
        if op == "assert":
            expectation(step)
        for item in checkpoints.get(i, []):
            expectation(item)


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
