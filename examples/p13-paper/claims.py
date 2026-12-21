"""Evidence, review and release calculations."""
from datetime import datetime, timezone
from decimal import Decimal, ROUND_HALF_UP
from hashlib import sha256
import json
import re
from revision import norm, span, need


def number(s):
    need(type(s) is str and re.fullmatch(r"[+-]?[0-9]+(?:\.[0-9]+)?",s),"decimal token")
    return Decimal(s)


def change(a,b):
    x,y=number(a),number(b)
    return [y-x,(y-x)*100/x if x else None]


def state(votes,mixed,over):
    v=set(votes)
    if mixed:
        return "mixed_runs"
    if "C" in v:
        return "conflict" if v&{"P","Q","S"} else "refuted"
    if "P" in v:
        return "out_of_scope" if over else "supported"
    if "Q" in v:
        return "partial"
    return "pending" if v&{"S","U"} else "missing"


def vote(relation,primary,checked,scope):
    if relation=="does_not_address":
        return None
    if not checked:
        return "U"
    if relation=="contradicts":
        return "C"
    if not primary:
        return "S"
    return {"supports":"P","partly_supports":"Q"}[relation]


def components(ids,edges):
    groups=[{x} for x in ids]
    for a,b in edges:
        joined={a,b}
        keep=[]
        for g in groups:
            if joined&g:
                joined.update(g)
            else:
                keep.append(g)
        groups=keep+[joined]
    return len(groups)


def shortest(graph,start,end):
    todo=[[start]]
    while todo:
        path=todo.pop(0)
        if path[-1]==end:
            return path
        todo.extend(path+[k] for k in graph.get(path[-1],[]) if k not in path)
    return []


def claims(e,p,line):
    def rating(refs,over=False):
        return state([vote(*e["sources"][k]) for k in refs],False,over)
    results={}
    for key,refs in e["cases"].items():
        status=rating(refs)
        results[key]=[status,status in ("pending","mixed_runs","conflict")]
    before=[rating(g) for g in e["groups"]]
    narrow={}
    for lost in e["invalid"]:
        changes=[]
        for i,refs in enumerate(e["groups"]):
            remaining=sorted(k for k in refs if k!=lost)
            after=rating(remaining)
            if before[i]!=after and after!="supported":
                scope=e["sources"][remaining[0]][3] if after=="partial" else after
                changes.append(dict(assertion=i,span=e["assertions"][i]["span"],remaining=remaining,reason=scope))
        narrow[lost]=changes
    marker="實際錄用率"
    index=line.index(marker)
    def ratings(groups):
        return [rating(refs,marker in span(line,p["quotes"][i]["span"]) and
                       len(set(e["outcomes"]))>1) for i,refs in enumerate(groups)]
    claims=dict(states=ratings(e["four"]),three=ratings(e["three"]),words=[index,index+len(marker)])
    mixed=state([],len(set(e["mixed"].values()))>1,False)
    lit=dict(independent=components(e["citations"],e["works"]),
             preprint_uses=len(e["reuse"]) if any(x=="preprint" for x,y in e["works"]) else 0,
             mixed=mixed,frozen=mixed=="mixed_runs",level=state(["P"],False,len(set(e["levels"]))>1),
             subgroup=next(e["sources"][ref][3] for ref in e["cases"]["subgroup"]
                           if vote(*e["sources"][ref])=="Q"),
             revisit=[k for k,yes in (("primary",results["only_secondary"][0]=="pending"),
                     ("caption",len(set(e["versions"]))>1),("export",not all(e["screenshots"]))) if yes])
    mentions=e["mentions"]
    unresolved=[i for i,s in enumerate(mentions) if i not in e["bound"] and
                e["variable"] in s and e["direction"] in s]
    history=e["history"]
    paraphrase=dict(bound=len(set(e["bound"])),unresolved=unresolved,suspended=bool(unresolved),
        no_numbers=[i for i,s in enumerate(mentions) if not re.search(r"\d",s)],
        scope=e["sample"][0] in e["discussion"] and e["sample"][0]!=e["sample"][1],
        alias_conflict=len(set(e["aliases"].values()))>1,
        unsearched=[i for i,v in enumerate(e["screenshots"]) if not v],
        versions=len(set(e["versions"])),causal=[i for i,s in enumerate(e["strengths"]) if re.search("促進|導致|cause",s)],
        se_only=len({x for x,y in history})==1 and len({y for x,y in history})>1,
        chain=shortest(e["chain"],"intro","sample"))
    captions={v for _,v in e["captions"]}
    candidate=re.search("促進|導致",e["candidate"])
    paths=[shortest(e["chain"],e["introductions"][0],end) for end in e["introductions"][1:]]
    return dict(states=results,narrow=narrow,V288=claims,literature=lit,V285=paraphrase,
        Q7573=dict(distinct=len(captions),single_sufficient=len(captions)==1),
        Q7579=paths,Q7874=[e["outcomes"][0]!=v for _,v in e["revision"]],
        Q7881=dict(flag=list(candidate.span()),protected=bool(e["handwritten"])))


def numbers(n,values):
    a,b=(str(100*values[n[k]]) for k in ("from_unit","to_unit"))
    pts,rel=change(a,b)
    flags=[]
    for s in n["forms"]:
        m=re.fullmatch(r"(相對)?增加 ([0-9]+) *(%|個百分點)",s)
        relative=bool(m[1])
        flags.append((relative==(m[3]=="%")) and number(m[2])==(rel if relative else pts))
    mean=sum(values.values())/len(values)
    want=str(mean.quantize(Decimal(1).scaleb(-n["digits"]),ROUND_HALF_UP))
    loc=n["locator"]["comparison"]
    cell=n["cell"]
    return dict(points=int(pts),relative=int(rel),valid=flags,
                rounding=[i for i,v in enumerate(n["rounding"]) if v!=want],
                cell=compare_cell({"cells":{"D":cell}},loc),
                zero="no_value" if not n["denominator"] else "value")


def utc(s):
    need(isinstance(s,str) and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s),"UTC")
    return datetime.strptime(s,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


def history(versions,dates,available,locked):
    first={}
    last=None
    rows=[]
    for parts,at in zip(versions,dates):
        key=sha256(json.dumps(list(map(norm,parts)),ensure_ascii=False,separators=(",",":")).encode()).hexdigest()
        t=utc(at)
        result=utc(available)
        restored=key in first and key!=last and t>=result
        first.setdefault(key,t)
        classification,role=classify_times(first[key],result,restored,key in locked)
        rows.append(dict(post_hoc=classification=="post_hoc",restored=restored,role=role))
        last=key
    return rows


def expand(tree,root):
    if root not in tree:
        return {root}
    return set().union(*(expand(tree,x) for x in tree[root]))


def review(r):
    targets=[r["targets"][x["target"]] for x in r["reviewers"]]
    shared=len(set(targets))<len(targets)
    done=set(targets)<=set(r["trusted"])
    confirmed={sha256(x.encode()).digest() for x in r["confirmed"]}
    status=dict(options=len({x["option"] for x in r["reviewers"]}),shared=shared,
                choose="shared_checks_pending" if shared and not done else "ready",
                state="done" if done else "not_run",reply="已完成" if done else "尚未執行",
                free=[sha256(s.encode()).digest() in confirmed for s in r["free"]])
    projected=[access([s],r["rights"]["content"]) for s in r["rights"]["states"]]
    rights=r["rights"]
    levels=[rights["levels"][s] for s in expand(rights["sources"],"draft")]
    visible=[s=="full" for s in rights["states"]]
    export=dict(visible=visible,copy=bool(levels) and "none" not in levels,
                restricted=[access_text for access_text in projected if access_text!=rights["content"]],
                submission=[x for x in r["export"] if x in ("paper","figure")],
                review_files=len(r["export"]),sent=False)
    return dict(review=status,export=export,history=history(r["versions"],r["dates"],r["available"],r["locked"]))

def access(states,text):
    return text if states and set(states)=={"full"} else "依據已受限"


def compare_cell(table,locator):
    kind=locator["table"]
    row=table[kind] if kind=="total" else table[kind][locator["key"]]
    if row.get("status","ok")!="ok":
        return "no_value"
    value=row
    for field in locator["field"].split("."):
        if not isinstance(value,dict) or value.get("status","ok")!="ok" or field not in value:
            return "no_value"
        value=value[field]
    if type(value) not in (float,int) or not Decimal(str(value)).is_finite():
        return "no_value"
    return value

def classify_times(first,available,restored,locked):
    if first is None or available is None or first>=available:
        return "post_hoc","exploratory"
    if restored:
        return "restored_after_result","confirmatory" if locked else "exploratory"
    return "prior","confirmatory"
