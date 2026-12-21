"""Independent synthetic P13 checker. Reads only scene and data files."""
import csv
from decimal import Decimal
from hashlib import sha256
import io
import json
from pathlib import Path
import re
import sys

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import claims
import impact
import premises
from revision import bookmark, transitions, align, conflicts, decide, need, read_docs, render, span

COMPONENTS="dataset definition coding identity window denominator undetermined_policy".split()


def read(path):
    def unique(pairs):
        need(len(dict(pairs))==len(pairs),path.name+" duplicate key")
        return dict(pairs)
    return json.loads(path.read_bytes(),object_pairs_hook=unique)


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def compare(actual,expected,field="expected.json"):
    if field.endswith("sha256"):
        need(isinstance(actual,str) and re.fullmatch("[0-9a-f]{64}",actual),field+" invalid digest syntax")
    need(type(actual)==type(expected),field+" type")
    if type(actual)==float:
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


def panel(root,name):
    v=1 if name=="old" else 2
    folder=root/name
    file=root/(name+".csv")
    header,*rows=csv.reader(io.StringIO(file.read_text(),newline=""),strict=True)
    need(header=="unit numerator denominator undetermined score measurement".split() and rows,
         file.name+" unique header")
    values={}
    weights={}
    for row in rows:
        need(len(row)==len(header),file.name+" width")
        k,a,b,u,y,measurement=row
        need(k not in values and k and measurement==f"reply@{v}",file.name+" key/measurement")
        need(all(re.fullmatch("[0-9]+",s) for s in (a,b,u)) and int(u)==0 and b=="100",
             file.name+" integer counts")
        val=claims.number(y)
        need(val*int(b)==int(a) and 0<=val<=1,file.name+" score numerator/denominator")
        values[k]=val
        weights[k]=int(a)
    wanted={"sun":20,"moon":21,"pine":15}
    if v==2:
        wanted.update(lake=30)
    compare(weights,wanted,file.name+" cohort")
    def ref(kind):
        f=folder/(("version" if kind=="measurement" else kind)+".json")
        return dict(study={"id":"north","synthetic":True},kind=kind,id="reply",
            version=v if kind in ("coding","dataset","measurement") else 1,sha256=digest(f))
    labels=digest(folder/"labels.json")
    declarations=dict(dataset=dict(units=list(values)),labels=weights,
          coding=dict(dataset=ref("dataset"),layers=[dict(definition=ref("definition"),label_map=None,
          labels_sha256=labels,sources=[dict(ruleset=ref("ruleset"),run="synthetic-labels",output_sha256=labels)])]),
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


def reruns(g,old,new,root):
    def edits(names):
        return [dict(path=p,role=g["files"][p],version=2) for p in names]
    changes=[edits(s) for s in g["replacements"]]
    pair=changeset(root)
    before,after=(read(root/x/"measurement.json") for x in ("old","new"))
    first=impact.by_grant(g["authorizations"],"own")
    failure=impact.replay(g["deps"],{"A":g["attempts"][0]})
    choices=[]
    for request in changes:
        verdict=impact.replacement(g["files"],request,True)
        if verdict!="out_of_scope":
            subset=[c for c in pair if c["path"] in [f["path"] for f in request]]
            verdict=impact.check_pair(subset,before,after)
        choices.append(verdict)
    outcome=dict(replace=choices,undeclared=impact.replacement(g["files"],changes[0],False),
        first=first,selected=g["selected"],generations=impact.generations(g["deps"],g["changes"]),
        failure=[failure["A"],failure["B"]],
        retry=g["attempts"].index("succeeded")+1,comparisons=len(set(map(Decimal,g["tolerances"]))))
    tables=dict(membership=[[k,k,1] for k in new],unit=[[k,x] for k,x in new.items()],sample=[[k] for k in new])
    def formal(actual):
        return impact.reconcile(tables,actual,g["report_term"],"mean",len(new),choices[0]=="ready")
    preview=dict(entered=sorted(new.keys()-old.keys()),estimate_changed=sum(old.values())*len(new)!=
        sum(new.values())*len(old),formal=formal(tables),
        altered={k:formal(dict(tables,**{k:[["wrong"]]+tables[k][1:]})) for k in g["tables"]})
    ok=impact.assign(g["inputs"],g["pending"],g["available"])
    pending=g["pending"][0]["source"]["pending"]
    failed=[dict(g["pending"][0],source=dict(pending=dict(pending,path=g["missing_path"])))]
    outcome["resolved"]=dict(used=[p for p,token in g["available"][pending["step"]].items()
                                   if token in ok.values()],
                             missing=impact.assign(g["inputs"],failed,g["available"]))
    return outcome,preview


def changes(c):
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
    return dict(scripts=scripts,figures=figures,page="cosmetic" if a[:-1]==b[:-1] else "value")


def error_of(fn,*args):
    try:
        fn(*args)
    except ValueError as exc:
        return str(exc)
    return "rendered"


def manuscript(p,docs):
    plans={k:align(*v) for k,v in p["plans"].items()}
    move=plans["move"]
    old,new,_=p["plans"]["move"]
    indices={m["old"]:m["new"] for m in move}
    moved=[old[i] for i in sorted(indices,key=indices.get)]
    removed=set(range(len(old)))-set(indices)
    deleted=p["counter"] in removed
    grouped={chapter:[] for chapter in p["chapters"]}
    for chapter,index in p["destinations"]:
        grouped[chapter].append(old[index])
    need(moved==[s for chapter in p["chapters"] for s in grouped[chapter]],"paper.json destinations move")
    v=dict(order=moved,split=sum(bool(set(p["paragraphs"][0]) & {old.index(s) for s in group})
                                 for group in grouped.values()),protected=moved[indices[p["handwritten"]]],
           detached=indices[p["note_anchor"]]!=p["incoming_note"],
           shifted=any("上一節" in old[i] and j!=i for i,j in indices.items()),
           tombstone=old[p["counter"]] if deleted else None,
           frozen=[0,p["counter"]] if deleted else [],margin_to=indices[p["margin"]])
    history=decide(p["text"],p["keys"],p["decisions"])
    long=p["plans"]["split"][0][0]
    a,b=p["edits"]
    cut=p["cut"]
    def clash(items):
        return "text_conflict" if conflicts(items) else "rendered"
    def accepted(open_items):
        return [x for x,status in open_items if status=="open"]
    rendered=dict(fragments=render(long,[],[cut],p["order"],False),
        same_text=clash([a,b]),different=clash([a,b[:2]+["異文"]]),
        within=error_of(decide,p["text"],[],[["item","edit",x[:2],x[2],[]] for x in (a,b)]),
        cross_cut=error_of(render,long,[(cut-1,cut+1,"x")],[cut],p["order"],False),
        abandoned=clash(accepted([(a,"open"),(b,"abandoned")])),stale_base=409 if p["latest"]>p["base"] else 200,
        retained=history[0]["text"])
    edits=p["incoming"]
    incoming=dict(conflict=len({x["first"] for x in edits if x["first"]!=p["source"]["first"]})>1,
        missing=[x["id"] for x in edits if Decimal(x["estimate"])!=Decimal(p["source"]["estimate"])],
        renumbered=[x["id"] for x in edits if x["table"]!=p["source"]["table"]],
        locks=sorted({p["home"] for _ in p["entries"]}),main_advanced=any(x["id"]=="main" for x in edits))
    supplied=p["card"]["supply"]
    card=dict(parts={k:"provided" if k in supplied else "absent" for k in ("sample","code","data")},
              coefficient="verified" if p["card"].get("run") else "unverified")
    formats=dict(paragraphs=len(docs)-1,sentences=sum(s.count("。") for s in docs[:-1]),notes=1,cross_node=True)
    responses=transitions(p["rejected"],p["revisit_on"])
    figure=dict(cross_page=max(p["figure_pages"])!=min(p["figure_pages"]),reminded=responses,
                anchor_kept=p["figure_anchor"] not in new)
    note=dict(original=p["margin"],mapped=indices[p["margin"]])
    return dict(align=plans,V287=v,render=rendered,decisions=history,incoming=incoming,card=card,
                formats=formats,Q7779=figure,Q7781=note)


def compute(root):
    docs=read_docs(root)
    need(docs[-1]=="合成註記只適用於原觀察。" and docs[0].startswith("𠮷"),"paper.md supplementary/footnote")
    data={}
    for name in premises.TABLE:
        obj=read(root/(name+".json"))
        premises.validate(name,obj,docs)
        data[name]=obj
    old,new=[panel(root,n) for n in ("old","new")]
    g=data["graph"]
    ri=impact.trace(g)
    ri["sentences"]=impact.sentences(g)
    states={k:"needs_review" for k in ri["places"]}
    for k,action in g["actions"]:
        states[k]={"accept":"accepted","discuss":"conflict"}[action]
    t08=dict(forks=sorted(s for s in g["studies"] if g["fork"][s]),states=states,
             unrelated="unchanged" if "other" not in ri["withdraw"] else "needs_review",
             returned=bookmark(g["cursor"],g["read"],states)==g["cursor"],
             auto_apply=g["effects"][-1]["kind"]=="approved")
    rerun,preview=reruns(g,old,new,root)
    def aggregate(values):
        return dict(n=len(values),mean=float(sum(values.values())/len(values)))
    ans=dict(impact=ri,T08=t08,rerun=rerun,preview=preview,old=aggregate(old),new=aggregate(new),
             races={k:impact.race(events) for k,events in g["races"].items()},
             numbers=claims.numbers(data["numbers"],new))
    ans.update(changes(data["changes"]))
    ans.update(manuscript(data["paper"],docs))
    ans.update(claims.claims(data["evidence"],data["paper"],docs[0]))
    ans.update(claims.review(data["review"]))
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
