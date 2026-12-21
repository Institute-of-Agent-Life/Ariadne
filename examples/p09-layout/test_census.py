"""Field-level mutation census for the two synthetic traces in test_layout."""
from copy import deepcopy
from hashlib import sha256
import json
from pathlib import Path
import sys
import time


# Exact record/path pairs only. A new survivor must be reviewed.
ALLOWED = {
    "activity.open_study.delete": "合法歷史不固定開啟次數。",
    "activity.open_study.request_id": "開啟請求號仍唯一。",
    "activity.view.request_id": "瀏覽請求號仍唯一，位置不變。",
    "activity.discuss_draft.request_id": "草稿事件號仍唯一，版本不變。",
    "activity.discuss_read.request_id": "閱讀事件號仍唯一，發言不變。",
    "activity.decide.request_id": "決策請求號仍唯一，輪次取序號。",
    "activity.decide.ref": "決策識別仍非空，沒有獨立決策封存。",
    "breakpoint.request_id": "版本請求號仍唯一，版本引用不變。",
    "events.env_changed.request_id": "環境事件號仍唯一，環境鍵不變。",
    "events.feedback.request_id": "回饋事件號仍唯一，配對取建議號。",
    "events.fit.request_id": "適配事件號仍唯一，適配結果不變。",
    "events.handoff.request_id": "交接事件號仍唯一，交接狀態不變。",
    "events.suggested.request_id": "建議事件號仍唯一，建議號不變。",
    "events.window.request_id": "窗口事件號仍唯一，幾何不變。",
    "feedback.shown.reason": "理由可自由表述，仍非空。",
    "job.task.data.by": "建立者署名未指定，任務歸屬另核。",
    "selection.note": "備註為自由文字。",
    "settings.researcher.request_id": "研究者請求號仍唯一，設定不變。",
    "settings.study.request_id": "研究請求號仍唯一，覆蓋條件不變。",
    "trace.context.ctx_seq": "首筆加一後仍不遞減。",
}


def encode(data):
    return json.dumps(data, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode()


def paths(value, path=()):
    if isinstance(value, dict):
        if not value:
            yield path
        for name, child in value.items():
            yield from paths(child, path+(name,))
    elif isinstance(value, list):
        yield path
        for index, child in enumerate(value):
            yield from paths(child, path+(index,))
    else:
        yield path


def mutate(value):
    if value is None:
        return "x"
    if type(value) is bool:
        return not value
    if isinstance(value, str):
        return value+"x"
    if isinstance(value, list):
        return value[:-1] if value else ["x"]
    if isinstance(value, dict):
        return {"x": 1}
    return value+1


def kind(file, data):
    if file.name in ("start.json", "end.json", "bindings.json", "trace.jsonl"):
        return file.stem
    if file.suffix == ".jsonl":
        return ("job" if len(file.parts) == 1 else file.stem)+"."+data["type"]
    if "settings" in file.parts:
        return "settings."+data["target"]
    return {"breakpoints":"breakpoint", "discussions":"request", "selections":"selection",
            "layouts":"layout"}[file.parts[0] if "breakpoints" not in file.parts else "breakpoints"]


class Corpus:
    def __init__(self, root):
        self.root = root
        self.raw, self.docs = {}, {}
        for path in sorted(root.rglob("*.json*")):
            file = path.relative_to(root)
            if file.parts[0] == "runs" or path.name.startswith("._"):
                continue
            raw = self.raw[file] = path.read_bytes()
            self.docs[file] = ([json.loads(line) for line in raw.splitlines()]
                               if path.suffix == ".jsonl" else json.loads(raw))

    def enumerate(self, cases):
        for file, doc in self.docs.items():
            many = isinstance(doc, list)
            for index, row in enumerate(doc if many else [doc]):
                label = "material" if "materials" in file.parts else kind(file, row)
                pos = index if many else None
                for path in paths(row):
                    name = ".".join("[]" if type(x) is int else x for x in path)
                    cases.setdefault(label+"."+name, (self, file, pos, path))
                for op in ("delete", "duplicate"):
                    cases.setdefault(label+"."+op, (self, file, pos, op))

    def renumber(self, doc, file, index, amount, edit):
        # Preserve the location of the start boundary, per-step cursors, decision
        # references and the job high-water mark in every saved breakpoint.
        for seq, row in enumerate(doc, 1):
            row["seq"] = seq
        is_job = len(file.parts) == 1
        field = "p04_seq" if is_job else "p05_seq" if file.name == "activity.jsonl" else "layout_seq"

        def move(obj, key):
            if obj[key] > index:
                obj[key] += amount

        for name in ("start.json", "end.json"):
            boundary = edit(name)
            move(boundary if is_job else boundary["studies"][file.parts[1]], field)
        for frame in edit("trace.jsonl"):
            if is_job or frame["study"]["id"]+"@synthetic" == file.parts[1]:
                move(frame["logs"], field)
        for other in self.docs:
            if is_job and "breakpoints" in other.parts:
                move(edit(other), "events_seq")
            if field == "p05_seq" and other.name == "feedback.jsonl" and other.parts[1] == file.parts[1]:
                for row in edit(other):
                    if "round_id" in row:
                        move(row["round_id"], "decision_seq")

    def change(self, file, index, path, transform):
        changed = {}

        def edit(other):
            if isinstance(other, str):
                other = Path(other)
            if other not in changed:
                changed[other] = deepcopy(self.docs[other])
            return changed[other]

        doc = edit(file)
        if transform:
            transform(doc)
        elif isinstance(path, tuple):
            target = doc if index is None else doc[index]
            for key in path[:-1]:
                target = target[key]
            target[path[-1]] = mutate(target[path[-1]])
        elif index is not None:
            if path == "delete":
                del doc[index]
            else:
                doc.insert(index, deepcopy(doc[index]))
            if file.name in ("activity.jsonl", "events.jsonl"):
                self.renumber(doc, file, index, -1 if path == "delete" else 1, edit)
        elif path == "delete":
            changed[file] = None
        elif file.name == "selection.json":
            changed[file.parent.with_name("duplicate")/file.name] = doc
        elif "requests" in file.parts:
            changed[file.with_name("duplicate.json")] = doc
        elif file.stem.startswith("v") and file.stem[1:].isdigit():
            version = max(int(p.stem[1:]) for p in self.docs if p.parent == file.parent)+1
            changed[file.with_name(f"v{version}.json")] = doc
        else:
            # Single-document boundaries and bindings have exactly one record.
            changed[file] = [doc, doc]

        if file.name == "selection.json" and changed[file] is not None:
            checksum = sha256(encode(doc)).hexdigest()
            for other, entry in self.docs.items():
                if isinstance(entry, dict) and entry.get("selection", {}).get("id") == file.parent.name:
                    edit(other)["selection"]["sha256"] = checksum

        for other, obj in list(changed.items()):
            if "breakpoints" in other.parts and obj is not None and path != ("sha256",):
                obj["sha256"] = sha256(encode({k:v for k,v in obj.items()
                                               if k not in ("sha256", "request_id")})).hexdigest()
            if "requests" in other.parts:
                if obj is not None and path != ("request_sha256",):
                    obj["request_sha256"] = sha256(encode({k:v for k,v in obj.items()
                                                          if k != "request_sha256"})).hexdigest()
                for boundary in ("start.json", "end.json"):
                    refs = edit(boundary)["requests"]
                    if obj is None:
                        refs.pop(str(other))
                    else:
                        refs[str(other)] = sha256(encode(obj)).hexdigest()
        return changed

    def exercise(self, file, index, path, check, transform=None):
        changed = self.change(file, index, path, transform)
        try:
            for name, value in changed.items():
                dest = self.root/name
                if value is None:
                    dest.unlink()
                elif name.suffix == ".jsonl":
                    dest.write_bytes(b"".join(encode(r)+b"\n" for r in value))
                else:
                    dest.parent.mkdir(parents=True, exist_ok=True)
                    dest.write_bytes(encode(value))
            return check(self.root)
        finally:
            for name in changed:
                dest = self.root/name
                if name in self.raw:
                    dest.write_bytes(self.raw[name])
                else:
                    dest.unlink()
                    if name.name == "selection.json":
                        dest.parent.rmdir()


def census(roots, check):
    started = time.monotonic()
    cases = {}
    for root in roots:
        code, output = check(root)
        assert code == 0, output
        Corpus(root).enumerate(cases)
    survivors = set()
    for name, (corpus, file, index, path) in cases.items():
        code, output = corpus.exercise(file, index, path, check)
        if code == 0:
            survivors.add(name)
        elif code != 1 or "FAIL " not in output:
            raise AssertionError((name, code, output))
    for root in roots:
        code, output = check(root)
        assert code == 0, output
    elapsed = time.monotonic()-started
    print(f"  census {len(cases)}/{len(cases)}, rejected {len(cases)-len(survivors)}, "
          f"survived {len(survivors)}, {elapsed:.3f}s", file=sys.stderr)
    if survivors != ALLOWED.keys():
        raise AssertionError(f"unexpected {sorted(survivors-ALLOWED.keys())}, stale {sorted(ALLOWED.keys()-survivors)}")
