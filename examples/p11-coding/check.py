"""Recompute synthetic P11 conclusions. No imports from the generator or tests."""
from collections import Counter, defaultdict
from datetime import timedelta
from decimal import Decimal
from fractions import Fraction
from functools import lru_cache
import csv
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
from contracts import Invalid, need, integer, number, utc, canonical, digest, complete_token, ref
from effects import classifier, corrections, effect, matches, revise, subject
from events import event_line, simulate, fold, journal
from sampling import (audit, audit_series, design_audit, design_sample, groups, perm, probability, public_projection,
                      public_sample, sample, upper, verify_draws)
from premises import validate, TABLE, walk, RAW_ROWS
from report import options, save


def decode(raw, path):
    def obj(pairs):
        need(len(pairs)==len(dict(pairs)),path,"duplicate key")
        return dict(pairs)
    def invalid(value):
        raise Invalid(path+" nonfinite "+value)
    try:
        return json.loads(raw,object_pairs_hook=obj,parse_constant=invalid,parse_float=Decimal)
    except (UnicodeError,json.JSONDecodeError) as exc:
        raise Invalid(path+" JSON "+str(exc)) from exc


def csv_rows(raw,path):
    enc="utf-16" if raw[:2] in (b"\xff\xfe",b"\xfe\xff") else "utf-8-sig"
    try:
        rows=list(csv.reader(io.StringIO(raw.decode(enc),newline=""),strict=True))
    except (UnicodeError,csv.Error) as exc:
        raise Invalid(path+" CSV encoding/quote") from exc
    need(len(rows)>=2 and rows[0] and "" not in rows[0] and len(rows[0])==len(set(rows[0])),path,"CSV header")
    for i,row in enumerate(rows[1:],2):
        need(len(row)==len(rows[0]),f"{path}.{i}","CSV width")
    return [dict(zip(rows[0],row)) for row in rows[1:]]


def equal(actual,want,path):
    if type(actual) in (Decimal,float):
        need(type(want) in (Decimal,float) and abs(Decimal(str(actual))-Decimal(str(want)))<=Decimal("1e-12"),
             path,"absolute tolerance 1e-12")
        return
    need(type(actual) is type(want),path,"type")
    if isinstance(actual,dict):
        need(actual.keys()==want.keys(),path+"."+str(sorted(actual.keys()^want.keys())),"keys")
        for key in actual:
            equal(actual[key],want[key],path+"."+key)
    elif isinstance(actual,list):
        need(len(actual)==len(want),path,"length")
        for i,v in enumerate(actual):
            equal(v,want[i],path+"."+str(i))
    else:
        need(actual==want,path,"derived value")


def norm(text):
    return " ".join("".join(chr(ord(c)-65248) if re.fullmatch("[Ａ-Ｚａ-ｚ０-９]",c)
                           else c for c in text).split()).lower()


def sim(a,b):
    a,b=norm(a),norm(b)
    if min(len(a),len(b))<5:
        return int(a==b)
    x,y=({s[i:i+5] for i in range(len(s)-4)} for s in (a,b))
    return Fraction(len(x&y),len(x|y))


def coverage(total,pages,truncated,failures):
    if not pages:
        return "failed" if failures else "unknown"
    return "complete" if (set(pages)==set(range(1,total+1)) and not truncated and not failures) else "partial"


def align(old,new):
    a,b=([v for v in re.split("[。！？；!?;\n]",x) if v] for x in (old,new))
    dp=defaultdict(int)
    for i in reversed(range(len(a))):
        for j in reversed(range(len(b))):
            dp[i,j]=1+dp[i+1,j+1] if norm(a[i])==norm(b[j]) else max(dp[i+1,j],dp[i,j+1])
    i=j=0
    used=set()
    state={}
    while i<len(a) and j<len(b):
        if norm(a[i])==norm(b[j]):
            state[i]="equal"
            used.add(j)
            i+=1
            j+=1
        elif dp[i+1,j]>=dp[i,j+1]:
            i+=1
        else:
            j+=1
    pairs=sorted((-sim(x,y),i,j) for i,x in enumerate(a) if i not in state
                 for j,y in enumerate(b) if j not in used and sim(x,y)>=Fraction(3,5))
    for score,i,j in pairs:
        if i in state or j in used:
            continue
        ties={k for s,t,k in pairs if t==i and s==score and k not in used}
        state[i]="ambiguous" if len(ties)>1 else "rewrite"
        used.update(ties)
    return [state.get(i,"deleted") for i in range(len(a))]+["added"]*(len(b)-len(used))


def asof(events,ids,t):
    rows={}
    for e in sorted(events,key=lambda r:r["time"]):
        if e["batch"] in ids and max(e["time"][:2])<=t:
            rows[e["record"]]=e
    return rows


def deletions(previous,current,mode,prior_coverage,coverage_now):
    if mode=="full_snapshot" and prior_coverage==coverage_now=="complete":
        return previous-current
    return set()


def raw(doc,data):
    need(doc["source"]=="store","raw.json.source","store record identity")
    events=[]
    cov={}
    sources={}
    batches={b["id"]:b for b in doc["batches"]}
    need(len(batches)==len(doc["batches"]) and {"may","june","late"}<=batches.keys(),
         "raw.json.batches","unique batch references")
    for schema in doc["schemas"]:
        need(schema["id"]=="text" and schema["quantity"]=="integer","raw.json.schemas","id and quantity types")
    for b in doc["batches"]:
        need(b["mode"] in ("full_snapshot","incremental"),"raw.json.batches.mode","enum")
        pages=b["received_pages"]+b["failures"]
        need(len(set(pages))==len(pages) and all(type(n) is int and 1<=n<=b["expected_pages"] for n in pages),
             "raw.json.batches.received_pages","distinct page range")
        name=b["id"]
        cov[name]=coverage(b["expected_pages"],b["received_pages"],b["truncated"],b["failures"])
        collected,arrived=[utc(b[k],"raw.json."+k) for k in ("collected_at","arrived_at")]
        need(arrived>=collected,"raw.json.arrived_at","causality")
        sources[name]=set()
        for idx,path in enumerate([b["file"]]+b["extra"]):
            need(path in data and path.endswith(".csv"),"raw.json.batches.file","declared file")
            for line,row in enumerate(data[path],2):
                if "-" in row["date"]:
                    utc(row["date"]+"T00:00:00Z",path+".date")
                need(row["quantity"] in doc["schemas"][0]["missing_codes"] or
                     re.fullmatch("-?[0-9]+",row["quantity"]),path+".quantity","integer or missing code")
                need(list(row)==["id","text","date","quantity"],path,"columns")
                rid=row["id"] or f"tmp:{name}:{idx}:{line}"
                need(rid not in sources[name],path+".id","duplicate")
                sources[name].add(rid)
                events.append(dict(record=rid,batch=name,time=(collected,arrived,idx,line,name),row=row))
    events.sort(key=lambda e:e["time"])
    frozen=doc["frozen"]
    path="history/measurement-v1.json"
    history=data[path]
    equal(frozen,history["binding"],path+".binding")
    def replay(binding):
        version=integer(binding["schema"],"raw.json.frozen.schema")
        need(1<=version<=len(doc["schemas"]),"raw.json.frozen.schema","version")
        schema=doc["schemas"][version-1]
        need(digest(canonical(schema))==binding["schema_sha256"],"raw.json.frozen.schema","declaration")
        chosen=asof(events,binding["batches"],utc(binding["as_of"],"raw.json.frozen.as_of"))
        records={k:dict(text_sha256=digest(v["row"]["text"].encode()),
                        missing=schema["missing_codes"].get(v["row"]["quantity"])) for k,v in chosen.items()}
        return dict(synthetic=True,binding=binding,records=records,
                    numerator=sum("閃退" in r["row"]["text"] for r in chosen.values()),denominator=len(chosen))
    cutoff=utc(frozen["as_of"],"raw.json.frozen.as_of")
    arrival=batches["late"]["arrived_at"]
    need(utc(arrival,"raw.json.late.arrived_at")>cutoff,"raw.json.late.arrived_at","must follow frozen.as_of")
    paths=[]
    for key in frozen["batches"]:
        need(key in batches,"raw.json.frozen.batches","batch reference")
        b=batches[key]
        need(utc(b["arrived_at"],"raw.json.arrived_at")<=cutoff,"raw.json."+key+".arrived_at","after frozen cutoff")
        paths.extend([b["file"]]+b["extra"])
    need(paths and set(paths)==frozen["files"].keys(),"raw.json.frozen.files","batch members")
    for name in paths:
        buf=io.StringIO()
        writer=csv.DictWriter(buf,fieldnames=["id","text","date","quantity"],lineterminator="\n")
        writer.writeheader()
        writer.writerows(data[name])
        need(digest(buf.getvalue().encode())==frozen["files"][name],name,"raw.json.frozen.files batch content")
    restored=replay(frozen)
    equal(restored,history,path)
    before=canonical(history)
    after=canonical(restored)
    revised=replay(dict(batches=frozen["batches"]+["late"],schema=len(doc["schemas"]),
                        schema_sha256=digest(canonical(doc["schemas"][-1])),as_of=arrival))
    old,new=restored["records"],revised["records"]
    need(old.keys()<=new.keys(),"raw.json.late","missing frozen records")
    def share(snapshot):
        return f"{snapshot['numerator']}/{snapshot['denominator']}"
    need(old and new and before==after and old!=new,"raw.json.frozen","frozen/revised snapshot")
    initial=data[batches["may"]["file"]]
    ids=[r["id"] for r in initial]
    need(len(set(ids))>len({int(k) for k in ids}) and len(ids)==len(set(ids)),"may.csv.id","leading zero collision")
    possible=[]
    for r in initial:
        if re.fullmatch("[0-9]{2}/[0-9]{2}/[0-9]{4}",r["date"]):
            m,d,_=map(int,r["date"].split("/"))
            if m!=d and 1<=m<=12 and 1<=d<=12:
                possible.append(r["id"])
    traces=[e["row"]["text"] for e in events if e["record"]==ids[0]]
    missing=sources["may"]-sources["june"]
    deleted=deletions(sources["may"],sources["june"],batches["june"]["mode"],cov["may"],cov["june"])
    need(missing and not deleted,"raw.json.partial","missing page cannot prove deletion")
    products=doc["product"]
    months=sorted({e["time"][0].strftime("%Y-%m") for e in events})
    latest=asof(events,sources,max(e["time"][1] for e in events))
    return dict(identifiers=ids,ambiguous=possible,
        missing=sorted({r["quantity"] for r in initial if r["quantity"] in doc["schemas"][0]["missing_codes"]}),
        coverage=cov,partial=dict(deleted=sorted(deleted),not_seen=sorted(missing-deleted)),
        segments=1+sum(a!=b for a,b in zip(products,products[1:])),
        counts=[len(traces),len(set(traces)),int(ids[0] in latest)],same_content=initial==data[batches["june"]["file"]],
        temporary_count=sum(k.startswith("tmp:") for k in latest),replay_equal=before==after,
        month_added=months[1:],alignment=align(traces[0],traces[-1]),
        old_missing={k:v["missing"] for k,v in old.items()},new_missing={k:v["missing"] for k,v in new.items()},
        old_share=share(restored),new_share=share(revised),
        latest_added=sorted(new.keys()-old.keys()))


def windows(d):
    need(d["left"] and all(len(r)==2 for r in d["left"]),"windows.json.left","pair")
    need(d["right"] and all(len(r)==3 for r in d["right"]),"windows.json.right","row with identity")
    need(d["units"] and all(v and len(set(v))==len(v) for v in d["units"].values()),
         "windows.json.units","unique membership")
    left=dict(d["left"])
    right=d["right"]
    need(len(left)==len(d["left"]) and all(left.get(k)==carry for k,carry,_ in right),
         "windows.json.right","join keys and carry")
    need(right and len({row[2] for row in right})==len(right),"windows.json.right","unique row keys")
    need(d["tz"]=="UTC","windows.json.tz","UTC only")
    need(len(d["exchange"])==2 and all(type(i) is int and 0<=i<len(right) for i in d["exchange"]),
         "windows.json.exchange","indices")
    exchanged=[row[:] for row in right]
    i,j=d["exchange"]
    exchanged[i][1:],exchanged[j][1:]=exchanged[j][1:],exchanged[i][1:]
    swapped=sorted({k for k,carry,_ in exchanged if left[k]!=carry})
    event=utc(d["event"],"windows.event").date()
    start=event.replace(day=1)
    next_month=lambda t:(t+timedelta(days=32)).replace(day=1)
    first=next_month(start)
    end=utc(d["asof"],"windows.asof").date()
    t=end-timedelta(days=d["length_days"])
    days=[(t+timedelta(days=j)).day for j in range(d["length_days"])]
    missing=sorted(set(days)-set(d["days"]))
    threshold=d["threshold"]
    need(integer(threshold["precision"],"windows.json.threshold.precision")==0,
         "windows.json.threshold.precision","whole records")
    need(threshold["rounding"]=="after","windows.json.threshold.rounding","after aggregation")
    basis=threshold["count_basis"]
    need(basis in ("pre_filter","post_filter"),"windows.json.threshold.count_basis","enum")
    need(threshold["op"] in (">",">="),"windows.json.threshold.op","enum")
    need(len(d["merge"])==3 and d["merge"][0] in d["units"],"windows.json.merge","unit and members")
    pre={k:len(records) for k,records in d["units"].items()}
    key,a,b=d["merge"]
    need(a!=b and {a,b}<=set(d["units"][key]),"windows.merge","members")
    post=dict(pre)
    post[key]-=1
    passes=lambda n:n>=threshold["value"] if threshold["op"]==">=" else n>threshold["value"]
    eligible={unit:passes(n) for unit,n in (pre if basis=="pre_filter" else post).items()}
    reasons={k:None if ok else "merged" if passes(pre[k]) else "below_threshold" for k,ok in eligible.items()}
    return dict(swapped=swapped,expansion=len(right)-len(left),pairs=[f"{k}:{v}" for k,_,v in right],
        rolling=dict(start=str(t),days=len(days)-len(missing),missing=missing,
                     assumption=bool(missing and d["partial"]=="include_as_assumption")),
        calendar=dict(start=str(start),end=str(first)),full=dict(start=str(first),end=str(next_month(first))),
        pre=pre,post=post,eligible=eligible,reasons=reasons,
        dropped=[f"{key}:{b}"] if reasons[key]=="merged" else [])


def evidence(text,row,path):
    span=row.get("span")
    need(isinstance(span,list) and len(span)==2 and all(type(x) is int for x in span)
         and 0<=span[0]<span[1]<=len(text),path+".span","range")
    quote=row.get("quote")
    need(quote and text[span[0]:span[1]]==quote and complete_token(text,quote)
         and not any(m.start()<edge<m.end() for edge in span
                     for m in re.finditer(r"[+−-]?[0-9]+(?:\.[0-9]+)?[%％]?",text)),
         path+".quote","complete evidence")


def identity_group(doc):
    group=doc["group"]
    members=set(group["members"])
    need(len(members)==len(group["members"]) and group["representative"] in members and
         members<=doc["records"].keys() and integer(group["version"],"labels.json.group.version")>0,
         "labels.json.group","unique members")
    links=group["judgments"]
    edges=defaultdict(set)
    need(links and len(links)==len(doc["judgments"]),"labels.json.judgments","references")
    for link,j in zip(links,doc["judgments"]):
        need(j["by"]=="researcher","labels.json.judgments.by","researcher")
        need(link["id"] and link==ref("identity_judgment",link["id"],0,j),"labels.json.judgments","fixed event")
        pair=set()
        for row in j["evidence"]:
            k=row["item"]
            need(k in members and row["version"]==doc["record_versions"].get(k),
                 "labels.json.judgments.version","record version")
            evidence(doc["records"][k],row,"labels.json.judgments")
            pair.add(k)
        need(len(pair)==len(j["evidence"])==2,"labels.json.judgments.evidence","two items")
        answers=j["answers"]
        need(set(answers)==set("same_account same_record same_person same_event same_issue duplicate_capture".split())
             and set(answers.values())<={"yes","no","unknown"},"labels.json.answers","six questions")
        if answers["duplicate_capture"]=="yes" or answers["same_event"]=="yes":
            for k in pair:
                edges[k].update(pair)
    connected=set()
    todo=[group["representative"]]
    while todo:
        k=todo.pop()
        connected.add(k)
        todo.extend(edges[k]-connected)
    need(connected==members,"labels.json.group","merge basis connectivity")
    return group


def measure(labels,group,mode):
    rep=group["representative"]
    remove=set()
    if mode=="merge":
        need(rep in group["members"],"labels.group","merge basis")
        remove=set(group["members"])-{rep}
        if any(labels[k] not in (None,labels[rep]) for k in remove):
            labels=dict(labels,**{rep:"undetermined"})
    if mode=="exclude":
        remove=set(group["members"])
    den=sorted(set(labels)-remove)
    gap=[k for k in den if labels[k] is None]
    num=[k for k in den if labels[k]=="positive"]
    return dict(denominator=den,numerator=num,excluded={k:mode for k in remove},gap=gap,
                share=None if gap or not den else f"{len(num)}/{len(den)}")


def t02(doc):
    need(len(doc["versions"])>=3,"labels.json.versions","two layers and offsetting control")
    group=identity_group(doc)
    captures=doc["captures"]
    path="labels.json.timeline"
    need(isinstance(captures,dict) and captures and all(isinstance(k,str) and re.fullmatch(r"c[1-9][0-9]*",k)
         for k in captures),"labels.json.captures","positive capture numbers")
    rows=doc["timeline"]
    need(isinstance(rows,list) and len(rows)==len(captures),path+".capture","one per capture")
    timeline=[]
    for row,key in zip(rows,sorted(captures,key=lambda k:(len(k),k))):
        need(isinstance(row,dict),path,"row")
        diff=sorted(set(row)^{"capture","state","basis","by"})
        need(not diff,path,"fields "+str(diff))
        need(row["capture"]==key,path+".capture","expected "+key)
        need(row["by"]=="researcher",path+".by","researcher")
        need(row["state"] in ("persisting","resolved"),path+".state","judgment")
        text=captures[key]
        evidence(text,row["basis"],"labels.json.timeline")
        need(row["basis"]["span"]==[0,len(text)] and row["basis"]["quote"]==text,
             "labels.json.timeline.basis.quote","complete capture required")
        timeline.append(row["state"])
    layers=doc["versions"]
    ans={f"{m}{i}":measure(v,group,m) for m in ("keep","merge","exclude")
         for i,v in enumerate(layers[:2],1)}
    alt={**layers[1],**doc["variant"]}
    counts=Counter(alt.values())
    changes=sorted(k for k,v in layers[0].items() if layers[2][k]!=v)
    ans.update(variant=dict(positive=counts["positive"],negative=counts["negative"],
                            unknown=[k for k in alt if alt[k]=="undetermined"]),
               timeline=timeline,
               changed=changes,offsetting=bool(changes) and Counter(layers[0].values())==Counter(layers[2].values()))
    return ans


def design_t02(ans):
    equal([ans[k]["share"] for k in ("merge1","keep1","exclude1","merge2","keep2","exclude2")],
          ["2/7","3/8","1/6","1/7",None,"0/6"],"T02.cells")
    need(ans["keep2"]["gap"]==["r2"] and ans["variant"]==dict(positive=1,negative=6,unknown=["r2"]),
         "T02.r2","not_covered vs undetermined")
    return ans


@lru_cache(maxsize=16)
def core_bounds(payload):
    with tempfile.TemporaryDirectory() as td:
        path=Path(td)/"bounds.json"
        path.write_bytes(payload)
        cli=Path(os.environ.get("ARIADNE_BIN") or Path(os.environ.get("TMPDIR",td))/"ariadne")
        if not cli.exists() and "ARIADNE_BIN" not in os.environ:
            cli=Path(td)/"ariadne"
            subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
        return decode(subprocess.check_output([cli,"bounds","-in",path]),"T03 bounds")["cases"]


def t03(doc):
    cases=[]
    definitions=doc["definitions"]
    coding=doc["coding"]
    need(coding==ref("coding","pairs",1,doc["groups"]),"bounds.json.coding","current version")
    need(doc["versions"] and all(v==ref("definition","witness",i,dict(label="positive",revision=i))
         for i,v in enumerate(doc["versions"],1)),"bounds.json.versions","definition versions")
    need(doc["text"].keys()==definitions.keys() and all(v in doc["versions"] for v in definitions.values()),
         "bounds.json.definitions","registered versions")
    seen=set()
    for case in doc["cases"]:
        valid=[]
        path="bounds.json."+case["id"]
        for c in case["constraints"]:
            need(isinstance(c,dict) and c.get("kind") in ("equal","fixed"),path+".constraints","bounds.json kind")
            item=c["item"]
            need(item in definitions and c["definition"]==definitions[item],path+".definition","fixed version")
            need(c["coding"]==coding and c["label"]=="positive",path+".coding/label","fixed coding and label")
            if c["kind"]=="fixed":
                row=doc["decisions"].get(item)
                need(row and row["by"]=="researcher",path+".by","researcher")
                need(c["basis"]=="researcher" and row["item"]==item and row["value"]==c["value"],
                     path+".basis","§0.13 decision")
                for field in ("coding","definition","label"):
                    need(c[field]==row[field],path+"."+field,"current decision binding")
                evidence(doc["text"][item],row,path)
                seq=integer(row["seq"],path+".seq")
                need(seq>0 and c.get("event")==ref("judgment_event",f"pairs#{seq}",0,row),
                     path+".event","fixed reference")
                seen.add(item)
                valid.append(dict(item=item,kind="fixed",value=c["value"]))
            else:
                other=c["other"]
                need(other in definitions and definitions[other]==definitions[item],path+".definition","same version")
                need(c["kind"]=="equal" and c["basis"]=="normalized_text" and
                     norm(doc["text"][item])==norm(doc["text"][other]),path+".basis","§0.13 normalized text")
                valid.append(dict(item=item,kind="equal",other=other))
        cases.append(dict(id=case["id"],constraints=valid))
    need(seen==doc["decisions"].keys() and len(seen)==len({r["seq"] for r in doc["decisions"].values()}),
         "bounds.json.decisions","unique used events")
    rows=core_bounds(canonical(dict(schema="ariadne.bounds/v1",synthetic=True,groups=doc["groups"],cases=cases)))
    fields="legal a_more tie b_more min_pp max_pp".split()
    result={r["id"]:[r[k] for k in fields] for r in rows}
    return result


def design_t03(result):
    equal(result,dict(free=[256,219,28,9,-20,60],fixA=[128,120,7,1,-10,60],
                      fixB=[64,42,15,7,-20,40],paired=[16,16,0,0,20,20]),"T03")
    return result


def execute_order(rows,steps):
    trace=[]
    for step in steps:
        op,key=step.split(":")
        if op=="filter":
            rows=[r for r in rows if r["item"]!=key]
        elif op=="dedupe":
            keep={}
            for r in sorted(rows,key=lambda x:(x["rank"],x["item"])):
                keep.setdefault(r[key],r)
            rows=list(keep.values())
        else:
            raise Invalid("rules.steps "+op)
        trace.append([r["item"] for r in rows])
    return trace


def destinations(d):
    queues=defaultdict(list)
    classify=classifier(d)
    for row in d["rows"]:
        route,_=classify(subject(row),"rows")
        queues[route].append(row["item"])
    return dict(queues)


def trial(d,minimum):
    classify=classifier(d)
    return sorted(r["item"] for r in d["rows"]
                  if classify(subject(r),"rows")[0] in ("applied","no_match") and r["score"]>=minimum)


def rules(d):
    need(d["rows"] and all(r["score"] is None or type(r["score"]) is int for r in d["rows"]),
         "rules.json.rows.score","nullable integer")
    need(sorted(d["order"])==list(range(len(d["steps"]))) and len(d["steps"])>=2 and
         all(step.startswith("filter:") or step in ("dedupe:g","dedupe:h") for step in d["steps"]),
         "rules.json.order","step references")
    q=destinations(d)
    steps=[d["steps"][i] for i in d["order"]]
    a=execute_order(d["swap"],steps)
    b=execute_order(d["swap"],[steps[1],steps[0]]+steps[2:])
    first=next((i for i,(x,y) in enumerate(zip(a,b),1) if x!=y),None)
    order=dict(original=a[-1],swapped=b[-1],first=first,same=a[-1]==b[-1],
               changed=sorted(set(a[-1])^set(b[-1])))
    script=trial(d,d["script"]["min_score"])
    diff=sorted(set(q.get("applied",[]))^set(script))
    writes=effect(d["actions"])
    return dict(destinations=q,order=order,**revise(d,d["accept"]),
                script=dict(changed=diff,same=not diff,authoritative=script),
                after_withdraw=writes,**corrections(d))


def design_rules(result):
    q=result["destinations"]
    need(len(q)==8 and set(map(len,q.values()))=={1},"rules.destinations","eight routes")
    order=result["order"]
    need(order["first"]==1 and order["original"]==["C"] and order["swapped"]==["B"],
         "rules.order","equal totals different items")
    need(len(result["script"]["changed"])==1,"rules.script","one mismatch")


def leak(doc):
    hits={}
    reasons={}
    removed=[]
    before=[]
    after=[]
    for unit in doc["units"]:
        k=unit["unit"]
        t=utc(unit["prediction_at"],"leak.prediction_at")
        target=utc(unit["target_at"],"leak.target_at")
        need(k in doc["history"] and k in doc["used"] and 0<=doc["used"][k]<len(doc["history"][k]),
             "leak.json.used","existing capture")
        h=doc["history"][k][:doc["used"][k]+1]
        for c in h:
            utc(c["event_at"],"leak.json.history.event_at")
            utc(c["arrived_at"],"leak.json.history.arrived_at")
        rank=h[-1]["value"]
        times=[max(utc(c["available_at"],"leak.available_at"),utc(c["arrived_at"],"leak.arrived_at"))
               if c["available_at"] else None for c in h]
        start=len(h)-1
        while start and h[start-1]["value"]==rank:
            start-=1
        visible=times[start]
        flags=[]
        if target<=t:
            flags.append("target_already_happened")
        if visible is None:
            flags.append("unverified")
        else:
            if visible>t:
                flags.append("late_feature")
            if visible>=target:
                flags.append("after_target")
            if visible>t and any(when and when<=t and c["value"]!=rank for c,when in zip(h,times)):
                flags.append("backfilled")
        text=unit["text"]
        masked=text
        for pattern in doc["patterns"]:
            masked=re.sub(pattern,lambda m:"□"*len(m[0]),masked)
        if masked!=text:
            flags.append("target_in_text")
        if any(sim(text,train)>=Fraction(4,5) for train in doc["train"]):
            flags.append("near_duplicate_of_train")
        reasons[k]=flags
        hits[k]={r:(["text" if r=="target_in_text" else "rank"] if r in flags else [])
                 for r in ("late_feature","after_target","backfilled","target_in_text","unverified")}
        row=dict(unit=k,text=text,rank=rank,target=str(unit["target"]))
        before.append(row)
        if {"target_already_happened","near_duplicate_of_train"} & set(flags):
            removed.append(k)
        else:
            clear={"unverified","after_target","late_feature","backfilled"}&set(flags)
            after.append(dict(row,text=masked,rank="" if clear else rank))
    return dict(hits=hits,reasons=reasons,removed=removed,restricted=any(reasons.values())),[before,after]


def metrics(rows):
    correct={r["unit"]:int(int(r["target"])==int(r["rank"]=="A" or "只给一星" in r["text"])) for r in rows}
    n=len(correct)
    need(n and n==len(rows),"features.csv.unit","nonempty unique")
    avg=Decimal(sum(correct.values()))/n
    return dict(synthetic=True,n=n,correct=correct,accuracy=avg,se=((avg-avg*avg)/n).sqrt())


def estimate(lines,rows,path):
    result=metrics(rows)
    need(len(lines)==4 and lines[0]==f'N= {result["n"]}' and lines[1]=="term estimate se"
         and lines[3]=="END MODEL",path,"estimate block / n")
    tokens=lines[2].split(" ")
    need(len(tokens)==3 and tokens[0]=="accuracy",path,"accuracy term")
    for k,token in zip(("accuracy","se"),tokens[1:]):
        need(abs(number(token,path+"."+k)-result[k])<=Decimal("1e-9"),path+"."+k,"absolute tolerance")


def export(rows):
    fp=io.StringIO()
    w=csv.DictWriter(fp,fieldnames=["unit","text","rank","target"],lineterminator="\n")
    w.writeheader()
    w.writerows(rows)
    return fp.getvalue().encode()


def manifest(m,rows,script,path):
    need(type(m) is dict,path,"object")
    info=dict(sample="eligible",parameters="synthetic",model="one star")
    cmd=dict(workdir=".",pipeline=[["/usr/bin/python3","metrics.py"]])
    inp=digest(export(rows))
    code=digest(script)
    need(code=="47e0761ac55c7f531706b14fd566a82eedc4197c0fd53e073aa7f17088a76364",path+".metrics.py","reviewed script")
    required=dict(schema="ariadne.baseline/v1",study="合成星級預測",synthetic=True,
        target=dict(term="accuracy",label="合成命中率"),spec=info,
        files=[dict(path="features.csv",role="input",rows=dict(format="csv"),sha256=inp),
               dict(path="metrics.py",role="script",sha256=code)],
        env_probes=[dict(name="python_version",argv=["/usr/bin/python3","-V"],timeout_seconds=30)],
        steps=[dict(name="estimate",role="original",**cmd,stdout="out/estimate.txt",
                    outputs=["out/sample.csv","out/metrics.json"],timeout_seconds=60)],
        extract=dict(block=dict(file="out/estimate.txt",start="^N= ",start_occurrence=1,end="^END MODEL$",
                                require=["^term estimate se$",r"^accuracy\s"]),
                     estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                     n=dict(line="^N= ",occurrence=1,field=2),fit=[],sample=dict(file="out/sample.csv",key_cols=["unit"])),
        tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),
        reference=dict(kind="output",files={"out/estimate.txt":"reference.txt"},sample_file="sample.csv",spec=info,
            commands=dict(estimate=cmd),file_sha256={"features.csv":inp,"metrics.py":code},
            env=dict(python_version=python_version()),values=None,image=None))
    required["confirmation"]=dict(by="synthetic-fixture",
        digest=digest(canonical({k:required[k] for k in ("target","spec","tolerance","extract")})))
    equal(required,m,path)


@lru_cache(None)
def python_version():
    return subprocess.check_output(["/usr/bin/python3","-V"],text=True).strip()


def documents(root):
    data={}
    files=[name+".json" for name in TABLE]
    files.extend(["may.csv","june.csv","page2.csv","edit.csv","unknown1.csv","unknown2.csv","late.csv"])
    files.extend(side+"/"+name for side in ("before","after") for name in
                 ("manifest.json","metrics.py","features.csv","sample.csv","reference.txt"))
    for name in files:
        payload=(root/name).read_bytes()
        if name.endswith(".json"):
            data[name]=decode(payload,name)
        elif name.endswith(".csv"):
            data[name]=csv_rows(payload,name)
            if name=="edit.csv":
                need(payload.startswith(b"\xff\xfe"),name,"UTF-16LE")
            elif name.startswith("unknown"):
                need(payload.startswith(b"\xef\xbb\xbf"),name,"UTF-8 BOM")
            elif name.endswith("features.csv"):
                need(payload==export(data[name]),name,"canonical CSV")
        elif name.endswith(".txt"):
            data[name]=payload.decode().splitlines()
        else:
            data[name]=payload
    validate("sample",data["sample.json"])
    public_sample(data["sample.json"])
    for name in ("history/measurement-v1.json","protected/draws.json"):
        payload=(root/name).read_bytes()
        data[name]=decode(payload,name)
        if name.startswith("history/"):
            need(payload==canonical(data[name])+b"\n",name,"canonical measurement bytes")
    for name,sha in data["raw.json"]["frozen"]["files"].items():
        need(name in data and name.endswith(".csv") and digest((root/name).read_bytes())==sha,
             name,"raw.json.frozen.files actual bytes")
    return data


def derive(data,premises=True):
    for path,doc in data.items():
        if path.endswith(".json") and not path.endswith("/manifest.json"):
            need(doc.get("synthetic") is True,path+".synthetic","required")
    if premises:
        check_premises(data)
    public_sample(data["sample.json"])
    verify_draws(data["sample.json"],data["protected/draws.json"])
    return conclusions(data)


def check_premises(data):
    for name in TABLE:
        validate(name,data[name+".json"])
    for name,rows in RAW_ROWS.items():
        path=name+".csv"
        header="id text date quantity".split()
        walk(data[path],[dict(zip(header,r)) for r in rows],path,True)
        walk(data[path],[dict(zip(header,r)) for r in rows],path,False)


def conclusions(data):
    ans=dict(synthetic=True,raw=raw(data["raw.json"],data))
    for fn,name in ((t02,"labels"),(t03,"bounds"),(windows,"windows"),(rules,"rules"),
                    (audit,"audit"),(sample,"sample"),(journal,"journal")):
        ans[fn.__name__]=fn(data[name+".json"])
    design_t02(ans["t02"])
    design_t03(ans["t03"])
    design_rules(ans["rules"])
    design_audit(ans["audit"])
    design_sample(ans["sample"])
    ans["leak"],exports=leak(data["leak.json"])
    for side,rows in zip(("before/","after/"),exports):
        equal(rows,data[side+"features.csv"],side+"features.csv")
        equal([dict(unit=r["unit"]) for r in rows],data[side+"sample.csv"],side+"sample.csv")
        estimate(data[side+"reference.txt"],rows,side+"reference.txt")
        manifest(data[side+"manifest.json"],rows,data[side+"metrics.py"],side+"manifest.json")
    return ans


def check(root):
    result=derive(documents(root))
    equal(result,decode((root/"expected.json").read_bytes(),"expected.json"),"expected.json")
    return result


if __name__=="__main__":
    args=options()
    try:
        result=check(ROOT)
    except (ValueError,OSError,subprocess.CalledProcessError) as exc:
        save(args.json,__file__,[dict(name="P11",outcome="failed")])
        sys.exit(f"FAIL {exc}")
    save(args.json,__file__,[dict(name=k,outcome="passed") for k in result if k!="synthetic"])
    print("PASS synthetic P11", " ".join(k for k in result if k!="synthetic"))
