"""Semantic mutation census. Only temporary copies may be modified."""
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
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
import contrasts
import schema

ALLOW={}
from unaffected import INERT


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
        for i,row in enumerate(rows):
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
            if new==obj:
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


class Memory:
    """Same path API as the file reader. No OS cache or disk writes per trial."""
    def __init__(self,files,key=""):
        self.files=files
        self.key=key
        self.name=key.split("/")[-1]

    def __truediv__(self,k):
        return Memory(self.files,self.key+"/"+k if self.key else k)

    def is_file(self):
        return self.key in self.files

    def read_bytes(self):
        return self.files[self.key]

    def __str__(self):
        return self.key


class Replay:
    def __init__(self,root,files,base):
        self.root=root
        self.files=files
        self.data={k:json.loads(files[k+".json"]) for k in schema.SCHEMAS}
        self.docs=check.read_docs(root)
        self.base=base
        self.old,self.new=[check.panel(root,k) for k in ("old","new")]

    def run(self,rel,changes,field,modified=None):
        part=field.split(".")[0]
        where=Path(rel).stem
        memory=Memory(dict(self.files,**changes))
        if rel in ("paper.md","paper.tex","paper.docx"):
            return check.compute(self.root,False)
        d=self.data.copy()
        for k in schema.SCHEMAS:
            if k+".json" in changes:
                d[k]=modified if k==where and modified is not None else json.loads(changes[k+".json"])
        if where=="paper" and rel=="paper.json":
            ans=check.manuscript(d["paper"],self.docs)
            if part=="quotes":
                ans.update(check.claims.claims(d["evidence"],d["paper"],self.docs[0]))
        elif where=="evidence":
            ans=check.claims.claims(d["evidence"],d["paper"],self.docs[0])
            if part=="result":
                check.linked(memory,d)
        elif where=="review":
            ans=check.claims.review(d["review"])
            if part=="binding":
                check.linked(memory,d)
        elif where in ("changes","plot"):
            ans=check.changes(d["changes"],memory)
        elif where=="graph":
            g=d["graph"]
            if part=="races":
                race=field.split(".")[1]
                ans=dict(races=dict(self.base["races"],**{race:check.impact.race(g["races"][race])}))
            elif part in ("plan","pending","replace","replacements","forbidden","preview","switch",
                          "missing_path","files","inputs","comparisons"):
                if part in ("plan","replace","comparisons"):
                    check.linked(memory,d)
                rerun,preview=check.reruns(g,self.old,self.new,memory)
                ans=dict(rerun=rerun,preview=preview)
            else:
                ri=check.impact.trace(g)
                if part=="nodes":
                    check.linked(memory,d)
                ans=dict(impact=ri,T08=check.impact.reading(g,ri))
        elif where=="numbers" or where.startswith("comparison-"):
            tables=check.comparisons(memory,d["graph"])
            check.linked(memory,d)
            n=d["numbers"]
            ans=dict(numbers=check.claims.numbers(n,self.new,tables[n["cell"]["ref"]["id"]]))
        else:
            old,new=[check.panel(memory,k) for k in ("old","new")]
            check.linked(memory,d)
            ans={k:dict(n=len(v),mean=float(sum(v.values())/len(v))) for k,v in (("old",old),("new",new))}
        return dict(self.base,**ans)

    def premise(self,rel,changes):
        k=Path(rel).stem
        if rel.endswith(".json") and k in schema.SCHEMAS:
            check.premises.validate(k,json.loads(changes[rel]),self.docs)
        elif rel.startswith(("old","new")):
            m=Memory(dict(self.files,**changes))
            check.premises.measurements(m,check.panel(m,"old"),check.panel(m,"new"))


def alternatives(obj,role):
    """Exercise a typed alternative in addition to the destructive sweep."""
    # Prefer a legal value on the opposite side of the decision.
    other={
        ("paper","latest"):obj.get("base",{}).get("version"),
        ("paper","incoming_note"):2,
        ("paper","caption"):obj.get("new_caption"),
        ("paper","new_caption"):obj.get("caption"),
        ("paper","candidates.1"):obj.get("candidates",[None])[0],
        ("paper","incoming.0.first"):obj.get("source",{}).get("first"),
        ("paper","incoming.1.first"):obj.get("source",{}).get("first"),
        ("paper","incoming.0.table"):1,("paper","incoming.0.estimate"):"0.20",
        ("paper","figure_anchor"):obj.get("source",{}).get("first"),
        ("paper","figure_pages.1"):4,("paper","edits.1.0"):3,
        ("paper","fragments.0.chapter"):"discussion",("paper","fragments.1.chapter"):"method",
        ("review","reviewers.1.estimand"):"conditional",
        ("review","reviewers.0.estimand"):"total",
        ("review","reviewers.0.option"):"避免過度控制",("review","reviewers.1.option"):"加入控制",
        ("evidence","aliases.reply"):"speed",("evidence","aliases.回覆"):"length",
        ("evidence","candidate"):"回覆和意願相關",("evidence","discussion"):"限年輕組",
        ("evidence","strengths.0"):"導致",("evidence","strengths.1"):"相關",
        ("evidence","mixed.n"):"new",("evidence","mixed.estimate"):"old",
        ("evidence","captions.0.1"):"new",("evidence","captions.1.1"):"old",
        ("evidence","versions.0"):"new",("evidence","versions.1"):"old",
        ("evidence","history.0.1"):"0.07",("evidence","history.1.1"):"0.04",
        ("evidence","revision.0.1"):"intention",("evidence","revision.1.1"):"behaviour",
        ("evidence","sample.1"):"全樣本",("evidence","levels.0"):"individual",
        ("evidence","levels.1"):"team",("evidence","cases.positive.0"):"d",
        ("graph","missing_path"):"unit",("graph","plan.deps.C.A.0"):"unit",
        ("changes","edits.unit.units"):"share",("changes","edits.title.title"):"合成比較",
        ("changes","edits.coordinates.range.1"):1,("changes","figure.spec.range.1"):2,
        ("changes","figure.spec.title"):"比較",("changes","figure.spec.units"):"percent"}
    # Replace a whole reference, including the digest, from a real registry.
    # A corrupted id on its own only tests resolution, not the target calculation.
    def referenced(route,ref):
        if role=="graph":
            return list(obj["nodes"].values())+[v["ref"] for v in obj["comparisons"]]
        if role=="evidence":
            return ([v["ref"] for v in obj["sources"].values()]+
                    [v["sentence"] for v in obj["mentions"]])
        if role=="numbers":
            return [v["sentence"] for v in obj["forms"]+obj["rounding"]]
        if role=="review":
            if route[-1]=="expects":
                return [obj["rerun"],obj["binding"]["proposal"]]
            return obj["rights"]["registry"]
        return []

    def list_change(route,x):
        if role=="review":
            if route==("trusted",):
                return [obj["binding"]["proposal"]]
            if route==("locked",):
                return [check.records.sha(check.records.canonical(obj["versions"][0]))]
            if route==("confirmed",):
                return [check.records.sha(v.encode()) for v in obj["free"]]
            if route==("events",):
                return [dict(seq=1,op="merge",by="researcher",checks=[v["id"] for v in obj["planned_checks"]]),
                        dict(x[0],seq=2)]
        if role=="graph" and route==("changed",):
            return ["relation"]
        if role=="paper" and route[-1]=="settles":
            return [obj["keys"][-1]]
        if role=="evidence" and route[-1]=="evidence":
            return [obj["sources"]["d" if not x or x[0]["relation"]!="contradicts" else "a"]]
        if role=="evidence" and route[0]=="cases":
            return ["a" if x!=["a"] else "d"]
        if len(x)>1 and x[0]!=x[-1]:
            return x[::-1]

    def visit(x,route=()):
        if isinstance(x,dict):
            if x.keys()==check.records.REF.keys():
                pool=referenced(route,x)
                valid=[y for y in pool if y!=x and (x["kind"]==y["kind"] or route[-1]=="expects")]
                if valid:
                    yield route,valid[0]
            for k,y in x.items():
                yield from visit(y,route+(k,))
        else:
            k=route[-1]
            if isinstance(x,list):
                variant=list_change(route,x)
                if variant is not None:
                    yield route,variant
                for i,y in enumerate(x):
                    yield from visit(y,route+(i,))
                return
            leaf=".".join(str(v) for v in route)
            if (role,leaf) in other:
                yield route,other[(role,leaf)]
                return
            if role=="numbers" and k=="text":
                yield route,("0.22" if route[0]=="rounding" else
                             "增加 1 個百分點" if route[1]>=2 else "增加 2 個百分點")
                return
            if role=="numbers" and k=="key":
                yield route,"D" if x!="D" else "A"
                return
            if role=="numbers" and k=="field":
                yield route,"n"
                return
            if role=="changes" and route[0]=="scripts" and k in (1,2):
                yield route,obj["scripts"][route[1]][3-k]
                return
            if role=="review" and route[0]=="free":
                yield route,obj["free"][0 if x==obj["free"][-1] else -1]
                return
            if x is None:
                if k=="map":
                    yield route,{"relation":"body"}
                if k=="result":
                    yield route,obj["result"]
                return
            if type(x)==bool:
                yield route,not x
                return
            if type(x) in (float,int):
                yield route,x+1
                return
            if len(x)==64 and all(c in "0123456789abcdef" for c in x):
                yield route,check.records.sha(x.encode())
                return
            if x.endswith("Z") and "T00:" in x:
                yield route,x.replace("T00:","T01:")
                return
            if x.replace(".","",1).isdigit():
                yield route,str(check.Decimal(x)+1)
                return
            choices={
                "relation":["supports","contradicts","partly_supports"],"outcome_type":["intention","behaviour"],
                "level":["individual","team"],"scope":["young","full"],"action":["accept","discuss"],
                "use":["copy","derived"],"actor":list(obj.get("roles",{})),
                "state":["conflict","needs_review"],"declared":["not_run","done"],
                "role":["input","support"],"op":["lock","unlock"],"by":["researcher","assistant"],
                "entry":obj.get("entries",[]),"chapter":obj.get("chapters",[]),
                "check":[v["id"] for v in obj.get("planned_checks",[])],
                "from_unit":["sun","moon","pine"],"to_unit":["moon","sun","pine"]}
            pool=choices.get(k,[])
            if role=="graph":
                plan=obj["plan"]
                if k=="op":
                    pool={"reading":["single","dual"],"plan":["receipt","reselect"],
                          "switch":["replace","reselect"]}.get(route[0],pool)
                if k in ("origin","focus","element","sentence"):
                    pool=list(obj["uses"] if k!="sentence" else obj["locations"])
                if k=="run" or "trusted" in route:
                    pool=plan["trusted"]
                if k in ("authorization","owner"):
                    pool=[v["authorization"] for v in plan["grants"]]
                if k=="intent":
                    pool=["paper","rights","export"]
                if k=="kind" and route[0]=="effects" and len(route)==3:
                    pool=["approved","withdrawn"]
            if role=="graph" and route==("changed",0):
                pool=["relation"]
            if role=="graph" and k=="file":
                pool=["sidecar","csv"]
            if role=="graph" and k=="job":
                pool=[r["job"] for r in obj["plan"]["receipts"]]
            if role=="review" and "export" in route:
                pool=["paper","figure","dependencies"]
            if role=="review" and route[0]=="events" and k=="option":
                pool=[v["estimand"] for v in obj["reviewers"]]
            if role=="review" and "levels" in route:
                pool=["full","none"]
            if role=="review" and "states" in route:
                pool=["full","revoked","neutral"]
            if role=="paper" and k=="action":
                pool=["edit","accept"] if x in ("accept","edit") else ["reject","withdraw"]
            if role=="paper" and "branches" in route:
                pool=["open","abandoned"]
            if role=="paper" and "roles" in route:
                pool=["researcher","assistant"]
            if role=="evidence" and route[0] in ("invalid","cases"):
                pool=[v for v in obj["sources"] if v not in (obj["invalid"] if route[0]=="invalid" else obj["cases"][route[1]])]
            if role=="changes" and "scripts" in route and k==0:
                pool=["py","R","do"]
            yield route,next((v for v in pool if v!=x),x+"X")
    yield from visit(obj)


def other_variant(obj,route,value):
    new=replace(obj,route,value)
    if route[0] in ("forms","rounding","mentions") and route[-1]=="text":
        group=route[0]
        rows=new[group] if group=="mentions" else new["forms"]+new["rounding"]
        texts=[r["text"] for r in rows]
        doc=check.records.sha(check.records.canonical(texts))
        if group=="mentions":
            new["document"]=texts
        for row in rows:
            row["document"]["sha256"]=doc
            row["sentence"]["sha256"]=check.records.sha(row["text"].encode())
            row["span"]=[0,len(row["text"])]
    return new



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
                sidecar.write_bytes(initial.replace(check.records.sha(raw).encode(),check.digest(path).encode()))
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

    def test_alternatives(self):
        original=contrasts.snapshot(self.root)
        replay=Replay(self.root,original,self.base)
        neutral=set()
        errors=[]
        count=Counter()
        for name in schema.SCHEMAS:
            rel=name+".json"
            raw=original[rel]
            original_obj=json.loads(raw)
            for path,value in alternatives(original_obj,name):
                field=".".join(map(str,path))
                obj=other_variant(json.loads(raw) if path[0] in ("forms","rounding","mentions") else original_obj,path,value)
                key=rel+"."+field
                self.assertNotEqual(obj,original_obj,key)
                try:
                    if name=="graph" and path[0] in ("races","uses","nodes"):
                        schema.shape(obj[path[0]][path[1]],schema.graph[path[0]]["*"],rel+"."+field)
                    else:
                        schema.validate(name,obj)
                except ValueError:
                    count["structure"]+=1
                    continue
                rehash=name=="graph" and field.startswith(("replace.","plan.receipts."))
                changes=(contrasts.rebound(original,rel,json.dumps(obj).encode()) if rehash else {rel:raw})
                try:
                    now=replay.run(rel,changes,field,None if rehash else obj)
                except ValueError as exc:
                    if not explains(rel,field,str(exc)):
                        errors.append((key,str(exc)))
                    ref_problem=any(x in str(exc) for x in ("unresolved","reference","candidate version","ref endpoints",
                                  "identity","digest","version/kind","ref sha","binding","trace","inputs","path missing"))
                    count["reference" if ref_problem else "rejected"]+=1
                    continue
                if now==self.base:
                    neutral.add(key)
                else:
                    count["changed"]+=1
        print("typed alternatives",dict(count),"unchanged",len(neutral))
        print("neutral",sorted(neutral),"errors",errors,flush=True)
        self.assertEqual(errors,[])
        self.assertEqual(neutral,set(INERT))

    def probe_batch(self,root,original,trials):
        # One independent copy per worker. Never share a writable file across probes.
        for key,changes,expected in trials:
            for f,b in changes.items():
                (root/f).write_bytes(b)
            try:
                p=subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                self.assertEqual(p.returncode,expected,(key,p.stderr))
                self.assertNotIn("Traceback",p.stderr,key)
            finally:
                for f in changes:
                    (root/f).write_bytes(original[f])

    def test_inputs(self):
        start=time.monotonic()
        root=self.root
        original=contrasts.snapshot(root)
        replay=Replay(root,original,self.base)
        totals=Counter()
        survivors=[]
        errors=[]
        used=set()
        probes=[]
        print("file 總數 語義拒絕 結論改變 允許 存活 未具名例外 | 結構拒絕 前提拒絕")
        for rel in sorted(original):
            counts=Counter()
            for field,raw in variants(root/rel):
                key=rel+"."+field
                self.assertNotEqual(original[rel],raw,key)
                counts["total"]+=1
                changes=(contrasts.rebound(original,rel,raw) if rel!="graph.json" or
                         field.startswith(("replace.","plan.receipts.")) else {rel:raw})
                probe=len(probes)<30 and counts["total"]==1
                write=rel in ("paper.md","paper.tex","paper.docx")
                if write:
                    for f,b in changes.items():
                        (root/f).write_bytes(b)
                try:
                    stage="structure"
                    if rel.endswith(".json") and Path(rel).stem in schema.SCHEMAS:
                        name=Path(rel).stem
                        if name=="graph" and "." in field and field.split(".")[0] in ("races","uses","nodes"):
                            part,k,*_=field.split(".")
                            schema.shape(json.loads(raw)[part][k],schema.graph[part]["*"],rel+"."+part+"."+k)
                        else:
                            schema.validate(name,json.loads(raw))
                    stage="derive"
                    now=replay.run(rel,changes,field)
                    if now!=self.base:
                        counts["changed"]+=1
                    else:
                        stage="premise"
                        replay.premise(rel,changes)
                        if key in ALLOW:
                            used.add(key)
                            counts["allow"]+=1
                        else:
                            counts["alive"]+=1
                            survivors.append(key)
                except ValueError as ex:
                    detail=str(ex)
                    if not explains(rel,field,detail):
                        errors.append((key,detail[:140]))
                        counts["error"]+=1
                    else:
                        counts[{"structure":"structure","derive":"reject","premise":"premise"}[stage]]+=1
                except Exception as ex:
                    errors.append((key,repr(ex)))
                    counts["error"]+=1
                if probe:
                    probes.append((key,changes,0 if key in used or key in survivors else 1))
                if write:
                    for f in changes:
                        (root/f).write_bytes(original[f])
            totals.update(counts)
            print(rel,*(counts[k] for k in "total reject changed allow alive error structure premise".split()),flush=True)
        with ThreadPoolExecutor(max_workers=3) as workers:
            jobs=[]
            for i in range(3):
                dest=shutil.copytree(root,root.parent/("worker"+str(i)))
                jobs.append(workers.submit(self.probe_batch,dest,original,probes[i::3]))
            for job in jobs:
                job.result()
        print("TOTAL",*(totals[k] for k in "total reject changed allow alive error structure premise".split()),"processes",len(probes))
        print("survivors",survivors,"exceptions",errors)
        self.assertEqual((set(ALLOW)-used,survivors,errors,len(probes)),(set(),[],[],30))
        check.compare(check.compute(root),self.base)
        self.assertLess(time.monotonic()-start,60)


def explains(rel,field,detail):
    where=rel+"."+field
    root=field.split(".")[0]
    if where in detail or (rel in detail and root in detail):
        return True
    if rel.startswith(("old","new")):
        base=rel[:3]
        return (rel.endswith(".csv") and (rel in detail or base+"/dataset.json.units" in detail)
                or "measurement" in field and (base+".csv measurement" in detail or "dataset study" in detail)
                or any(part in field and part in detail for part in ("ruleset","definition","coding","dataset","run")))
    if rel.startswith("comparison-"):
        return rel in detail and field.split(".")[1] in detail
    if rel in ("paper.tex","paper.md","paper.docx"):
        return "paper." in detail and any(s in detail for s in ("footnote","paragraphs","cross-node","sentences"))
    if rel=="plot.csv":
        return "plot.csv" in detail or "filter plot inputs" in detail
    rules={
        "changes":{"plot_inputs":"filter","edits":"filter","figure":"filter"},
        "numbers":{"cell":"comparison cells","to_unit":"forms measurement","forms":"locations span","rounding":"locations span comparison numeric"},
        "graph":{"nodes":"endpoints uses focus/origin","locations":"reading sentence","effects":"reading sentence","forbidden":"replacements path","uses":"nodes coding reference","comparisons":"comparison numbers.json",
                 "plan":"comparison- binding preview nodes.run","switch":"plan","grants":"reading","pending":"inputs"},
        "paper":{"decisions":"settles text_conflict range_conflict span","keys":"settles","order":"structure_conflict",
                 "entries":"writes","chapters":"references destinations","roles":"actor","plans":"destinations span sentence index fragments source","candidates":"candidate version","edits":"span","cut":"fragments"},
        "review":{"planned_checks":"reviewers.check","rerun":"expects binding","rights":"registry","reviewers":"option","free":"confirmed",
                  "versions":"dates","binding":"expects","dates":"UTC","fields":"redact"},
        "evidence":{"document":"mentions","mentions":"span","sources":"evidence.ref assertion subgroup",
                    "four":"evidence.ref span","three":"evidence.ref span","assertions":"evidence.ref span",
                    "cases":"reference","sentence":"assertions"}}
    return any(term in detail for term in rules.get(Path(rel).stem,{}).get(root,"").split())


if __name__=="__main__":
    unittest.main()
