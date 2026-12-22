"""Handwritten premises for synthetic inputs only. Paths are relative to a case."""
from contracts import canonical, digest, equal, require, unique

# Per-case isolation: only the columns indicated here may diverge.
# mode -> (additional term, target, weight, report scale, missing fit, other intervention)
CASES = {
    "base": (None,"xw",None,1,False,None),
    "paths": (None,"xw",None,1,False,"split"),
    "broken_map": (None,"xw",None,1,False,"record"),
    "swapped": (None,"xw",None,1,False,"sample"),
    "legacy": (None,"xw",None,1,True,None),
    "inflated": (None,"xw",None,1.01,False,None),
    "inflated_legacy": (None,"xw",None,1.01,True,None),
    "absorbed": (None,"w",None,1,False,None),
    "ambiguous": (None,"xz",None,1,False,None),
    "square": ("x2","xw",None,1,False,None),
    "rank_drop": ("rare","rare",None,1,False,None),
    "weighted": (None,"xw","wt",1,False,None),
    "mismatch": (None,"xw",None,1,False,"sample_report"),
    "script_failed": (None,"xw",None,1,False,"exit"),
}
PROBE = ["/usr/bin/python3","-c","import sys; print(sys.version.split()[0])"]
AUDIT = dict(schema="ariadne.audit/v1",frame=dict(file="out/frame.csv",key="unit"),
             time=dict(column="month",format="YYYY-MM",range=["2025-01","2025-08"]),
             sources=[dict(id="panel",table="panel.csv",key=["app","month"])],
             candidates=dict(table="panel.csv",key="unit",entity="app",time="month"))
RULES = {k:dict(label=k,dedupe=k,weights="unit",missing="complete",threshold="none",restore="none")
         for k in ("text","exclude")}
LEVERS = dict(schema="ariadne.levers/v1",study="s01",step="estimate",stage=0,gap_exit=3,
              preview=dict(append=["--preview"],outputs=["out/membership.csv","out/units.csv","out/sample.csv"]),
              levers=[dict(id="dedupe",kind="enum",position=2,label="合成去重",
                           values={k:dict(argv=k,rule=r) for k,r in RULES.items()}),
                      dict(id="definition",kind="option",flag="--definition",default="standard",label="合成定義",
                           values=dict(standard=dict(label="標準"),review=dict(label="覆核")))])
LEVELS = dict(sample=dict(file="outputs/out/sample.csv",key="unit"),
              unit=dict(file="outputs/out/units.csv",key="unit",columns=dict(product="app",time="month",
                        value="rate",numerator="numerator",denominator="denominator",status="status",in_sample="in_sample")),
              membership=dict(file="outputs/out/membership.csv",key="record",unit="unit",
                        columns={k:k for k in "kept weight reason reason_code in_numerator group representative rule rule_version label_version".split()}),
              record=dict(file="evidence/files/records.csv",key="record",unit="unit",
                          columns=dict(text="text",account="account",order="seq")))
INPUTS = "panel.csv products.csv records.csv estimate.py audit.json model.json study.lineage.json levers.json".split()


def paths(files,name):
    for i,row in enumerate(files):
        require(type(row.get("path")) is str and row["path"],f"{name}.files.{i}.path","nonempty string")


def declarations(case,docs,raw,version):
    extra,target,weight,scale,legacy,fault = CASES[case]
    terms = ["x","w","xz" if target=="xz" else "xw"]+([extra] if extra else [])
    def fixed(name,value):
        equal(docs[name],value,"models/"+case+"/"+name,"fixed or related")
    fixed("audit.json",AUDIT)
    fixed("levers.json",LEVERS)
    factors = {"xw":["x","w"],"xz":["x","z"],"x2":["x"]}
    columns = "x w z xw xz x2 rare wt y".split()
    design = [dict(name=t,factors=[dict(column=c,power=2 if t=="x2" else 1) for c in factors.get(t,[t])]) for t in terms]
    fixed("model.json",dict(schema="ariadne.model-decl/v1",output="out/model.json",stage=dict(step=0,stage=0),
          base=dict(outcome="y",terms=terms,fixed_effects=["app"],weights=weight,sample="original",products="original",
                    engine="python",inference=dict(cluster="app",se_type="cluster")),
          flags={"--spec":dict(main=dict(terms=terms),simple=dict(terms=["x"]))},
          engines=dict(python=dict(probe="python_version",argv=PROBE,version=r"^([0-9]+\.[0-9]+\.[0-9]+)$",files=["estimate.py"])),
          products=dict(table="products.csv",key="app",lists=dict(original=dict(column="included"),
                        reselect=dict(rank_by="score",top=8))),samples=dict(original=dict(require=[])),
          variables={c:dict(column=c,source="panel") for c in columns},
          design=dict(intercept=False,terms=design,correction="cluster_g",
                      candidates=[dict(name=t,factors=[dict(column=c,power=1) for c in factors[t]])
                                  for t in ("xw","xz")])))
    question = "合成產品使用量有何變化？"
    coefficient = dict(term=target,label="合成 "+target)
    fixed("study.lineage.json",dict(schema="ariadne.lineage/v1",synthetic=True,study=dict(id="s01",question=question),
          branch=dict(id="base",label="合成 S01",parent=None,purpose="合成模型"),coefficient=coefficient,
          levels=LEVELS,rules=dict(exclude=RULES["exclude"]),
          theory=dict(nodes=[dict(id=t,kind="construct",label=t) for t in (target,"y")],
             edges=[{"id":"effect","term":target,"kind":"effect","from":target,"to":"y"}]),
          flow=dict(nodes=[dict(id="panel",kind="input",file="evidence/files/panel.csv",label="合成",key="unit"),
                           dict(id="fit",kind="estimate",terms=terms,label="OLS")],
                    edges=[{"id":"source","from":"panel","to":"fit"}]),
          binds=[dict(theory="effect",flow="fit",relation="estimated_by")]))
    command = dict(pipeline=[["/usr/bin/python3","estimate.py","exclude",case,"--spec","main"]],workdir=".")
    spec = dict(sample="original",model="y ~ "+" + ".join(terms)+" | app",parameters="synthetic cluster app")
    out = "out/estimate.txt"
    extract = dict(block=dict(file=out,start="^term ",start_occurrence=1,end="^END ",require=["^N "]),
                   estimate=dict(occurrence=1,term_field=1,estimate_field=3,se_field=5),
                   n=dict(line="^N ",occurrence=1,field=3),fit=[],sample=dict(file="out/sample.csv",key_cols=["unit"]))
    tol = {k:"1e-9" for k in ("estimate_abs","se_abs","block_abs")}
    files = docs["manifest.json"].get("files")
    require(isinstance(files,list) and files and all(isinstance(f,dict) for f in files),"manifest.json.files","object list")
    names = [f.get("path") for f in files]
    paths(files,"manifest.json")
    require(set(names)==set(INPUTS) and len(names)==len(INPUTS),"manifest.json.files.path","file set")
    hashes = {k:digest(raw[k]) for k in names}
    entries = [dict(path=k,role="input",rows={"format":"csv"},sha256=hashes[k]) if k.endswith(".csv")
               else dict(path=k,role="script" if k.endswith(".py") else "support",sha256=hashes[k]) for k in names]
    outputs = ["frame.csv","units.csv","sample.csv","membership.csv","model.json"]
    if not legacy:
        outputs += ["fit.json","flow.json","record_map.csv","sample_map.csv","weights.csv"]
        steps = ["dedupe","panel","eligible"]+(["complete"] if fault=="split" else [])
        outputs += [s+"-"+k+".csv" for s in steps for k in ("in","out","hits")]
    outputs = sorted("out/"+s for s in outputs)
    confirmation = canonical(dict(spec=spec,extract=extract,target=coefficient,tolerance=tol))
    fixed("manifest.json",dict(schema="ariadne.baseline/v1",synthetic=True,study=question,target=coefficient,
          spec=spec,extract=extract,tolerance=tol,confirmation=dict(by="synthetic-fixture",digest=confirmation),files=entries,
          reference=dict(kind="output",files={out:"old.csv"},sample_file="keys.csv",spec=spec,commands=dict(estimate=command),
                    file_sha256=hashes,env=dict(python_version=version),image=None,values=None),
          steps=[dict(name="estimate",role="original",timeout_seconds=60,stdout=out,outputs=outputs,**command)],
          env_probes=[dict(name="python_version",argv=PROBE,timeout_seconds=30)]))


def panel_rules(case,docs):
    # Independent data design: nine products, last product out, eight months per product.
    prefix = "models/"+case+"/"
    ids = {f"a{i}":i for i in range(9)}
    products = docs["products.csv"]
    require({r.get("app") for r in products}==ids.keys() and len(products)==len(ids),prefix+"products.csv.app","product set")
    for row in products:
        i = ids[row["app"]]
        equal(row,dict(app="a"+str(i),included=str(int(i!=8)),score=str(10-i)),prefix+"products.csv","eligibility")
    panel = docs["panel.csv"]
    keys = {f"{a}-2025-0{j}":(i,j) for a,i in ids.items() for j in range(1,9)}
    require(len(panel)==len(keys) and {r.get("unit") for r in panel}==keys.keys(),prefix+"panel.csv.unit","panel keys")
    for row in panel:
        u = row["unit"]
        i,j = keys[u]
        x = (j*(j+3+i)+i*i)%11
        if case=="square":
            x = (1,3,4,4,4,5,5,7)[(j-1+i)%8]
        w = i//4
        y = "" if (i,j)==(8,1) else (3+w)*x+i+j*(i+2*j)%7
        fields = dict(unit=u,app=u[:2],month=u[3:],x=x,w=w,z=w,x2=x**2,xw=x*w,xz=x*w,
                      wt=1+j%2,rare=j if i==7 else 0,y=y)
        equal(row,{k:str(v) for k,v in fields.items()},prefix+"panel.csv."+u,"panel relationship")
    records = docs["records.csv"]
    units = [r for r in panel for _ in range(1+int(r["y"]==""))]
    require(len(units)==len(records),prefix+"records.csv","duplicates")
    for n,(p,r) in enumerate(zip(units,records),1):
        equal(r,dict(seq=str(n),record=f"r{n}",unit=p["unit"],text="合成"+p["unit"],account=p["app"],
                     positive=str(int(p["x"])%2)),prefix+"records.csv."+str(n),"record relationship")


def story_rules(s):
    questions = ["合成需求","合成定價","合成留存","合成渠道"]
    names = ["n"+str(i) for i in range(40)]
    nodes = s.get("nodes")
    require(isinstance(nodes,list) and len(nodes)==len(names),"story.json.nodes","four groups of ten")
    for i,node in enumerate(nodes):
        kind = ["run","proposal","proposal","proposal","run"][i] if i<5 else "branch"
        parent = None if i%10==0 or i==3 else "n12" if i==11 else "n0" if i==2 else names[i-1]
        expected = dict(id=names[i],question=questions[i//10],kind=kind,parent=parent)
        if kind=="proposal":
            edits = [dict(lever="dedupe",old="exclude",new="text"),dict(lever="definition",old="standard",new="review")]
            expected["request"]=dict(base="base",changes=edits if i==3 else [edits[i-1]])
        equal(node,expected,
              "story.json.nodes."+str(i),"parent reference and question")
    # Fixed histograms are inputs. Never use them to infer support by case name.
    histograms = {"separate":({"0":10,"1":10},{"8":10,"9":10}),
                  "partial":({"0":10,"1":10,"2":10},{"1":10,"2":10,"3":10}),
                  "hole":({"0":10,"1":10,"9":10,"10":10},{"4":10,"5":10,"6":10}),
                  "reference":({"0":30,"10":10},{"8":5,"10":10}),
                  "near":({"0":30,"49":10},{"50":10,"100":30})}
    equal(s,dict(synthetic=True,nodes=nodes,support={k:list(v) for k,v in histograms.items()},
          merge=dict(cell="n3",parents=["n1","n2"],common_base="n0",produced=["n4"]),
          alternate=dict(child="n8",parent="n6"),archive=["n7"],rejections={"n2":"樣本期不符"},
          seat=dict(role="researcher",participated=True,exposed=False),
          rounds=[dict(id=k,protected=True,closed=True,expanded=i>0,ruling="keep" if i==2 else None)
                  for i,k in enumerate(["sealed","argument","decided"])],
          decisions=["deadline","conflict"],notifications=["exact","wrong_origin","old_preview","no_ref"],
          progress=[{"datasets/d1/events.jsonl":a,"datasets/d2/events.jsonl":b,
                     "jobs/n4/events.jsonl":x,"jobs/n0/events.jsonl":y} for a,b,x,y in [(8,2,1,1),(3,4,2,3)]],
          away=dict(left="2025-05-01T01:00:00Z",returned="2025-05-01T03:00:00Z",
                    completions=dict(n0=dict(at="2025-05-01T00:00:00Z",source="jobs/n0/events.jsonl",seq=3),
                                     n4=dict(at="2025-05-01T02:00:00Z",source="jobs/n4/events.jsonl",seq=3))),
          signals=["heartbeat","heartbeat"]),"story.json","fixed scenario")
    for node in nodes:
        require(node["parent"] is None or node["parent"] in names,"story.json.nodes.parent","reference")


def access_rules(data):
    def time(n):
        return "2025-07-01T%02d:00:00Z"%n
    log = []
    for seq,(kind,hour) in enumerate(zip(["license","revoke","revoke","restore","license"],[1,2,3,4,12]),1):
        event = dict(seq=seq,at=time(hour),by="researcher",kind=kind)
        if kind=="restore":
            event.update(settles=2)
        else:
            event.update(keep_original=False,keep_citation=True,keep_derived=kind=="revoke")
            if kind=="revoke":
                event.update(subject="may",reason="withdrawn")
            else:
                event.update(subject="paper",basis="synthetic" if seq==1 else "renewal",
                             expires_at=time(10) if seq==1 else None)
        log.append(event)
    kinds = {"original":"raw mixed base version external","fragment":"selection passage",
             "derived":"child grandchild","copy":"proposal visible share"}
    routes = dict(passage=["paper"],child=["base"],grandchild=["child"],external=["other"])
    files = data.get("files")
    require(isinstance(files,list) and files and all(type(r)==dict for r in files),"access.json.files","object list")
    paths(files,"access.json")
    names = unique([r.get("path") for r in files],"access.json.files.path")
    require(set(names)==set(" ".join(kinds.values()).split()),"access.json.files.path","impact paths")
    for row in files:
        k = row["path"]
        via = ["may","june"] if k in ("raw","mixed","version") else routes.get(k,["may"])
        kind = next(t for t,items in kinds.items() if k in items.split())
        equal(row,dict(path=k,kind=kind,via=via,mixed=k=="mixed",content="合成"+("raw" if k=="external" else k)),
              "access.json.files."+k,"reference relationship")
    equal(data,dict(synthetic=True,log=log,clock=[time(n) for n in (9,11,8,12)],files=files,
          captures=[dict(batch=b,record="feed:01",text="合成相同文字",collected_at="2025-0%d-01T00:00:00Z"%i)
                    for i,b in enumerate(["may","june"],5)],erase="selection proposal visible share base".split(),
          interrupt=2,replacements=dict(visible="新內容"),later_missing=["visible"],running=[
              dict(id="pending-run",input="may",kind="job"),dict(id="share-lease",input="may",kind="export")],
          steps=[dict(action="request"),dict(action="stop",id="pending-run"),
                 dict(action="terminal",id="pending-run",outcome="access_revoked",quarantined=True),
                 dict(action="release",id="share-lease"),dict(action="delete")],
          authorization=dict(limit=1,source="authorization-use.json")),"access.json","fixed scenario")


def coverage_rules(d,data):
    names = ["plain","control","trend","full"]
    series = dict(middle="1-11",all="1111",ends="1..1",zero="1011",missing="1.11",
                  conflict="1111",constrained="11.1",period="1111",neutral="0-10")
    fixed = dict(period=["2025-01","2025-08"],sample="original",engine="python")
    fixed.update(input_sha256=digest(data["models/base/panel.csv"]),script_sha256=digest(data["estimate.py"]),
          dependency_sha256=digest(data["models/base/products.csv"]),command=["/usr/bin/python3","estimate.py","exclude","base"],
          sample_rule="complete+listed",model=dict(outcome="y",fixed_effects=["app"],intercept=False,correction="cluster_g"),
          settings=dict(weights=None,products="original",cluster="app",se_type="cluster"))
    flags = {v:dict(terms=["x","c0","c1","c2"][:i+1]) for i,v in enumerate(names)}
    equal({k:v for k,v in d.items() if k!="cases"},dict(synthetic=True,term="x",flags=flags,fixed=fixed,
          levers=[dict(id="spec",target="command_flag",name="--spec",values=names)]),"coverage.json","fixed axis")
    require(type(d.get("cases"))==dict and d["cases"].keys()==series.keys(),"coverage.json.cases","case set")
    for k,pattern in series.items():
        rows = []
        for v,ch in zip(names,pattern):
            if ch==".":
                continue
            changes = [] if v=="plain" else [dict(lever="spec",old="plain",new=v)]
            r = dict(fixed,run=k+"-"+v,changes=changes,term="x",argv=["--spec",v],estimate=-1 if ch=="-" else int(ch),se="0.2",**flags[v])
            if k=="period" and v=="control":
                r["period"]=["2025-02","2025-08"]
            rows.append(r)
            if k=="conflict" and v=="control":
                rows.append(dict(r,run=k+"-repeat",estimate=-1))
        constraints = [dict(when=dict(spec="trend"),allow=dict(spec=["full"]))] if k=="constrained" else []
        base = dict(run=k+"-plain",sha256=canonical(rows[0]))
        for row in rows:
            row["base"]=base
        require(type(d["cases"][k]) is dict,f"coverage.json.cases.{k}","case object")
        observed = d["cases"][k].get("observations")
        require(isinstance(observed,list) and observed and isinstance(observed[0],dict),
                f"coverage.json.cases.{k}.observations","base observation")
        equal({a:b for a,b in observed[0].items() if a!="base"},
              {a:b for a,b in rows[0].items() if a!="base"},f"coverage.json.cases.{k}.observations.0","base inputs")
        equal(d["cases"][k],dict(observations=rows,constraints=constraints,base=base),
              "coverage.json.cases."+k,"isolated spec, period and result")


def tables_rules(data,values,original,manifest):
    code = b'read.csv("absent.csv")\nread.csv(variable)\n'
    scripts = {k:digest(code) for k in ("a/analyse.R","b/analyse.R","c/analyse.R","old.R")}
    scripts["gone.R"]=digest(code+b"# revised\n")
    proof = dict(manifest=canonical(manifest),reproduced=True,reference_sha256=digest(original),
                 readings={key:dict(line=line,field=field,raw=value) for key,line,field,value in
                           zip(("estimate","se","n"),(2,2,3),(3,5,3),values)})
    base = dict(spec="main",sample_period=["2025-01","2025-08"],script="estimate.py",
                source="panel.csv",confirmed=True,file="a/old.csv",column="A")
    columns = dict(confirmed=base,different_period=dict(base,sample_period=["2025-02","2025-08"]),
                   no_script=dict(base,script=None),wrong_n=dict(base,file="b/old.csv"),
                   image=dict(base,file="scan.pbm",transcribed_by="researcher",values=values),
                   other_column=dict(base,column="B"),latex=dict(base,file="table.tex"),
                   namesake=dict(base,column="B",file="b/old.csv"))
    equal(data,dict(synthetic=True,comparison=proof,scripts=scripts,mapped={"old.R":"new.R"},columns=columns),
          "tables.json","isolated column")


def intervention(case):
    extra,target,wt,scale,legacy,fault = CASES[case]
    return dict(scale=scale,exit="synthetic failure after fit" if fault=="exit" else None,
                sample="other" if fault=="sample_report" else None,record=[[0,1]] if fault=="record" else [],
                sample_swap=[[0,1],[1,0]] if fault=="sample" else [],drop="a7" if case in ("base","rank_drop") else None,
                variation=case=="base")


def source_rules(raw,story,policies):
    from contracts import csv_rows,parse

    study = dict(id="s01",synthetic=True)
    seen = set()
    def get(name):
        seen.add(name)
        require(name in raw,"sources/"+name,"reference")
        return raw[name]
    def verify(name,want):
        body = get(name)
        value = ([parse(r,name) for r in body.splitlines()] if name.endswith(".jsonl")
                 else parse(body,name))
        equal(value,want,"sources/"+name,"fixed or related")
        return value
    def reference(kind,name,path,version):
        return dict(study=study,kind=kind,id=name,version=version,sha256=digest(get(path)))
    verify("source.json",dict(study=study,request_id="synthetic-paper",text="合成文獻"))
    refs = {"paper":reference("source","paper","source.json",1)}
    feed = get("feed.csv")
    equal(csv_rows(feed,"sources/feed.csv"),[dict(external_id="01",text="合成相同文字")],"sources/feed.csv")
    previous = None
    for cap in policies["captures"]:
        alias = cap["batch"]
        date = cap["collected_at"]
        coverage = alias+".coverage.json"
        captures = alias+".captures.jsonl"
        batch = alias+".batch.json"
        verify(coverage,dict(expected_pages=1,received_pages=1,truncated=False,duplicates=0,failures=[],status="complete"))
        verify(captures,[dict(record=cap["record"],version=1,file=0,row=2,original=cap["text"],
                       event_at="2025-04-03T00:00:00Z",captured_at=date,arrived_at=date,available_at=date)])
        key = dict(source="feed",collected_at=date,files=[dict(name="feed.csv",rows=1,bytes=len(feed),sha256=digest(feed))],
                   window=dict(tz="UTC",start="2025-04-01T00:00:00Z",end="2025-05-01T00:00:00Z"),corrects=None)
        verify(batch,dict(key,schema="ariadne.rawbatch/v1",mode="partial",arrived_at=date,previous=previous,
                     coverage_sha256=digest(get(coverage)),captures_sha256=digest(get(captures)),
                     deletions=[],allowed_uses=["original","derived"]))
        refs[alias] = previous = reference("batch",canonical(dict(key,study=study))[:16],batch,0)
    log = []
    for e in policies["log"]:
        event = dict(e)
        if "subject" in event:
            ref = refs[event["subject"]]
            event["subject"] = dict(kind=ref["kind"],ref=ref)
        log.append(event)
    events = verify("log.jsonl",log)
    aliases = {v["id"]:alias for alias,v in refs.items()}
    for e in events:
        if "subject" in e:
            e["subject"] = aliases[e["subject"]["ref"]["id"]]
    verify("question.json",dict(study=study,request_id="issue",question="保留哪個設定？"))
    question = reference("question","issue","question.json",1)
    for r in story["rounds"]:
        k = r["id"]
        path = k+".round.json"
        record = verify(path,dict(study=study,question=question,request_id="round-"+k,protected=r["protected"],closed=r["closed"]))
        expanded = k+".round_events.jsonl"
        ruling = k+".ruling.json"
        if expanded in raw:
            verify(expanded,[dict(type="expanded",request_id="reveal-"+k)])
            require(record["closed"],path,"closed before expanded")
            if ruling in raw:
                verify(ruling,dict(request_id="rule-"+k,base_version=0,outcome=r["ruling"],basis=[],proposals=[],reason="合成覆核"))
        require((expanded in raw)==r["expanded"] and (ruling in raw)==bool(r["ruling"]),path,"round events")
    verify("plan.json",dict(study=study,request_id="night",deadline=story["away"]["returned"]))
    plan = reference("plan","night","plan.json",1)
    for kind in story["decisions"]:
        fields = dict(study=study,batch="night",item="timing",reason=kind)
        obj = dict(obligation=kind,object=plan,origin_step="",binding_sha256=plan["sha256"])
        notice = verify(kind+".notification.json",dict(fields,id=canonical(fields),kind="decision",status="pending",
                        request_id="notice-"+kind,refers_to=obj))
    verify("pending.json",dict(synthetic=True,requests={n["id"]:n["request"] for n in story["nodes"] if n["kind"]=="proposal"},
           bases=dict(base=dict(dedupe=dict(old="exclude",values=["exclude","text"]),
                                definition=dict(old="standard",values=["review","standard"]))),proposal="n1",origin_step="tool",
           required=["run_authorization","tool_grant"],previews=[1,2]))
    request = dict(request_id="s01-run",authorization="authorization/n3",item=0,proposal="n3",
                   content_sha256="n3/content",base_run="base",base_run_sha256="base/run.json",
                   preview=dict(version=1,sha256="n3/preview/1"))
    verify("authorization.json",dict(id=request["authorization"],limit=1,
           items=[{k:request[k] for k in ("proposal","content_sha256","base_run","base_run_sha256","preview")}]))
    child = dict(run="child",run_sha256="child/run.json",status="succeeded")
    receipt = dict(child,request_id=request["request_id"])
    verify("authorization-use.json",dict(synthetic=True,limit=1,request=request,use=dict(request,result=child),
           receipt=receipt,receipt_sha256=canonical(receipt),base=dict(run="base",run_sha256="base/run.json",status="succeeded")))
    # The registry binds the bytes on its own. It never reads the file list it is compared with.
    verify("archives.json",dict(synthetic=True,runs=[
        dict(run="base",run_sha256="base/run.json",status="succeeded",content_sha256=digest("合成base".encode()),
             derivation=None),
        dict(child,content_sha256=digest("合成child".encode()),
             derivation={k:request[k] for k in ("authorization","item","request_id","base_run","base_run_sha256")})]))
    require(seen==raw.keys(),"sources","unexpected records "+str(sorted(raw.keys()-seen)))
    return events


def dispatch_rules(doc):
    equal(doc,dict(synthetic=True,request=dict(proposal="n1",preview_attempts=[1,2],amount=1,
          available=0,needs=["run_authorization","tool_grant"],granted=[]),
          notices=[dict(requirement="tool_grant",attempt=None,same_step=True),
                   dict(requirement="run_authorization",attempt=2,same_step=False),
                   dict(requirement="run_authorization",attempt=1,same_step=True),None]),
          "dispatch.json","trigger and preview order")


def history(raw,base):
    from contracts import parse
    import copy
    names = "a/analyse.R b/analyse.R c/analyse.R old.R gone.R input.csv estimate.py".split()
    require(set(raw)==set(names+["old.csv","keys.csv","manifest.json"]),"legacy","archive files")
    for k,content in {"input.csv":b"unit,x\nu,1\nv,3\n","keys.csv":b"unit\nu\nv\n",
                      "old.csv":b"term estimate se\nx 2.0 1\nN 2\nEND\n"}.items():
        require(raw[k]==content,"legacy/"+k,"synthetic mean")
    m = copy.deepcopy(base)
    m["study"]="合成歷史腳本"
    m["target"]=dict(term="x",label="合成均值")
    m["spec"]=dict(sample="original",model="mean(x)",parameters="synthetic")
    m["files"]=[dict(path=k,sha256=digest(raw[k]),role="script") for k in names]
    m["files"][-2].update(role="input",rows={"format":"csv"})
    cmd = dict(workdir=".",pipeline=[["/usr/bin/python3","estimate.py"]])
    m["steps"][0].update(cmd,outputs=["out/sample.csv"])
    m["reference"].update(commands=dict(estimate=cmd),spec=m["spec"],file_sha256={k:digest(raw[k]) for k in names})
    m["extract"]["estimate"].update(estimate_field=2,se_field=3)
    m["extract"]["n"]["field"]=2
    m["extract"]["block"]["end"]="^END"
    m["confirmation"]["digest"]=canonical({k:m[k] for k in ("spec","extract","target","tolerance")})
    observed = parse(raw["manifest.json"],"legacy/manifest.json")
    require(type(observed) is dict,"legacy/manifest.json","object")
    for key in ("spec","target","extract","tolerance"):
        equal(observed.get(key),m[key],"legacy/manifest.json."+key,"archive contract")
    equal(observed,m,"legacy/manifest.json","archive contract")
