"""Build synthetic S01 files in isolation. Only this program publishes answers."""
import csv
import hashlib
import io
import json
import math
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
from estimate import fit

CASES = "base legacy inflated inflated_legacy mismatch absorbed square rank_drop paths ambiguous broken_map swapped weighted script_failed".split()
PYTHON = "/usr/bin/python3"


def dump(obj):
    return (json.dumps(obj,indent=2,ensure_ascii=False,allow_nan=False)+"\n").encode()


def sha(b):
    return hashlib.sha256(b).hexdigest()


def csv_bytes(rows):
    out = io.StringIO()
    writer = csv.DictWriter(out,list(rows[0]),lineterminator="\n")
    writer.writeheader()
    writer.writerows(rows)
    return out.getvalue().encode()


def inputs(square=False):
    products, panel, raw = [], [], []
    for i in range(9):
        app = f"a{i}"
        products.append(dict(app=app,included=int(i<8),score=10-i))
        for j in range(1,9):
            month = "2025-0"+str(j)
            u = app+"-"+month
            x = (i*i+3*j+i*j+j*j)%11
            if square:
                x = [1,3,4,4,4,5,5,7][(i+j-1)%8]
            w = i//4
            y = 3*x + w*x + i + (i*j+2*j*j)%7
            panel.append(dict(unit=u,app=app,month=month,x=x,w=w,z=w,xw=x*w,xz=x*w,x2=x*x,
                              rare=int(i==7)*j,wt=1+j%2,y="" if i==8 and j==1 else y))
            for _ in range(2 if i==8 and j==1 else 1):
                n = len(raw)+1
                raw.append(dict(record="r"+str(n),unit=u,text="合成"+u,account=app,seq=n,positive=x%2))
    return {k+".csv":csv_bytes(v) for k,v in zip(("products","panel","records"),(products,panel,raw))}


def declarations(case,terms,target):
    argv = [PYTHON,"-c","import sys; print(sys.version.split()[0])"]
    flags = {"--spec":{"main":dict(terms=terms),"simple":dict(terms=["x"])}}
    base = dict(outcome="y",terms=terms,fixed_effects=["app"],weights="wt" if case=="weighted" else None,
                sample="original",inference=dict(se_type="cluster",cluster="app"),engine="python",products="original")
    design = [dict(name=t,factors=[dict(column=c,power=2 if t=="x2" else 1)
                                    for c in (list(t) if t in ("xw","xz") else ["x" if t=="x2" else t])])
              for t in terms]
    model = dict(schema="ariadne.model-decl/v1",output="out/model.json",stage=dict(step=0,stage=0),
                 base=base,flags=flags,engines=dict(python=dict(probe="python_version",argv=argv,
                 version=r"^([0-9]+\.[0-9]+\.[0-9]+)$",files=["estimate.py"])),
                 products=dict(table="products.csv",key="app",lists=dict(original=dict(column="included"),
                               reselect=dict(rank_by="score",top=8))),
                 variables={k:dict(source="panel",column=k) for k in "x w z xw xz x2 rare wt y".split()},
                 samples=dict(original=dict(require=[])),design=dict(intercept=False,terms=design,correction="cluster_g",
                 candidates=[dict(name="x"+c,factors=[dict(column="x",power=1),dict(column=c,power=1)])
                             for c in ("w","z")]))
    audit = dict(schema="ariadne.audit/v1",time=dict(column="month",format="YYYY-MM",range=["2025-01","2025-08"]),
                 candidates=dict(table="panel.csv",key="unit",entity="app",time="month"),
                 sources=[dict(id="panel",table="panel.csv",key=["app","month"])],frame=dict(file="out/frame.csv",key="unit"))
    rules = {r:dict(label=r,dedupe=r,weights="unit",missing="complete",threshold="none",restore="none")
             for r in ("exclude","text")}
    levers = dict(schema="ariadne.levers/v1",study="s01",step="estimate",stage=0,gap_exit=3,
                  preview=dict(append=["--preview"],outputs=["out/membership.csv","out/units.csv","out/sample.csv"]),
                  levers=[dict(id="dedupe",kind="enum",position=2,label="合成去重",
                         values={r:dict(argv=r,rule=v) for r,v in rules.items()}),
                          dict(id="definition",kind="option",flag="--definition",default="standard",label="合成定義",
                               values={"standard":dict(label="標準"),"review":dict(label="覆核")})])
    fields = "kept reason_code reason weight in_numerator group representative rule rule_version label_version".split()
    levels = dict(sample=dict(file="outputs/out/sample.csv",key="unit"),
                  unit=dict(file="outputs/out/units.csv",key="unit",columns=dict(product="app",time="month",value="rate",
                            numerator="numerator",denominator="denominator",status="status",in_sample="in_sample")),
                  membership=dict(file="outputs/out/membership.csv",key="record",unit="unit",columns={k:k for k in fields}),
                  record=dict(file="evidence/files/records.csv",key="record",unit="unit",
                              columns=dict(text="text",account="account",order="seq")))
    line = dict(schema="ariadne.lineage/v1",synthetic=True,study=dict(id="s01",question="合成產品使用量有何變化？"),
                branch=dict(id="base",label="合成 S01",parent=None,purpose="合成模型"),
                coefficient=dict(term=target,label="合成 "+target),rules={"exclude":rules["exclude"]},levels=levels,
                theory=dict(nodes=[dict(id=k,label=k,kind="construct") for k in (target,"y")],
                            edges=[{"id":"effect","from":target,"to":"y","kind":"effect","term":target}]),
                flow=dict(nodes=[dict(id="panel",kind="input",label="合成",file="evidence/files/panel.csv",key="unit"),
                                 dict(id="fit",kind="estimate",label="OLS",terms=terms)],
                          edges=[{"id":"source","from":"panel","to":"fit"}]),
                binds=[dict(theory="effect",flow="fit",relation="estimated_by")])
    return model,audit,line,levers


def build_case(work,cli,case):
    work.mkdir(exist_ok=True)
    terms = ["x","w","xz" if case=="ambiguous" else "xw"]
    terms += {"square":["x2"],"rank_drop":["rare"]}.get(case,[])
    target = {"absorbed":"w","ambiguous":"xz","rank_drop":"rare"}.get(case,"xw")
    model,audit,line,levers = declarations(case,terms,target)
    sources = inputs(case=="square")
    sources["estimate.py"] = (ROOT/"estimate.py").read_bytes()
    for name,doc in zip(("model","audit","study.lineage","levers"),(model,audit,line,levers)):
        sources[name+".json"] = dump(doc)
    files = []
    for name,data in sources.items():
        (work/name).write_bytes(data)
        f = dict(path=name,sha256=sha(data),role="script" if name=="estimate.py" else "support")
        if name.endswith(".csv"):
            f.update(role="input",rows=dict(format="csv"))
        files.append(f)
    engine = model["engines"]["python"]
    argv = [PYTHON,"estimate.py","exclude",case,"--spec","main"]
    cmd = dict(workdir=".",pipeline=[argv])
    info = dict(sample="original",model="y ~ "+" + ".join(terms)+" | app",parameters="synthetic cluster app")
    run = subprocess.run(argv,cwd=work,capture_output=True)
    if run.returncode != int(case=="script_failed") or (run.returncode and run.stderr!=b"synthetic failure after fit\n"):
        raise ValueError(case+" script "+run.stderr.decode())
    (work/"old.csv").write_bytes(run.stdout)
    (work/"keys.csv").write_bytes((work/"out/sample.csv").read_bytes())
    outputs = sorted("out/"+p.name for p in (work/"out").iterdir())
    out = "out/estimate.txt"
    ref = dict(kind="output",files={out:"old.csv"},sample_file="keys.csv",spec=info,commands=dict(estimate=cmd),
               file_sha256={f["path"]:f["sha256"] for f in files},
               env={engine["probe"]:subprocess.check_output(engine["argv"],text=True).strip()},values=None,image=None)
    m = dict(schema="ariadne.baseline/v1",study=line["study"]["question"],synthetic=True,confirmation=None,
             target=line["coefficient"],spec=info,files=files,
             env_probes=[dict(name=engine["probe"],argv=engine["argv"],timeout_seconds=30)],
             steps=[dict(name="estimate",role="original",**cmd,stdout=out,timeout_seconds=60,outputs=outputs)],
             extract=dict(block=dict(file=out,start="^term ",start_occurrence=1,end="^END ",require=["^N "]),
                          estimate=dict(occurrence=1,term_field=1,estimate_field=3,se_field=5),
                          n=dict(line="^N ",occurrence=1,field=3),fit=[],sample=dict(file="out/sample.csv",key_cols=["unit"])),
             tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),reference=ref)
    path = work/"manifest.json"
    path.write_bytes(dump(m))
    digest = subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
    m["confirmation"] = dict(by="synthetic-fixture",digest=digest)
    path.write_bytes(dump(m))
    dest = work/"out"
    frame = list(csv.DictReader((dest/"frame.csv").read_text().splitlines()))
    report = json.loads((dest/"model.json").read_bytes())
    faults = []
    if (dest/"flow.json").exists():
        ids = {r["record"]:r["unit"] for r in csv.DictReader(sources["records.csv"].decode().splitlines())}
        for r in csv.DictReader((dest/"record_map.csv").read_text().splitlines()):
            if ids[r["record"]]!=r["unit"]:
                faults.append(r["record"])
        unit_to_key = {r["unit"]:r["app"]+"-"+r["month"] for r in frame}
        for r in csv.DictReader((dest/"sample_map.csv").read_text().splitlines()):
            if unit_to_key[r["unit"]]!=r["sample"]:
                faults.append(r["unit"])
    flags = dict(faults=faults,stderr=run.stderr.decode().strip(),fit=(dest/"fit.json").exists())
    shutil.rmtree(dest)
    return frame,model,report,flags


def model_answer(case,frame,model,report,flags):
    base = model["base"]
    res = fit(frame,model["design"],base["weights"])
    estimates = {r["name"]:r for r in res["terms"]}
    target = report["term"]
    if base["weights"]:
        return dict(state="unsupported_model",alternative="delete_refit_proposal")
    if target in res["absorbed"]:
        return dict(state="structural",reason="absorbed_by_fe",remaining=res["vcov_order"],estimate=None)
    if report["sample"]!=base["sample"]:
        return dict(state="model_mismatch",diffs=["sample"])
    if abs(estimates[target]["se"]-report["inference"]["se"])>1e-8:
        return dict(state="not_reproduced",diffs=["report.se","extract.se"],
                    fit_correct=flags["fit"])
    if flags["stderr"]:
        return dict(state="script_failed",reason=flags["stderr"])
    if flags["faults"]:
        return dict(state="flow_inconsistent",keys=flags["faults"])
    result = dict(state="target_only" if not flags["fit"] else "verified",estimate=estimates[target]["estimate"],
                  se=estimates[target]["se"],absorbed=res["absorbed"],rank=res["rank"])
    if not flags["fit"]:
        result.update(flow="no_step_evidence",correction="cluster_g")
    if case=="paths":
        result["intermediate"] = len([r for r in csv.DictReader(inputs()["panel.csv"].decode().splitlines()) if r["y"]])
    if case in ("base","rank_drop"):
        smaller = [r for r in frame if r["app"]!="a7"]
        refit = fit(smaller,model["design"])
        term = next((t for t in refit["terms"] if t["name"]==target),None)
        result["delete_a7"] = dict(n_after=len(smaller),rank=refit["rank"],change=term["estimate"]-result["estimate"] if term else None,
                                   state="estimated" if term else "not_estimable")
    if case=="base":
        v = {}
        for k in ("x","w","xw"):
            def centered(t):
                return [int(r[t])-sum(int(s[t]) for s in frame if s["app"]==r["app"])/8 for r in frame]
            vals = [int(r[k]) for r in frame]
            total = sum(x*x for x in vals)-sum(vals)**2/len(vals)
            a,b = centered(k),centered("xw" if k=="x" else "x")
            ss = sum(x*x for x in a)
            left = ss-sum(x*y for x,y in zip(a,b))**2/sum(y*y for y in b)
            v[k] = dict(total=total,within=ss,between=total-ss,remaining=left,share=left/total)
        result["variation"] = v
    if case=="square":
        def estimate(c):
            b = math.fsum(x*t["estimate"] for x,t in zip(c,res["terms"]))
            se = math.sqrt(math.fsum(c[i]*c[j]*v for i,row in enumerate(res["vcov"]) for j,v in enumerate(row)))
            delta = 2.3646242515927844*se
            return dict(c=c,estimate=b,se=se,ci=[b-delta,b+delta])
        result["conditional"] = dict(prediction=estimate([1,1,9]),effect=estimate([1,1,10]),gap=estimate([0,1,0]))
    return result


def terrain():
    return dict(separate=[{0:10,1:10},{8:10,9:10}],partial=[{0:10,1:10,2:10},{1:10,2:10,3:10}],
                hole=[{0:10,1:10,9:10,10:10},{4:10,5:10,6:10}],reference=[{0:30,10:10},{8:5,10:10}],
                near=[{0:30,49:10},{50:10,100:30}])


def support(data):
    groups = [[x for x,n in row.items() for _ in range(n)] for row in data]
    xs = sorted(sum(groups,[]))
    def q(p):
        n = p*(len(xs)-1)
        lo,hi = math.floor(n),math.ceil(n)
        return xs[lo]+(xs[hi]-xs[lo])*(n-lo)
    h = (q(.75)-q(.25))/10
    grid = sorted({q(i/10) for i in range(11)})
    def flags(x):
        return [sum(abs(y-x)<=h for y in group)>=5 and min(group)<=x<=max(group) for group in groups]
    valid = [x for x in grid if all(flags(x))]
    return dict(common_support=bool(valid),references=valid,reference_supported=flags(q(.5)),
                gap_positions=valid if all(flags(q(.5))) else [],
                near=[[sum(abs(x-y)<=h for y in g) for g in groups] for x in grid])


def identity(value):
    return sha(json.dumps(value,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode())


def coverage(dest):
    values = ["plain","control","trend","full"]
    cases = dict(middle=[1,-1,1,1],all=[1]*4,ends=[1,None,None,1],zero=[1,0,1,1],missing=[1,None,1,1],
                 conflict=[1,1,1,1],constrained=[1,1,None,1],period=[1,1,1,1],neutral=[0,-1,1,0])
    doc = dict(synthetic=True,levers=[dict(id="spec",target="command_flag",name="--spec",values=values)],
               flags={v:dict(terms=["x"]+["c"+str(j) for j in range(i)]) for i,v in enumerate(values)},
               fixed=dict(period=["2025-01","2025-08"],sample="original",engine="python"),cases={})
    doc["term"]="x"
    model = dest/"models/base"
    doc["fixed"].update(input_sha256=sha((model/"panel.csv").read_bytes()),
        script_sha256=sha((model/"estimate.py").read_bytes()),dependency_sha256=sha((model/"products.csv").read_bytes()),
        command=[PYTHON,"estimate.py","exclude","base"],sample_rule="complete+listed",
        model=dict(outcome="y",fixed_effects=["app"],intercept=False,correction="cluster_g"),
        settings=dict(weights=None,products="original",cluster="app",se_type="cluster"))
    answers = {}
    for name,bs in cases.items():
        rows,states,excluded = [],{},[]
        for i,(key,b) in enumerate(zip(values,bs)):
            if name=="constrained" and i==2:
                continue
            if b is not None:
                opts = dict(doc["fixed"])
                if name=="period" and i==1:
                    opts["period"] = ["2025-02","2025-08"]
                    excluded.append(dict(index=i,fields=["period"]))
                changes = [dict(lever="spec",old=values[0],new=key)] if i else []
                rows.append(dict(run=name+"-"+key,term=doc["term"],changes=changes,argv=["--spec",key],terms=doc["flags"][key]["terms"],estimate=b,se="0.2",**opts))
            if b is None or name=="period" and i==1:
                state = "no_result"
            elif name=="conflict" and i==1:
                state = "conflict"
                rows.append(dict(rows[-1],run=name+"-repeat",estimate=-1))
            elif b==0:
                state = "zero"
            elif bs[0]==0:
                state = "negative" if b<0 else "positive"
            else:
                state = "same" if b==bs[0] else "opposite"
            states[key] = state
        constraints = [dict(when=dict(spec="trend"),allow=dict(spec=["full"]))] if name=="constrained" else []
        base = dict(run=rows[0]["run"],sha256=identity(rows[0]))
        for row in rows:
            row["base"]=base
        doc["cases"][name] = dict(base=base,constraints=constraints,observations=rows)
        checked = [bs[values.index(k)] for k,v in states.items() if v not in ("no_result","conflict")]
        worst = min(checked) if bs[0] else None
        answers[name] = dict(legal=len(states),enumerated=True,checked=len(checked),states=states,not_comparable=excluded,
                             counts={v:list(states.values()).count(v) for v in sorted(set(states.values()))},
                             uncovered=[k for k,v in states.items() if v in ("no_result","conflict")],
                             worst_checked=worst,worst_overall=worst if len(checked)==len(states) else None,
                             bounds=None if bs[0] else [min(checked),max(checked)])
    return doc,answers


def story(dispatch):
    questions = ["合成需求","合成定價","合成留存","合成渠道"]
    nodes = []
    for i in range(40):
        n = "n"+str(i)
        nodes.append(dict(id=n,question=questions[i//10],kind={0:"run",1:"proposal",2:"proposal",
                          3:"proposal",4:"run"}.get(i,"branch"),parent="n"+str(i-1) if i%10 and i!=3 else None))
    left = dict(lever="dedupe",old="exclude",new="text")
    right = dict(lever="definition",old="standard",new="review")
    for i,changes in enumerate(([left],[right],[left,right]),1):
        nodes[i]["request"]=dict(base="base",changes=changes)
    nodes[2]["parent"]="n0"
    nodes[11]["parent"]="n12"
    obj = dict(synthetic=True,nodes=nodes,merge=dict(cell="n3",parents=["n1","n2"],common_base="n0",produced=["n4"]),
               alternate=dict(child="n8",parent="n6"),archive=["n7"],rejections={"n2":"樣本期不符"},
               seat=dict(role="researcher",participated=True,exposed=False),
               rounds=[dict(id="sealed",protected=True,closed=True,expanded=False,ruling=None),
                       dict(id="argument",protected=True,closed=True,expanded=True,ruling=None),
                       dict(id="decided",protected=True,closed=True,expanded=True,ruling="keep")],
               decisions=["deadline","conflict"],notifications=["exact","wrong_origin","old_preview","no_ref"],
               progress=[{"datasets/d1/events.jsonl":8,"datasets/d2/events.jsonl":2,"jobs/n4/events.jsonl":1,"jobs/n0/events.jsonl":1},
                         {"datasets/d1/events.jsonl":3,"datasets/d2/events.jsonl":4,"jobs/n4/events.jsonl":2,"jobs/n0/events.jsonl":3}],
               away=dict(left="2025-05-01T01:00:00Z",returned="2025-05-01T03:00:00Z",
                         completions={n:dict(source="jobs/"+n+"/events.jsonl",seq=3,at=at) for n,at in
                                      (("n4","2025-05-01T02:00:00Z"),("n0","2025-05-01T00:00:00Z"))}),
               signals=["heartbeat","heartbeat"],support=terrain())
    cycle = set()
    for n in nodes:
        path = []
        while n:
            if n["id"] in path:
                cycle.update(path[path.index(n["id"]):])
                break
            path.append(n["id"])
            n = nodes[int(n["parent"][1:])] if n["parent"] else None
    request = dispatch["request"]
    pending = [k for k in request["needs"] if k not in request["granted"]]
    if request["amount"]>request["available"]:
        pending.append("budget_confirm")
    merged = [n for n in dispatch["notices"] if n and n["requirement"] in pending and n["same_step"]
              and (n["attempt"] is None or n["attempt"]==max(request["preview_attempts"]))]
    for r in obj["rounds"]:
        if r["closed"] and not r["ruling"]:
            pending.append("dispute" if r["expanded"] else "researcher_input")
    pending += obj["decisions"]
    away = obj["away"]
    m = obj["merge"]
    routes = []
    for parent in m["parents"]:
        route = [m["cell"],m["produced"][0]]
        while parent:
            route.insert(0,parent)
            parent = nodes[int(parent[1:])]["parent"]
        routes.append(route)
    routes.sort()
    return obj,dict(ancestor_paths=routes,cycles=sorted(cycle),parents=m["parents"],conflicts=["n8"],
                    rejected=sorted(obj["rejections"]),archived=sorted(obj["archive"]),
                    progress={k:max(row[k] for row in obj["progress"]) for k in obj["progress"][0]},
                    pending=sorted(pending),unknown=len(dispatch["notices"])-len(merged),
                    groups=[sum(n["question"]==q for n in nodes) for q in questions],
                    unseen=sorted(n for n,t in away["completions"].items() if all(t["seq"]>snap.get(t["source"],0) for snap in obj["progress"])),
                    heartbeat=next((s for s in reversed(obj["signals"]) if s!="heartbeat"),None))


def waiting(folder,dispatch):
    def ref(path,kind,key,version):
        return dict(study=dict(id="s01",synthetic=True),kind=kind,id=key,version=version,sha256=sha((folder/path).read_bytes()))
    rows = []
    def add(kind,obj,step,binding,notes=None):
        ident = dict(obligation=kind,object=obj,origin_step=step,binding_sha256=binding)
        rows.append(dict(obligation=kind,identity=ident,also_from=notes or [],question=None,options=None,reason=None,decide_by=None,evidence=None))
    for p in folder.glob("*.round.json"):
        data = json.loads(p.read_bytes())
        k = p.name.split(".")[0]
        if data["closed"] and not (folder/(k+".ruling.json")).exists():
            if (folder/(k+".round_events.jsonl")).exists():
                add("dispute",data["question"],"",sha(p.read_bytes()))
            elif data["protected"]:
                add("researcher_input",ref(p.name,"round",k,0),"",sha(p.read_bytes()))
    for p in folder.glob("*.notification.json"):
        notice = json.loads(p.read_bytes())
        obj = ref("plan.json","plan","night",1)
        add(notice["reason"],obj,"",obj["sha256"])
    source = json.loads((folder/"pending.json").read_bytes())
    key = source["proposal"]
    for kind in source["required"]:
        preview = max(source["previews"]) if kind=="run_authorization" else None
        suffix = "/preview/"+str(preview) if preview else "/pending"
        matches = [name for name,n in zip(("exact","wrong_origin","old_preview","no_ref"),dispatch["notices"])
                   if n and n["same_step"] and n["requirement"]==kind and n["attempt"]==preview]
        add(kind,key,source["origin_step"],key+suffix,matches)
    add("budget_confirm","budget","budget","budget/job")
    return sorted(rows,key=lambda r:(r["obligation"],identity(r["identity"]["object"]),
                                     r["identity"]["origin_step"],r["identity"]["binding_sha256"]))


def access(usage):
    def stamp(hour):
        return f"2025-07-01T{hour:02d}:00:00Z"
    def policy(what,subject,keep=False,**kw):
        return dict(kind=what,subject=subject,keep_original=False,keep_derived=keep,keep_citation=True,
                    by="researcher",**kw)
    events = [policy("license","paper",expires_at=stamp(10),basis="synthetic"),
              policy("revoke","may",True,reason="withdrawn"),policy("revoke","may",True,reason="withdrawn"),
              dict(kind="restore",settles=2,by="researcher"),
              policy("license","paper",expires_at=None,basis="renewal")]
    for i,e in enumerate(events):
        e.update(seq=i+1,at=stamp([1,2,3,4,12][i]))
    owners = dict(raw=["may","june"],mixed=["may","june"],selection=["may"],proposal=["may"],
                  visible=["may"],share=["may"],base=["may"],child=["base"],grandchild=["child"],
                  version=["may","june"],passage=["paper"],external=["other"])
    files = []
    for k,links in owners.items():
        kind = ("derived" if k in ("child","grandchild") else "fragment" if k in ("selection","passage")
                else "copy" if k in ("proposal","visible","share") else "original")
        files.append(dict(path=k,kind=kind,via=links,content="合成"+("raw" if k=="external" else k),
                          mixed=k=="mixed"))
    data = dict(synthetic=True,log=events,clock=[stamp(9),stamp(11),stamp(8),stamp(12)],
                captures=[dict(batch=m,record="feed:01",text="合成相同文字",collected_at=f"2025-0{i}-01T00:00:00Z")
                          for i,m in ((5,"may"),(6,"june"))],
                files=files,erase=["selection","proposal","visible","share","base"],interrupt=2,
                replacements={"visible":"新內容"},later_missing=["visible"],running=[
                    dict(id="pending-run",kind="job",input="may"),dict(id="share-lease",kind="export",input="may")],
                steps=[dict(action="request"),dict(action="stop",id="pending-run"),
                       dict(action="terminal",id="pending-run",outcome="access_revoked",quarantined=True),
                       dict(action="release",id="share-lease"),dict(action="delete")],
                authorization=dict(limit=usage["limit"],source="authorization-use.json"))
    # Work from the remaining revocations after explicit settlements.
    revoked = [e for e in events if e["kind"]=="revoke" and not any(s.get("settles")==e["seq"] for s in events)]
    affected = {e["subject"] for e in revoked}
    impacted = []
    for f in files:
        if affected.intersection(f["via"]):
            impacted.append(f)
            affected.add(f["path"])
    shared = [f["path"] for f in impacted if set(f["via"])-affected and not f["mixed"]]
    erased = [k for k in data["erase"] if k not in data["replacements"]]
    high = 0
    denied = []
    for when in data["clock"]:
        high = max(when,high) if high else when
        lic = [e for e in events if e["kind"]=="license" and e["at"]<=high][-1]
        denied.append(bool(lic["expires_at"] and lic["expires_at"]<=high))
    blocked = sorted(x["id"] for x in data["running"] if x["input"] in affected)
    stopped = set()
    waiting_ids = set(blocked)
    for step in data["steps"]:
        if step["action"]=="stop":
            stopped.add(step["id"])
        if step["action"]=="release" or (step["action"]=="terminal" and step["id"] in stopped
                and step["quarantined"] and step["outcome"]=="access_revoked"):
            waiting_ids.remove(step["id"])
    if waiting_ids:
        raise ValueError("access.json.steps: in_flight")
    journal = []
    for i,k in enumerate(data["erase"]):
        for state in (["changed"] if k in data["replacements"] else ["deleting","deleted"]):
            journal.append(dict(seq=len(journal)+1,path=k,item=i,sha256=sha(next(
                f["content"].encode() for f in files if f["path"]==k)),state=state))
    used = {usage["use"]["request_id"]:usage["use"]["result"]["run"]}
    eligible = [f["path"] for f in impacted if f["kind"]!="derived" and not f["mixed"] and f["path"] not in shared]
    erase_derived = [dict(run=k,erased=k in affected,rerun_allowed=k not in affected)
                     for k in used.values()]
    expired_paths = [f["path"] for f in files if "paper" in f["via"] and denied[1]]
    runs = [dict(usage["base"],seq=step["seq"],state="deleted") for step in journal
            if step["path"]==usage["base"]["run"] and step["state"]=="deleted"]
    other = runs.copy()
    seq = len(journal)
    for path in sorted(f["path"] for f in impacted if f["kind"]=="derived"):
        if path in data["replacements"]:
            seq+=1
            continue
        seq+=2
        if path in used.values():
            other.append(dict(usage["use"]["result"],seq=seq,state="deleted"))
    return data,dict(refused=dict(status="in_flight",running=blocked,events=[]),
                     after_terminal=dict(status="ready",running=[],events=journal,runs=runs,alternative_runs=other),
                     citations=sorted({e["subject"] for e in revoked+[events[0]] if e["keep_citation"]}),
                     proposal_retained=[dict(run=k,erased=k in erased,rerun_allowed=False) for k in used.values()],
                     proposal_after_erase=erase_derived,expired_only=expired_paths,erasable=sorted(eligible),
                     before=dict(status="in_flight" if blocked else "ready",quarantine=blocked),
                     overlap=len(revoked),expired=denied[1],rollback=denied[2],renewed=not denied[3],
                     shared=sorted(shared),mixed=sorted(f["path"] for f in impacted if f["mixed"]),
                     changed=sorted(data["replacements"]),interrupted=data["erase"][:data["interrupt"]-1],
                     recovered=erased,missing=sorted(set(data["later_missing"])-set(erased)),
                     may="may" in affected,june="june" in affected,used=len(used),
                     running=blocked,retained=sorted(f["path"] for f in impacted if f["kind"]=="derived"),
                     descendants=sorted(k for k in affected if k in ("child","grandchild")),
                     same_content=sorted(f["path"] for f in files if f not in impacted and f["content"] in [g["content"] for g in impacted]))


def legacy(dest,cli):
    """Minimal synthetic archive for script history, independent of the model cases."""
    folder = dest/"legacy"
    body = b'read.csv("absent.csv")\nread.csv(variable)\n'
    files = {k:body for k in ("a/analyse.R","b/analyse.R","c/analyse.R","old.R","gone.R")}
    files["gone.R"]+=b"# revised\n"
    scripts = {k:sha(v) for k,v in files.items()}
    files["input.csv"]=b"unit,x\nu,1\nv,3\n"
    files["estimate.py"]=b'''"""Synthetic historical script inventory."""
import csv
from pathlib import Path
rows=list(csv.DictReader(Path("input.csv").read_text().splitlines()))
Path("out").mkdir(exist_ok=True)
Path("out/sample.csv").write_text("unit\\n"+"".join(r["unit"]+"\\n" for r in rows))
print("term estimate se")
print("x",sum(int(r["x"]) for r in rows)/len(rows),1)
print("N",len(rows))
print("END")
'''
    entries = []
    for name,data in files.items():
        path = folder/name
        path.parent.mkdir(parents=True,exist_ok=True)
        path.write_bytes(data)
        entry = dict(path=name,sha256=sha(data),role="input" if name=="input.csv" else "script")
        if name=="input.csv":
            entry["rows"]=dict(format="csv")
        entries.append(entry)
    m = json.loads((dest/"models/base/manifest.json").read_bytes())
    m.update(study="合成歷史腳本",files=entries,target=dict(term="x",label="合成均值"),
             spec=dict(sample="original",model="mean(x)",parameters="synthetic"),confirmation=None)
    cmd = dict(workdir=".",pipeline=[[PYTHON,"estimate.py"]])
    m["steps"][0].update(cmd,outputs=["out/sample.csv"])
    rule = m["extract"]
    rule["estimate"].update(estimate_field=2,se_field=3)
    rule["n"]["field"]=2
    rule["block"]["end"]="^END"
    m["reference"].update(commands=dict(estimate=cmd),spec=m["spec"],file_sha256={e["path"]:e["sha256"] for e in entries})
    (folder/"old.csv").write_bytes(b"term estimate se\nx 2.0 1\nN 2\nEND\n")
    (folder/"keys.csv").write_bytes(b"unit\nu\nv\n")
    path = folder/"manifest.json"
    path.write_bytes(dump(m))
    value = subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
    m["confirmation"]=dict(by="synthetic-fixture",digest=value)
    path.write_bytes(dump(m))
    return scripts


def project(folder,old,scripts):
    a = old.decode().splitlines()
    term,b,se,_,_ = a[1].split(" , ")
    n = a[2].split(" , ")[1]
    table = f"{term} & {b} & {se} & {n}"
    # Portable black-and-white bitmap for the transcription case.
    glyphs = dict(zip("0123456789.- ",[31599,11415,29671,29647,23497,31183,31215,29257,31727,31695,2,448,0]))
    text = " ".join([b,se,n])
    pixels = [" ".join(str(glyphs[c]>>(14-3*y-x)&1) if x<3 else "0" for c in text for x in range(4)) for y in range(5)]
    code = b'read.csv("absent.csv")\nread.csv(variable)\n'
    contents = {"a/old.csv":old,"b/old.csv":old.replace(b"N , 64",b"N , 65"),
                "table.tex":("\\begin{tabular}{lrrr}\n"+table+" "+chr(92)*2+"\n\\end{tabular}\n").encode(),
                "scan.pbm":("P1\n"+str(len(text)*4)+" 5\n"+"\n".join(pixels)+"\n").encode(),
                "a/analyse.R":code,"b/analyse.R":code+b"# revised\n","new.R":code,
                "secrets/marker.txt":b"SYNTHETIC-S01-PRIVATE-71F", "raw.dta":b"synthetic opaque\n"}
    for name,body in contents.items():
        (folder/name).parent.mkdir(parents=True,exist_ok=True)
        (folder/name).write_bytes(body)
    (folder/"outside").symlink_to("../story.json")
    metadata = dict(spec="main",sample_period=["2025-01","2025-08"],script="estimate.py",source="panel.csv")
    columns = {}
    states = {}
    for k in ("confirmed","different_period","no_script","wrong_n","image","other_column","latex","namesake"):
        src = dict(image="scan.pbm",latex="table.tex",namesake="b/old.csv",wrong_n="b/old.csv").get(k,"a/old.csv")
        item = dict(metadata,file=src,column="B" if k in ("other_column","namesake") else "A",confirmed=True)
        if k=="different_period":
            item["sample_period"]=["2025-02","2025-08"]
        if k=="no_script":
            item["script"]=None
        if k=="image":
            item.update(transcribed_by="researcher",values=[b,se,n])
        columns[k]=item
        states[k] = ("contradicted" if item["sample_period"]!=metadata["sample_period"] else
                     "candidate" if src=="b/old.csv" and item["column"]=="A" else
                     "reproduced" if item["script"] and item["column"]=="A" and old==contents[src] else "numeric_match")
    manifest = json.loads((folder.parent/"models/base/manifest.json").read_bytes())
    comparison = dict(manifest=identity(manifest),reproduced=True,reference_sha256=sha(old),
                      readings=dict(estimate=dict(line=2,field=3,raw=b),se=dict(line=2,field=5,raw=se),
                                    n=dict(line=3,field=3,raw=n)))
    gaps = {}
    for k,state in states.items():
        if state=="numeric_match":
            row = columns[k]
            reasons = []
            if not row["script"] or row.get("transcribed_by"):
                reasons.append("metadata")
            if contents[row["file"]]!=old:
                reasons.append("reference")
            if row["column"]!="A":
                reasons.append("column")
            gaps[k]=reasons
    states["gaps"]=gaps
    inventory = dict(same_name=[["a/analyse.R","b/analyse.R"],["a/old.csv","b/old.csv"]],
                     duplicates=[sorted(k for k in contents if contents[k]==code)],missing=["absent.csv"],
                     skipped=["outside","secrets"],scripts={k:("same" if sha(contents.get(k,b""))==v else
                     "changed" if k in contents else "moved_candidate" if k.endswith("/analyse.R") else
                     "renamed" if k=="old.R" else "missing") for k,v in scripts.items()})
    return dict(synthetic=True,columns=columns,comparison=comparison,scripts=scripts,mapped={"old.R":"new.R"}),inventory,states




def sources(folder,plot,policies):
    """Publish only records for the still synthetic P07, P08, P11 and S01 contracts."""
    folder.mkdir()
    study = dict(id="s01",synthetic=True)
    def compact(obj):
        return json.dumps(obj,ensure_ascii=False,sort_keys=True,separators=(",",":")).encode()
    def put(name,data):
        payload = data if isinstance(data,bytes) else dump(data)
        (folder/name).write_bytes(payload)
        return sha(payload)
    def ref(kind,key,name,body,version=0):
        return dict(kind=kind,id=key,study=study,version=version,sha256=put(name,body))
    paper = ref("source","paper","source.json",dict(study=study,request_id="synthetic-paper",text="合成文獻"),1)
    subjects = {"paper":dict(kind="source",ref=paper)}
    previous = None
    for capture in policies["captures"]:
        alias = capture["batch"]
        at = capture["collected_at"]
        name = "feed.csv"
        body = csv_bytes([dict(external_id=capture["record"].split(":")[1],text=capture["text"])])
        file = dict(name=name,bytes=len(body),rows=1,sha256=put(name,body))
        key = dict(study=study,source="feed",collected_at=at,
                   window=dict(start="2025-04-01T00:00:00Z",end="2025-05-01T00:00:00Z",tz="UTC"),
                   files=[file],corrects=None)
        batch = sha(compact(key))[:16]
        coverage = dict(expected_pages=1,received_pages=1,truncated=False,duplicates=0,failures=[],status="complete")
        captures = dict(record=capture["record"],version=1,file=0,row=2,original=capture["text"],
                        event_at="2025-04-03T00:00:00Z",captured_at=at,available_at=at,arrived_at=at)
        manifest = dict(schema="ariadne.rawbatch/v1",source="feed",files=[file],collected_at=at,window=key["window"],
                        mode="partial",deletions=[],allowed_uses=["original","derived"],arrived_at=at,previous=previous,
                        corrects=None,coverage_sha256=put(alias+".coverage.json",coverage),
                        captures_sha256=put(alias+".captures.jsonl",compact(captures)+b"\n"))
        previous = ref("batch",batch,alias+".batch.json",manifest)
        subjects[alias]=dict(kind="batch",ref=previous)
    put("log.jsonl",b"".join(compact(dict(e,subject=subjects[e["subject"]]) if "subject" in e else e)+b"\n"
                            for e in policies["log"]))
    # Input recipes remain separate from real P04 jobs and time-dependent proposal versions.
    issue = ref("question","issue","question.json",dict(study=study,request_id="issue",question="保留哪個設定？"),1)
    for r in plot["rounds"]:
        name = r["id"]
        put(name+".round.json",dict(study=study,request_id="round-"+name,question=issue,
                                    protected=r["protected"],closed=r["closed"]))
        if r["expanded"]:
            put(name+".round_events.jsonl",compact(dict(type="expanded",request_id="reveal-"+name)) + b"\n")
        if r["ruling"]:
            put(name+".ruling.json",dict(request_id="rule-"+name,base_version=0,outcome=r["ruling"],
                                         basis=[],proposals=[],reason="合成覆核"))
    plan = ref("plan","night","plan.json",dict(study=study,request_id="night",deadline=plot["away"]["returned"]),1)
    for reason in plot["decisions"]:
        identity = dict(study=study,batch="night",item="timing",reason=reason)
        refers = dict(obligation=reason,object=plan,origin_step="",binding_sha256=plan["sha256"])
        put(reason+".notification.json",dict(identity,id=sha(compact(identity)),kind="decision",status="pending",
                                             request_id="notice-"+reason,refers_to=refers))


# Digests of the archived bytes, written down here. Never compute them from access.json.
ARCHIVED = dict(base="dcdb1b8dc0f4ddd3c0b47c98daf53a10dcbb036bd396fdd34218a7f12e7e51bd",
                child="4082ef1a3f26b07b2666dc0fa33a9d8eb9cb8f5b874a676124bace29fb79b191")


def registry():
    origin = dict(authorization="authorization/n3",item=0,request_id="s01-run",
                  base_run="base",base_run_sha256="base/run.json")
    return dict(synthetic=True,runs=[dict(run=k,run_sha256=k+"/run.json",status="succeeded",content_sha256=v,
                                          derivation=origin if k=="child" else None) for k,v in ARCHIVED.items()])


def assemble(dest,cli):
    dispatch = dict(synthetic=True,request=dict(proposal="n1",preview_attempts=[1,2],
                    needs=["run_authorization","tool_grant"],granted=[],amount=1,available=0),
                    notices=[dict(requirement="tool_grant",attempt=None,same_step=True),
                             dict(requirement="run_authorization",attempt=2,same_step=False),
                             dict(requirement="run_authorization",attempt=1,same_step=True),None])
    (dest/"dispatch.json").write_bytes(dump(dispatch))
    plot,tree = story(dispatch)
    policies,impact = access(json.loads((ROOT/"sources/authorization-use.json").read_bytes()))
    sources(dest/'sources',plot,policies)
    (dest/"sources/archives.json").write_bytes(dump(registry()))
    for frozen in FROZEN:
        shutil.copyfile(ROOT/"sources"/frozen,dest/"sources"/frozen)
    tree["details"]=waiting(dest/"sources",dispatch)
    models = {}
    operations = {}
    for key in CASES:
        operations[key] = dict(scale=1.01 if key.startswith("inflated") else 1,
                    exit="synthetic failure after fit" if key=="script_failed" else None,
                    sample="other" if key=="mismatch" else None,record=[[0,1]] if key=="broken_map" else [],
                    sample_swap=[[0,1],[1,0]] if key=="swapped" else [],
                    drop="a7" if key in ("base","rank_drop") else None,variation=key=="base")
    (dest/"operations.json").write_bytes(dump(operations))
    (dest/"models").mkdir()
    for case in CASES:
        frame,model,report,flags = build_case(dest/"models"/case,cli,case)
        models[case] = model_answer(case,frame,model,report,flags)
        target = report["term"]
        cols = {c["name"]:[math.prod(int(row[f["column"]])**f["power"] for f in c["factors"])
                           for row in frame] for c in model["design"]["candidates"]}
        same = sorted(k for k,v in cols.items() if v==cols.get(target))
        if len(same)>1:
            models[case]["ambiguous_in_sample"]=same
    switches,combinations = coverage(dest)
    old,inventory,states = project(dest/"project",(dest/"models/base/old.csv").read_bytes(),legacy(dest,cli))
    raw = list(csv.DictReader(inputs()["records.csv"].decode().splitlines()))
    duplicates = [r for r in raw if sum(s["text"]==r["text"] for s in raw)>1]
    empty = sorted({r["unit"] for r in duplicates}-{r["unit"] for r in raw if r not in duplicates})
    excluded = [r["record"] for r in duplicates]
    counts = {}
    for r in csv.DictReader(inputs()["panel.csv"].decode().splitlines()):
        causes = [k for k,flag in (("empty_unit",r["unit"] in empty),("not_listed",r["app"]=="a8"),
                  ("missing_input",not r["y"])) if flag]
        if causes:
            key = "|".join(causes)
            counts[key] = counts.get(key,0)+1
    answer = dict(synthetic=True,models=models,tree=tree,inventory=inventory,old=states,coverage=combinations,
                  access=impact,flow=dict(excluded=excluded,empty_unit=empty,overlap=counts),
                  support={k:support(v) for k,v in plot["support"].items()})
    for f,obj in (("story",plot),("access",policies),("coverage",switches),("tables",old),("expected",answer)):
        (dest/(f+".json")).write_bytes(dump(obj))


FROZEN = {'authorization.json': '183fc9ed0e4e8971e96daeba56dd1ca51cbea9c18bd15cb01d59e2c84d043de1',
          'authorization-use.json': 'b8407bd623f88f5b278053359c6d8ca0e918a6b61c05d9714128b2964140d68e', 'pending.json': 'aaeeabefd506677eda83718c3bb6733743178714429ac84905c7a802c7fab25c'}


def preflight():
    # The only non-generated inputs here are projections of live evidence.
    names = {*FROZEN,"archives.json","question.json","plan.json","log.jsonl",
             "source.json","feed.csv","decided.ruling.json"}
    names.update(k+".round.json" for k in ("decided","argument","sealed"))
    names.update(k+".round_events.jsonl" for k in ("decided","argument"))
    names.update(k+".notification.json" for k in ("deadline","conflict"))
    names.update(k+suffix for k in ("may","june") for suffix in (".batch.json",".coverage.json",".captures.jsonl"))
    existing = {p.name for p in (ROOT/"sources").iterdir() if not p.name.startswith("._")}
    if names!=existing:
        sys.exit("sources/"+sorted(names^existing)[0]+" unexpected or missing record")
    from contracts import parse, require, Invalid
    def read(name):
        return parse((ROOT/"sources"/name).read_bytes(),"sources/"+name)
    try:
        issue = read("question.json")
        plan = read("plan.json")
        for name in sorted(names):
            path = ROOT/"sources"/name
            if path.is_symlink() or not path.is_file():
                sys.exit("sources/"+name+" regular record")
            if name.endswith(".round.json"):
                row = read(name)
                ref = row["question"]
                require(ref["id"]==issue["request_id"] and ref["kind"]=="question" and
                        ref["sha256"]==sha((ROOT/"sources/question.json").read_bytes()),name+".question","round source")
            elif name.endswith(".notification.json"):
                row = read(name)
                ref = row["refers_to"]
                require(ref["obligation"]==row["reason"] and ref["object"]["id"]==plan["request_id"] and
                        ref["object"]["sha256"]==ref["binding_sha256"]==sha((ROOT/"sources/plan.json").read_bytes()),
                        name+".refers_to","plan binding")
        usage = read("authorization-use.json")
        use = usage["use"]
        require(usage["request"]=={k:v for k,v in use.items() if k!="result"} and
                usage["receipt"]==dict(use["result"],request_id=use["request_id"]) and
                identity(usage["receipt"])==usage["receipt_sha256"] and
                usage["base"]["run_sha256"]==use["base_run_sha256"],
                "sources/authorization-use.json.use","request, receipt and baseline")
    except (KeyError,TypeError,Invalid) as e:
        sys.exit("sources/ "+str(e)+" invalid reference")
    # Bind the inputs to the independently observed P03/P04 projections.
    for name,expected in FROZEN.items():
        path = ROOT/"sources"/name
        if path.is_symlink() or not path.is_file() or sha(path.read_bytes())!=expected:
            sys.exit("sources/"+name+" normalized request or receipt")


def contents(root):
    paths=set()
    for name in ("models","project","sources","legacy"):
        if (root/name).is_symlink():
            sys.exit(name+" symbolic link")
        paths.add(Path(name))
        for parent,dirs,files in os.walk(root/name):
            dirs[:]=[d for d in dirs if not d.startswith("._")]
            for item in dirs+files:
                if not item.startswith("._"):
                    paths.add((Path(parent)/item).relative_to(root))
    return paths


def destinations():
    seen={}
    for rel in sorted(contents(ROOT)|{Path(n) for n in ("expected.json","operations.json","story.json",
                        "tables.json","dispatch.json","coverage.json","access.json","estimate.py")}):
        path=ROOT/rel
        if rel==Path("project/outside") and path.is_symlink() and os.readlink(path)=="../story.json":
            continue
        if path.is_symlink():
            sys.exit(str(rel)+" symbolic link")
        if path.is_dir() and rel.parts[0] in ("models","project","sources","legacy"):
            continue
        if rel==Path("expected.json") and not path.exists():
            continue
        if not path.is_file():
            sys.exit(str(rel)+" regular file required")
        stat=path.stat()
        inode=stat.st_dev,stat.st_ino
        if inode in seen:
            sys.exit(str(rel)+" same file as "+str(seen[inode]))
        seen[inode]=rel
        # A source such as contracts.py need not itself be a generated file.
        if stat.st_nlink>1:
            for other in ROOT.rglob("*"):
                if other!=path and not other.is_symlink() and path.samefile(other):
                    sys.exit(str(rel)+" same file as "+str(other.relative_to(ROOT)))


def main():
    destinations()
    preflight()
    with tempfile.TemporaryDirectory() as tmp:
        tmp = Path(tmp)
        cli = tmp/"ariadne"
        subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
        dest = tmp/"fixture"
        dest.mkdir()
        assemble(dest,cli)
        destinations()
        difference = contents(ROOT)^contents(dest)
        if difference:
            sys.exit(str(sorted(difference)[0])+" unexpected or missing source")
        # Validate all sources against the independently constructed scenario before publication.
        paths = [p.relative_to(dest) for p in dest.rglob("*") if p.is_file() or p.is_symlink()]
        for rel in paths:
            path = ROOT/rel
            if rel.name=="expected.json":
                continue
            if path.is_symlink() or (dest/rel).is_symlink():
                if (path.is_symlink() or path.exists()) and not (path.is_symlink() and (dest/rel).is_symlink()
                        and os.readlink(path)==os.readlink(dest/rel)):
                    sys.exit(str(rel)+" external link")
            elif not path.is_file() or path.read_bytes()!=(dest/rel).read_bytes():
                sys.exit(str(rel)+" synthetic source differs")
        for rel in paths:
            path = ROOT/rel
            path.parent.mkdir(parents=True,exist_ok=True)
            if (dest/rel).is_symlink():
                if not path.is_symlink():
                    path.symlink_to(os.readlink(dest/rel))
            elif not path.exists() or path.read_bytes()!=(dest/rel).read_bytes():
                path.write_bytes((dest/rel).read_bytes())
        print("PASS synthetic S01",len(paths),"files",len(CASES),"models")


if __name__=="__main__":
    main()
