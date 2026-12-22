"""Evidence, review and release calculations."""
from datetime import datetime, timezone
from decimal import Decimal, ROUND_HALF_UP
from hashlib import sha256
import json
import re
from records import reference,resolve,locator,sha,canonical,sequence
from records import checked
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


@checked("evidence.json")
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


@checked("evidence.json")
def shortest(graph,start,end):
    todo=[[start]]
    while todo:
        path=todo.pop(0)
        if path[-1]==end:
            return path
        todo.extend(path+[k] for k in graph.get(path[-1],[]) if k not in path)
    return []


def locations(rows,document,where,expected=None):
    need(rows and len(rows)==len(document),where+"."+str(min(len(rows),len(document)))+" occurrence count")
    seen=set()
    manuscripts=[row["document"] for row in rows]
    common=max(manuscripts,key=manuscripts.count)
    for i,(row,text) in enumerate(zip(rows,document)):
        path=where+"."+str(i)
        doc=row["document"]
        ref=row["sentence"]
        reference(doc,path+".document","document")
        key=reference(ref,path+".sentence","sentence")
        need(key not in seen and key==doc["id"]+"#"+str(i) and doc["version"]==ref["version"]
             and ref["study"]==doc["study"],path+" sentence binding")
        seen.add(key)
        need(doc["sha256"]==sha(canonical(document)) and ref["sha256"]==sha(text.encode()) and
             span(text,row["span"])==row["text"],path+" text/span")
        need(doc==common,path+".document common manuscript")
        if row["result"] is not None:
            locator(row["result"],path+".result")
            need(expected is None or row["result"]==expected,path+" result version")


@checked("evidence.json")
def claims(e,p,line,tables=None):
    book=e["sources"]
    registry={k:v["ref"] for k,v in book.items()}
    need(e["claims"].keys()==registry.keys(),"evidence.json.claims source set")
    for k,ref in registry.items():
        need(e["claims"][k][0]==k and sha(canonical(e["claims"][k]))==ref["sha256"],
             "evidence.json.sources."+k+".ref claims content")
        need(reference(ref,"evidence.json.sources."+k+".ref","claim")==k,"evidence.json.sources."+k+" identity")
    def rating(rows,wording=None):
        votes=[]
        over=False
        flags=set()
        for x in rows:
            resolve(x["ref"],registry,"evidence.json.evidence.ref","claim")
            v=vote(x["relation"],x["primary"],x["reviewed"],x["scope"])
            votes.append(v)
            if v in ("S","U"):
                flags.add("secondary" if v=="S" else "unreviewed")
            if v=="P" and wording:
                over|=any(val!="other" and val!=x[k] for k,val in wording.items())
        status=state(votes,False,over)
        return [status,status in ("pending","mixed_runs","conflict"),sorted(flags)]
    need(e["subgroup"] in {x["scope"] for x in book.values()},"evidence.json.subgroup population")
    results={}
    for key,refs in e["cases"].items():
        need(refs and set(refs)<=book.keys(),"evidence.json.cases."+key+" source")
        results[key]=rating([book[k] for k in refs])
    def assess(key,text):
        out=[]
        for i,row in enumerate(e[key]):
            field="evidence.json."+key+"."+str(i)
            need(span(text,row["span"])==row["text"],field+" text/span")
            a,b=row["word_span"]
            need(row["span"][0]<=a<b<=row["span"][1] and span(text,[a,b]),field+" word_span")
            if row["wording"]["outcome_type"]=="other":
                need(row["word_span"]==row["span"],field+" word_span whole assertion")
            out.append(rating(row["evidence"],row["wording"])[0])
        return out
    before=assess("assertions",e["sentence"])
    need(e["sentence"]=="，".join(x["text"] for x in e["assertions"])+"。",
         "evidence.json.assertions sentence coverage")
    narrow={}
    details={}
    for lost in e["invalid"]:
        changes=[]
        details[lost]=[]
        for i,row in enumerate(e["assertions"]):
            kept=[x for x in row["evidence"] if x["ref"]["id"]!=lost]
            remaining=sorted(x["ref"]["id"] for x in kept)
            after=rating(kept,row["wording"])[0]
            details[lost].append(dict(before=before[i],after=after,remaining=remaining))
            if before[i]!=after and after!="supported":
                reason=next((x["scope"] for x in kept if x["relation"]=="partly_supports"),after)
                changes.append(dict(assertion=i,span=row["span"],remaining=remaining,reason=reason))
        narrow[lost]=changes
    need(all(a["text"]==b["text"] and a["span"]==b["span"] for a,b in zip(e["four"],p["quotes"]))
         and len(e["four"])==len(p["quotes"]),"paper.json.quotes evidence.json.four spans")
    states=assess("four",line)
    need(all(v["word_span"]==w["word_span"] for v,w in zip(e["three"],e["four"])
             if v["text"]==w["text"] and v["wording"]==w["wording"]),
         "evidence.json.three/four word_span shared phrase")
    claims=dict(states=states,three=assess("three",line),
                words=[x for row,v in zip(e["four"],states) if v=="out_of_scope" for x in row["word_span"]])
    mixed=state([],len(set(e["mixed"].values()))>1,False)
    lit=dict(independent=components(e["citations"],e["works"]),
             preprint_uses=len(e["reuse"]) if any(x=="preprint" for x,y in e["works"]) else 0,
             mixed=mixed,frozen=mixed=="mixed_runs",level=state(["P"],False,len(set(e["levels"]))>1),
             subgroup=next((book[k]["scope"] for k in e["cases"]["subgroup"]
                           if rating([book[k]])[0]=="partial"),None),
             revisit=[k for k,yes in (("primary","secondary" in results["only_secondary"][2]),
                     ("caption",len(set(e["versions"]))>1),("export",not all(e["screenshots"]))) if yes])
    locations(e["mentions"],e["document"],"evidence.json.mentions",e["result"])
    registration=e["registration"]
    need(len(registration)==len(e["mentions"]),"evidence.json.mentions."+str(min(len(registration),len(e["mentions"])))+" registered count")
    for i,(row,registered) in enumerate(zip(e["mentions"],registration)):
        path="evidence.json.mentions."+str(i)
        for k in ("document","sentence"):
            need(row[k]==registered[k],path+"."+k+" registered version")
        loc=row["result"]
        if tables is not None and loc:
            ref=loc["ref"]
            need(ref["kind"]=="comparison" and ref["id"] in tables and ref["id"]==ref["sha256"],
                 path+".result comparison reference")
            cell=loc["locator"].get("comparison",{})
            rows=[x for x in tables[ref["id"]]["cells"] if x["cell"]==cell.get("key")]
            need(cell.get("table")=="cells" and len(rows)==1,path+".result.key missing comparison cell")
            need(rows[0]["status"]=="ok" and type(rows[0].get(cell.get("field"))) in (int,Decimal),
                 path+".result.field unavailable")
        need(loc==registered["result"],path+".result registered binding")
    bound={i for i,r in enumerate(e["mentions"]) if r["result"] is not None}
    mentions=[r["text"] for r in e["mentions"]]
    unresolved=[i for i,s in enumerate(mentions) if i not in bound and
                e["variable"] in s and e["direction"] in s]
    history=e["history"]
    paraphrase=dict(bound=len(set(bound)),unresolved=unresolved,suspended=bool(unresolved),
        no_numbers=[i for i,s in enumerate(mentions) if not re.search(r"\d",s)],
        scope=e["sample"][0] in e["discussion"] and e["sample"][0]!=e["sample"][1],
        alias_conflict=len(set(e["aliases"].values()))>1,
        unsearched=[i for i,v in enumerate(e["screenshots"]) if not v],
        versions=len(set(e["versions"])),causal=[i for i,s in enumerate(e["strengths"]) if re.search("促進|導致|cause",s)],
        se_only=len({x for x,y in history})==1 and len({y for x,y in history})>1,
        chain=shortest(e["chain"],*e["introductions"][:2]))
    captions={v for _,v in e["captions"]}
    candidate=re.search("促進|導致",e["candidate"])
    paths=[shortest(e["chain"],e["introductions"][0],end) for end in e["introductions"][1:]]
    return dict(states=results,remaining=details,narrow=narrow,V288=claims,literature=lit,V285=paraphrase,
        Q7573=dict(distinct=len(captions),single_sufficient=len(captions)==1),
        Q7579=paths,Q7874=[e["four"][1]["evidence"][0]["outcome_type"]!=v for _,v in e["revision"]],
        Q7881=dict(flag=list(candidate.span()) if candidate else [],protected=bool(e["handwritten"])))


@checked("numbers.json")
def numbers(n,values,comparison):
    rows=n["forms"]+n["rounding"]
    locations(rows,[x["text"] for x in rows],"numbers.json.locations")
    need(n["from_unit"] in values and n["to_unit"] in values,"numbers.json.from_unit/to_unit measurement")
    for row in n["forms"]:
        need(row["result"]["locator"].get("measurement")==dict(row=n["to_unit"],column="score"),
             "numbers.json.forms measurement")
    rounded=[]
    for i,row in enumerate(n["rounding"]):
        need(row["result"] and row["result"]["ref"]==n["cell"]["ref"],"numbers.json.rounding result numeric cell")
        value=compare_cell(comparison,row["result"]["locator"]["comparison"])
        need(value!="no_value","numbers.json.rounding result numeric cell")
        fmt=Decimal(1).scaleb(-n["digits"])
        if row["text"]!=str(Decimal(str(value)).quantize(fmt,ROUND_HALF_UP)):
            rounded.append(i)
    a,b=(str(100*values[n[k]]) for k in ("from_unit","to_unit"))
    pts,rel=change(a,b)
    flags=[]
    for row in n["forms"]:
        s=row["text"]
        m=re.fullmatch(r"(相對)?增加 ([0-9]+) *(%|個百分點)",s)
        need(m,"numbers.json.forms percent token")
        relative=bool(m[1])
        flags.append((relative==(m[3]=="%")) and number(m[2])==(rel if relative else pts))
    loc=n["cell"]["locator"]["comparison"]
    return dict(points=int(pts),relative=int(rel),valid=flags,
                rounding=rounded,
                cell=compare_cell(comparison,loc),
                zero="no_value" if not n["denominator"] else "value")


def utc(s):
    need(isinstance(s,str) and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s),"UTC")
    return datetime.strptime(s,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


@checked("review.json")
def history(versions,dates,available,locked):
    first={}
    last=None
    rows=[]
    need(versions and len(versions)==len(dates),"review.json.dates version count")
    previous=None
    for parts,at in zip(versions,dates):
        key=sha256(json.dumps(list(map(norm,parts)),ensure_ascii=False,separators=(",",":")).encode()).hexdigest()
        t=utc(at)
        need(previous is None or previous<t,"review.json.dates order")
        previous=t
        result=utc(available)
        restored=key in first and key!=last and t>=result
        first.setdefault(key,t)
        classification,role=classify_times(first[key],result,restored,key in locked)
        rows.append(dict(post_hoc=classification=="post_hoc",restored=restored,role=role))
        last=key
    return rows


@checked("review.json")
def expand(tree,root,seen=()):
    need(root not in seen,"review.json.rights.sources cycle")
    if root not in tree:
        return {root}
    return set().union(*(expand(tree,x,{*seen,root}) for x in tree[root]))


@checked("review.json")
def review(r,graph=None):
    where="review.json."
    step=r["binding"]
    proposal=step["proposal"]
    reference(proposal,where+"binding.proposal","proposal")
    reference(r["rerun"],where+"rerun","rerun")
    need(r["rerun"]["study"]==proposal["study"],where+"rerun study differs from the proposal")
    reg={x["id"]:x for x in [proposal,r["rerun"]]}
    need(r["rerun"]["sha256"]==sha(canonical(step)),where+"binding current generation")
    checks={}
    for i,x in enumerate(r["planned_checks"]):
        path=where+"planned_checks."+str(i)+".expects"
        key=resolve(x["expects"],reg,path)
        need(x["id"] not in checks,path+" duplicate check")
        checks[x["id"]]=proposal["id"] if key==r["rerun"]["id"] else key
    ids={v["check"] for v in r["reviewers"]}
    need(ids and ids<=checks.keys(),where+"reviewers.check unresolved")
    targets={checks[k] for k in ids}
    for i,ref in enumerate(r["trusted"]):
        reference(ref,where+"trusted."+str(i)+" run","run")
    done=False
    if graph is not None:
        import impact
        plan=graph["plan"]
        flow=step["stream"]
        need(flow in ("switch","retry","events"),where+"binding.stream")
        events=impact.stream(graph,flow)
        final=impact.fold(dict(plan,events=events))
        seq=step["event_seq"]
        need(final["event_seq"]==seq and seq is not None,where+"binding.event_seq last selection")
        result=impact.fold(dict(plan,events=[e for e in events if e["seq"]<=seq]))
        need(step["step"]==plan["root"] and step["gen"]==result["generations"][plan["root"]],
             where+"binding.gen current generation")
        grant=next(x for x in plan["grants"] if x["authorization"]==plan["owner"])
        need(grant["bound"]["rerun"]==r["rerun"]["id"],where+"binding rerun identity")
        row=next(x for x in plan["receipts"] if x["run"]==result["selected"])
        need(proposal["id"]==row["proposal"] and proposal["sha256"]==row["content_sha256"],
             where+"binding.proposal content_sha256")
        # The proposal, its grants and its runs belong to the study whose measurement it replaces.
        need(row["content_sha256"]==sha(canonical(graph["replace"])),where+"binding.proposal content")
        need(all(proposal["study"]==x["source"]["measurement"]["study"] for x in graph["replace"]),
             where+"binding.proposal study differs from its content")
        need(impact.verify_receipt(graph["preview"],row)=="verified",where+"binding selected receipt")
        current=dict(study=proposal["study"],kind="run",id=row["run"],version=0,sha256=row["run_sha256"])
        need(not r["trusted"] or r["trusted"]==[current],where+"trusted selected run generation")
        done=bool(r["trusted"]) and targets=={proposal["id"]}
    else:
        need(not r["trusted"],where+"trusted requires receipt")
    pending=len(ids)>len(targets)
    shared=len(ids)<len(r["reviewers"])
    choice=selected=None
    for event in sequence(r["events"],where+"events"):
        need(event["by"]=="researcher",where+"events.by researcher")
        if event["op"]=="merge":
            need(pending and set(event["checks"])==ids,where+"events.merge checks")
            pending=False
            shared=True
        else:
            need(event["op"]=="choose" and event["option"] in {x["estimand"] for x in r["reviewers"]},
                 where+"events.choose option")
            choice="shared_checks_pending" if pending or (shared and not done) else "ready"
            if choice=="ready":
                selected=dict(estimand=event["option"],event_seq=event["seq"])
    status=dict(selected=selected,options=len({x["estimand"] for x in r["reviewers"]}),shared=shared,merge_pending=pending,
                choose=choice,false_claim=r["declared"]=="done" and not done,
                state="done" if done else "not_run",reply="已完成" if done else "尚未執行",
                free=[sha(s.encode()) in r["confirmed"] for s in r["free"]])
    rights=r["rights"]
    reasons=set()
    visible=[]
    need(len(rights["states"])==len(rights["uses"])>0,where+"rights.uses coverage")
    registry={r["id"]:r for r in rights["registry"]}
    need(len(registry)==len(rights["registry"])==len(rights["uses"]),where+"rights.registry coverage")
    roots=set(rights["sources"])-{child for children in rights["sources"].values() for child in children}
    leaves={x for root in roots for x in expand(rights["sources"],root)}
    need(leaves==set(rights["home"])=={x["ref"]["study"]["id"] for x in rights["uses"]},
         where+"rights.sources coverage")
    for i,(src,mode) in enumerate(zip(rights["uses"],rights["states"])):
        ref=src["ref"]
        resolve(ref,registry,where+"rights.uses.ref")
        study=ref["study"]["id"]

        need(study in rights["levels"],where+"rights.levels study")
        level=rights["levels"][study]
        if level=="none" or (src["use"]=="copy" and level!="full"):
            reasons.add(level+":"+study)
        if mode!="full":
            reasons.add(mode)
        visible.append(mode=="full")
    need({src["ref"]["id"] for src in rights["uses"]}==set(registry),where+"rights.uses duplicate source")
    if not status["free"] or not all(status["free"]):
        reasons.add("unconfirmed")
    if status["false_claim"]:
        reasons.add("false_claim")
    reasons.update("redact:"+f for f in set(r["fields"])-set(r["redact"]))
    export=dict(visible=visible,copy=not reasons,reasons=sorted(reasons),
                restricted=[access([s],rights["content"]) for s in rights["states"] if s!="full"],
                submission=[x for x in r["export"] if x in ("paper","figure")],
                review_files=len(r["export"]),sent=False)
    return dict(review=status,export=export,history=history(r["versions"],r["dates"],r["available"],r["locked"]))

def access(states,text):
    return text if states and set(states)=={"full"} else "依據已受限"


@checked("numbers.json")
def compare_cell(table,locator):
    kind=locator["table"]
    fields={"cells":{"estimate","se","n","groups","ci.lo","ci.hi"},
            "steps":{"delta","interval.lo","interval.hi"},"total":{"delta","interval.lo","interval.hi"}}
    need(locator["field"] in fields.get(kind,set()),"comparison cells field")
    need(kind in ("cells","steps","total") and kind in table,"comparison table")
    if kind=="total":
        row=table[kind]
    else:
        def key(x):
            return x.get("cell") if kind=="cells" else f'{x.get("from")}>{x.get("to")}:{x.get("kind")}'
        need(type(table[kind]) is list and all(type(x) is dict for x in table[kind]),"comparison rows")
        matches=[x for x in table[kind] if key(x)==locator["key"]]
        need(len(matches)==1,"comparison "+kind+" key "+str(locator["key"]))
        row=matches[0]
    if kind=="cells":
        need(row.get("status") in ("ok","not_estimable","invalid","absent"),"comparison cells status")
    if row.get("status","ok")!="ok":
        return "no_value"
    value=row
    for field in locator["field"].split("."):
        if not isinstance(value,dict) or value.get("status","ok")!="ok" or field not in value:
            return "no_value"
        value=value[field]
    if type(value) not in (Decimal,int):
        return "no_value"
    return value

def classify_times(first,available,restored,locked):
    if first is None or available is None or first>=available:
        return "post_hoc","exploratory"
    if restored:
        return "restored_after_result","confirmatory" if locked else "exploratory"
    return "prior","confirmatory"
