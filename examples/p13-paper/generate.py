"""Synthetic P13 authoring program. No checker imports or mutable answers."""
import csv
from decimal import Decimal
import hashlib
from io import BytesIO
import json
from pathlib import Path
import re
from xml.sax.saxutils import escape
from zipfile import ZipFile, ZipInfo, ZIP_STORED

ROOT = Path(__file__).resolve().parent
FILES = {}
STUDY = dict(id="north",synthetic=True)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def put(path, obj):
    raw = obj if isinstance(obj,bytes) else (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()
    FILES[path] = raw
    return sha(raw)


def measurements():
    result = {}
    for i, name in enumerate(("old","new"),1):
        path = ROOT/(name+".csv")
        with path.open(newline="") as f:
            header,*rows = csv.reader(f)
        if header!="unit numerator denominator undetermined score measurement".split() or not rows:
            raise ValueError(path.name+" columns")
        panel = {}
        for r in rows:
            if (len(r)!=6 or not re.fullmatch("[a-z]+",r[0]) or r[0] in panel or
                any(not re.fullmatch("[0-9]+",s) for s in r[1:4]) or int(r[2])<=0 or r[3]!="0"
                or not re.fullmatch(r"0\.\d{2}",r[4]) or Decimal(r[4])*int(r[2])!=int(r[1])
                or r[5]!=f"reply@{i}"):
                raise ValueError(path.name+" score or unit")
            panel[r[0]]=int(r[1])
        wanted = dict(sun=20,moon=21,pine=15)
        if i==2:
            wanted.update(lake=30)
        if panel!=wanted or any(r[2]!="100" for r in rows):
            raise ValueError(path.name+" synthetic cohort")
        def ref(kind,body,version=1):
            digest = put(f"{name}/{kind}.json",body)
            return dict(study=STUDY,kind=kind,id="reply",version=version,sha256=digest)
        dataset = ref("dataset",dict(units=list(panel)),i)
        definition = ref("definition",dict(label="fast"))
        rule = ref("ruleset",dict(steps=["fast"]))
        labels = put(name+"/labels.json",panel)
        run="labels-"+labels[:16]
        put(name+"/receipt.json",dict(run=run,outputs={"labels.json":labels}))
        coding = ref("coding",dict(dataset=dataset,layers=[dict(definition=definition,
                     sources=[dict(ruleset=rule,run=run,output_sha256=labels)],
                     label_map=None,labels_sha256=labels)]),i)
        measure = ref("measurement",dict(schema="ariadne.measurement/v1",dataset=dataset,
                      definition=definition,coding=coding,identity=ref("identity",dict(unit="record")),
                      window=ref("window",dict(month="2026-01")),
                      denominator=ref("denominator",dict(unit="record",filter="all",threshold=1)),
                      undetermined_policy=ref("undetermined_policy",dict(kind="exclude_both",constraints=[])),
                      score=dict(direction="+",weights={},aggregate="share",missing="exclude")),i)
        FILES[name+"/version.json"]=FILES.pop(name+"/measurement.json")
        put(name+"/measurement.json",dict(study=STUDY,measurement=measure,csv_sha256=sha(path.read_bytes())))
        result[name]=dict(n=len(panel),mean=sum(panel.values())/(100*len(panel)))
    return result


def documents(lines,note,anchor):
    md="\n\n".join(lines).replace(anchor,anchor+"[^1]")+"\n\n[^1]: "+note+"\n"
    tex="\n\n".join(lines).replace(anchor,anchor+r"\footnote{"+note+"}")+"\n"
    put("paper.md",md.encode())
    put("paper.tex",tex.encode())
    ns="http://schemas.openxmlformats.org/wordprocessingml/2006/main"
    rel="http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
    def relationship(kind,target):
        return ('<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
                f'<Relationship Id="rId1" Type="{rel}{kind}" Target="{target}"/></Relationships>')
    def run(s):
        return "<w:r><w:t>"+escape(s)+"</w:t></w:r>"
    paragraphs=["<w:p>"+run(x[:2])+run(x[2:])+"</w:p>" for x in lines]
    i=next(i for i,x in enumerate(lines) if anchor in x)
    a,b=lines[i].split(anchor)
    paragraphs[i]="<w:p>"+run(a+anchor)+'<w:r><w:footnoteReference w:id="1"/></w:r>'+run(b)+"</w:p>"
    files={"[Content_Types].xml":'<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
           '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
           '<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>'
           '<Override PartName="/word/footnotes.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.footnotes+xml"/></Types>',
           "_rels/.rels":relationship("officeDocument","word/document.xml"),
           "word/_rels/document.xml.rels":relationship("footnotes","footnotes.xml"),
           "word/document.xml":f'<w:document xmlns:w="{ns}"><w:body>'+"".join(paragraphs)+"</w:body></w:document>",
           "word/footnotes.xml":f'<w:footnotes xmlns:w="{ns}"><w:footnote w:id="1"><w:p><w:r><w:footnoteRef/></w:r>'+run(note)+"</w:p></w:footnote></w:footnotes>"}
    buf=BytesIO()
    with ZipFile(buf,"w",ZIP_STORED) as doc:
        for k,v in files.items():
            doc.writestr(ZipInfo(k,(2000,1,1,0,0,0)),v.encode())
    put("paper.docx",buf.getvalue())


def ref(kind,key,body,version=0,study=STUDY):
    raw=body if isinstance(body,bytes) else json.dumps(body,sort_keys=True,ensure_ascii=False,
        separators=(",",":")).encode()
    return dict(study=study,kind=kind,id=key,version=version,sha256=sha(raw))


def events(*rows):
    return [dict(seq=i,**r) for i,r in enumerate(rows,1)]


# What each scenario has to show. Written by hand so that a deleted step cannot shrink the list.
INTENTS=dict(before="export paper rights",check_revoke="export paper rights",resume="export paper rights",
    repeat="export paper rights",lock="lookup paper",committed_export="export paper rights",
    wait="export paper rights wait",after="export paper rights",normal="export lookup paper")


def publish_cases(ans):
    store="lock commit unlock"
    revoke="lock commit publish unlock"
    send="precheck lock recheck rename read ready unlock"
    deny="lock recheck refuse unlock"
    def journal(*steps):
        return events(*(dict(intent=key,op=op) for key,ops in steps for op in ops.split()))
    commit=("paper",store)
    restored=("paper","recover")
    withdraw=("rights",revoke)
    check=("export","precheck")
    ok=("export",send)
    refuse=("export",deny)
    races=dict(
        before=journal(commit,restored,withdraw,check,refuse),
        check_revoke=journal(commit,restored,check,withdraw,refuse),
        resume=journal(commit,("paper","interrupt"),withdraw,restored,check,refuse),
        repeat=journal(commit,("paper","interrupt"),withdraw,("paper","recover recover"),check,refuse),
        lock=journal(("lookup","lock snapshot unlock"),commit,restored),
        committed_export=journal(commit,restored,check,("rights","lock commit interrupt lock recover unlock"),refuse),
        wait=journal(commit,restored,("export","precheck lock recheck"),("rights","wait"),
                     ("export","rename read ready unlock"),withdraw),
        after=journal(commit,restored,ok,withdraw),
        normal=journal(commit,restored,("lookup","lock snapshot unlock"),ok))
    ans["races"]={}
    for name,stream in races.items():
        timeline=[(r["intent"],r["op"]) for r in stream]
        def pos(op):
            return timeline.index(op) if op in timeline else len(timeline)
        stop=min(pos(("rights","publish")),pos(("rights","recover")))
        ans["races"][name]=dict(internal=True,ready=pos(("export","ready"))<stop,
            refused=("export","refuse") in timeline,
            visible=pos(("paper","recover"))<pos(("lookup","snapshot"))<stop,
            initial=pos(("export","precheck"))<stop if ("export","precheck") in timeline else None,
            waited=("rights","wait") in timeline,recovered_rights=("rights","recover") in timeline,
            recoveries=timeline.count(("paper","recover")),publications=1,
            interrupted=("paper","interrupt") in timeline,readable_before_ready=False)
    return {name:dict(events=rows,required=INTENTS[name].split()) for name,rows in races.items()}


def bindings(graph,ans,uses):
    uses["aside"]={"appendix":None}
    kinds={"aside":"citation","ruleset":"ruleset","coding":"coding","measure":"measurement","run":"run",
           "south-coding":"coding","south-measure":"measurement","south-run":"run",
           "table":"table","figure":"figure","element":"model","hypothesis":"hypothesis"}
    nodes={}
    for key in sorted(set(uses)|{k for group in uses.values() for k in group}):
        kind=kinds.get(key,"sentence")
        study=dict(id="south",synthetic=True) if key.startswith("south") or key=="talk" else STUDY
        data=dict(name=key,study=study,kind=kind)
        nodes[key]=ref(kind,key,data,int(kind!="run"),study)
    graph["nodes"]=nodes
    graph["uses"]={k:{to:dict(ref=nodes[k],consumer=nodes[to],map=m)
                      for to,m in group.items()} for k,group in uses.items()}
    graph["grants"]=[dict(study=s,allow=ok) for s,ok in graph.pop("fork").items()]
    graph.pop("actions")
    graph.pop("cursor")
    graph.pop("read")
    graph["reading"]=events(dict(op="decide",sentence="result",action="accept"),
        dict(op="decide",sentence="abstract",action="discuss"),
        *[dict(op=op,document=doc,sentence=s,state=state) for op,doc,s,state in [
            ("dual","north","result","accepted"),("single","north","result","accepted"),
            ("switch","south","talk","needs_review"),("dual","north","result","accepted")]])
    graph["origin"]="ruleset"
    graph["focus"]="hypothesis"
    graph["element"]="element"
    graph["nodes"]["measure"]=json.loads(FILES["new/measurement.json"])["measurement"]
    graph["nodes"]["coding"]=json.loads(FILES["new/version.json"])["coding"]
    graph["nodes"]["ruleset"]=json.loads(FILES["new/coding.json"])["layers"][0]["sources"][0]["ruleset"]
    for src,group in graph["uses"].items():
        for dst,item in group.items():
            item.update(ref=nodes[src],consumer=nodes[dst])
    graph["effects"]=[dict(r,ref=nodes["ruleset"]) for r in graph["effects"]]
    def paths(x):
        return [[x]] if x=="ruleset" else [a+[x] for k,c in uses.items() if x in c for a in paths(k)]
    a=ans["impact"]
    a.update(withdraw_paths={k:paths(k) for k in graph["locations"]},gap=[],
        parts={k:("all" if k=="theory" else ["interaction" if k=="element" else "a"]) for k in a["review"]},
        certainty={k:"certain" for k in a["review"]})


def rerun_cases(graph,ans):
    graph.update(files={"input.csv":"input","measurement.json":"input","levers.json":"support"},
        replacements=[["input.csv","measurement.json"],["input.csv"],["levers.json"]])
    old,new=[json.loads(FILES[k+"/measurement.json"]) for k in ("old","new")]
    pair=[]
    for name,kind,a,b in [("input.csv","csv",old["csv_sha256"],new["csv_sha256"]),
            ("measurement.json","sidecar",sha(FILES["old/measurement.json"]),sha(FILES["new/measurement.json"]))]:
        pair.append(dict(path=name,role="input",old_sha256=a,sha256=b,
                         source=dict(measurement=new["measurement"],file=kind)))
    graph.update(replace=pair,forbidden=dict(pair[0],role="support",path="levers.json"))
    def tables(source):
        rows=list(csv.DictReader((ROOT/(source+".csv")).read_text().splitlines()))
        return dict(membership=[[r["unit"]+"-aggregate",r["unit"],1,1] for r in rows],
            unit=[[r[k] for k in ("unit","numerator","denominator","score")] for r in rows],
            sample=[[r["unit"]] for r in rows])
    t=tables("new")
    inputs=[dict(path=p["path"],sha256=p["sha256"]) for p in pair]
    graph["preview"]=dict(tables=t,inputs=inputs,term="mean")
    def receipt(key,auth,table):
        prefix="receipts/"+key+"/"
        files=[]
        for path,data in (("input.csv",(ROOT/"new.csv").read_bytes()),("measurement.json",FILES["new/measurement.json"])):
            files.append(dict(path=path,role="input",sha256=put(prefix+"files/"+path,data)))
        outputs=[]
        def emit(path,data):
            outputs.append(dict(path="out/"+path,step="estimate",sha256=put(prefix+"outputs/out/"+path,data)))
        for name,header in (("membership","record,unit,kept,weight"),("unit","unit,numerator,denominator,score"),("sample","unit")):
            lines=[header]+[",".join(map(str,row)) for row in table[name]]
            emit(name+".csv",("\n".join(lines)+"\n").encode())
        import statistics
        values=[float(row[-1]) for row in table["unit"]]
        emit("report.json",dict(term="mean",estimate=statistics.mean(values),n=len(values),
                                se=statistics.stdev(values)/len(values)**0.5))
        checksum=put(prefix+"run.json",dict(run_id=key,status="succeeded",files=files,outputs=outputs))
        proposal="measurement-upgrade"
        return dict(run=key,run_sha256=checksum,job="job-"+key,authorization=auth,proposal=proposal,
                    content_sha256=ref("proposal",proposal,pair)["sha256"])
    t=json.loads(json.dumps(t))
    for row in t["unit"]:
        row[-1]=str(float(row[-1]))
    other=json.loads(json.dumps(t))
    other["unit"][0][-1]="0.200"
    receipts=[receipt("A1","own",t),receipt("A2","another",t),receipt("A3","replacement",other)]
    # A3 has the same exact scores but a different immutable unit output.
    receipts.append(receipt("A4","retry",t))
    plan=dict(root="A",deps={"A":{},"B":{"A":["unit"]},"C":{"A":["sample"]},"D":{"B":["table"]}},
        owner="own",grants=[dict(authorization=r["authorization"],job=r["job"],
            proposal=r["proposal"],limit=1) for r in receipts],trusted=[r["run"] for r in receipts],receipts=receipts,
        events=events(dict(op="receipt",run="A2"),dict(op="receipt",run="A1"),
                      dict(op="reselect",run="A2")),
        retry=events(dict(op="failed",authorization="own"),dict(op="retry",authorization="retry"),
                     dict(op="receipt",run="A4")))
    for grant,gen in zip(plan["grants"],[1,None,None,2]):
        grant["bound"]=dict(rerun="upgrade",step=plan["root"],gen=gen) if gen else None
    previous=put("receipts/B0/files/upstream.csv",FILES["receipts/A3/outputs/out/unit.csv"])
    b0=dict(run_id="B0",status="succeeded",files=[dict(path="upstream.csv",role="input",sha256=previous)],outputs=[])
    base=dict(study=STUDY,id="B0",kind="run",version=0,sha256=put("receipts/B0/run.json",b0))
    plan["bases"]={"B":base}
    graph["plan"]=plan
    run=receipts[0]
    node=dict(study=STUDY,kind="run",id=run["run"],version=0,sha256=run["run_sha256"])
    graph["nodes"]["run"]=node
    graph["uses"]["measure"]["run"]["consumer"]=node
    for edge in graph["uses"]["run"].values():
        edge["ref"]=node
    nodes=graph["nodes"]
    contents=graph["contents"]={}
    content={"sentence","figure","table","talk"}
    def declare(key):
        if key in contents:
            return
        row=nodes[key]
        src=[k for k,group in graph["uses"].items() if key in group]
        for parent in src:
            declare(parent)
        body=dict(name=key,study=row["study"],kind=row["kind"],sources=[nodes[s] for s in src])
        if row["kind"] in content:
            body["state"]="accepted"
        contents[key]=body
        if key not in ("ruleset","coding","measure","run"):
            row["sha256"]=ref(row["kind"],key,body)["sha256"]
    for key in nodes:
        declare(key)
    ans["impact"]["positions"]={k:dict(study=nodes[k]["study"],kind=nodes[k]["kind"]) for k in graph["locations"]}
    states=ans["T08"]["states"]
    for k,body in contents.items():
        if "state" in body:
            states.setdefault(k,"needs_review" if k in ans["impact"]["withdraw"] else body["state"])
    ans["T08"]["unrelated"]={k:v for k,v in states.items() if k not in ans["impact"]["withdraw"]}
    graph["switch"]=dict(seq=3,op="replace",run="A3")
    graph["races"]=publish_cases(ans)
    graph.update(pending=[dict(path="upstream.csv",role="input",base=base,step="B",old_sha256=previous,
                 source=dict(pending=dict(step="A",path="unit")))],inputs={"upstream.csv":"input"},
                 missing_path="missing")
    def snapshot(changed,selected="A1"):
        retry=selected=="A4"
        attempts=[]
        for r in receipts:
            run=r["run"]
            if run==selected:
                state="selected"
            elif retry and run=="A1":
                state="failed"
            elif not retry and run in ("A1","A2"):
                state="consumed"
            else:
                continue
            attempts.append(dict(authorization=r["authorization"],state=state,run=run))
        gens={k:1+int(k in changed) for k in plan["deps"]}
        return dict(first="A4" if retry else "A1",selected=selected,event_seq=2 if selected=="A1" else 3,
                    attempts=sorted(attempts,key=lambda x:x["authorization"]),generations=gens,superseded=[k+":1" for k in sorted(changed)],
                    states={k:"done" if k=="A" else "waiting" for k in gens},
                    needs_authorization=[] if retry else sorted(changed))
    ans["rerun"]=dict(replace=["ready","pair_required","out_of_scope"],undeclared="needs_setup",
        initial=snapshot(""),reselect=snapshot("BCD","A2"),replacement=snapshot("BD","A3"),
        failure=["failed","blocked"],retry=snapshot("A","A4"),comparisons=2,resolved=dict(current=[base],used=["unit"],missing="source_missing"))
    ans["preview"]=dict(entered=["lake"],estimate_changed=ans["old"]["mean"]!=ans["new"]["mean"],
                   formal="verified",altered={k:"preview_mismatch" for k in t})
    graph["comparisons"]=[]
    for tolerance in ("0.001","0.0001"):
        runs=[dict(study=STUDY,id=r["run"],kind="run",version=0,sha256=r["run_sha256"]) for r in receipts[:3]]
        request=dict(original_old=runs[0],common_old=runs[1],common_new=runs[2],
                     estimate_abs=tolerance,se_abs=tolerance)
        cells=[dict(cell=k,run=r["id"],run_sha256=r["sha256"],status="ok",estimate=ans["new"]["mean"],
                    n=ans["new"]["n"],reason=None,missing=[]) for k,r in zip("ABC",runs)]
        cells.append(dict(cell="D",status="not_estimable",reason="missing lag",estimate=None,n=None,
                          run=None,run_sha256=None,missing=["lag"]))
        for cell in cells:
            cell.update(se=None,ci=None,level=None,groups=None,se_type=None,cluster=None)
        steps=[dict(**{"from":a,"to":b},kind=k,delta=0.0,interval=dict(status="not_estimated"),exits=[])
               for a,b,k in [("A","B","sample"),("B","C","spec")]]
        body=dict(request=request,output=dict(schema="ariadne.sequence/v1",cells=cells,steps=steps,
                  total=dict(delta=0),order="A→B→C",alternative=None))
        path="comparison-"+tolerance+".json"
        ident=put(path,body)
        graph["comparisons"].append(dict(path=path,estimate_abs=tolerance,se_abs=tolerance,new_spec=dict(variables=["score","lag"]),ref=dict(kind="comparison",study=STUDY,
                                      id=ident,version=0,sha256=ident)))



def dependencies(ans):
    places="table figure abstract theory result discussion talk".split()
    body=["background","method","summary"]
    moderators=["condition","conclusion"]
    uses={
        "ruleset":{"coding":None,"south-coding":None},
        "coding":{"measure":None},"south-coding":{"south-measure":None},
        "measure":{"run":None},"south-measure":{"south-run":None},
        "south-run":{"talk":None},"run":{"table":None,"figure":None,"hypothesis":None},
        "table":{"result":None},"figure":{"abstract":None,"discussion":None},
        "hypothesis":{"element":{"relation":"body","moderator":"interaction"},"theory":None},
        "element":{k:{"body" if k in body else "interaction":"a"} for k in body+moderators}}
    graph=dict(uses=uses,changed=["moderator"],locations=places,
               outputs={"source1":"a,b\n1,2\n","source2":"a,b\n1,2\n"},input="a,b\n1,2\n",
               effects=[dict(seq=1,kind="approved"),dict(seq=2,kind="withdrawn")],
               studies=["north","south"],fork={"north":True,"south":False},
               actions=[["result","accept"],["abstract","discuss"]],
               read=["dual","single","dual"],cursor="result")
    # Compute reachability by closing a relation, separately for each source.
    def closure(src):
        s=set()
        while True:
            more={x for y in s|{src} for x in uses.get(y,{})}-s
            if not more:
                return s
            s.update(more)
    active=[k for k in uses["element"] if "interaction" in uses["element"][k]]
    impacted=active+["element","theory"]
    ans["impact"]=dict(sentences=sorted(active),review=sorted(impacted),unknown=["theory"],unaffected=sorted(body),
        shared_basis=sorted(closure("run")-closure("hypothesis")-{"hypothesis"}),
        paths={x:[["hypothesis"]+(["element"] if x in active else [])+[x]] for x in impacted},
        withdraw=sorted(closure("ruleset")),places=sorted(closure("ruleset")&set(places)),
        producer="maybe_stale" if list(graph["outputs"].values()).count(graph["input"])>1 else "certain")
    ans["T08"]=dict(forks=[k for k,v in graph["fork"].items() if v],
                    states={k:{"accept":"accepted","discuss":"conflict"}.get(dict(graph["actions"]).get(k),"needs_review")
                            for k in places},unrelated="unchanged",returned=graph["read"][0]==graph["read"][-1],
                    auto_apply=False)
    bindings(graph,ans,uses)
    rerun_cases(graph,ans)
    put("graph.json",graph)
    scripts={}
    expected={}
    for lang,comment,expr in [("py","#","s = '#'"),("R","#",'s <- "#"'),("do","//",'local s "//"')]:
        scripts[lang+"_note"]=[lang,expr+" "+comment+" old",expr+" "+comment+" new"]
        scripts[lang+"_literal"]=[lang,expr,expr.replace(comment,"!")]
        expected[lang+"_note"]="cosmetic"
        expected[lang+"_literal"]="value"
    scripts.update(indent=["py","if a:\n x=1\n y=2","if a:\n x=1\ny=2"],
                   dynamic=["py","eval(s)","eval(s) # note"],
                   encoding=["py","# coding: utf-8\nx=1","# coding: latin-1\nx=1"],
                   sample=["py","keep=x>0","keep=x>1"])
    expected.update(indent="value",dynamic="undecided",encoding="undecided",sample="sample")
    spec=dict(variables=["score"],units="share",scale="linear",direction="+",groups=["a","b"],
              range=[0,1],title="合成比較",note="合成")
    points=b"group,score\na,0.20\nb,0.21\n"
    fig=dict(data=dict(path="plot.csv",sha256=put("plot.csv",points)),spec=spec,script="plot(rows)",style=dict(font="A"))
    edits=dict(title={"title":"比較"},unit={"units":"percent"},font={"font":"B"},
               coordinates={"range":[0,2]},filter={"script":"plot(rows[rows.group!='a'])"})
    ans["dropped"]=["a"]
    put("changes.json",dict(plot_inputs=dict(before=["a","b"],after=["b"]),scripts=scripts,figure=fig,edits=edits,citation=[["p","original",1],["p","original",2]]))
    ans["scripts"]=expected
    ans["figures"]={k:("value" if set(v)&{"units","range"} else
                        "cosmetic" if "font" in v else "undecided") for k,v in edits.items()}
    ans["page"]="cosmetic"


def manuscript(ans):
    four="𠮷快覆提升溫暖，溫暖促實際錄用率，中介成立，急迫時更強。"
    parts=["快覆提升溫暖","溫暖促實際錄用率","中介成立","急迫時更強"]
    line="合成研究的回覆速度和意願相關。"
    earlier="上一節列出同一群人的觀察。"
    manual="手寫推理仍需要排除其他解釋。"
    counter="唯一反證是另一組的反向訪談。"
    note="合成註記只適用於原觀察。"
    documents([four,line+earlier+manual,counter],note,earlier)
    head="本研究比較快覆和慢覆時的錄用意願，只有核對樣本資料與原始紀錄後，才能判斷分組差異是否來自回覆速度，並且必須區分錄用意願與錄用行為的差異，"
    tail="仍需另行查證實際錄用情形"
    long=head+tail
    if len(head)!=68 or len(tail)!=12:
        raise ValueError(f"split lengths {len(head)} {len(tail)}")
    old=[line,earlier,manual,counter]
    incoming=[manual,line.replace("相關","不相關"),earlier]
    plans=dict(move=[old,incoming,[[0,1]]],
               split=[[long,line],[long[68:],line,long[:68]],[]],
               merge=[[long[:68],long[68:]],[long],[]],
               translation=[[manual],["Other explanations remain possible."],[[0,0]]])
    ans["align"]={}
    for name,(a,b,anchors) in plans.items():
        links=[]
        for i,x in enumerate(a):
            for j,y in enumerate(b):
                if x==y or [i,j] in anchors:
                    how="same" if x==y else "edited"
                elif y in x:
                    how="split"
                elif x in y:
                    how="merged"
                else:
                    continue
                start=max(x.find(y),0)
                end=max(y.find(x),0)
                links.append(dict(old=i,new=j,source=[start,start+min(len(x),len(y))],
                            target=[end,end+(len(y) if how=="edited" else min(len(x),len(y)))],how=how,
                            meaning_changed=("不" in x)!=("不" in y),
                            decision="inherited" if how=="same" else "needs_reconfirm"))
        ans["align"][name]=links
    spans=[[four.index(x),four.index(x)+len(x)] for x in parts]
    keys=["withdraw1/s/a/v1","withdraw1/s/b/v1","withdraw2/s/a/v1"]
    decisions=[["A","accept",[0,3],"修訂段",keys[:1]],["B","accept",[3,7],"已核對",keys[:1]],
               ["A","withdraw",[0,3],"",[]],["B","withdraw",[3,7],"",[]],
               ["A","edit",[0,3],"手改",keys[:1]],["A","edit",[0,3],"再改",keys[:1]]]
    text="結果段仍待核對"
    candidates=[]
    revisions=[]
    for version,(left,right) in enumerate([("修訂段","已核對"),("改寫段","待補充")],1):
        candidates.append(dict(version=version,pieces=[dict(span=[0,3],text=left),dict(span=[3,7],text=right)]))
        revisions.append(dict(version=version,from_seq=0 if version==1 else len(decisions),
                              candidate_sha256=sha((left+right).encode())))
    active={}
    identities={}
    ans["decisions"]=[]
    for name,action,(a,b),value,settles in decisions:
        active[name]=(value,settles) if action!="withdraw" else ("",[])
        remaining=set(keys)-{k for _,ks in active.values() for k in ks}
        if action=="withdraw":
            del identities[name]
        else:
            identities[name]=dict(item=name,item_version=1,candidate_sha256=revisions[0]["candidate_sha256"],
                                  span=[a,b],action=action,text=value)
        ans["decisions"].append(dict(active=list(identities.values()),text=(active["A"][0] or text[:3])+(active.get("B",("",))[0] or text[3:]),
             open=sorted(remaining),recheck=action=="withdraw" and name=="A"))
    base=ref("document","paper/body",FILES["paper.md"],1)
    decisions=events(*(dict(op="decide",item=name,item_version=1,prev=i,base=base,
        old_sha256=sha(text.encode()),candidate_sha256=revisions[0]["candidate_sha256"],
        spans=[dict(span=bounds,action=action,text=value,settles=settles)])
        for i,(name,action,bounds,value,settles) in enumerate(decisions)))
    paper=dict(plans=plans,quotes=[dict(text=x,span=s) for x,s in zip(parts,spans)],
               incoming=[dict(id=base["id"]+"@"+x,line="incoming",version=1,ancestor=base,first=line.replace("相關",v),table=n,estimate=b)
                         for x,v,n,b in [("L","不相關",2,"0.25"),("R","正相關",1,"0.20")]],
               source=dict(first=line,table=1,estimate="0.20"),handwritten=2,
               original_note=dict(sentence_id=old.index(earlier),span=[0,len(earlier)],note_text=note),
               incoming_note=dict(sentence_id=0,span=[0,len(incoming[0])],note_text=note),chapters=["method","result","discussion"],counter=3,
               margin=2,base=base,latest=2,keys=keys,text=text,decisions=decisions,
               candidates=candidates,revisions=revisions,branches=["open","abandoned"],
               fragments=[dict(span=[0,68],chapter="method"),dict(span=[68,80],chapter="discussion")],
               writes=events(*(dict(op="write",entry=s,base_version=v)
                               for s,v in [("north",1),("south",1),("south",2)])),
               edits=[[0,3,"修訂"],[2,5,"修訂"]],cut=68,order=[1,0],
               roles={"editor":"researcher","helper":"assistant"},actor="editor",
               home="north",entries=["north","south"],card=dict(visible="上升",claim="有因果",supply=["sample","data"]))
    paper.update(destinations=[["method",2],["result",0],["discussion",1]],
                 figure_pages=[4,5],figure_anchor="plot",caption="fast",new_caption="slow",
                 rejected=["rejected","page","caption","primary","export"],
                 revisit_on=["primary","caption","export"],
                 paragraphs=[[0,1,2],[3]])
    put("paper.json",paper)
    order=[old[k] for _,k in paper["destinations"]]
    ans["V287"]=dict(order=order,split=len({c for c,_ in paper["destinations"]}),
                     original=paper["original_note"],incoming=paper["incoming_note"],
                     detached=order.index(earlier)!=paper["incoming_note"]["sentence_id"],
                     shifted=old.index(earlier)!=order.index(earlier),
                     protected=old[paper["handwritten"]],tombstone=next(s for s in old if s not in order),
                     frozen=[old.index(line),old.index(counter)],margin_to=order.index(old[paper["margin"]]))
    ans["render"]=dict(fragments=[long[68:],long[:68]],same_text="text_conflict",
        different="text_conflict",within="range_conflict",cross_cut="cut_conflict",
        cross_chapter=True,candidate_changed=True,abandoned="rendered",stale_base=409,retained=ans["decisions"][0]["text"])
    ans["incoming"]=dict(conflict=len({x["first"] for x in paper["incoming"]})>1,
        missing=[x["id"].split("@")[1] for x in paper["incoming"] if x["estimate"]!=paper["source"]["estimate"]],
        renumbered=[x["id"].split("@")[1] for x in paper["incoming"] if x["table"]!=paper["source"]["table"]],
        locks=[paper["home"]],main_advanced=False,writes=[
            dict(entry=e["entry"],status=s,version=v,conflicts_with=c)
            for e,(s,v,c) in zip(paper["writes"],[(200,2,None),(409,2,"north"),(200,3,None)])])
    ans["card"]=dict(parts={k:"provided" if k in paper["card"]["supply"] else "absent"
                            for k in ["sample","code","data"]},coefficient="unverified")
    ans["Q7779"]=dict(cross_page=len(set(paper["figure_pages"]))>1,
                        reminded=[k in paper["revisit_on"] for k in paper["rejected"]],
                        anchor_kept=paper["figure_anchor"] not in old)
    ans["Q7781"]=dict(original=paper["margin"],mapped=incoming.index(manual))
    ans["formats"]=dict(paragraphs=3,sentences=5,notes=1,cross_node=True)
    return four,spans


def evidence(ans,four,spans):
    # Evidence codebook: relation, primary, reviewed, coverage.
    sources=dict(a=["supports",True,True,"full"],b=["supports",True,True,"full"],
                 c=["partly_supports",True,True,"young"],d=["contradicts",True,True,"full"],
                 e=["does_not_address",False,False,"full"],f=["supports",False,True,"full"],
                 g=["supports",True,False,"full"])
    groups=[["a"],["b"],["b","c"],["a","b"]]
    words=["方向相關","中介成立","所有人","回覆速度"]
    assertion="，".join(words)+"。"
    def interval(word):
        start=assertion.index(word)
        return [start,start+len(word)]
    ans["narrow"]={}
    for lost in "abc":
        narrow=[]
        for i,refs in enumerate(groups):
            remain=sorted(set(refs)-{lost})
            if not set(remain)&{"a","b"}:
                narrow.append(dict(assertion=i,span=interval(words[i]),remaining=remain,
                                   reason="young" if remain else "missing"))
        ans["narrow"][lost]=narrow
    cases=dict(secondary_partial=["f","c"],irrelevant=["e"],only_secondary=["f"],unchecked=["g"],
               supplement=["a","d"],subgroup=["c","d"],negative=["d"],positive=["a"],partial=["c"])
    ans["states"]={}
    for name,refs in cases.items():
        votes=set(refs)
        status=("conflict" if len(votes)>1 else "refuted") if "d" in votes else (
            "supported" if "a" in votes else "partial" if "c" in votes else
            "pending" if votes&{"f","g"} else "missing")
        flags=(["secondary"] if "f" in refs else [])+(["unreviewed"] if "g" in refs else [])
        ans["states"][name]=[status,status in ("conflict","pending"),flags]
    ans["V288"]=dict(states=["supported","out_of_scope","missing","missing"],
                      words=[four.index("實際錄用率"),four.index("實際錄用率")+5],
                      three=["supported","out_of_scope","refuted"])
    mentions=["回覆越快意願越高","回覆與意願相關","回覆 20%","正文 20%","圖說 20%","演講 20%","表 20%"]
    evidence=dict(sources=sources,groups=groups,sentence=assertion,
                  assertions=[dict(text=x,span=interval(x)) for x in words],cases=cases,
                  invalid=["a","b","c"],outcomes=["intention","behaviour"],
                  four=[["a"],["b"],[],[]],three=[["a"],["b"],["d"]],
                  mixed=dict(n="old",estimate="new"),levels=["team","individual"],
                  works=[["preprint","journal"],["journal","replication"]],citations=["preprint","journal","replication"],
                  reuse=["literature","conclusion"],subgroup="young",
                  mentions=mentions,bound=[1,2,3,4,5,6],direction="越高",variable="回覆",
                  sample=["全樣本","年輕組"],discussion="全樣本皆適用",aliases={"回覆":"speed","reply":"length"},
                  screenshots=[False,True],versions=["old","new"],strengths=["相關","促進"],
                  chain={"intro":["interaction"],"interaction":["old","new"],"new":["sample","model"]},
                  history=[["0.20","0.04"],["0.20","0.07"]])
    evidence.update(captions=[["figure-1","old"],["figure-2","new"]],
                    revision=[["v1","behaviour"],["v2","intention"]],
                    handwritten="相關的理論仍須驗證",
                    introductions=["intro","sample","model"],candidate="回覆促進意願")
    graph=json.loads(FILES["graph.json"])
    result=dict(ref=graph["comparisons"][0]["ref"],locator=dict(comparison=dict(table="cells",key="A",field="estimate")))
    def location(text,i,loc):
        doc=ref("document","paper/mentions",mentions,1)
        return dict(text=text,span=[0,len(text)],result=loc,document=doc,
                    sentence=ref("sentence",doc["id"]+"#"+str(i),text.encode(),doc["version"]))
    evidence.update(mentions=[location(x,i,result if i else None) for i,x in enumerate(mentions)],
                    document=mentions,result=result)
    # The registered manuscript and cell of each place, declared apart from the mentions above.
    manuscript=ref("document","paper/mentions",mentions,1)
    cells=[None,"A","A","A","A","A","A"]
    evidence["registration"]=[dict(document=manuscript,sentence=ref("sentence","paper/mentions#"+str(i),text.encode(),1),
        result=cell and dict(ref=graph["comparisons"][0]["ref"],locator=dict(comparison=dict(table="cells",key=cell,field="estimate"))))
        for i,(text,cell) in enumerate(zip(mentions,cells))]
    book={k:dict(ref=ref("claim",k,[k,scope],1),relation=rel,primary=primary,reviewed=reviewed,
               scope=scope,level="individual",outcome_type="intention" if k=="b" else "other")
          for k,(rel,primary,reviewed,scope) in sources.items()}
    evidence["sources"]=book
    evidence["claims"]={k:[k,v["scope"]] for k,v in book.items()}
    def assertion_row(t,pos,ids,behaviour=False):
        mark=t.index("實際錄用率") if behaviour else 0
        return dict(text=t,span=pos,word_span=[pos[0]+mark,pos[0]+mark+5] if behaviour else pos,
                    wording=dict(outcome_type="behaviour" if behaviour else "other",scope="full",level="individual"),
                    evidence=[book[k] for k in ids])
    for key in ("four","three"):
        evidence[key]=[assertion_row(four[a:b],[a,b],ids,i==1)
                       for i,((a,b),ids) in enumerate(zip(spans,evidence[key]))]
    evidence["assertions"]=[assertion_row(w,interval(w),ids) for w,ids in zip(words,groups)]
    evidence.pop("groups")
    ans["remaining"]={}
    for lost in evidence["invalid"]:
        rows=[]
        for ids in groups:
            left=sorted(set(ids)-{lost})
            after="supported" if set(left)&{"a","b"} else "partial" if left else "missing"
            rows.append(dict(before="supported",after=after,remaining=left))
        ans["remaining"][lost]=rows
    put("evidence.json",{k:v for k,v in evidence.items() if k not in ("outcomes","bound")})
    ans["Q7874"]=[v!=evidence["outcomes"][0] for _,v in evidence["revision"]]
    ans["Q7573"]=dict(distinct=len(set(x[1] for x in evidence["captions"])),single_sufficient=False)
    ans["Q7881"]=dict(flag=[2,4],protected=True)
    ans["Q7579"]=[["intro","interaction","new",k] for k in evidence["introductions"][1:]]
    ans["V285"]=dict(bound=len(evidence["bound"]),unresolved=[0],suspended=True,
        no_numbers=[i for i,s in enumerate(mentions) if "%" not in s],scope=True,alias_conflict=True,
        unsearched=[0],versions=2,causal=[1],se_only=True,chain=["intro","interaction","new","sample"])
    ans["literature"]=dict(independent=1,preprint_uses=2,mixed="mixed_runs",frozen=True,
                         level="out_of_scope",subgroup="young",revisit=["primary","caption","export"])
    a,b=20,21
    diff=b-a
    rel=100*diff//a
    forms=["增加 1 個百分點","相對增加 5%","增加 1%","相對增加 1%"]
    ans["numbers"]=dict(points=diff,relative=rel,
        valid=[f in (f"增加 {diff} 個百分點",f"相對增加 {rel}%") for f in forms],
        rounding=[0,1,2],cell="no_value",zero="no_value")
    def numeric(t,i):
        row=location(t,i,result)
        if i<len(forms):
            row["result"]=dict(ref=graph["nodes"]["measure"],locator=dict(measurement=dict(row="moon",column="score")))
        row["document"]=ref("document","paper/numbers",(forms+rounding),1)
        row["sentence"]["id"]="paper/numbers#"+str(i)
        return row
    rounding=["0.21","0.215","0.23"]
    put("numbers.json",dict(from_unit="sun",to_unit="moon",forms=[numeric(x,i) for i,x in enumerate(forms)],
        rounding=[numeric(x,len(forms)+i) for i,x in enumerate(rounding)],digits=2,
        cell=dict(ref=result["ref"],locator=dict(comparison=dict(table="cells",key="D",field="estimate"))),
        denominator=0))


def review(ans):
    versions=[["回覆","正","全部","急迫"],["回覆","正","部分","信任"],
              ["回覆","正","全部","信任"],["回覆","正","全部","急迫"]]
    dates=[f"2026-01-0{i}T00:00:00Z" for i in range(1,5)]
    rights=dict(home=["north","south"],levels={"north":"full","south":"none"},
                sources={"draft":["comparison"],"comparison":["north","south"]},
                states=["full","neutral","revoked"],content="係數為正 0.21，屬相關")
    story=dict(hypothesis="H1",versions=versions,dates=dates,available=dates[2],locked=[],
               reviewers=[dict(option="加入控制",target="proposal",estimand="conditional"),
                          dict(option="避免過度控制",target="step",estimand="total")],
               targets={"proposal":"p","step":"p"},declared="done",trusted=[],rights=rights,
               free=["已完成穩健檢驗","估計為 0.21","謝謝提問"],confirmed=["謝謝提問"],
               export=["paper","figure","dependencies"],redact=["account","quote","path","person"])
    plan=json.loads(FILES["graph.json"])["plan"]
    r=plan["receipts"][0]
    proposal=dict(study=STUDY,kind="proposal",id=r["proposal"],version=0,sha256=r["content_sha256"])
    step=dict(step=plan["root"],gen=1,proposal=proposal,stream="events",event_seq=3)
    rerun=ref("rerun","upgrade",step,1)
    story.pop("targets")
    story.update(planned_checks=[dict(id="left",expects=proposal),dict(id="right",expects=rerun)],
                 binding=step,rerun=rerun,events=events(dict(op="choose",by="researcher",option="conditional")),
                 fields=["account","quote","path","person"])
    for row,k in zip(story["reviewers"],story["planned_checks"]):
        row.pop("target")
        row["check"]=k["id"]
    rights["uses"]=[dict(ref=ref("claim","source-"+str(i),[s,i],1,dict(id=s,synthetic=True)),use=use)
                    for i,(s,use) in enumerate([("north","derived"),("north","derived"),("south","copy")])]
    rights["registry"]=[x["ref"] for x in rights["uses"]]
    put("review.json",dict(story,confirmed=[sha(x.encode()) for x in story["confirmed"]]))
    ans["history"]=[]
    for i,v in enumerate(versions):
        first=versions.index(v)
        post=dates[first]>=story["available"]
        restored=first<i and dates[i]>story["available"] and versions[i-1]!=v
        ans["history"].append(dict(post_hoc=post,restored=restored,
            role="exploratory" if post or restored else "confirmatory"))
    ans["review"]=dict(options=len({r["estimand"] for r in story["reviewers"]}),shared=False,merge_pending=True,false_claim=True,
                       selected=None,choose="shared_checks_pending",state="not_run",reply="尚未執行",
                       free=[s in story["confirmed"] for s in story["free"]])
    ans["export"]=dict(visible=[True,False,False],reasons=["false_claim","neutral","none:south","revoked","unconfirmed"],copy=False,restricted=["依據已受限","依據已受限"],
                       submission=["paper","figure"],review_files=len(story["export"]),sent=False)


def main():
    answers=measurements()
    dependencies(answers)
    evidence(answers,*manuscript(answers))
    review(answers)
    put("expected.json",answers)
    for path,data in FILES.items():
        target=ROOT/path
        target.parent.mkdir(parents=True,exist_ok=True)
        target.write_bytes(data)
    print("PASS synthetic P13",len(FILES),"generated files")


if __name__=="__main__":
    main()
