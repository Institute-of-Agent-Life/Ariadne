"""Semantic mutation census. Only temporary copies may be modified."""
from collections import Counter
import csv
from io import StringIO
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
sys.dont_write_bytecode=True
import check

ALLOW={}


def mutations(x,path=()):
    if isinstance(x,dict):
        if not x:
            yield path,{"extra":1}
        for k,v in x.items():
            yield from mutations(v,path+(k,))
    elif isinstance(x,list):
        yield path,x[:-1] if x else ["extra"]
        for i,v in enumerate(x):
            yield from mutations(v,path+(i,))
    else:
        yield path,("unknown" if x is None else not x if type(x)==bool else
                    x+1 if isinstance(x,(float,int)) else x+"X")


def replace(obj,route,value):
    if not route:
        return value
    x=obj.copy()
    k=route[0]
    x[k]=replace(x[k],route[1:],value)
    return x


def variants(path):
    if path.suffix==".csv":
        rows=list(csv.reader(StringIO(path.read_text())))
        for i,row in enumerate(rows[:2]):
            for j,v in enumerate(row):
                tmp=StringIO()
                new=str(int(v)+1) if v.isdigit() else v+"X"
                csv.writer(tmp,lineterminator="\n").writerows(replace(rows,(i,j),new))
                yield f"{i}.{j}",tmp.getvalue().encode()
        yield "rows",("\n".join(path.read_text().splitlines()[:-1])+"\n").encode()
    elif path.suffix==".json":
        obj=check.read(path)
        for route,value in mutations(obj):
            new=replace(obj,route,value)
            if check.premises.same(new,obj):
                raise AssertionError(route)
            yield ".".join(map(str,route)),json.dumps(new,ensure_ascii=False).encode()
    elif path.suffix==".docx":
        from zipfile import ZipFile
        for k in ("word/document.xml","word/footnotes.xml"):
            raw=__import__("io").BytesIO()
            with ZipFile(path) as doc, ZipFile(raw,"w") as z:
                for part in doc.namelist():
                    data=doc.read(part)
                    if k==part:
                        data=data.replace(b"<w:t>",b"<w:t>X",1)
                    z.writestr(part,data)
            yield k,raw.getvalue()
    else:
        for i,paragraph in enumerate(path.read_text().split("\n\n")):
            yield str(i),path.read_text().replace(paragraph,paragraph+"X",1).encode()


def rebind(root,rel):
    source=Path(rel)
    name=source.stem if source.suffix==".csv" else source.parent.name
    if name not in ("old","new"):
        return
    folder=root/name
    dirty={source.name}
    for target in ("coding","version","measurement"):
        path=folder/(target+".json")
        if path.name==source.name:
            continue
        obj=check.read(path)
        changed=False
        def update(v):
            nonlocal changed
            if isinstance(v,list):
                for item in v:
                    update(item)
            if isinstance(v,dict):
                for field,y in v.items():
                    p=None
                    if field=="sha256" and "kind" in v:
                        p=folder/("version.json" if v["kind"]=="measurement" else v["kind"]+".json")
                    elif field=="csv_sha256":
                        p=root/(name+".csv")
                    elif field in ("labels_sha256","output_sha256"):
                        p=folder/"labels.json"
                    if p and p.name in dirty:
                        v[field]=check.digest(p)
                        changed=True
                    else:
                        update(y)
        update(obj)
        if changed:
            path.write_text(json.dumps(obj,ensure_ascii=False))
            dirty.add(path.name)


class Census(unittest.TestCase):
    def setUp(self):
        t=tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.root=shutil.copytree(ROOT,Path(t.name)/"case",ignore=shutil.ignore_patterns("._*"))
        self.base=check.compute(self.root)
        check.compare(self.base,check.read(self.root/"expected.json"))

    def test_answers(self):
        raw=check.read(self.root/"expected.json")
        n=0
        for route,value in mutations(raw):
            bad=replace(raw,route,value)
            with self.assertRaises(ValueError,msg=route):
                check.compare(self.base,bad)
            n+=1
        print("expected.json",n,"rejected")

    def test_premises(self):
        for file,field,bad in [
            ("paper","actor","helper"),("graph","effects",list(reversed(check.read(self.root/"graph.json")["effects"]))),
            ("review","available","2026-01-03T00:00:00+08:00"),("numbers","digits",2.0)]:
            path=self.root/(file+".json")
            raw=path.read_bytes()
            path.write_text(json.dumps(dict(json.loads(raw),**{field:bad})))
            with self.assertRaisesRegex(ValueError,file+".json"):
                check.compute(self.root)
            path.write_bytes(raw)
            check.compare(check.compute(self.root),self.base)

        for name,missing in (("review","rights"),("paper","plans"),("evidence","assertions"),
                             ("graph","outputs"),("changes","scripts"),("numbers","forms")):
            path=self.root/(name+".json")
            original=path.read_bytes()
            obj=json.loads(original)
            del obj[missing]
            path.write_text(json.dumps(obj))
            with self.subTest(missing=missing):
                with self.assertRaisesRegex(ValueError,name+".json.*"+missing):
                    check.compute(self.root)
            path.write_bytes(original)
        for name,field in (("graph","races"),("evidence","cases")):
            path=self.root/(name+".json")
            original=path.read_bytes()
            obj=json.loads(original)
            obj[field]["unregistered"]=[]
            path.write_text(json.dumps(obj))
            with self.subTest(extra=field):
                with self.assertRaisesRegex(ValueError,name+".json.*"+field):
                    check.compute(self.root)
            path.write_bytes(original)
        sidecar=self.root/"old/measurement.json"
        initial=sidecar.read_bytes()
        path=self.root/"old.csv"
        raw=path.read_bytes()
        for case,data in (("duplicate header",raw.replace(b"score",b"unit",1)),
                          ("short row",raw.replace(b",reply@1",b"",1)),
                          ("bad decimal",raw.replace(b"0.20",b"0_20",1))):
            with self.subTest(case=case):
                path.write_bytes(data)
                rebind(self.root,"old.csv")
                with self.assertRaises(ValueError):
                    check.compute(self.root)
                path.write_bytes(raw)
                sidecar.write_bytes(initial)
        path=self.root/"review.json"
        raw=path.read_bytes()
        path.write_bytes(b'{"hypothesis":"H1",'+raw[1:])
        with self.assertRaisesRegex(ValueError,"duplicate key"):
            check.compute(self.root)
        path.write_bytes(raw)
        check.compare(check.compute(self.root),self.base)

    def test_inputs(self):
        start=time.monotonic()
        root=self.root
        original={p.relative_to(root).as_posix():p.read_bytes() for p in root.rglob("*")
                  if p.is_file() and p.suffix in (".json",".csv",".tex",".md",".docx")
                  and p.name not in ("expected.json","README.md") and "acceptance" not in p.parts}
        totals=Counter()
        survived=[]
        errors=[]
        used=set()
        probes=0
        print("file 總數 語義拒絕 結論改變 允許 存活 未具名例外")
        for rel in sorted(original):
            counts=Counter()
            for field,raw in variants(root/rel):
                key=rel+"."+field
                self.assertNotEqual(original[rel],raw,key)
                (root/rel).write_bytes(raw)
                rebind(root,rel)
                counts["total"]+=1
                try:
                    now=check.compute(root)
                except ValueError as ex:
                    if not str(ex) or ("sha256" in str(ex) and not (key.endswith("sha256") and "invalid digest syntax" in str(ex))):
                        errors.append((key,str(ex)))
                        counts["error"]+=1
                    else:
                        counts["reject"]+=1
                except Exception as ex:
                    errors.append((key,repr(ex)))
                    counts["error"]+=1
                else:
                    if now!=self.base:
                        counts["changed"]+=1
                    elif key in ALLOW:
                        counts["allow"]+=1
                        used.add(key)
                    else:
                        survived.append(key)
                        counts["alive"]+=1
                if probes<30 and (counts["total"]==1 or counts["total"]%23==0):
                    p=subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                    self.assertEqual(p.returncode,0 if key in used or key in survived else 1,key)
                    self.assertNotIn("Traceback",p.stderr,key)
                    probes+=1
                for f,b in original.items():
                    if f==rel or ("/" in f and f.split("/")[-1] in ("coding.json","version.json","measurement.json")):
                        (root/f).write_bytes(b)
            totals.update(counts)
            print(rel,*(counts[k] for k in "total reject changed allow alive error".split()))
        print("TOTAL",*(totals[k] for k in "total reject changed allow alive error".split()),"processes",probes)
        print("survivors",survived,"exceptions",errors)
        self.assertEqual((set(ALLOW)-used,survived,errors,probes),(set(),[],[],30))
        check.compare(check.compute(root),self.base)
        self.assertLess(time.monotonic()-start,60)


if __name__=="__main__":
    unittest.main()
