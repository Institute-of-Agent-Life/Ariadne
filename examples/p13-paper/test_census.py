"""Semantic mutation census. Only temporary copies may be modified."""
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import csv
from decimal import Decimal
from io import StringIO
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest


def cpu():
    """Seconds of processor time, children included. The clock on the wall also counts what else the machine does."""
    return sum(os.times()[:4])


ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
sys.dont_write_bytecode=True
import check
import contrasts
import schema

ALLOW={"receipts/A4/outputs/out/report.json.estimate":
       "重試回執未參加兩張比較表。授權核對三表、樣本量與目標，不限制新估計值。"}
from unaffected import INERT, NO_ALTERNATIVE
from census_rules import RULES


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
                    Decimal(repr(float(x)+1)) if type(x)==Decimal else x+1 if isinstance(x,int) else x+"X")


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
            yield ".".join(map(str,route)),json.dumps(new,ensure_ascii=False,default=check.records.plain).encode()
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


def layout(name):
    return schema.comparison if name.startswith("comparison-") else schema.SCHEMAS[name]


def validate_variant(name,obj,branch):
    # The initial object passed validate(). Only this subtree was replaced.
    schema.shape(obj[branch],layout(name)[branch],name+".json."+branch)
    schema.relations(name,obj)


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
        self.graph=check.loaded(Memory(files),self.data["graph"])
        self.tables=check.comparisons(Memory(files),self.graph)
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
        if rel.startswith("receipts/"):
            graph=check.loaded(memory,d["graph"])
            d["graph"]=graph
            check.linked(memory,d)
            rerun,preview=check.reruns(graph,self.old,self.new,memory)
            ans=dict(rerun=rerun,preview=preview)
        elif where=="paper" and rel=="paper.json":
            ans=check.manuscript(d["paper"],self.docs)
            if part=="quotes":
                ans.update(check.claims.claims(d["evidence"],d["paper"],self.docs[0],self.tables))
        elif where=="evidence":
            ans=check.claims.claims(d["evidence"],d["paper"],self.docs[0],self.tables)
            if part=="result":
                check.linked(memory,d)
        elif where=="review":
            ans=check.claims.review(d["review"],self.graph)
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
                g=check.loaded(memory,g)
                rerun,preview=check.reruns(g,self.old,self.new,memory)
                ans=dict(rerun=rerun,preview=preview)
            else:
                ri=check.impact.trace(g)
                if part in ("nodes","contents"):
                    check.linked(memory,d)
                ans=dict(impact=ri,T08=check.impact.reading(g,ri))
        elif where=="numbers" or where.startswith("comparison-"):
            # A changed table has a new identity. Follow the references updated with it.
            g=d["graph"]=check.loaded(memory,d["graph"]) if "graph.json" in changes else self.graph
            tables=check.comparisons(memory,g)
            check.linked(memory,d)
            n=d["numbers"]
            ans=dict(numbers=check.claims.numbers(n,self.new,tables[n["cell"]["ref"]["id"]]))
            if where!="numbers":
                ans.update(check.claims.claims(d["evidence"],d["paper"],self.docs[0],tables))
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


def alternatives(obj,role,registry=()):
    """Exercise a typed alternative in addition to the destructive sweep."""
    # Prefer a legal value on the opposite side of the decision.
    other={
        ("paper","latest"):obj.get("base",{}).get("version"),
        ("paper","incoming_note.sentence_id"):2,
        ("paper","caption"):obj.get("new_caption"),
        ("paper","new_caption"):obj.get("caption"),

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
                return [next(r for r in registry if r["kind"]=="run" and r["id"]=="A2")]
            if route==("locked",):
                return [check.records.sha(check.records.canonical(obj["versions"][0]))]
            if route==("confirmed",):
                return [check.records.sha(v.encode()) for v in obj["free"]]
            if route==("events",):
                return [dict(seq=1,op="merge",by="researcher",checks=[v["id"] for v in obj["planned_checks"]]),
                        dict(x[0],seq=2)]
        if role=="graph" and route[-1]=="sources" and not x:
            return [obj["nodes"]["aside" if route[1]=="ruleset" else "ruleset"]]
        if role=="paper" and route[0]=="plans" and route[-1]==2 and not x:
            return [[0,0]]
        if role=="graph" and route==("changed",):
            return ["relation"]
        if role=="paper" and route[-1]=="settles":
            return [obj["keys"][-1]]
        if role=="evidence" and route[-1]=="evidence":
            return [obj["sources"]["d" if not x or x[0]["relation"]!="contradicts" else "a"]]
        if role=="evidence" and route[0]=="cases":
            return ["a" if x!=["a"] else "d"]
        if role.startswith("comparison-") and route[-1]=="missing" and not x:
            return ["lag"]
        if len(x)>1 and x[0]!=x[-1]:
            return x[::-1]

    def spec(route):
        current=obj
        rule=layout(role)
        for k in route:
            if hasattr(rule,"fields"):
                rule=dict(seq=int,op=set(rule.fields),**rule.fields[current["op"]])
            if isinstance(rule,dict):
                rule=rule.get(k,rule.get("*"))
            elif isinstance(rule,list) and rule:
                rule=rule[0]
            elif isinstance(rule,tuple):
                rule=rule[k]
            else:
                return None
            current=current[k]
        return rule

    def visit(x,route=()):
        if isinstance(x,dict):
            if not x and role=="graph" and route[:2]==("plan","deps"):
                yield route,{obj["plan"]["root"]:["unit"]}
            if x.keys()==check.records.REF.keys():
                pool=referenced(route,x)+list(registry)
                valid=[y for y in pool if y!=x and (x["kind"]==y["kind"] or route[-1]=="expects")]
                if valid:
                    remaining={"id","kind","version","sha256","study"}
                    for candidate in valid:
                        changed={k for k in remaining if x[k]!=candidate[k]}
                        if changed:
                            yield route,candidate
                            remaining-=changed
            for k,y in x.items():
                yield from visit(y,route+(k,))
        else:
            k=route[-1]
            if isinstance(x,list):
                variant=list_change(route,x)
                if variant is None and x:
                    variant=[]
                if variant is not None and variant!=x:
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
                if k=="bound":
                    yield route,obj["plan"]["grants"][0]["bound"]
                if k=="map":
                    yield route,{"relation":"body"}
                if k=="result":
                    yield route,obj["result"]
                if role.startswith("comparison-"):
                    # Each empty slot gets a well-typed value.
                    yield route,{"run":"A1","run_sha256":obj["request"]["original_old"]["sha256"],"ci":{"lo":0,"hi":1},
                                 "reason":"unavailable","se_type":"iid","cluster":"unit"}.get(k,1)
                return
            if type(x)==bool:
                yield route,not x
                return
            if type(x) in (Decimal,float,int):
                if role=="paper" and route[0] in ("counter","paragraphs","handwritten","margin"):
                    yield route,(x+1)%len(obj["plans"]["move"][0])
                else:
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
            if role=="paper" and route[0] in ("chapters","destinations"):
                pool=obj["chapters"]
            if role=="graph" and route[:2]==("plan","retry") and k=="op":
                pool=["retry","failed"] if route[2]<2 else ["replace"]
            if role=="graph" and k=="path" and route[0]=="comparisons":
                pool=[r["path"] for r in obj["comparisons"]]
            if role=="graph" and route[0]=="contents" and k=="kind":
                pool=["sentence","figure"] if "state" in obj["contents"][route[1]] else ["coding","run"]
            if k=="table" and "locator" in route:
                pool=["steps","cells"]
            field=spec(route)
            if isinstance(field,set):
                pool=[v for v in pool if v in field]+sorted(field)
            yield route,next((v for v in pool if v!=x),x+"X")
    yield from visit(obj)


def other_variant(obj,route,value):
    new=replace(obj,route,value)
    if route[0]=="chapters" and len(route)==2:
        new["destinations"]=[[value if chapter==obj["chapters"][route[1]] else chapter,i]
                             for chapter,i in obj["destinations"]]
        new["fragments"]=[dict(f,chapter=value) if f["chapter"]==obj["chapters"][route[1]] else f
                          for f in obj["fragments"]]
    if route[:2]==("plan","trusted") and len(route)==3:
        new["plan"]["trusted"][obj["plan"]["trusted"].index(value)]=obj["plan"]["trusted"][route[2]]
    if route[:2]==("plan","receipts") and route[-1]=="run":
        peer=next(r for r in obj["plan"]["receipts"] if r["run"]==value)
        new["plan"]["receipts"][route[2]]["run_sha256"]=peer["run_sha256"]
    if route[0]=="planned_checks" and route[-1]=="id":
        new["reviewers"]=[dict(x,check=value) if x["check"]==obj["planned_checks"][route[1]]["id"] else x
                          for x in obj["reviewers"]]
    if route[0]=="reading" and route[-1]=="op" and obj["reading"][route[1]]["op"]=="decide":
        new["reading"][route[1]]=dict(obj["reading"][2],op=value,seq=route[1]+1)
    if route[0]=="events" and route[-1]=="op" and value=="merge":
        new["events"][route[1]]=dict(op="merge",seq=route[1]+1,by="researcher",checks=[r["id"] for r in obj["planned_checks"]])
    if route[0] in ("forms","rounding","mentions") and route[-1]=="text":
        group=route[0]
        rows=new[group] if group=="mentions" else new["forms"]+new["rounding"]
        texts=[r["text"] for r in rows]
        doc=check.records.sha(check.records.canonical(texts))
        if group=="mentions":
            new["document"]=texts
            for i,entry in enumerate(new["registration"]):
                entry["document"]["sha256"]=doc
                entry["sentence"]["sha256"]=check.records.sha(texts[i].encode())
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
        found=sweep(replay,original,[k for k in original if k.startswith("comparison-")]+
                    [name+".json" for name in schema.SCHEMAS])
        missing=found.expected-found.coverage
        print("legal fields",len(found.expected & found.coverage),"fixed",len(missing))
        self.assertEqual(missing,set(NO_ALTERNATIVE),
                         {k:found.reasons.get(k,"not exercised") for k in missing^set(NO_ALTERNATIVE)})
        print("typed alternatives",dict(found.count),"unchanged",len(found.neutral))
        if found.errors:
            print("errors",found.errors[:12],flush=True)
        self.assertEqual(found.errors,[])
        verify_inert(found.neutral,INERT)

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
        start=cpu()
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
                         field.startswith(("replace.","plan.receipts.","contents.")) else {rel:raw})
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
                            validate_variant(name,json.loads(raw),field.split(".")[0])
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
        self.assertLess(cpu()-start,60)


class Sweep:
    def __init__(self):
        self.neutral,self.coverage,self.expected=set(),set(),set()
        self.reasons,self.errors,self.count={},[],Counter()


def sweep(replay,original,names):
    """Replay typed alternatives of the named files, with dependent digests updated."""
    out=Sweep()
    registry=[]
    def refs(obj):
        if isinstance(obj,list):
            for x in obj:
                refs(x)
        if isinstance(obj,dict):
            if obj.keys()==check.records.REF.keys() and obj not in registry:
                registry.append(obj)
            for x in obj.values():
                refs(x)
    for doc in replay.data.values():
        refs(doc)
    for path in original:
        if path.startswith("comparison-") or path.endswith("/measurement.json"):
            refs(json.loads(original[path]))
    for rel in names:
        name=rel[:-5]
        raw=original[rel]
        original_obj=check.records.loads(raw,rel)
        out.expected.update(rel+"."+".".join(map(str,path)) for path,_ in mutations(original_obj))
        for path,value in alternatives(original_obj,name,registry):
            field=".".join(map(str,path))
            obj=other_variant(json.loads(raw) if path[0] in ("forms","rounding","mentions") else original_obj,path,value)
            key=rel+"."+field
            if obj==original_obj:
                raise AssertionError(key+" alternative equals the original")
            try:
                if name=="graph" and path[0] in ("races","uses","nodes"):
                    schema.shape(obj[path[0]][path[1]],schema.graph[path[0]]["*"],rel+"."+field)
                else:
                    validate_variant(name,obj,path[0])
            except ValueError as exc:
                out.reasons[key]="structure "+str(exc)
                out.count["structure"]+=1
                continue
            rehash=(name.startswith("comparison-") or
                    name=="graph" and field.startswith(("replace.","plan.receipts.","contents.")) or
                    name=="paper" and path[0] in ("text","candidates") or
                    name=="review" and path[0]=="binding")
            changes=(contrasts.rebound(original,rel,json.dumps(obj,default=check.records.plain).encode())
                     if rehash else {rel:raw})
            if isinstance(value,dict) and value.keys()==check.records.REF.keys():
                ref=original_obj
                for k in path:
                    ref=ref[k]
                for k in ("id","version","kind","sha256"):
                    if ref[k]!=value[k]:
                        out.coverage.add(key+"."+k)
                if ref["study"]["id"]!=value["study"]["id"]:
                    out.coverage.add(key+".study.id")
            try:
                now=replay.run(rel,changes,field,None if rehash else obj)
            except ValueError as exc:
                if not explains(rel,field,str(exc)):
                    out.errors.append((key,str(exc)))
                ref_problem=broken_reference(original_obj,path,value,str(exc))
                if ref_problem:
                    out.reasons[key]="reference "+str(exc)
                else:
                    out.coverage.add(key)
                out.count["reference" if ref_problem else "rejected"]+=1
                continue
            out.coverage.add(key)
            if now==replay.base:
                out.neutral.add(key)
            else:
                out.count["changed"]+=1
    # A valid substitution in a tuple also exercises that tuple.
    for key in list(out.coverage):
        while "." in key:
            key=key.rsplit(".",1)[0]
            if key in out.expected:
                out.coverage.add(key)
    return out


def broken_reference(original,path,value,reason):
    obj=original
    for segment in path:
        if isinstance(obj,dict) and obj.keys()==check.records.REF.keys():
            return True
        obj=obj[segment]
    if path[-1]=="run" and "receipts" in path or "trusted" in path and len(path)==3:
        return False
    if isinstance(value,dict) and value.keys()==check.records.REF.keys():
        # A complete Ref from the registry can legitimately violate a use-site rule.
        return False
    return any(x in reason for x in ("unresolved","missing file","unknown run","path missing","run_sha256",
               "candidate version digest","sha256 syntax","run.json missing","receipt reference"))


def verify_inert(neutral,registered):
    difference=neutral ^ set(registered)
    if difference:
        raise AssertionError("unreviewed or stale neutral fields "+str(sorted(difference)))


def explains(rel,field,detail):
    import re
    where=rel+"."+field
    if re.search(r"(?<![.\w])"+re.escape(where)+r"(?![.\w])",detail):
        return True
    rule=detail.split(" computed ")[0].split(" unresolved Ref ")[0]
    return rule in RULES.get(where,())


if __name__=="__main__":
    unittest.main()
