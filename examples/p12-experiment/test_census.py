"""Per-file synthetic P12 semantic mutation survey, with all parent references rebound."""
from collections import Counter
from contextlib import redirect_stdout
import copy
import csv
from hashlib import sha256
import io
import json
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check

ALLOW = {}
COLUMNS = ("total","rejected","changed","allowed","survived","unhandled")


def variants(x, path=()):
    if isinstance(x,dict) and x:
        for k,v in x.items():
            yield from variants(v,path+(k,))
    else:
        if isinstance(x,list):
            new = x[:-1] if x else ["extra"]
        elif isinstance(x,dict):
            new = {"extra":1}
        elif isinstance(x,bool):
            new = not x
        elif x is None:
            new = {"planned_n":240,"started":True,"weights":"w","equivalence":[-1,1],
                   "confirmation":{"by":"synthetic-fixture","digest":"1"*64},
                   "min_share":.9,"sign":"positive"}.get(path[-1],"1"*64)
        elif isinstance(x,str):
            new = x+"x"
        else:
            new = x+1
        yield path,new
        if isinstance(x,list):
            for i,v in enumerate(x):
                yield from variants(v,path+(i,))


def changed(obj,path,new):
    if not path:
        return new
    item = copy.deepcopy(obj)
    parent = item
    for k in path[:-1]:
        parent = parent[k]
    parent[path[-1]] = new
    return item


def encoded(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def rebind(raw,file,new):
    """Follow the reference graph in child-before-parent order, never repair the mutation."""
    out = dict(raw)
    out[file] = new
    updates = {sha256(raw[file]).hexdigest().encode():sha256(new).hexdigest().encode()}
    for name in ("design","analysis","alternative","launch","received","pilot","simulation","alt_plan","trials","simulation_result","alt_result","snapshot","protocol"):
        key = name+".json"
        if key==file:
            continue
        before = after = raw[key]
        if key=="snapshot.json" and file=="formal.csv":
            keys = sorted(r[0] for r in list(csv.reader(io.StringIO(new.decode())))[1:])
            doc = json.loads(before)
            doc["keys_sha256"] = sha256(json.dumps(keys,separators=(",",":")).encode()).hexdigest()
            doc["files"][0]["size"] = len(new)
            after = encoded(doc)
        for old,now in updates.items():
            after = after.replace(old,now)
        if before!=after:
            updates[sha256(before).hexdigest().encode()] = sha256(after).hexdigest().encode()
            out[key] = after
    return out


def edits(file,raw):
    if file.endswith(".json"):
        obj = json.loads(raw)
        for path,value in variants(obj):
            yield ".".join(map(str,path)),encoded(changed(obj,path,value))
    elif file.endswith(".csv"):
        rows = list(csv.reader(io.StringIO(raw.decode())))
        for i,row in enumerate(rows):
            for j,field in enumerate(row):
                buf = io.StringIO()
                replacement = str(int(field)+1) if field.isdecimal() else field+"x"
                csv.writer(buf,lineterminator="\n").writerows(changed(rows,(i,j),replacement))
                yield ("header" if not i else row[0])+"."+rows[0][j],buf.getvalue().encode()


class Census(unittest.TestCase):
    def test_census(self):
        start = time.monotonic()
        raw = check.inputs()
        expected = check.compute(raw)
        total = Counter()
        used,problems = set(),[]
        print("P12 census",*COLUMNS)
        for name in sorted(raw):
            if name.endswith(".py"):
                continue
            stats = Counter()
            for label,content in edits(name,raw[name]):
                self.assertNotEqual(raw[name],content)
                updated = rebind(raw,name,content)
                key = name+"."+label
                stats["total"] += 1
                try:
                    answer = check.compute(updated)
                except ValueError as exc:
                    if name in str(exc) and " reference " not in str(exc):
                        stats["rejected"] += 1
                    else:
                        stats["unhandled"] += 1
                        problems.append((key,str(exc)))
                except Exception as exc:
                    stats["unhandled"] += 1
                    problems.append((key,repr(exc)))
                else:
                    if answer!=expected:
                        stats["changed"] += 1
                    elif key in ALLOW:
                        stats["allowed"] += 1
                        used.add(key)
                    else:
                        stats["survived"] += 1
                        problems.append((key,"survived"))
            print(name,*(stats[k] for k in COLUMNS))
            total.update(stats)
        print("TOTAL",*(total[k] for k in COLUMNS),"seconds",round(time.monotonic()-start,3))
        self.assertFalse(problems,problems[:20])
        self.assertEqual(used,set(ALLOW))
        self.assertLess(time.monotonic()-start,60)

    def test_subprocess(self):
        raw = check.inputs()
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT,Path(tmp)/"experiment",ignore=shutil.ignore_patterns("._*"))
            cases = [k for k in sorted(raw) if not k.endswith(".py")]
            for i in range(30):
                name = cases[i%len(cases)]
                samples = list(edits(name,raw[name]))
                label,mutation = samples[(i*17)%len(samples)]
                updated = rebind(raw,name,mutation)
                for key in raw:
                    if updated[key]!=raw[key]:
                        (root/key).write_bytes(updated[key])
                try:
                    check.same(check.compute(updated),check.decode((root/"expected.json").read_bytes()),"expected.json")
                except ValueError as exc:
                    reason = "FAIL "+str(exc)
                else:
                    reason = ""
                p = subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                self.assertEqual(p.returncode,int(bool(reason)),(name,label,p.stderr))
                self.assertEqual(p.stderr.strip(),reason)
                for key in raw:
                    if updated[key]!=raw[key]:
                        (root/key).write_bytes(raw[key])

    def test_answers(self):
        source = json.loads((ROOT/"expected.json").read_bytes())
        derived = check.compute(check.inputs())
        check.same(derived,source,"expected.json")
        count = 0
        for path,new in variants(source):
            with self.assertRaises(ValueError,msg=path):
                check.same(derived,changed(source,path,new),"expected.json")
            count += 1
        print("expected.json rejected",count)

    def test_pins(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()):
            acc = shutil.copytree(ROOT/"acceptance",Path(tmp)/"acceptance")
            gate = runpy.run_path(str(acc/"check.py"))
            for name in ("scope","p12","fixture"):
                file = (acc/(name+".json")).resolve()
                old = file.read_bytes()
                doc = json.loads(old)
                for path,new in variants(doc):
                    bad = encoded(changed(doc,path,new))
                    read = Path.read_bytes
                    def mutated(p):
                        return bad if p==file else read(p)
                    with patch.object(Path,"read_bytes",mutated), self.assertRaises(ValueError,msg=path):
                        if name=="fixture":
                            gate["fixture"](acc/"fixture.json")
                        else:
                            gate["check"]()
            gate["check"]()


if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
