"""Field-level mutation census for synthetic traces and a real run in test_layout."""
from copy import deepcopy
from hashlib import sha256
import json
from pathlib import Path
import subprocess
import sys
import time


# Keys are source.record.role.path. Expand only these named sources and roles.
ALLOWED = {}


def allow(sources, path, reason):
    for source in sources.split():
        ALLOWED[source+"."+path] = reason


for path, reason in {
    "activity.open_study.delete": "合法歷史不固定開啟次數。",
    "activity.open_study.request_id": "開啟請求號仍唯一。",
    "activity.view.last.request_id": "瀏覽請求號仍唯一，最終位置不變。",
    "activity.discuss_draft.request_id": "草稿事件號仍唯一，版本不變。",
    "activity.discuss_read.last.request_id": "閱讀事件號仍唯一，發言不變。",
    "activity.discuss_send.pos.filters": "建立時的篩選僅由事件記錄，後續版本另存。",
    "breakpoint.discuss_send.request_id": "建立版請求號仍唯一，版本引用不變。",
    "breakpoint.discuss_draft.request_id": "草稿版請求號仍唯一，版本引用不變。",
    "job.task.data.by": "建立者署名未指定，任務歸屬另核。",
    "selection.note": "備註為自由文字。",
    "settings.researcher.request_id": "研究者請求號仍唯一，設定不變。",
    "trace.context.ctx_seq": "首筆加一後仍不遞減。",
}.items():
    allow("V332 V334 history", path, reason)

allow("V332 history", "events.env_changed.request_id", "環境事件號仍唯一，環境鍵不變。")
allow("V332 history", "events.fit.request_id", "適配事件號仍唯一，適配結果不變。")
allow("V332 history", "events.handoff.request_id", "交接事件號仍唯一，交接狀態不變。")
allow("V332 history", "events.window.request_id", "窗口事件號仍唯一，幾何不變。")
allow("V334 history", "activity.decide.request_id", "決策請求號仍唯一，輪次取序號。")
allow("V334 history", "activity.decide.ref", "決策識別仍安全，沒有獨立決策封存。")
allow("V334", "activity.view.new.request_id", "新瀏覽請求號仍唯一，位置不變。")
allow("V334", "events.feedback.request_id", "回饋事件號仍唯一，配對取建議號。")
allow("V334", "events.suggested.request_id", "建議事件號仍唯一，建議號不變。")
allow("V334", "feedback.shown.new.reason", "新建議理由可自由表述，仍非空。")
allow("V334", "feedback.shown.preset.reason", "預置理由可自由表述，仍非空。")
allow("V334", "settings.study.request_id", "研究請求號仍唯一，覆蓋條件不變。")

allow("history", "activity.cursor.request_id", "游標活動號仍唯一，對應版本不變。")
allow("history", "activity.cursor.pos.filters", "游標可改篩選，該版只有事件記錄篩選。")
allow("history", "breakpoint.cursor.request_id", "游標版請求號仍唯一，沒有重送。")
allow("history", "feedback.shown.history.reason", "歷史理由可自由表述，仍非空。")
allow("history", "feedback.response.history.delete", "非預置顯示可無終態，刪除後不計接受。")
for role in ("earlier1", "earlier2"):
    prefix = "activity.discuss_read."+role+"."
    allow("history", prefix+"request_id", "重讀請求號仍唯一。")
    allow("history", prefix+"delete", "其後仍有相同發言的有效閱讀。")
    allow("history", prefix+"pos.discussion.end", "舊句內範圍仍有序，最後閱讀未改。")
    allow("history", prefix+"pos.discussion.scroll.offset", "舊捲動量非負，最後閱讀未改。")
allow("history", "activity.discuss_read.last.delete", "前一次重讀保留相同發言、位置和捲動量。")
for role in ("source", "earlier"):
    prefix = "activity.view."+role+"."
    allow("history", prefix+"request_id", "歷史瀏覽請求號仍唯一。")
    allow("history", prefix+"pos.depth", "舊展開程度仍在 0 至 4。")
    allow("history", prefix+"pos.filters", "歷史篩選沒有其他副本，不改變閱讀對象。")
    allow("history", prefix+"pos.selection.pieces.[].start", "起點仍在同一條評論的有效範圍內。")
    for field in ("x", "y", "zoom"):
        allow("history", prefix+"pos.viewport."+field, "舊視野仍有效，最終畫布另核。")
allow("history", "activity.view.earlier.pos.selection.pieces.[].end", "終點仍在評論內。")
allow("history", "activity.view.earlier.pos.table.scroll.[]", "表格舊捲動量仍非負。")
allow("history", "activity.view.earlier.delete", "保留相同的最後畫布位置。")
allow("history", "activity.view.last.delete", "前一筆畫布瀏覽具有相同位置。")
for event in ("abandoned", "resolved"):
    prefix = "job."+event+".unbound.data.resolution."
    allow("history", prefix+"accept_risk", "已有獨立處置依據，不依賴風險確認。")
    allow("history", prefix+"exit_evidence", "處置仍有退出說明或查無操作的證據。")
    allow("history", prefix+"artifact", "處置可另附產物，無對應外部產物清冊。")
    allow("history", prefix+"provider_id", "沒有用量結算，提供者識別無獨立引用。")
    allow("history", prefix+"reason", "有處置依據時可另附原因。")
allow("history", "job.resolved.unbound.data.resolution.not_found", "非 Yuki 的成功處置以退出證據為準。")
for event in ("abandoned", "resolved", "exited"):
    allow("history", "job."+event+".unbound.delete", "未綁定歷史可在上一狀態停止，後續無終態引用。")

allow("run", "host.os", "系統名稱只有運行時自述。")
allow("run", "host.arch", "處理器架構沒有第二份記錄。")
allow("run", "host.ariadne", "建置描述不能用核對機的執行檔還原。")
allow("run", "root", "源目錄可搬移，封存只保留當時路徑。")
for name in ("LANG", "LC_ALL", "PATH", "PYTHONPATH", "R_LIBS", "R_LIBS_USER"):
    allow("run", "environment."+name, "環境變數為執行時字串，探測輸出不記錄該值。")
allow("run", "env_probes.[].duration_ms", "探測耗時仍非負，無獨立計時。")
allow("run", "steps.[].duration_ms", "步驟耗時仍涵蓋階段，無獨立計時。")
allow("run", "steps.[].stages.[].duration_ms", "階段耗時仍在步驟耗時內，無獨立計時。")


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
        bound = set(self.docs[Path("bindings.json")]["ids"].values())
        for file, doc in self.docs.items():
            many = isinstance(doc, list)
            for index, row in enumerate(doc if many else [doc]):
                label = "material" if "materials" in file.parts else kind(file, row)
                if label == "activity.discuss_read":
                    reads = [i for i,r in enumerate(doc) if r["type"] == "discuss_read"]
                    label += ".last" if index == reads[-1] else ".earlier"+str(reads.index(index)+1)
                if label == "activity.view":
                    edge = self.docs[Path("start.json")]["studies"][file.parts[1]]
                    if index >= edge["p05_seq"]:
                        label += ".new"
                    elif row["pos"]["place"]["object"]["kind"] == "record":
                        label += ".source"
                    elif any(r["type"] == "view" for r in doc[index+1:edge["p05_seq"]]):
                        label += ".earlier"
                    else:
                        label += ".last"
                if label == "breakpoint":
                    events = self.docs[Path("sessions")/file.parts[1]/"activity.jsonl"]
                    version = int(file.stem[1:])
                    saved = next(e["type"] for e in events if e.get("pos", {}).get("version") == version)
                    label += "."+saved
                if label.startswith("feedback."):
                    sid = row["suggestion_id"]
                    label += ".preset" if sid == "prior" else ".new" if sid in bound else ".history"
                if label.startswith("job.") and row["job_id"]:
                    label += ".bound" if row["job_id"] in bound else ".unbound"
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


def run_cases(folder, cli, check):
    """Change metadata, never repair the field under test from another snapshot."""
    path = folder/"run.json"
    report = folder/"comparison.json"
    ledger = folder.parent/"RECEIPTS.jsonl"
    originals = {p:p.read_bytes() for p in (path, report, ledger)}
    record = json.loads(originals[path])
    prior = json.loads(originals[report])
    cases = {}
    for location in paths(record):
        key = ["[]" if type(x) is int else x for x in location]
        if key[:2] == ["files", "[]"]:
            key[1] = record["files"][location[1]]["role"]
        cases.setdefault("run."+".".join(key), location)
    cases.update({"run.delete":None, "run.duplicate":()})
    for name, location in cases.items():
        try:
            if location is None:
                path.unlink()
            else:
                obj = deepcopy(record)
                if location:
                    target = obj
                    for key in location[:-1]:
                        target = target[key]
                    target[location[-1]] = mutate(target[location[-1]])
                else:
                    obj = [obj, obj]
                raw = encode(obj)
                path.write_bytes(raw)
                digest = sha256(raw).hexdigest()
                entries = [json.loads(line) for line in originals[ledger].splitlines() if line.strip()]
                for item in entries:
                    if item["run_id"] == folder.name:
                        item["run_json_sha256"] = digest
                        if location and location[0] in ("status", "manifest_sha256", "ended_at"):
                            item[location[0]] = obj[location[0]]
                ledger.write_bytes(b"".join(encode(r)+b"\n" for r in entries))
                # Payload files are unchanged, so their inventory hashes already agree.
                # The core can refuse malformed records before emitting a comparison.
                report.unlink()
                result = subprocess.run([cli, "baseline", "compare", folder], capture_output=True, timeout=30)
                if result.returncode:
                    if "回執" in result.stderr.decode() and name not in ("run.derivation", "run.run_id"):
                        raise AssertionError((name, result.stderr))
                    report.write_bytes(encode(dict(prior, run_json_sha256=digest)))
            yield name, check(folder.parent.parent)
        finally:
            for file, data in originals.items():
                file.write_bytes(data)


def census(roots, check, folder, cli, bindings):
    started = time.monotonic()
    survivors = set()
    total = 0
    for source, root in roots.items():
        code, output = check(root)
        assert code == 0, output
        cases = {}
        Corpus(root).enumerate(cases)
        for name, (corpus, file, index, path) in cases.items():
            code, output = corpus.exercise(file, index, path, check)
            if code == 0:
                survivors.add(source+"."+name)
            elif code != 1 or "FAIL " not in output:
                raise AssertionError((source, name, code, output))
        code, output = check(root)
        assert code == 0, output
        total += len(cases)
        print(f"  census {source} {len(cases)}", file=sys.stderr)
    count = 0
    for name, (code, output) in run_cases(folder, cli, bindings):
        count += 1
        if code == 0:
            survivors.add(name)
        elif code != 1 or "FAIL " not in output:
            raise AssertionError((name, code, output))
    code, output = bindings(folder.parent.parent)
    assert code == 0, output
    print(f"  census run {count}", file=sys.stderr)
    total += count
    elapsed = time.monotonic()-started
    print(f"  census {total}/{total}, rejected {total-len(survivors)}, "
          f"survived {len(survivors)}, {elapsed:.3f}s", file=sys.stderr)
    if survivors != ALLOWED.keys():
        raise AssertionError(f"unexpected {sorted(survivors-ALLOWED.keys())}, stale {sorted(ALLOWED.keys()-survivors)}")
