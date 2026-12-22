"""Independent synthetic P13 checker. Reads only scene and data files."""
import csv
from decimal import Decimal
from fractions import Fraction
from hashlib import sha256
from pathlib import Path
import re
import sys

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import records
import schema
import claims
import impact
import premises
from records import checked
from revision import intersects, bookmark, transitions, align, conflicts, decide, need, read_docs, render, span

COMPONENTS="dataset definition coding identity window denominator undetermined_policy".split()


read=records.read


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def compare(actual,expected,field="expected.json"):
    if field.endswith("sha256") and actual is not None:
        need(isinstance(actual,str) and re.fullmatch("[0-9a-f]{64}",actual),field+" invalid digest syntax")
    computed=type(actual) is float and type(expected) in (float,Decimal)
    need(computed or type(actual)==type(expected),field+" type")
    if computed:
        # Only values computed in binary carry a tolerance. Two stored numbers must be equal.
        need(abs(Decimal(str(actual))-Decimal(str(expected)))<=Decimal("1e-12"),field+" absolute tolerance")
    elif isinstance(actual,dict):
        need(actual.keys()==expected.keys(),field+" keys "+str(actual.keys()^expected.keys()))
        for k,v in actual.items():
            compare(v,expected[k],field+"."+k)
    elif isinstance(actual,list):
        need(len(actual)==len(expected),field+" length")
        for i,x in enumerate(actual):
            compare(x,expected[i],field+"."+str(i))
    else:
        need(actual==expected,f"{field} computed {actual!r}, found {expected!r}")


@checked("measurement.json")
def panel(root,name):
    folder=root/name
    file=root/(name+".csv")
    side=read(folder/"measurement.json")
    obj=side.get("measurement") if type(side) is dict else None
    ident=records.reference(obj,name+"/measurement.json.measurement","measurement")
    v=obj["version"]
    rows=records.scores(file)
    values={r["unit"]:Decimal(r["score"]) for r in rows}
    weights={r["unit"]:int(r["numerator"]) for r in rows}
    need(all(r["measurement"]==f"{ident}@{v}" for r in rows),file.name+" measurement")
    source=read(folder/"version.json")
    coding=read(folder/"coding.json")
    records.shape(coding,dict(dataset=records.REF,layers=[dict(definition=records.REF,label_map={None},
          labels_sha256=records.digest_field,sources=[dict(ruleset=records.REF,run=str,output_sha256=records.digest_field)])]),
          name+"/coding.json")
    need(coding["layers"] and coding["layers"][0]["sources"],name+"/coding.json.layers sources")

    def ref(kind):
        f=folder/(("version" if kind=="measurement" else kind)+".json")
        r=(obj if kind=="measurement" else coding["layers"][0]["sources"][0][kind]
           if kind=="ruleset" else source.get(kind) if type(source) is dict else None)
        records.reference(r,name+"/version.json."+kind,kind)
        need(r["study"]==obj["study"],name+"/version.json."+kind+" study")
        return dict(r,sha256=digest(f))
    labels=digest(folder/"labels.json")
    receipt=read(folder/"receipt.json")
    records.shape(receipt,dict(run=str,outputs={"labels.json":records.digest_field}),name+"/receipt.json")
    need(receipt["outputs"]["labels.json"]==labels,name+"/receipt.json outputs labels")
    declarations=dict(dataset=dict(units=list(values)),labels=weights,
          coding=dict(dataset=ref("dataset"),layers=[dict(definition=ref("definition"),label_map=None,
          labels_sha256=labels,sources=[dict(ruleset=ref("ruleset"),run=receipt["run"],output_sha256=labels)])]),
          definition=dict(label="fast"),ruleset=dict(steps=["fast"]),identity=dict(unit="record"),
          window=dict(month="2026-01"),denominator=dict(unit="record",filter="all",threshold=1),
          undetermined_policy=dict(kind="exclude_both",constraints=[]),
          version=dict(schema="ariadne.measurement/v1",score=dict(direction="+",weights={},aggregate="share",
                       missing="exclude"),**{k:ref(k) for k in COMPONENTS}),
          measurement=dict(study=ref("measurement")["study"],measurement=ref("measurement"),csv_sha256=digest(file)))
    for key,decl in declarations.items():
        compare(read(folder/(key+".json")),decl,name+"/"+key+".json")
    return values


def changeset(root):
    sidecar=read(root/"new/measurement.json")
    return [dict(path=path,role="input",old_sha256=digest(root/old),
                 source={"measurement":sidecar["measurement"],"file":kind},sha256=digest(root/new))
            for path,old,new,kind in [
                ("input.csv","old.csv","new.csv","csv"),
                ("measurement.json","old/measurement.json","new/measurement.json","sidecar")]]


@checked("graph.json")
def loaded(root,g):
    plan=g["plan"]
    rows=[]
    for i,binding in enumerate(plan["receipts"]):
        key=binding["run"]
        need(re.fullmatch("[A-Za-z0-9_-]+",key),"graph.json.plan.receipts."+str(i)+".run local identity")
        archive=records.archive(root/"receipts"/key,key,binding["run_sha256"])
        rows.append(dict(binding,**archive))
    return dict(g,plan=dict(plan,receipts=rows))


def current_inputs(root,g):
    bases,deps=g["plan"]["bases"],g["plan"]["deps"]
    result=[]
    for i,change in enumerate(g["pending"]):
        field="graph.json.pending."+str(i)
        base,step,source=change["base"],change["step"],change["source"]["pending"]
        need(source["path"] in deps.get(step,{}).get(source["step"],[]),
             field+".step "+step+" does not use "+source["step"]+"."+source["path"])
        need(bases.get(step)==base,field+".base registered step")
        run=records.reference(base,field+".base","run")
        need(base["version"]==0 and re.fullmatch("[A-Za-z0-9_-]+",run),field+".base immutable run")
        files=records.archive(root/"receipts"/run,run,base["sha256"],base=True)
        path=change["path"]
        need(path in files,field+".path missing input")
        need(change["role"]==files[path]["role"]=="input",field+".role input")
        need(change["old_sha256"]==files[path]["sha256"],field+".old_sha256 baseline input")
        result.append(base)
    for step in bases:
        need(step in deps,"graph.json.plan.bases."+step+" unknown step")
    return result


@checked("graph.json.comparisons")
def comparisons(root,g):
    rows={r["run"]:r for r in g["plan"]["receipts"]}
    tables={}
    group=None
    specifications={}
    need(len(g["comparisons"])==2,"graph.json.comparisons pair")
    for entry in g["comparisons"]:
        name=entry["path"]
        need(Path(name).name==name,"graph.json.comparisons local path")
        need((root/name).is_file(),"graph.json.comparisons.path missing file "+name)
        table=read(root/name)
        field=name+"."
        records.reference(entry["ref"],"graph.json.comparisons.ref","comparison")
        need(entry["ref"]["version"]==0 and entry["ref"]["study"]==g["nodes"][g["focus"]]["study"],
             "graph.json.comparisons ref identity")
        records.shape(table,schema.comparison,name)
        request=table["request"]
        cells=table["output"]["cells"]
        need([x["cell"] for x in cells]==list("ABCD"),field+"cells A-D unique order")
        runs=[request[k] for k in ("original_old","common_old","common_new")]
        need(len({x["id"] for x in runs})==len(runs),field+"request must name three distinct runs")
        need(group is None or group==runs,field+"request run group")
        group=runs
        variables=entry["new_spec"]["variables"]
        need(variables and len(set(variables))==len(variables),field+"new_spec.variables unique")
        spec=set(variables)
        key=runs[2]["id"]
        previous,source=specifications.setdefault(key,(spec,name))
        need(previous==spec,field+"new_spec.variables inconsistent with "+source)
        unavailable=dict(se=None,ci=None,level=None,groups=None,se_type=None,cluster=None)
        for i,role in enumerate(("original_old","common_old","common_new")):
            ref=request[role]
            run=records.reference(ref,field+role,"run")
            need(ref["study"]==entry["ref"]["study"] and ref["version"]==0,field+"request."+role+" run identity")
            need(run in rows and rows[run]["run_sha256"]==ref["sha256"],field+role+" run")
            r=rows[run]
            if type(cells[i]["estimate"]) is int:
                cells[i]["estimate"]=Decimal(cells[i]["estimate"])
            compare(cells[i],dict(unavailable,cell="ABC"[i],run=run,run_sha256=r["run_sha256"],
                estimate=Decimal(r["estimate"]),n=r["n"],status="ok",reason=None,missing=[]),field+"cells."+str(i))
        need(table["output"]["order"]=="→".join(x["cell"] for x in cells[:-1]),field+"output.order")
        sample=rows[runs[0]["id"]]["variables"]
        missing=sorted(k for k in spec if any(not row.get(k) for row in sample))
        compare(cells[-1],dict(unavailable,cell="D",status="not_estimable" if missing else "absent",
                               reason="missing "+", ".join(missing) if missing else None,estimate=None,n=None,
                               run=None,run_sha256=None,missing=missing),field+"cells.D")
        for k in ("estimate_abs","se_abs"):
            need(records.decimal(request[k],field+k)==Decimal(entry[k])>0,field+k+" declared tolerance")
        need(len(table["output"]["steps"])==2,field+"steps length")
        total=Fraction(0)
        for i,step in enumerate(table["output"]["steps"]):
            left,right=cells[i:i+2]
            delta=Fraction(right["estimate"])-Fraction(left["estimate"])
            need(Fraction(step["delta"])==delta,field+"steps."+str(i)+".delta")
            compare(step,{"from":left["cell"],"to":right["cell"],"kind":("sample","spec")[i],
                    "delta":step["delta"],"interval":{"status":"not_estimated"},"exits":[]},field+"steps."+str(i))
            total+=delta
        need(Fraction(table["output"]["total"]["delta"])==total,field+"total.delta")
        key=digest(root/name)
        need(entry["ref"]["id"]==entry["ref"]["sha256"]==key and key not in tables,field+"comparison identity")
        tables[key]=table["output"]
    return tables


@checked("graph.json")
def reruns(g,old,new,root):
    pair=g["replace"]
    compare(pair,changeset(root),"graph.json.replace")
    items={x["path"]:x for x in pair+[g["forbidden"]]}
    choices=[]
    for names in g["replacements"]:
        need(set(names)<=items.keys(),"graph.json.replacements path")
        edits=[items[k] for k in names]
        verdict=impact.replacement(g["files"],edits,True)
        if verdict=="ready":
            verdict=impact.check_pair(edits,*[(root/k/"measurement.json").read_bytes() for k in ("old","new")])
        choices.append(verdict)
    plan=g["plan"]
    preview=g["preview"]
    rows=records.scores(root/"new.csv")
    tables=dict(membership=[[k+"-aggregate",k,1,1] for k in new],
                unit=[[x[k] for k in ("unit","numerator","denominator","score")] for x in rows],
                sample=[[k] for k in new])
    compare(preview["tables"],tables,"graph.json.preview.tables")
    compare(preview["inputs"],[dict(path=x["path"],sha256=x["sha256"]) for x in pair],"graph.json.preview.inputs")
    need(g["forbidden"]["source"]==pair[0]["source"],"graph.json.forbidden.source isolate role")
    for i,r in enumerate(plan["receipts"]):
        field="graph.json.plan.receipts."+str(i)
        need(r["proposal"]==plan["receipts"][0]["proposal"],field+" proposal identity")
        need(impact.verify_receipt(preview,r)=="verified",field+" preview_mismatch")
        need(r["content_sha256"]==records.sha(records.canonical(pair)),field+" proposal")

        need(records.decimal(r["estimate"],field+".estimate").is_finite(),field+" estimate")
    main,switched,retried=[impact.snapshots(g,k) for k in ("events","switch","retry")]
    first=next((x for x in main if x["selected"]),main[-1])
    r=next((x for x in plan["receipts"] if x["run"]==first["first"]),None)
    need(r is not None,"graph.json.plan receipt missing")
    selected={plan["root"]:r["outputs"]}
    current=current_inputs(root,g)
    used=impact.assign(g["inputs"],g["pending"],selected)
    need(type(used) is dict,"graph.json.pending "+str(used))
    pending=g["pending"][0]["source"]["pending"]
    failed=[dict(g["pending"][0],source=dict(pending=dict(pending,path=g["missing_path"])))]
    users=[k for k,d in plan["deps"].items() if plan["root"] in d]
    need(users,"graph.json.plan.deps no downstream")
    failure=next((x for x in retried if x["states"][plan["root"]]=="failed"),None)
    need(failure,"graph.json.plan.retry failure required")
    retry=retried[-1]
    need(retry["first"] is not None,"graph.json.plan.retry own authorization required")
    outcome=dict(replace=choices,undeclared=impact.replacement(g["files"],pair,False),initial=first,
        reselect=main[-1],replacement=switched[-1],
        failure=[failure["states"][x] for x in (plan["root"],users[0])],
        retry=retry,comparisons=len(comparisons(root,g)),
        resolved=dict(current=current,used=[k for k,v in r["outputs"].items() if v in used.values()],
                      missing=impact.assign(g["inputs"],failed,selected)))
    return outcome,dict(entered=sorted(new.keys()-old.keys()),estimate_changed=Decimal(r["estimate"])!=sum(old.values())/len(old),
        formal=impact.verify_receipt(preview,r),altered={k:impact.verify_receipt(preview,dict(r,
            tables=dict(r["tables"],**{k:[["wrong"]]+r["tables"][k][1:]}))) for k in tables})


@checked("changes.json")
def changes(c,root):
    data=c["figure"]["data"]
    need(Path(data["path"]).name==data["path"],"changes.json.figure.data path")
    path=root/data["path"]
    need(path.is_file(),"changes.json.figure.data.path missing")
    points=records.csv_rows(path,["group","score"])
    groups=[group for group,value in points if records.decimal(value,"plot.csv.score").is_finite()]
    need(data["sha256"]==digest(path),"changes.json.figure.data digest")
    predicate=re.fullmatch(r"plot\(rows\[rows\.group!='([^']+)'\]\)",c["edits"]["filter"]["script"])
    need(predicate and c["plot_inputs"]["before"]==groups==c["figure"]["spec"]["groups"] and
         [k for k in groups if k!=predicate[1]]==c["plot_inputs"]["after"],"changes.json.filter plot inputs")
    scripts={k:impact.classify(*v) for k,v in c["scripts"].items()}
    figures={}
    old=c["figure"]
    for k,edit in c["edits"].items():
        new=old.copy()
        if "script" in edit:
            new.update(edit)
        else:
            field="style" if "font" in edit else "spec"
            new[field]=dict(old[field],**edit)
        figures[k]=impact.figure(old,new)
    a,b=c["citation"]
    return dict(dropped=sorted(set(groups)-set(c["plot_inputs"]["after"])),scripts=scripts,figures=figures,page="cosmetic" if a[:-1]==b[:-1] else "value")


def error_of(fn,*args):
    try:
        fn(*args)
    except ValueError as exc:
        return str(exc)
    return "rendered"


@checked("paper.json")
def manuscript(p,docs):
    plans={k:align(*v) for k,v in p["plans"].items()}
    move=plans["move"]
    old,new,_=p["plans"]["move"]
    indices={m["old"]:m["new"] for m in move}
    for key in ("margin","handwritten"):
        need(p[key] in indices,"paper.json."+key+" unmapped")
    moved=[old[i] for i in sorted(indices,key=indices.get)]
    removed=set(range(len(old)))-set(indices)
    deleted=p["counter"] in removed
    grouped={chapter:[] for chapter in p["chapters"]}
    for chapter,index in p["destinations"]:
        grouped[chapter].append(old[index])
    need(moved==[s for chapter in p["chapters"] for s in grouped[chapter]],"paper.json destinations move")
    paragraphs=["".join(old[i] for i in group) for group in p["paragraphs"]]
    need(paragraphs==docs[1:-1],"paper.json.paragraphs original sentences")
    need(docs.note==p["original_note"],"paper.json.original_note footnote owner")
    note=docs.note["sentence_id"]
    need(note in indices and old[note]==span(old[note],docs.note["span"]),"paper.json.original_note span")
    incoming=p["incoming_note"]
    target=incoming["sentence_id"]
    need(0<=target<len(new) and span(new[target],incoming["span"])==new[target],
         "paper.json.incoming_note sentence span")
    need(p["roles"].get(p["actor"])=="researcher","paper.json.actor researcher required")
    need(p["base"]["sha256"]==docs.digest,"paper.json.base document")
    records.reference(p["base"],"paper.json.base document","document")
    candidates={}
    for i,candidate in enumerate(p["candidates"]):
        path="paper.json.candidates."+str(i)
        pieces={}
        for part in candidate["pieces"]:
            bounds=tuple(part["span"])
            span(p["text"],bounds)
            need(not any(intersects(bounds,b) for b in pieces),path+".pieces overlap")
            pieces[bounds]=part["text"]
        full=render(p["text"],[(a,b,s) for (a,b),s in pieces.items()],[],[0],False)[0]
        v=candidate["version"]
        need(v>0 and v not in candidates and pieces,path+" unique version and pieces")
        candidates[v]=(records.sha(full.encode()),pieces)
    revisions=p["revisions"]
    need(revisions and revisions[0]["from_seq"]==0 and len(revisions)==len(candidates),
         "paper.json.revisions from_seq coverage")
    # Versions and decisions share one log, so a verbatim replay keeps its first position.
    decisions=list(records.sequence(p["decisions"],"paper.json.decisions"))
    prior=-1
    seen=set()
    for i,record in enumerate(revisions):
        path="paper.json.revisions."+str(i)
        v=record["version"]
        need(v in candidates and v not in seen and candidates[v][0]==record["candidate_sha256"],
             path+" candidate version digest")
        need(prior<record["from_seq"]<=len(decisions),path+".from_seq order")
        prior=record["from_seq"]
        seen.add(v)
    for row in decisions:
        path="paper.json.decisions."+str(row["seq"]-1)
        need(row["base"]==p["base"],path+" base document")
        visible=next(r for r in reversed(revisions) if r["from_seq"]<row["seq"])
        need(row["item_version"]==visible["version"] and row["candidate_sha256"]==visible["candidate_sha256"],
             path+" candidate version at sequence")
        for j,piece in enumerate(row["spans"]):
            if piece["action"]=="accept":
                need(candidates[row["item_version"]][1].get(tuple(piece["span"]))==piece["text"],
                     path+".spans."+str(j)+".text accept candidate piece")
    v=dict(order=moved,split=sum(bool(set(p["paragraphs"][0]) & {old.index(s) for s in group})
                                 for group in grouped.values()),protected=moved[indices[p["handwritten"]]],
           original=docs.note,incoming=incoming,detached=indices[note]!=target,
           shifted=any("上一節" in old[i] and j!=i for i,j in indices.items()),
           tombstone=old[p["counter"]] if deleted else None,
           frozen=[0,p["counter"]] if deleted else [],margin_to=indices[p["margin"]])
    history=decide(p["text"],p["keys"],decisions)
    long=p["plans"]["split"][0][0]
    a,b=p["edits"]
    cut=p["cut"]
    def clash(items):
        return "text_conflict" if conflicts(items) else "rendered"
    def accepted(open_items):
        return [x for x,status in open_items if status=="open"]
    need(len(p["branches"])==len(p["edits"]),"paper.json.branches edits length")
    fr=p["fragments"]
    need(all(x["chapter"] in p["chapters"] for x in fr),"paper.json.fragments chapter reference")
    need([x["span"] for x in fr]==[[0,cut],[cut,len(long)]],"paper.json.fragments source")
    overlapping=[dict(decisions[0],seq=i+1,prev=i,
                      spans=[dict(span=x[:2],action="edit",text=x[2],settles=[])]) for i,x in enumerate((a,b))]
    rendered=dict(cross_chapter=len(set(x["chapter"] for x in fr))>1,
        candidate_changed=decisions[0]["candidate_sha256"]!=revisions[-1]["candidate_sha256"],fragments=render(long,[],[cut],p["order"],False),
        same_text=clash([a,b]),different=clash([a,b[:2]+["異文"]]),
        within=error_of(decide,p["text"],[],overlapping),
        cross_cut=error_of(render,long,[(cut-1,cut+1,"x")],[cut],p["order"],False),
        abandoned=clash(accepted(zip((a,b),p["branches"]))),stale_base=409 if p["latest"]>p["base"]["version"] else 200,
        retained=history[0]["text"])
    edits=p["incoming"]
    need(len({(x["id"],x["version"]) for x in edits})==len(edits),"paper.json.incoming duplicate identity")
    for i,x in enumerate(edits):
        field="paper.json.incoming."+str(i)
        records.decimal(x["estimate"],field+".estimate")
        records.reference(x["ancestor"],field+".ancestor document","document")
        need(x["line"]=="incoming",field+".line incoming only")
        need(x["ancestor"]==p["base"] and x["id"].startswith(p["base"]["id"]+"@"),field+".ancestor")
    version=p["base"]["version"]
    writes=[]
    winner=loser=None
    for i,x in enumerate(records.sequence(p["writes"],"paper.json.writes")):
        entry=x["entry"]
        path="paper.json.writes."+str(i)
        need(entry in p["entries"],path+" entry")
        if i==0:
            winner=entry
        if i==1:
            need(entry!=winner,path+" distinct entry")
            loser=entry
        if i>=2:
            need(i==2 and entry==loser,path+" retry entry")
        need(x["base_version"]==(p["base"]["version"] if i<2 else version),path+" base_version retry")
        ok=x["base_version"]==version
        version+=int(ok)
        writes.append(dict(entry=entry,status=200 if ok else 409,version=version,
                           conflicts_with=None if ok else winner))
    need(loser is not None,"paper.json.writes competing entry")
    incoming=dict(writes=writes,conflict=len({x["first"] for x in edits if x["first"]!=p["source"]["first"]})>1,
        missing=[x["id"].split("@")[-1] for x in edits if Decimal(x["estimate"])!=Decimal(p["source"]["estimate"])],
        renumbered=[x["id"].split("@")[-1] for x in edits if x["table"]!=p["source"]["table"]],
        locks=sorted({p["home"] for _ in p["entries"]}),main_advanced=any(x["line"]=="main" for x in edits))
    supplied=p["card"]["supply"]
    card=dict(parts={k:"provided" if k in supplied else "absent" for k in ("sample","code","data")},
              coefficient="verified" if p["card"].get("run") else "unverified")
    formats=dict(paragraphs=len(docs)-1,sentences=sum(s.count("。") for s in docs[:-1]),notes=1,cross_node=True)
    responses=transitions(p["rejected"],[v for v in p["revisit_on"] if v!="caption" or p["new_caption"]!=p["caption"]])
    figure=dict(cross_page=max(p["figure_pages"])!=min(p["figure_pages"]),reminded=responses,
                anchor_kept=p["figure_anchor"] not in new)
    note=dict(original=p["margin"],mapped=indices[p["margin"]])
    return dict(align=plans,V287=v,render=rendered,decisions=history,incoming=incoming,card=card,
                formats=formats,Q7779=figure,Q7781=note)


@checked("graph.json")
def linked(root,data):
    g=data["graph"]
    r=g["plan"]["receipts"][0]
    reg=g["nodes"]
    def node(k):
        need(k in reg,"graph.json.nodes."+k+" reference")
        return reg[k]
    measure=read(root/"new/measurement.json")["measurement"]
    for key,ref in (("measure",measure),("coding",read(root/"new/version.json")["coding"]),
                    ("ruleset",read(root/"new/coding.json")["layers"][0]["sources"][0]["ruleset"])):
        need(node(key)==ref,"graph.json.nodes."+key+" measurement trace")
    need(node("run") == dict(study=measure["study"],id=r["run"],kind="run",version=0,sha256=r["run_sha256"]),
         "graph.json.nodes.run receipt")
    for k,obj in reg.items():
        if k not in ("measure","coding","ruleset","run"):
            need(obj["id"]==k and obj["sha256"]==records.sha(records.canonical(
                 g["contents"][k])),"graph.json.nodes."+k+" content")
    n=data["numbers"]
    need(all(row["result"]["ref"]==measure for row in n["forms"]),"numbers.json.forms measurement version")
    reg={entry["ref"]["id"]:entry["ref"] for entry in g["comparisons"]}
    records.resolve(n["cell"]["ref"],reg,"numbers.json.cell","comparison")
    records.resolve(data["evidence"]["result"]["ref"],reg,"evidence.json.result","comparison")
    step=data["review"]["binding"]
    need(step["step"]==g["plan"]["root"] and
         step["proposal"]==dict(study=measure["study"],id=r["proposal"],kind="proposal",version=0,
                                sha256=r["content_sha256"]),"review.json.binding current proposal")


def compute(root,scenario=True):
    docs=read_docs(root)
    if scenario:
        need(docs[-1]=="合成註記只適用於原觀察。" and docs[0].startswith("𠮷"),"paper.md supplementary/footnote")
    data={}
    for name in schema.SCHEMAS:
        obj=read(root/(name+".json"))
        schema.validate(name,obj)
        data[name]=obj
    if scenario:
        for name,obj in data.items():
            premises.validate(name,obj,docs)
    old,new=[panel(root,n) for n in ("old","new")]
    need(read(root/"old/receipt.json")["run"]!=read(root/"new/receipt.json")["run"],"old/receipt.json new/receipt.json run identities")
    if scenario:
        premises.measurements(root,old,new)
    g=data["graph"]=loaded(root,data["graph"])
    if scenario:
        premises.placements(data["evidence"],g)
        a,b=g["plan"]["receipts"][:2]
        # Extra variables change the unit file, never the four shared columns or the other files.
        extra=a["variables"][0].keys()!=b["variables"][0].keys()
        need(a["tables"]==b["tables"] and all(a["outputs"][k]==b["outputs"][k] for k in a["outputs"]
             if k!="unit" or not extra),"graph.json.plan.receipts same outputs")
    ri=impact.trace(g)
    linked(root,data)
    t08=impact.reading(g,ri)
    n=data["numbers"]
    tables=comparisons(root,g)
    key=n["cell"]["ref"]["id"]
    need(key in tables and n["cell"]["ref"]==data["evidence"]["result"]["ref"],"numbers.json.cell comparison")
    rerun,preview=reruns(g,old,new,root)
    def aggregate(values):
        return dict(n=len(values),mean=float(sum(values.values())/len(values)))
    ans=dict(impact=ri,T08=t08,rerun=rerun,preview=preview,old=aggregate(old),new=aggregate(new),
             races={k:impact.race(events) for k,events in g["races"].items()},
             numbers=claims.numbers(n,new,tables[key]))
    ans.update(changes(data["changes"],root))
    ans.update(manuscript(data["paper"],docs))
    ans.update(claims.claims(data["evidence"],data["paper"],docs[0],tables))
    ans.update(claims.review(data["review"],g))
    return ans


def check(root):
    answer=compute(root)
    compare(answer,read(root/"expected.json"))
    need(len(answer["impact"]["places"])==7 and len(answer["impact"]["unaffected"])==3 and
         len(answer["impact"]["sentences"])==2 and answer["impact"]["producer"]=="maybe_stale",
         "graph.json T08 and moderation design")
    print("PASS synthetic P13",len(answer),"conclusions")


if __name__=="__main__":
    try:
        check(ROOT)
    except (ValueError,OSError,csv.Error) as exc:
        sys.exit("FAIL "+str(exc))
