"""Synthetic semantic census. Mutate sources in memory, plus thirty CLI replays."""
from collections import defaultdict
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
import time
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0,str(ROOT))
import check
from contracts import Invalid,canonical,digest,equal,parse
from test_acceptance import pending

ALLOW = {}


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
            value = obj
            if name.endswith("/manifest.json") and path[0] in ("spec","extract","target","tolerance"):
                sha = canonical({k:obj[k] for k in ("spec","extract","target","tolerance")})
                value = dict(obj,confirmation=dict(obj["confirmation"],digest=sha))
            body = b"".join(json.dumps(v,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode()+b"\n"
                            for v in value["rows"]) if lines else encode(value)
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
    if name.startswith("models/"):
        folder,file = name.rsplit("/",1)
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


class Census(unittest.TestCase):
    def test_semantic_census(self):
        start = time.monotonic()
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
                    for file,body in dirty.items():
                        (root/file).write_bytes(body)
                    proc = subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                    self.assertEqual(proc.returncode,int(bool(reason)),label+proc.stderr)
                    self.assertIn(reason,proc.stderr,label)
                    for file in dirty:
                        (root/file).write_bytes(clean[file])
            print("檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
            for name,counts in sorted(totals.items()):
                print(name,*counts)
            print("合計",*map(sum,zip(*totals.values())),"integrity",bindings,"subprocess",len(samples),flush=True)
            self.assertEqual(set(ALLOW),used)
            self.assertFalse(errors,"\n".join(errors[:50]))
            self.assertLess(time.monotonic()-start,60)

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
