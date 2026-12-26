"""Synthetic semantic census. Mutate sources in memory, plus thirty CLI replays."""
from collections import defaultdict
from concurrent.futures import ThreadPoolExecutor
import csv
import io
import json
import os
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest


def cpu():
    """Seconds of processor time, children included. The clock on the wall also counts what else the machine does."""
    return sum(os.times()[:4])


ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0,str(ROOT))
import check
from contracts import Invalid,canonical,digest,equal,parse
from test_acceptance import pending

ALLOW = {}

# Only these exact mutations can leave the derived result unchanged. A change
# in either direction requires review. No regular expressions or path globs.
UNUSED = {}


def unchanged(file,reason,paths):
    for path in paths.split():
        key = file+".json."+path
        if key in UNUSED:
            raise ValueError(key)
        UNUSED[key]=reason


unchanged("operations","先以錯誤、不可重現或吸收終止，未執行變化分解。",
          "inflated.variation inflated_legacy.variation mismatch.variation absorbed.variation "
          "broken_map.variation swapped.variation weighted.variation script_failed.variation")
unchanged("operations","樣本名改後仍與宣告不同。","mismatch.sample")
unchanged("operations","映射、權重或腳本狀態優先於樣本比較。",
          "broken_map.sample swapped.sample weighted.sample script_failed.sample")
unchanged("operations","被吸收項沒有標準誤可放大。","absorbed.scale")
unchanged("operations","替換目的仍屬另一單位，錯鍵仍為 r1。","broken_map.record.0.1")
unchanged("dispatch","增加用量後仍超額。","request.amount")
unchanged("dispatch","改成異步驟後仍引用舊預覽。","notices.2.same_step")
unchanged("story","這些識別沒有下游引用，改名不改群組、循環或合併路徑。",
          "nodes.9.id nodes.10.id nodes.19.id nodes.29.id nodes.39.id")
unchanged("story","新增跨組單親邊不在合併節點的祖先路徑上，也未形成環。",
          "nodes.10.parent nodes.20.parent nodes.30.parent")
unchanged("story","否決理由改字後仍非空。","rejections.n2")
unchanged("story","未能合併的通知只計入來源不明總數。","notifications.1 notifications.2 notifications.3")
unchanged("story","較小的游標加一後仍未超過同來源最大值。",
          "progress.0.datasets/d2/events.jsonl progress.1.datasets/d1/events.jsonl "
          "progress.0.jobs/n0/events.jsonl progress.0.jobs/n4/events.jsonl")
unchanged("story","序號增加後仍大於該工作已見進度。","away.completions.n4.seq")
unchanged("story","少一次心跳後仍無實質進展。","signals")
unchanged("tables","時期仍矛盾，其他條件無法提升狀態。",
          "columns.different_period.spec columns.different_period.sample_period.0 "
          "columns.different_period.sample_period.1 "
          "columns.different_period.script columns.different_period.source columns.different_period.confirmed")
unchanged("tables","仍有腳本缺口、樣本數不符或人工轉錄，僅確認無法復現。",
          "columns.no_script.confirmed columns.wrong_n.confirmed columns.image.confirmed")
unchanged("access","到期時只列受影響路徑，續期後該來源不在刪除集合。",
          "log.0.keep_original log.0.keep_derived")
unchanged("access","說明文字不改變授權主體或效力。","log.0.basis log.1.reason log.2.reason log.4.basis")
unchanged("access","這一筆已由 restore 結清。","log.1.keep_original log.1.keep_derived log.1.keep_citation")
unchanged("access","改為結清另一筆同批次同政策的撤權，仍餘一筆。","log.3.settles")
unchanged("access","續期權限在觀測截止時仍有效。","log.4.keep_original log.4.keep_derived log.4.keep_citation log.4.expires_at")
unchanged("access","未刪路徑改字後仍無新增的同內容檔案。",
          "files.1.content files.8.content files.9.content files.10.content")
unchanged("access","只有單一來源，無混合來源的分類。",
          "files.2.mixed files.3.mixed files.4.mixed files.5.mixed files.6.mixed "
          "files.7.mixed files.8.mixed files.10.mixed files.11.mixed")
unchanged("access","替換內容仍異於原件。","replacements.visible")
for case,indices in {"middle":"123","all":"123","ends":"1","zero":"123","missing":"12",
                     "conflict":"1234","constrained":"12","period":"123","neutral":"123"}.items():
    for i in indices:
        unchanged("coverage","非基準觀測改名後仍唯一，配對依據是槓桿值。",
                  f"cases.{case}.observations.{i}.run")
for case,indices in {"middle":"023","all":"0123","ends":"01","zero":"023","missing":"012",
                     "conflict":"034","constrained":"012","period":"023"}.items():
    for i in indices:
        unchanged("coverage","正值加一不跨零，且未提高所有並列最小值。",
                  f"cases.{case}.observations.{i}.estimate")
unchanged("coverage","改值後同一設定仍有兩個不同結果。",
          "cases.conflict.observations.1.estimate cases.conflict.observations.2.estimate")
unchanged("coverage","該觀測的時期仍然不符，未納入統計。",
          "cases.period.observations.1.estimate cases.period.observations.1.se "
          "cases.period.observations.1.period.0 cases.period.observations.1.period.1")



def mutations(obj,path=()):
    if isinstance(obj,dict) and obj:
        for k,v in obj.items():
            yield from mutations(v,path+(k,))
        return
    if isinstance(obj,list):
        for i,v in enumerate(obj):
            yield from mutations(v,path+(i,))
        new = obj[:-1] if obj else ["extra"]
    elif isinstance(obj,dict):
        new = {"x":1}
    elif type(obj) is bool:
        new = not obj
    elif obj is None:
        new = {"weights":"wt","parent":"n3","ruling":"keep","expires_at":"2025-07-01T13:00:00Z",
               "script":"estimate.py","values":{"estimate":1,"se":1,"n":3},"estimate":1}.get(path[-1],"other")
    elif isinstance(obj,str):
        new = obj+"x"
    else:
        new = obj+1
    yield path,new


def variants(obj):
    for path,replacement in mutations(obj):
        container = obj
        for k in path[:-1]:
            container = container[k]
        key = path[-1]
        previous = container[key]
        container[key]=replacement
        try:
            yield path
        finally:
            container[key]=previous


def encode(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def changes(name,raw):
    if name.endswith((".json",".jsonl")):
        lines = name.endswith(".jsonl")
        obj = dict(rows=[parse(row,name) for row in raw.splitlines()]) if lines else parse(raw,name)
        for path in variants(obj):
            integrity = path[-1] in ("sha256","digest","coverage_sha256","captures_sha256","binding_sha256") or "file_sha256" in path
            if isinstance(path[-1],str) and path[-1].endswith("_sha256"):
                integrity = True
            value = obj
            if name=="coverage.json" and path[:1]==("cases",) and path[2:4]==("observations",0) and path[4]!="base":
                groups = obj["cases"].copy()
                group = groups[path[1]]
                first = group["observations"][0]
                base = dict(run=first["run"],sha256=canonical({k:v for k,v in first.items() if k!="base"}))
                rows = [dict(row,base=base) for row in group["observations"]]
                groups[path[1]] = dict(group,base=base,observations=rows)
                value = dict(obj,cases=groups)
            if name.endswith("/manifest.json") and path[0] in ("spec","extract","target","tolerance"):
                sha = canonical({k:obj[k] for k in ("spec","extract","target","tolerance")})
                value = dict(obj,confirmation=dict(obj["confirmation"],digest=sha))
            if lines:
                body = b"".join(json.dumps(v,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode()+b"\n"
                                for v in value["rows"])
            elif name=="coverage.json" or name.startswith("models/"):
                # These mutations are semantic. Rebind any manifest hashes in refresh.
                body = json.dumps(value,ensure_ascii=False).encode()
            else:
                body = encode(value)
            yield ".".join(map(str,path)),body,integrity
    elif name.endswith(".csv") and not name.endswith("/old.csv"):
        rows = list(csv.reader(io.StringIO(raw.decode())))
        for col,field in enumerate(rows[0]):
            for blank in (False,True):
                row = next((r for r in rows[1:] if (not r[col])==blank),None)
                if row is None:
                    continue
                value = row[col]
                row[col] = "1" if not value else str(int(value)+1) if value.isdigit() else value+"x"
                out = io.StringIO()
                csv.writer(out,lineterminator="\n").writerows(rows)
                yield field+(".blank" if blank else ""),out.getvalue().encode(),False
                row[col] = value
    elif name.endswith(".pbm"):
        for i,line in enumerate(raw.splitlines(keepends=True)):
            lines = raw.splitlines(keepends=True)
            lines[i] = line.rstrip()+b"1\n"
            yield str(i),b"".join(lines),False
    else:
        for i,m in enumerate(re.finditer(rb"[^\s,]+",raw)):
            val = m[0]
            changed = str(int(val)+1).encode() if val.isdigit() else val+b"x"
            yield str(i),raw[:m.start()]+changed+raw[m.end():],False


def refresh(sources,name,raw):
    dirty = {name:raw}
    if name.startswith(("models/","legacy/")):
        folder,file = name.split("/",1) if name.startswith("legacy/") else name.rsplit("/",1)
        manifest = folder+"/manifest.json"
        m = json.loads(sources[manifest])
        for entry in m["files"]:
            if entry["path"]==file:
                entry["sha256"] = m["reference"]["file_sha256"][file] = digest(raw)
                dirty[manifest] = encode(m)
    if name.startswith("sources/"):
        # Rebind hashes in dependency order, including the prior batch and the journal.
        for key in ("may.batch.json","june.batch.json","log.jsonl","sealed.round.json","argument.round.json",
                    "decided.round.json","deadline.notification.json","conflict.notification.json"):
            file = "sources/"+key
            if file==name:
                continue
            body = sources[file]
            for changed,payload in dirty.items():
                if changed.endswith(".coverage.json") and not file.startswith(changed.split(".")[0]+"."):
                    continue
                body = body.replace(digest(sources[changed]).encode(),digest(payload).encode())
            if body!=sources[file]:
                dirty[file] = body
    return dirty


def wrong_types(doc):
    # Include the document root, intermediate containers and list positions.
    holder=[doc]
    def visit(parent,key,path):
        old=parent[key]
        for value in (["x"],None):
            if old==value:
                continue  # An identical value is not a mutation.
            parent[key]=value
            try:
                yield path,holder[0]
            finally:
                parent[key]=old
        if type(old) in (dict,list):
            for k in old if isinstance(old,dict) else range(len(old)):
                yield from visit(old,k,path+"."+str(k))
    yield from visit(holder,0,"")


class Census(unittest.TestCase):
    def test_type_census(self):
        import contracts as c
        from test_acceptance import module
        gate=module(ROOT/"acceptance/check.py")
        clean,skip=check.documents(ROOT)
        totals=defaultdict(lambda:[0]*6)
        errors=[]
        def exercise(name,obj,verify):
            counts=totals[name]
            verify(obj)
            for path,new in wrong_types(obj):
                counts[0]+=1
                try:
                    verify(new)
                except (Invalid,ValueError) as exc:
                    if not str(exc) or (not isinstance(exc,Invalid) and not name.startswith("acceptance/")):
                        counts[5]+=1
                        errors.append((name+path,repr(exc)))
                    else:
                        counts[1]+=1
                except Exception as exc:
                    counts[5]+=1
                    errors.append((name+path,repr(exc)))
                else:
                    counts[4]+=1
                    errors.append((name+path,"survived"))
        for name,raw in sorted(clean.items()):
            if name.endswith(".csv"):
                # Parsed CSV cells are strings, including empty cells. Exercise every row.
                for row in c.csv_rows(raw,name):
                    exercise(name,row,lambda r:c.shape(r,dict.fromkeys(row,"text"),name))
                continue
            if not name.endswith((".json",".jsonl")):
                continue
            lines=name.endswith(".jsonl")
            obj=[parse(r,name) for r in raw.splitlines()] if lines else parse(raw,name)
            def verify(doc):
                if name.startswith("models/"):
                    case=name.split("/")[1]
                    prefix="models/"+case+"/"
                    c.shape(doc,c.MODEL_DOCS[name.split("/")[-1]],name)
                    data=refresh(clean,name,encode(doc))
                    entries=tuple(sorted((k[len(prefix):],data.get(k,v)) for k,v in clean.items() if k.startswith(prefix)))
                    check.case_result(case,entries)
                    return
                if lines:
                    c.shape(doc,[dict,1],name)
                    payload=b"".join(json.dumps(r,ensure_ascii=False).encode()+b"\n" for r in doc)
                else:
                    payload=json.dumps(doc,ensure_ascii=False).encode()
                check.compute(dict(clean,**refresh(clean,name,payload)),skip)
            exercise(name,obj,verify)
        scope=gate.load(ROOT/"acceptance/scope.json")
        ledger=pending(scope)
        exercise("acceptance/scope.json",scope,gate.validate_scope)
        exercise("acceptance/s01.json",ledger,lambda d:gate.validate_ledger(scope,d))
        report=[dict(t,status="passed") for t in gate.load(ROOT/"acceptance/python.json")]
        exercise("acceptance/results/python.json",report,lambda r:list(gate.python_rows(r)))
        print("型別 檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
        for name,counts in sorted(totals.items()):
            print(name,*counts)
        print("型別合計",*map(sum,zip(*totals.values())))
        self.assertFalse(errors,str(errors[:30]))

    def test_semantic_census(self):
        start = cpu()
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT,Path(tmp)/"examples/s01-details",symlinks=True,
                                   ignore=shutil.ignore_patterns("._*","__pycache__"))
            clean,skipped = check.documents(root)
            baseline = check.compute(clean,skipped)
            answer = json.loads((root/"expected.json").read_bytes())
            equal(answer,baseline,"expected.json")
            count = 0
            for path in variants(answer):
                with self.assertRaises(Invalid,msg=str(path)):
                    equal(answer,baseline,"expected.json")
                count+=1
            print("expected.json mutations",count,flush=True)
            cases = [(name,key,new,integrity) for name,raw in sorted(clean.items())
                     if not name.endswith(".py") for key,new,integrity in changes(name,raw)]
            indices = [i for i,case in enumerate(cases) if not case[-1]]
            samples = {indices[i*len(indices)//30] for i in range(30)}
            self.assertEqual(len(samples),30)
            # Each worker has an isolated copy. Restore all references before the
            # next mutation and launch a fresh interpreter for every replay.
            def replay(slot):
                folder = shutil.copytree(root,Path(tmp)/str(slot),symlinks=True)
                results = {}
                for i in sorted(samples)[slot::3]:
                    name,_,raw,_ = cases[i]
                    dirty = refresh(clean,name,raw)
                    for file,body in dirty.items():
                        (folder/file).write_bytes(body)
                    results[i] = subprocess.run([sys.executable,"-I",folder/"check.py"],
                                                capture_output=True,text=True)
                    for file in dirty:
                        (folder/file).write_bytes(clean[file])
                return results

            with ThreadPoolExecutor(max_workers=3) as pool:
                replays = [pool.submit(replay,i) for i in range(3)]
                reasons = {}
                totals = defaultdict(lambda:[0]*6)
                errors,used,bindings = [],set(),0
                for i,(name,key,raw,integrity) in enumerate(cases):
                    dirty = refresh(clean,name,raw)
                    data = dict(clean,**dirty)
                    label = name+"."+key
                    self.assertNotEqual(clean[name],raw,label)
                    reason = ""
                    counts = totals[name]
                    try:
                        if name.startswith("models/"):
                            case = name.split("/")[1]
                            prefix = "models/"+case+"/"
                            entries = tuple(sorted((k[len(prefix):],v) for k,v in data.items() if k.startswith(prefix)))
                            result,flow = check.fit_result(case,entries,json.dumps(check.premises.intervention(case),sort_keys=True))
                            changed = result!=baseline["models"][case] or (case=="base" and flow!=baseline["flow"])
                        else:
                            changed = check.compute(data,skipped)!=baseline
                    except Invalid as exc:
                        reason = str(exc)
                        if not integrity and ("sha256" in reason or ".confirmation.digest" in reason or ":" not in reason):
                            errors.append(label+" outer "+reason)
                    except Exception as exc:
                        counts[0]+=1
                        counts[5]+=1
                        errors.append(label+" "+repr(exc))
                        continue
                    if integrity:
                        self.assertTrue(reason,label)
                        bindings+=1
                        continue
                    counts[0]+=1
                    if reason:
                        counts[1]+=1
                    elif changed:
                        counts[2]+=1
                        reason="expected.json"
                    elif label in ALLOW:
                        used.add(label)
                        counts[3]+=1
                    else:
                        counts[4]+=1
                        errors.append(label+" survived")
                    if i in samples:
                        reasons[i] = (label,reason)
                for future in replays:
                    for i,proc in future.result().items():
                        label,reason = reasons.pop(i)
                        self.assertEqual(proc.returncode,int(bool(reason)),label+proc.stderr)
                        self.assertIn(reason,proc.stderr,label)
                self.assertFalse(reasons)
            print("檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
            for name,counts in sorted(totals.items()):
                print(name,*counts)
            print("合計",*map(sum,zip(*totals.values())),"integrity",bindings,"subprocess",len(samples),flush=True)
            self.assertEqual(set(ALLOW),used)
            self.assertFalse(errors,"\n".join(errors[:50]))
            self.assertLess(cpu()-start,60)

    def test_without_premises(self):
        """Run every script field through the derivation, bypassing the fixed examples."""
        import scenarios
        import model_check
        import inventory
        from test_revision import model
        raw,skipped = check.documents(ROOT)
        registry = "sources/archives.json"
        scripts = {n:parse(raw[n],n) for n in raw if ("/" not in n or n==registry) and n.endswith(".json")}
        src = {k[8:]:v for k,v in raw.items() if k.startswith("sources/")}
        obligations = scenarios.source_items(src)
        pending_record = parse(src["pending.json"],"pending.json")
        files = {k[8:]:v for k,v in raw.items() if k.startswith("project/") and not k.startswith("project/secrets/")}
        args = {key:model(key)[:3] for key in scripts["operations.json"]}
        base = args["base"][0]
        fit = dict(model_check.derive(*args["base"],scripts["operations.json"]["base"])[0],n=len(base["keys.csv"]))

        def derive(name,case):
            doc = scripts[name]
            if name=="story.json" or name=="dispatch.json":
                story = scripts["story.json"]
                tree = scenarios.tree(story,obligations,dict(scripts["dispatch.json"],pending=pending_record))
                return tree,{k:scenarios.distribution(v) for k,v in story["support"].items()}
            if name in ("access.json",registry):
                doc = scripts["access.json"]
                source = doc["authorization"]["source"]
                if source not in src:
                    raise Invalid("access.json.authorization.source: reference")
                return scenarios.access(dict(doc,usage=parse(src[source],source),grant=parse(src["authorization.json"],"authorization.json"),
                                             archives=scripts[registry]))
            if name=="tables.json":
                inventory.verify_scripts(doc["scripts"],{k[7:]:v for k,v in raw.items()
                                                        if k.startswith("legacy/") and k.endswith(".R")})
                return (inventory.inventory(files,skipped,doc),
                        inventory.old_table(files,doc["columns"],base["manifest.json"],raw["models/base/old.csv"],
                        fit,base["audit.json"]["time"]["range"],doc["comparison"]))
            if name=="coverage.json":
                return {k:scenarios.coverage(doc,v) for k,v in doc["cases"].items() if case is None or k==case}
            if name=="operations.json":
                return model_check.derive(*args[case],doc[case])
            self.fail("uncovered "+name)
        totals = defaultdict(lambda:[0]*6)
        missed,allowed = [],set()
        for name,doc in scripts.items():
            counts = totals[name]
            baseline = {key:derive(name,key) for key in (doc if name=="operations.json" else
                        [None,*doc["cases"]] if name=="coverage.json" else [None])}
            for path in variants(doc):
                case = path[0] if name=="operations.json" else path[1] if path[0]=="cases" else None
                label = name+"."+".".join(map(str,path))
                counts[0]+=1
                try:
                    if case and name=="coverage.json" and path[2:4]==("observations",0) and path[4]!="base":
                        group = doc["cases"][case]
                        refs = [group["base"]]+[r["base"] for r in group["observations"]]
                        saved = [ref["sha256"] for ref in refs]
                        try:
                            for ref in refs:
                                ref["sha256"]=canonical({k:v for k,v in group["observations"][0].items() if k!="base"})
                            result = derive(name,case)
                        finally:
                            for ref,value in zip(refs,saved):
                                ref["sha256"]=value
                    else:
                        result = derive(name,case)
                except Invalid as exc:
                    self.assertIn(":",str(exc))
                    counts[1]+=1
                except Exception as exc:
                    counts[5]+=1
                    print("ERROR",label,repr(exc))
                else:
                    if result!=baseline[case]:
                        counts[2]+=1
                    elif label in UNUSED:
                        counts[3]+=1
                        allowed.add(label)
                        print(label,UNUSED[label])
                    else:
                        missed.append(label)
                        print("UNUSED",label)
                        counts[4]+=1
        for name,counts in totals.items():
            print(name,*counts)
        print("無前提合計",*map(sum,zip(*totals.values())))
        self.assertEqual(allowed,set(UNUSED))
        self.assertFalse(missed or any(r[5] for r in totals.values()))

    def test_ledgers(self):
        with tempfile.TemporaryDirectory() as tmp:
            acc = shutil.copytree(ROOT/"acceptance",Path(tmp)/"examples/s01-details/acceptance")
            gate = runpy.run_path(str(acc/"check.py"))["check"]
            scope = json.loads((acc/"scope.json").read_bytes())
            (acc/"s01.json").write_bytes(encode(pending(scope)))
            gate()
            for name in ("scope.json","s01.json"):
                path = acc/name
                obj = json.loads(path.read_bytes())
                for field in variants(obj):
                    path.write_bytes(encode(obj))
                    with self.assertRaises(ValueError,msg=str(field)):
                        gate()
                path.write_bytes(encode(obj))
            gate()


if __name__=="__main__":
    unittest.main()
