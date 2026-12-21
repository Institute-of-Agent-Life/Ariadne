"""Synthetic semantic mutations. Outer digests never count as semantic detection."""
from copy import deepcopy
import hashlib
import csv
import io
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import check
from contracts import Invalid
from test_acceptance import pending


# Exact paths, including array indices. Reasons apply to the specific mutation only.
ALLOW = {}


def allow(paths, why):
    for path in paths.split():
        assert path not in ALLOW
        ALLOW[path] = why


allow("data/panel.csv.record", "新記錄鍵仍唯一，單位鍵與分析樣本不變")
allow("data/panel.csv.text", "回信文字仍非空，不參與數值編碼")
allow("data/panel.csv.ability", "能力加一後仍獨立且滿秩，響應性方程不用能力")
allow("data/panel.csv.intent", "意願仍有值，只作下游結果，不是估計目標")
allow("data/panel.csv.inside data/panel.csv.outside", "控制值加一未改缺值位置、樣本或秩")
allow("data/products.csv.score model.json.products.lists.reselect.top", "有效設定用 original，未啟用重新選樣")
allow("graph.json.time.intent graph.json.time.scale", "加一仍維持各入邊和出邊的時間順序")
allow("graph.json.items.ability graph.json.items.linear", "加字後題文仍無交集，按鍵的數值關係未變")
allow("graph.json.steps.13.op.time", "能力時點由負一改為零，仍早於響應性及溫暖")
allow("graph.json.steps.15.op.reason graph.json.steps.16.op.reason", "理由仍非空，控制的作用點和發生時間不變")
allow("graph.json.dictionary.scale.definition", "定義仍存在，量表仍未落欄")
allow("graph.json.layout.1.x graph.json.layout.1.y", "第二次移動已撤銷，最終座標由第一次移動決定")
allow("levers.json.gap_exit", "仍是合法非零碼，三個基準都未走缺規格的腳本退出路徑")
allow(" ".join(f"literature.json.sources.s{i}.data_id" for i in range(5,9)),
      "獨立資料改名後仍各自唯一，來源連通分量不變")
allow("literature.json.corrections.0.reason literature.json.corrections.1.reason",
      "理由仍非空，變更依段落與來源核實")
allow("literature.json.interview.refutes", "加字後仍是全稱命題，未聲稱發生率")
allow("literature.json.interview.inference_scope", "限制說明仍非空，沒有新增比例統計")
allow("sources/s1.pdf.1 sources/s1.pdf.2", "預印本這兩行本來就與正式版相異，未用於更正核對")
allow("sources/s3.txt.0", "此篇只有來源關係，沒有被引用的文字")
allow("sources/s5.html.0 sources/s6.txt.0 sources/s8.txt.0", "改動未引用的首段，段號不變")
allow("sources/s5.html.1 sources/s6.txt.1 sources/s8.txt.1", "加字位於引文右界以外，所引文字與位置不變")
allow("sources/s5.html.2", "表格左上角標題不在被引列名或欄名內")
allow("sources/s5.html.6", "另一列改名後仍與被引列異名同值")
allow("story.json.starts.question.original story.json.starts.phenomenon.original",
      "原話仍非空，未填欄位與起點資格不變")
allow("story.json.direction.scene story.json.direction.falsifiers.0 story.json.direction.stop_when",
      "說明仍非空，未新增可測欄或證據")
allow("story.json.direction.explanations.0 story.json.direction.explanations.1",
      "兩個解釋仍不同，對應預測未變")
allow(" ".join(f"story.json.searches.{i}.id" for i in (0,1,3,4,5)),
      "請求號仍唯一，這些請求沒有核實回執引用")
allow("story.json.searches.1.discipline", "加字後仍屬未授權學科")
allow("story.json.searches.5.library", "加字後仍屬未授權資料庫")
allow("story.json.searches.4.query", "合成服務仍回空集合，沒有失聯核實要配對")
for prefix in ("draft.factors.0","draft_edits.0"):
    allow(" ".join(f"story.json.{prefix}.levels.{i}.operation" for i in range(2)),
          "操作說明仍非空，操縱水平與節點未變")
allow("story.json.draft.planned_contrasts.0.id", "測得時的對照仍可估，未涉及缺組")
for prefix,n in (("draft",1),("draft_edits.0",3)):

    allow(" ".join(f"story.json.{prefix}.planned_contrasts.{i}.failure" for i in range(n)),
          "失敗判據仍有文字，元素和權重未變")
allow("story.json.draft.rule.text", "規則文字仍非空，制定順序及判斷依據不變")


def changes(value, path=()):
    if isinstance(value, dict) and value:
        for k,v in value.items():
            yield from changes(v,path+(k,))
        return
    if isinstance(value, list):
        for i,v in enumerate(value):
            yield from changes(v,path+(i,))
        altered = value[:-1] if value else ["added"]
    elif isinstance(value, dict):
        altered = {"added":1}
    elif type(value) is bool:
        altered = not value
    elif value is None:
        altered = {
            "blank":6, "measure":"scale", "corrected":{"text":"修訂"}, "reply":"2026-10-01T12:01:00Z",
            "groups":2, "weights":"weight", "cluster":"person", "n":312, "legacy":"reduced",
            "target":"speed-resp", "gap":{"missing_terms":["trust"],"extra_terms":[]},
            "image":"reference/estimate.png", "values":{"estimate":1,"se":1,"n":34},
        }.get(path[-1],"observed")
    elif isinstance(value, str):
        altered = value+"x"
    else:
        altered = value+1
    yield path,altered


def variants(obj):
    for path,new in changes(obj):
        parent = obj
        for k in path[:-1]:
            parent = parent[k]
        old = parent[path[-1]]
        assert old != new
        parent[path[-1]] = new
        try:
            yield path
        finally:
            parent[path[-1]] = old


def encoded(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def payloads(p):
    raw = p.read_bytes()
    if p.suffix==".json":
        obj = json.loads(raw)
        for path in variants(obj):
            integrity = path[-1] in ("sha256","passage_sha256","digest") or "file_sha256" in path
            if path[0] in ("spec","extract","target","tolerance") and "confirmation" in obj:
                change = dict(obj,confirmation=dict(obj["confirmation"],digest=check.canonical(
                    {k:obj[k] for k in ("spec","extract","target","tolerance")})))
            else:
                change = obj
            yield ".".join(map(str,path)), encoded(change), integrity
    elif p.suffix==".csv":
        rows = list(csv.reader(io.StringIO(raw.decode())))
        for i,k in enumerate(rows[0]):
            # Sample both a present and a missing value when possible.
            for empty in (False,True):
                row = next((r for r in rows[1:] if bool(r[i])!=empty),None)
                if row is None:
                    continue
                old = row[i]
                row[i] = "1" if empty else str(int(old)+1) if old.lstrip("-").isdigit() else old+"x"
                out = io.StringIO()
                csv.writer(out,lineterminator="\n").writerows(rows)
                yield k+(".empty" if empty else ""),out.getvalue().encode(),False
                row[i] = old
    elif p.suffix==".pdf":
        # Preserve xref offsets and stream lengths when changing a text operand.
        for i,m in enumerate(re.finditer(rb"\(([^()]*)\) Tj",raw)):
            yield str(i),raw[:m.end(1)-1]+b"x"+raw[m.end(1):],False
        if b"/Scan Do" in raw:
            yield "image",raw.replace(b"/Scan Do",b"/Gone Do"),False
    elif p.suffix==".html":
        for i,m in enumerate(re.finditer(rb"<(?:p|th|td)>([^<]+)",raw)):
            yield str(i),raw[:m.end()]+b"x"+raw[m.end():],False
    elif p.parent.name=="reference":
        for i,m in enumerate(re.finditer(rb"\S+",raw)):
            word = m[0]
            new = str(float(word)+1).encode() if word[:1].isdigit() else word+b"x"
            yield str(i),raw[:m.start()]+new+raw[m.end():],False
    else:
        for i,m in enumerate(re.finditer(rb"[^\n]+",raw)):
            yield str(i),raw[:m.end()]+b"x"+raw[m.end():],False


class Census(unittest.TestCase):
    def test_census(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = shutil.copytree(ROOT,Path(tmp.name)/"examples/p10-literature",
                               ignore=shutil.ignore_patterns("._*", "__pycache__"))
        gate = runpy.run_path(str(root/"acceptance/check.py"))["check"]
        gate.__globals__["REPO"] = ROOT.parents[1]
        gate()
        plan = json.loads((root/"acceptance/scope.json").read_bytes())
        (root/"acceptance/p10.json").write_bytes(encoded(pending(plan)))
        gate()
        # Pinned scope and ledger integrity are separate from semantic mutations.
        for ledger in ("scope.json","p10.json"):
            path = root/"acceptance"/ledger
            original = path.read_bytes()
            obj = json.loads(original)
            for field in variants(obj):
                path.write_bytes(encoded(obj))
                with self.assertRaises(ValueError,msg=(ledger,field)):
                    gate()
            path.write_bytes(original)
            gate()
        clean = check.documents(root)
        baseline = check.compute(root,clean)
        expected = check.read(root/"expected.json")
        count = 0
        for path in variants(expected):
            with self.assertRaises(Invalid,msg=str(path)):
                check.equal(baseline,expected,"expected.json")
            count += 1
        print("answer leaves/lists",count,flush=True)
        files = sorted([p for p in root.glob("[a-z]*.json") if p.name!="expected.json"]+
                       [p for folder in ("sources","data","reference") for p in (root/folder).glob("[a-z]*.*")])
        cases = [(p,k,raw,integrity) for p in files for k,raw,integrity in payloads(p)]
        self.assertEqual(set(files),{p for p,_,_,_ in cases})
        saved = {p:p.read_bytes() for p in files}
        counts = {p:[0]*6 for p in files}
        integrity_count = 0
        survivors,errors,used = [],[],set()
        semantic = [i for i,case in enumerate(cases) if not case[-1]]
        sample = {semantic[len(semantic)*i//30] for i in range(30)}
        for i,(path,key,new,integrity) in enumerate(cases):
            label = str(path.relative_to(root))+"."+key
            self.assertNotEqual(saved[path],new,label)
            data = clean.copy()
            dirty = {}
            if path.parent==root:
                data[path.stem] = json.loads(new)
            # Only files consumed as bytes by derive need to be materialized.
            name = path.relative_to(root).as_posix()
            for k,m in clean.items():
                if k.endswith(".manifest"):
                    for n,f in enumerate(m["files"]):
                        if f["path"]==name:
                            copy = data[k] = deepcopy(m)
                            digest = hashlib.sha256(new).hexdigest()
                            copy["files"][n]["sha256"] = copy["reference"]["file_sha256"][name] = digest
                            dirty[root/(k+".json")] = copy
            materialized = bool(dirty) or path.parent!=root or i in sample
            if materialized:
                path.write_bytes(new)
            if name=="data/panel.csv":
                graph = data["graph"] = deepcopy(data["graph"])
                for binding in graph["measurements"].values():
                    binding["file_sha256"] = check.sha(path)
                dirty[root/"graph.json"] = graph
            if path.parent.name=="sources":
                library = data["literature"] = deepcopy(data["literature"])
                library["sources"][path.stem]["sha256"] = check.sha(path)
                if path.stem=="s2":
                    scale = library["quotes"]["scale"]
                    line = path.read_text().splitlines()[scale["paragraph"]-1]
                    library["corrections"][1]["passage_sha256"] = hashlib.sha256(line.encode()).hexdigest()
                dirty[root/"literature.json"] = library
            count = counts[path]
            reason = ""
            try:
                result = check.derive(root,data)
            except Invalid as exc:
                reason = str(exc)
            except Exception as exc:
                count[0] += 1
                count[5] += 1
                errors.append(label+" "+repr(exc))
                continue
            finally:
                if materialized:
                    path.write_bytes(saved[path])
            if integrity:
                integrity_count += 1
                self.assertTrue(reason,label)
            else:
                count[0] += 1
                if reason:
                    if "sha256" in reason or reason.endswith(" confirmation"):
                        errors.append(label+" outer "+reason)
                    count[1] += 1
                elif baseline!=result:
                    count[2] += 1
                    reason = "expected.json"
                elif label in ALLOW:
                    count[3] += 1
                    used.add(label)
                else:
                    count[4] += 1
                    survivors.append(label)
            if i in sample:
                path.write_bytes(new)
                for f,obj in dirty.items():
                    f.write_bytes(encoded(obj))
                proc = subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                self.assertEqual(proc.returncode,int(bool(reason)),label+proc.stderr)
                self.assertIn(reason,proc.stderr,label)
                path.write_bytes(saved[path])
                for f in dirty:
                    f.write_bytes(saved[f])
        print("檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
        for path,count in counts.items():
            print(path.relative_to(root), *count)
        print("合計", *map(sum,zip(*counts.values())), "integrity",integrity_count,
              "subprocess",len(sample),flush=True)
        self.assertEqual(len(sample),30)
        check.compute(root,check.documents(root))
        if errors or survivors:
            self.fail("\n".join(errors+survivors))
        self.assertEqual(set(ALLOW),used)


if __name__=="__main__":
    unittest.main()
