"""Generate synthetic P11 exercises in memory, then publish. No implementation outputs."""
import csv
from decimal import Decimal
from fractions import Fraction
import hashlib
import io
import itertools
import json
import math
import os
import shutil
from datetime import date, timedelta
from pathlib import Path
import subprocess
import tempfile
import sys

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
from contracts import eligible, utc
PY = "/usr/bin/python3"
PCG = ["go","run",ROOT/"permutation.go"]


def canonical(value):
    return json.dumps(value,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode()


def link(kind,key,version,body,study="p11"):
    return dict(study=dict(id=study,synthetic=True),kind=kind,id=key,version=version,
                sha256=digest(canonical(body)))


SCRIPT = "47e0761ac55c7f531706b14fd566a82eedc4197c0fd53e073aa7f17088a76364"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def encoded(x):
    return (json.dumps(x,indent=2,ensure_ascii=False,allow_nan=False)+"\n").encode()


def table(rows, encoding="utf-8"):
    f = io.StringIO()
    csv.writer(f,lineterminator="\n").writerows(rows)
    return f.getvalue().encode(encoding)


def require(test, msg):
    if not test:
        raise ValueError(msg)


def stamp(month, day=1):
    return f"2025-{month:02d}-{day:02d}T00:00:00Z"


def historical_measurement(paths,schema,when):
    binding=dict(batches=["may"],schema=1,as_of=when,
                 files={p:digest(b) for p,b in paths.items()},schema_sha256=digest(canonical(schema)))
    rows={}
    count=0
    for content in paths.values():
        for row in csv.DictReader(io.StringIO(content.decode())):
            rows[row["id"]]=dict(text_sha256=digest(row["text"].encode()),
                                 missing=schema["missing_codes"].get(row["quantity"]))
            count+=int("閃退" in row["text"])
    return dict(synthetic=True,binding=binding,records=rows,numerator=count,denominator=len(rows))


def raw(files):
    header = ["id","text","date","quantity"]
    may = [header,["001","閃退。仍無法登入。","03/04/2025","-99"],["1","測試","2025-05-01","NA"]]
    june = [header,["001","閃退修好了。仍無法登入。新增廣告。","2025-06-02","0"]]
    files["may.csv"] = files["june.csv"] = table(may)
    files["page2.csv"] = table([header,["extra","第二頁","2025-05-01","2"]])
    original=dict(id="text",quantity="integer",missing_codes={"-99":"unknown","NA":"not_applicable"})
    history=historical_measurement({k:files[k] for k in ("may.csv","page2.csv")},original,stamp(5,31))
    files["history/measurement-v1.json"]=canonical(history)+b"\n"
    files["edit.csv"] = table(june,"utf-16")
    for n in (1,2):
        files[f"unknown{n}.csv"] = table([header,["","未具名"+str(n),"2025-06-03","1"]],"utf-8-sig")
    files["late.csv"] = table([header,["2","補錄","2025-05-09","3"]])
    batches = []
    for name,month,day,received,cut,fail in [
        ("may",5,3,[1,2],False,[]), ("june",6,1,[1],False,[]),
        ("edit",6,2,[1,2],False,[]),("cut",6,3,[1,2],True,[]),
        ("fail",6,4,[1],False,[2]),("late",5,9,[1,2],False,[])]:
        path = {"cut":"unknown1","fail":"unknown2"}.get(name,name)+".csv"
        batches.append(dict(id=name,file=path,extra=["page2.csv"] if name=="may" else [],mode="incremental" if name=="late" else "full_snapshot",
                            collected_at=stamp(month,day),arrived_at=stamp(7) if name=="late" else stamp(month,day),
                            expected_pages=2,received_pages=received,truncated=cut,failures=fail))
    files["raw.json"] = encoded(dict(synthetic=True,source="store",batches=batches,
        schemas=[dict(id="text",quantity="integer",missing_codes={"-99":"unknown","NA":"not_applicable"}),
                 dict(id="text",quantity="integer",missing_codes={"-99":"not_visible","NA":"not_applicable"})],
        frozen=history["binding"],
        product=[dict(name="星",platform_id=x,developer="lab") for x in ("old","new")]))
    ids = [r[0] for r in may[1:]]
    require(len(set(ids))==2 and june[1][0]==ids[0],"raw id")
    doc=json.loads(files["raw.json"])
    frozen=doc["frozen"]
    def read(path):
        enc="utf-16" if path=="edit.csv" else "utf-8-sig"
        return list(csv.DictReader(io.StringIO(files[path].decode(enc))))
    def snapshot(source,schema):
        rows={}
        for b in source:
            for path in [b["file"]]+b["extra"]:
                for row in read(path):
                    rows[row["id"]]=row
        codes=doc["schemas"][schema-1]["missing_codes"]
        return dict(missing={k:codes.get(r["quantity"]) for k,r in rows.items()},
                    share=f"{sum('閃退' in r['text'] for r in rows.values())}/{len(rows)}")
    witness=snapshot(batches[:1],1)
    replay=snapshot([b for b in batches if b["id"] in frozen["batches"] and
                     b["arrived_at"]<=frozen["as_of"]],frozen["schema"])
    revised=snapshot([batches[0],batches[-1]],2)
    texts=[r["text"] for b in batches for r in read(b["file"]) if r["id"]==ids[0]]
    missing=set(witness["missing"])-{r["id"] for r in read("june.csv")}
    require(missing and texts[0]==texts[1]!=texts[2] and witness!=revised,"raw change control")
    return dict(identifiers=ids,ambiguous=[r[0] for r in may[1:] if "/" in r[2]],missing=sorted(r[3] for r in may[1:]),
                coverage={b["id"]:("partial" if b["failures"] or b["truncated"] or
                                    len(b["received_pages"])!=2 else "complete") for b in batches},
                partial=dict(deleted=[],not_seen=sorted(missing)),segments=len({r["platform_id"] for r in doc["product"]}),
                counts=[len(texts),len(set(texts)),int(bool(texts))],
                same_content=files["june.csv"]==files["may.csv"],
                temporary_count=sum(not r["id"] for b in batches for r in read(b["file"])),
                replay_equal=encoded(witness)==encoded(replay),old_share=witness["share"],new_share=revised["share"],
                new_missing=revised["missing"],month_added=sorted({b["collected_at"][:7] for b in batches})[1:],
                alignment=["deleted","equal","added","added"],old_missing=witness["missing"],
                latest_added=sorted(set(revised["missing"])-set(witness["missing"])))


def windows(files):
    data = dict(synthetic=True,left=[["a","A"],["b","B"]],
                right=[["a","A",1],["a","A",2],["b","B",3]],exchange=[0,2],
                days=[25,26,27,29,30,31],asof=stamp(6),event=stamp(5,4),tz="UTC",
                length_days=7,partial="include_as_assumption",
                units={k:list(range(1,n+1)) for k,n in zip("xyz",[9,10,11])},
                merge=["y",9,10],threshold=dict(op=">=",value=10,count_basis="post_filter",
                                                precision=0,rounding="after"))
    files["windows.json"]=encoded(data)
    require(set(data["units"]["y"]) >= {9,10},"merge")
    i,j=data["exchange"]
    right=data["right"]
    wrong=sorted(right[a][0] for a,b in ((i,j),(j,i)) if dict(data["left"])[right[a][0]]!=right[b][1])
    asof=date.fromisoformat(data["asof"][:10])
    days=[asof-timedelta(days=x) for x in range(data["length_days"],0,-1)]
    calendar=date.fromisoformat(data["event"][:10]).replace(day=1)
    full=date(calendar.year,calendar.month+1,1)
    unit,representative,exclude=data["merge"]
    pre={k:len(v) for k,v in data["units"].items()}
    post={k:len([r for r in v if (k,r)!=(unit,exclude)]) for k,v in data["units"].items()}
    dropped=[k+":"+str(exclude) for k in post if post[k]<data["threshold"]["value"]<=pre[k]]
    eligible={k:v>=data["threshold"]["value"] for k,v in post.items()}
    reasons={k:None if ok else "merged" if pre[k]>=data["threshold"]["value"] else "below_threshold"
             for k,ok in eligible.items()}
    return dict(swapped=wrong,expansion=len(right)-len(data["left"]),
                pairs=[k+":"+str(row) for k,_,row in right],rolling=dict(start=str(days[0]),days=len(data["days"]),
                missing=[t.day for t in days if t.day not in data["days"]],assumption=data["partial"]=="include_as_assumption"),
                calendar=dict(start=str(calendar),end=str(full)),
                full=dict(start=str(full),end=str(date(full.year,full.month+1,1))),
                pre=pre,post=post,dropped=dropped,eligible=eligible,reasons=reasons)


def labels(files):
    text = ["閃退後被迫重寫","閃退後被迫重寫","只好補救","可用","更新","流暢","慢","尚可"]
    records = {"r"+str(i):t for i,t in enumerate(text,1)}
    layers = [{k:("positive" if k in yes else "negative") for k in records}
              for yes in ({"r1","r2","r3"},{"r1"},{"r1","r2","r4"})]
    layers[1]["r2"]=None  # no event
    evidence=[dict(item=k,version=1,span=[0,len(records[k])],quote=records[k]) for k in ("r1","r2")]
    judgment=dict(by="researcher",evidence=evidence,answers=dict(duplicate_capture="yes",same_event="unknown",
                  same_account="unknown",same_record="unknown",same_issue="unknown",same_person="unknown"))
    group=dict(members=["r1","r2"],representative="r1",version=1,
               judgments=[link("identity_judgment","pair",0,judgment)])
    captures={"c1":"閃退","c2":"修好了"}
    timeline=[dict(capture=k,state=state,basis=dict(span=[0,len(captures[k])],quote=captures[k]),by="researcher")
              for k,state in zip(captures,["persisting","resolved"])]
    files["labels.json"]=encoded(dict(synthetic=True,records=records,versions=layers,group=group,
        record_versions={k:1 for k in records},judgments=[judgment],captures=captures,
        variant={"r2":"undetermined"},timeline=timeline))
    result = {}
    for v,labels in enumerate(layers[:2],1):
        for mode,remove in [("merge",["r2"]),("keep",[]),("exclude",group["members"])]:
            den=[k for k in records if k not in remove]
            num=[k for k in den if labels[k]=="positive"]
            gap=[k for k in den if labels[k] is None]
            result[mode+str(v)]=dict(denominator=den,numerator=num,gap=gap,
                excluded={k:mode for k in remove},share=None if gap else f"{len(num)}/{len(den)}")
    require([x["share"] for x in result.values()]==["2/7","3/8","1/6","1/7",None,"0/6"],"T02")
    alt=dict(layers[1],r2="undetermined")
    result.update(variant=dict(positive=list(alt.values()).count("positive"),
                               negative=list(alt.values()).count("negative"),unknown=["r2"]),
                  timeline=[r["state"] for r in timeline],offsetting=True,
                  changed=[k for k in records if layers[0][k]!=layers[2][k]])
    return result


def bounds(files):
    groups=[dict(id=k,label=name,positive=n,denominator=10,unknown=[k+str(i) for i in range(1,5)])
            for k,name,n in [("a","甲",4),("b","乙",2)]]
    fixed=lambda k:dict(kind="fixed",item=k,value=1,basis="researcher")
    pairs=[dict(kind="equal",item=a,other=b,basis="normalized_text")
           for a,b in zip(groups[0]["unknown"],groups[1]["unknown"])]
    cases=[dict(id=i,constraints=c) for i,c in [("free",[]),("fixA",[fixed("a1")]),
                                                  ("fixB",[fixed("b1"),fixed("b2")]),("paired",pairs)]]
    items={x:"合成證詞"+x[1] for g in groups for x in g["unknown"]}
    versions=[link("definition","witness",i,dict(label="positive",revision=i)) for i in (1,2)]
    coding=link("coding","pairs",1,groups)
    decisions={k:dict(item=k,seq=i,by="researcher",definition=versions[0],coding=coding,label="positive",
                      value=1,quote=items[k],span=[0,len(items[k])]) for i,k in enumerate(("a1","b1","b2"),1)}
    for case in cases:
        for c in case["constraints"]:
            c.update(definition=versions[0],coding=coding,label="positive")
            if c["kind"]=="fixed":
                c["event"]=link("judgment_event","pairs#"+str(decisions[c["item"]]["seq"]),
                                0,decisions[c["item"]])
    files["bounds.json"]=encoded(dict(synthetic=True,groups=groups,cases=cases,text=items,
        versions=versions,definitions={k:versions[0] for k in items},coding=coding,decisions=decisions))
    result={}
    for case in cases:
        gaps=[]
        for bits in itertools.product((0,1),repeat=len(items)):
            values=dict(zip(items,bits))
            if any(values[c["item"]]!=(c["value"] if c["kind"]=="fixed" else values[c["other"]])
                   for c in case["constraints"]):
                continue
            a,b=[Fraction(g["positive"]+sum(values[k] for k in g["unknown"]),g["denominator"]) for g in groups]
            gaps.append(int(100*(a-b)))
        result[case["id"]]=[len(gaps),sum(g>0 for g in gaps),gaps.count(0),sum(g<0 for g in gaps),
                            min(gaps),max(gaps)]
    return result


def rules(files):
    def dataset(study,batch):
        return link("dataset",batch,1,dict(study=study,batch=batch),study)
    preview=dataset("jia","second")
    rows = [dict(item=k,language=lang,text=t,group=g,score=n,dataset=preview)
            for k,lang,t,g,n in [
                ("out","en","fix","x",1),("except","zh","補","p",1),("drop","zh","略","d",0),
                ("dup","zh","補","a",1),("maybe","zh","補","m",None),("both","zh","補好","b",1),
                ("ok","zh","補","a",2),("none","zh","好嗎","n",1)]]
    swap = [dict(item=x,g=g,h="h1",rank=i) for i,(x,g) in enumerate(zip("ABC",["g1","g1","g2"]))]
    data=dict(synthetic=True,rows=rows,language="zh",exceptions=[dict(dataset=preview,item="except")],drop="略",
              labels=["補","補好"],exclusive=["negative","positive"],swap=swap,
              order=[0,1,2],steps=["dedupe:g","filter:A","dedupe:h"],
              comments={"m1":"補","m2":"補","m3":"補","new":"補"},
              studies=["jia","yi"],corrections={"jia":"keep_original","yi":"accept_correction"},version=1)
    ds=dataset("jia","first")
    manual=[dict(dataset=ds,item=k) for k in ("m1","m2")]
    ruleset=link("ruleset","review",1,{k:data[k] for k in ("language","labels","exclusive","steps","order")},"jia")
    locked=dict(dataset=ds,item="m3",label="positive",by="researcher",reason="引用他人")
    actions=[dict(op=op,study=s,ruleset=ruleset,effect_seq=2 if op=="withdraw" else 1,
                  scope=dict(dataset=dataset(s,"first")),intent=None if op in ("approve","withdraw") else "apply")
             for op,s in [("approve","jia"),("approve","yi"),("prepare","yi"),("withdraw","jia"),("publish","yi")]]
    data.update(script=dict(min_score=1),accept=dict(mode="items",items=manual),manual=manual,
                later=[dict(dataset=dataset("jia","second"),item="new")],locked=locked,
                ruleset=ruleset,actions=actions,
                misuse=dict(dataset=ds,item="old",actual="positive",reviewed="negative",version=1),
                adoptions=[dict(study=s,ruleset=ruleset,preview=True) for s in ("jia","yi")])
    files["rules.json"]=encoded(data)
    pending={r["item"]:r for r in rows}
    dest={}
    def take(key,predicate):
        dest[key]=[k for k,r in pending.items() if predicate(r)]
        for k in dest[key]:
            del pending[k]
    take("out_of_scope",lambda r:r["language"]!=data["language"])
    take("exception",lambda r:dict(dataset=r["dataset"],item=r["item"]) in data["exceptions"])
    take("filtered",lambda r:data["drop"] in r["text"])
    take("merged",lambda r:any(s["group"]==r["group"] and s["score"]>r["score"]
                              for s in pending.values() if s is not r))
    take("ambiguous",lambda r:r["score"] is None)
    take("conflict",lambda r:all(x in r["text"] for x in data["labels"]))
    trial=sorted(k for k,r in pending.items() if r["score"]>=data["script"]["min_score"])
    take("applied",lambda r:any(x in r["text"] for x in data["labels"]))
    take("no_match",lambda r:True)
    diff=set(trial)^set(dest["applied"])
    require(len(diff)==1 and set(map(len,dest.values()))=={1},"rules.routes")
    def pipeline(order):
        current=swap
        outputs=[]
        for index in order:
            op,field=data["steps"][index].split(":")
            if op=="filter":
                current=[r for r in current if r["item"]!=field]
            else:
                current=[min([r for r in current if r[field]==val],key=lambda r:r["rank"])
                         for val in sorted({r[field] for r in current})]
            outputs.append(sorted(r["item"] for r in current))
        return outputs
    order=data["order"]
    original=pipeline(order)
    reverse=pipeline([order[1],order[0],*order[2:]])
    first=next(i for i,x in enumerate(original,1) if x!=reverse[i-1])
    changed=sorted(set(original[-1])^set(reverse[-1]))
    next_batch=[x for x in data["later"] if x in data["accept"]["items"]]
    conflicts=[locked] if locked["label"]!=data["exclusive"][0] and data["labels"][0] in data["comments"][locked["item"]] else []
    return dict(destinations=dest,accepted=manual,next_batch=next_batch,held=[],locked_reason=locked["reason"],conflicts=conflicts,
                order=dict(original=original[-1],swapped=reverse[-1],first=first,same=not changed,changed=changed),
                script=dict(same=not diff,changed=sorted(diff),authoritative=trial),after_withdraw=[a["study"] for a in actions if a["op"]=="commit"],
                corrected=[k for k,v in data["corrections"].items() if v=="accept_correction"],
                branch=dict(parent=data["misuse"]["version"],version=data["version"]+1,items=[dict(dataset=ds,item=data["misuse"]["item"])]),
                original_preserved="keep_original" in data["corrections"].values())


def permutations(requests):
    draws=json.loads(subprocess.check_output(PCG,input=encoded(requests)))
    require(len(draws)==len(requests) and draws and
            all(type(row) is list and sorted(row)==list(range(q[2])) for row,q in zip(draws,requests)),
            "permutation.go invalid PCG permutations")
    return draws


def audit(files):
    policy=dict(rate="0.2",min_rate="0.1",max_rate="0.2",min_n=1,clean_batches=3,max_error="0.05",
                max_undetermined="0.1",max_drift="0.15",lower_to="0.1",raise_to="0.2",
                high_risk=dict(base=1,on_raise=2))
    def batch(n,seed,english=0,pending=False):
        return dict(applied=n,english=english,judgments=[],candidates=[],seed=seed)
    groups=dict(large=[batch(200,i,60 if i==4 else 0) for i in range(1,6)],
                small=[batch(50,i) for i in range(6,9)],pending=[batch(200,9,pending=True)],empty=[batch(0,10)])
    draws=iter(permutations([[b["seed"],0,b["applied"]] for bs in groups.values() for b in bs]))
    result={}
    for group,rows in groups.items():
        rate=Fraction(policy["rate"])
        total=streak=0
        high=policy["high_risk"]["base"]
        reports=[]
        for b in rows:
            n=math.ceil(rate*b["applied"])
            drift=Fraction(b["english"],max(b["applied"],1))
            ids=[j+1 for j in next(draws)[:n]]
            pending=group=="pending"
            positions=range(2 if pending else 1,n+1)
            b["judgments"]=[dict(position=j,outcome="correct") for j in positions]
            references=[f"{b['seed']}#{j}" if j in positions else None for j in range(1,n+1)]
            risk=[]
            if ids:
                lead=dict(item=ids[0],by="assistant",reason="boundary")
                review=dict(decision="accept",by="researcher",candidate_sha256=digest(canonical(lead)))
                reasons=["rare","near","low_confidence","near","low_confidence"]
                b["candidates"]=[dict(lead,review=review)]+[
                    dict(item=item,by="core",reason=reason) for item,reason in zip(ids[1:],reasons)]
                ordered=[lead]+[x for reason in ("near","low_confidence","rare")
                                for x in b["candidates"] if x["reason"]==reason]
                risk=[dict(x,judgment=references[ids.index(x["item"])]) for x in ordered[:high]]
            state="empty" if not n else "pending" if pending else "complete"
            action="hold"
            upper=None
            if state=="complete":
                streak+=1
                total+=n
                if drift>Fraction(policy["max_drift"]):
                    action="raise"
                    high=policy["high_risk"]["on_raise"]
                    rate=Fraction(policy["raise_to"])
                    total=streak=0
                elif streak==policy["clean_batches"]:
                    upper=1.96**2/(total+1.96**2)
                    if upper<=float(policy["max_error"]):
                        rate=Fraction(policy["lower_to"])
                        action="lower"
                        total=streak=0
            reports.append(dict(random=ids,random_judgments=references,high_risk=risk,n=n,state=state,action=action,to=str(rate),upper=upper,
                                drift=str(drift),effective=len(b["judgments"])))
        result[group]=reports[0] if len(rows)==1 else reports
    files["audit.json"]=encoded(dict(synthetic=True,policy=policy,baseline=dict(total=200,english=0),**groups))
    return result


def sample(files):
    data=dict(synthetic=True,accounts={k:k for k in "abcdefghij"},prior=["i"],translations={"j":"i"},
              strata=[dict(id=k,members=list(group),n=1) for k,group in zip("XYZ",["abc","ade","fgh"])],
              seed=1,random_n=4,errors=list("aceh"),purposive=["g"],zero=[1,0,1],
              public=[dict(role="check",counts=[1,1,1],names=list("XYZ")) for _ in range(2)])
    secrets=[(17385413033416863581,"c7e32bbfd209a893c40960e5d451a0c3fed98adeb61dbc3b6ac6a0c5923db51b"),
             (13890152899772250341,"586f710ab73c14875096b3eb26bb69f84e5b022807ee92aed8638450fe198187")]
    hidden=[]
    requests=[[seed,stream,n] for seed in [data["seed"]]+[x[0] for x in secrets] for stream,n in enumerate([8,3,2,3])]
    draws=permutations(requests)
    groups=["abc","de","fgh"]
    frame="".join(groups)
    for i in range(3):
        perm=draws[4*i:4*i+4]
        s={g[p[0]] for g,p in zip(groups,perm[1:])}
        r={frame[x] for x in perm[0][:data["random_n"]]}
        if not i:
            selected=s|r
            both=sorted(s&r)
        else:
            # Separate synthetic frames. Only the public projection crosses this boundary.
            private=[f"held-{i}-{k}" for k in sorted(s|r)]
            seed,salt=secrets[i-1]
            hidden.append(dict(seed=seed,salt=salt,items=private,excluded=["i","j"]))
            data["public"][i-1]["items_seal"]=digest((salt+":"+",".join(private)).encode())
    files["protected/draws.json"]=encoded(dict(synthetic=True,draws=hidden))
    files["sample.json"]=encoded(data)
    p={k:1-(1-Fraction(1,len(g)))*(1-Fraction(data["random_n"],len(frame))) for g in groups for k in g}
    weights={k:1/p[k] for k in selected}
    ratio=sum(w for k,w in weights.items() if k in data["errors"])/sum(weights.values())
    require(ratio==Fraction(35,53) and both==["f"],"sample hand estimate")
    return dict(main=dict(pi={k:str(v) for k,v in p.items()},both=both,selected=sorted(selected),
                          estimate=str(ratio),estimable=all(p.values()),missing=[],overlap={"a":["Y"]}),
                zero=dict(estimable=False,missing=["Y"],with_random=str(Fraction(data["random_n"],len(frame)))),purpose=dict(estimable=False),
                excluded=["i","j"],protected=2)


def journal(files):
    text={"u":"補","v":"好","w":"慢","x":"穩"}
    def change(k,prev,op="judged",label="negative"):
        return dict(item=k,prev=prev,type=op,quote=text[k],label=label)
    actions=[change("u",0),change("u",0,label="positive"),change("u",1,"returned",None),
             change("u",1),change("u",2),dict(type="seen",item="u",suggestion="u1"),
             dict(type="batch",items=[change("v",0,label="positive"),change("w",0)],delivery="torn"),
             dict(type="batch",items=[change("v",0,label="positive"),change("w",0)],delivery="lost_ack")]
    for i,row in enumerate(actions):
        row.update(request_id="q"+str(i),at=stamp(6,i+1),caller="ABABAAAA"[i],definition=1)
    actions.append(dict(actions[-1],at=stamp(6,9),delivery="normal"))
    for i,k in enumerate("uvw",10):
        actions.append(dict(change(k,0,label="positive" if k=="v" else "negative"),
                            at=stamp(6,i),caller="B",definition=2,request_id=f"q{i-2}"))
    definitions=[]
    for parent in (None,1):
        examples=[dict(record="u",version=1,span=[0,1],role="boundary",note="補")] if parent else []
        definitions.append(dict(schema="ariadne.definition/v1",construct=None,
            labels=[dict(id=x,role="topic") for x in ("positive","negative")],statement="合成語氣分類",
            include=["明示"],exclude=["未表達"],confusable=[],examples=examples,constraints=[],roles=True,
            valid={"from":stamp(5),"to":None,"app_versions":None,"languages":["zh"]},
            language_notes=[],parent=parent))
    suggestions=[dict(id=k+str(v),definition=v,item=k,confidence=c,quote=text[k],label=label)
                 for v,labels in enumerate([["positive","positive","negative"],["negative","positive","positive"]],1)
                 for k,label,c in zip("uvw",labels,["0.98","0.70","0.85"])]
    callers={k:dict(id=k,role="assistant" if k=="bot" else "researcher") for k in ("A","B","bot")}
    doc=dict(synthetic=True,text=text,attempts=actions,callers=callers,
             threshold="0.90",definitions=definitions,revision=2,suggestions=suggestions)
    files["journal.json"]=encoded(doc)
    return journal_answer(doc)


def journal_answer(doc):
    state={}
    saved={}
    requests=[]
    seen=[]
    last=None
    for a in doc["attempts"]:
        when=utc(a["at"],"journal.json.at")
        require(last is None or last<=when,"journal.json.at order")
        last=when
        require(doc["callers"].get(a["caller"],{}).get("role")=="researcher","journal.json.caller researcher")
        v=a["definition"]
        require(1<=v<=len(doc["definitions"]),"journal.json.definition")
        layer=state.setdefault(str(v),{})
        key=a["request_id"]
        n=len(saved)+1
        body={k:t for k,t in a.items() if k not in ("delivery","at")}
        result=dict(request_id=key,seq=None)
        requests.append(result)
        if key in saved:
            require(body==saved[key][0],"journal.json.request_id content")
            result.update(seq=saved[key][1],outcome="replayed")
            continue
        if a["type"]=="seen":
            item=a["item"]
            eligible(layer.get(item,{}).get("label"),"journal.json.seen")
            require(any(s["id"]==a["suggestion"] and s["definition"]==v and s["item"]==item
                        for s in doc["suggestions"]),"journal.json.suggestion")
            seen.append(dict(item=item,definition=v,seq=n))
        else:
            edits=a.get("items",[a])
            require(edits and len({x["item"] for x in edits})==len(edits),"journal.json.batch")
            for x in edits:
                require(x["quote"]==doc["text"][x["item"]] and x["type"] in ("returned","judged")
                        and "by" not in x,"journal.json.quote or type")
            wrong=[dict(item=x["item"],definition=v,seq=layer.get(x["item"],{}).get("seq",0)) for x in edits
                   if x["prev"]!=layer.get(x["item"],{}).get("seq",0)]
            if wrong:
                result.update(outcome="conflict",latest=wrong)
                continue
            if a.get("delivery")=="torn":
                result["outcome"]="torn"
                continue
            for i,x in enumerate(edits):
                event="tone#%d"%n+(".%d"%i if "items" in a else "")
                layer[x["item"]]=dict(label=x["label"],seq=n,event=event)
        saved[key]=(body,n)
        result.update(seq=n,outcome="lost_ack" if a.get("delivery")=="lost_ack" else "accepted")
    conflict=[]
    v=doc["revision"]
    examples={x["record"] for x in doc["definitions"][v-1]["examples"]}
    strata=dict(used=[],unused=[])
    for s in doc["suggestions"]:
        k=s["item"]
        require(s["quote"]==doc["text"][k],"journal.json.suggestions quote")
        match=s["label"]==state[str(s["definition"])][k]["label"]
        if s["definition"]==v:
            strata["used" if k in examples else "unused"].append(match)
        elif not match and Decimal(s["confidence"])>=Decimal(doc["threshold"]):
            conflict.append(k)
    active={k for layer in state.values() for k,row in layer.items() if row["label"]}
    outcomes=[r["outcome"] for r in requests]
    require(outcomes==("accepted conflict accepted conflict accepted accepted torn lost_ack replayed "
                       "accepted accepted accepted").split(),"journal.json delivery lost_ack / requests")
    require(conflict==["u"] and strata==dict(used=[True],unused=[True,False]),"journal.json V193")
    return dict(conflicts=outcomes.count("conflict"),torn=outcomes.count("torn"),persisted=len(saved),
                requests=requests,states=state,remaining=len(doc["text"])-len(active),
                seen=seen,conflict=conflict,not_covered=[],recovered=sorted(active),
                **{k:dict(n=len(vals),correct=sum(vals)) for k,vals in strata.items()})


def leak(files):
    def feature(value,day,arrive=None):
        return dict(value=value,event_at=stamp(5),available_at=stamp(5,day),arrived_at=stamp(5,arrive or day))
    history=dict(rank=[feature(None,1),feature("A",1,8)],
                 cycle=[feature("A",1),feature("B",2),feature("A",7)],
                 stable=[feature("B",1),feature("A",2),feature("A",8)],
                 words=[feature("C",1)],past=[feature("C",1)],near=[feature("A",1)],
                 missing=[feature("C",1)])
    history["missing"][0]["available_at"]=None
    texts=["排名","循環","正常","我只给一星","已知","相同訓練樣本原句","待查"]
    units=[dict(unit=k,text=t,prediction_at=stamp(5,5),target_at=stamp(5,3 if k=="past" else 7),
                target=1 if k!="missing" else 0) for k,t in zip(history,texts)]
    files["leak.json"]=encoded(dict(synthetic=True,history=history,units=units,
        used={k:len(v)-1 for k,v in history.items()},train=[texts[5]],patterns=["只给一星"]))
    # Forward scan of change points, independent of the verifier's backward traversal.
    spec=json.loads(files["leak.json"])
    masks={}
    removed=[]
    def grams(x):
        return {x[i:i+5] for i in range(len(x)-4)}
    for u in units:
        k=u["unit"]
        causes=masks[k]=[]
        old=object()
        prior=[]
        for h in history[k][:spec["used"][k]+1]:
            when=max(h["arrived_at"],h["available_at"]) if h["available_at"] else None
            if h["value"]!=old:
                old=h["value"]
                first=when
            if when and when<=u["prediction_at"]:
                prior.append(h["value"])
        if u["target_at"]<=u["prediction_at"]:
            causes.append("target_already_happened")
        if first is None:
            causes.append("unverified")
        else:
            if first>u["prediction_at"]:
                causes.append("late_feature")
            if first>=u["target_at"]:
                causes.append("after_target")
            if first>u["prediction_at"] and any(x!=old for x in prior):
                causes.append("backfilled")
        if any(x in u["text"] for x in spec["patterns"]):
            causes.append("target_in_text")
        for train in spec["train"]:
            a,b=grams(train),grams(u["text"])
            if (not a or not b) and train==u["text"] or a and b and 5*len(a&b)>=4*len(a|b):
                causes.append("near_duplicate_of_train")
                break
        if "target_already_happened" in causes or "near_duplicate_of_train" in causes:
            removed.append(k)
    hits={k:{reason:[("text" if reason=="target_in_text" else "rank")] if reason in reasons else []
             for reason in ("late_feature","after_target","backfilled","target_in_text","unverified")}
          for k,reasons in masks.items()}
    rows=[["unit","text","rank","target"]]
    masked=rows.copy()
    for u in units:
        k=u["unit"]
        row=[k,u["text"],history[k][-1]["value"],str(u["target"])]
        rows.append(row)
        if k not in removed:
            text=row[1]
            for token in spec["patterns"]:
                text=text.replace(token,"□"*len(token))
            hide=set(masks[k])-{"target_in_text"}
            masked.append([k,text,"" if hide else row[2],row[3]])
    require(len(removed)==2 and sum("backfilled" in v for v in masks.values())==2,"leak scenarios")
    return dict(hits=hits,removed=removed,reasons=masks,restricted=any(masks.values())),[rows,masked]


def manifest(inputs,script,version):
    info=dict(sample="eligible",model="one star",parameters="synthetic")
    cmd=dict(workdir=".",pipeline=[[PY,"metrics.py"]])
    target=dict(term="accuracy",label="合成命中率")
    estimate="out/estimate.txt"
    src=[dict(path="features.csv",sha256=digest(inputs),role="input",rows=dict(format="csv")),
         dict(path="metrics.py",sha256=digest(script),role="script")]
    return dict(schema="ariadne.baseline/v1",study="合成星級預測",synthetic=True,
        confirmation=None,target=target,spec=info,files=src,
        env_probes=[dict(name="python_version",argv=[PY,"-V"],timeout_seconds=30)],
        steps=[dict(name="estimate",role="original",**cmd,stdout=estimate,timeout_seconds=60,
                    outputs=["out/sample.csv","out/metrics.json"])],
        extract=dict(block=dict(file=estimate,start="^N= ",start_occurrence=1,end="^END MODEL$",
                                require=["^term estimate se$",r"^accuracy\s"]),
                     estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                     n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                     sample=dict(file="out/sample.csv",key_cols=["unit"])),
        tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),
        reference=dict(kind="output",files={estimate:"reference.txt"},sample_file="sample.csv",
                       spec=info,commands=dict(estimate=cmd),file_sha256={x["path"]:x["sha256"] for x in src},
                       env=dict(python_version=version),values=None,image=None))


def build(root):
    script=(ROOT/"metrics.py").read_bytes()
    require(digest(script)==SCRIPT,"metrics.py unreviewed script")
    compile(script,"metrics.py","exec")
    files={}
    answers={fn.__name__:fn(files) for fn in (raw,windows,rules,audit,sample,journal)}
    answers["t02"]=labels(files)
    answers["t03"]=bounds(files)
    answers["leak"],exports=leak(files)
    require(answers["t03"]["free"]==[256,219,28,9,-20,60],"T03")
    from preflight import validate
    validate(files,answers,historical_measurement,journal_answer,permutations)
    files["expected.json"]=encoded(dict(synthetic=True,**answers))
    version=subprocess.check_output([PY,"-V"],text=True).strip()
    for name,rows in zip(["before","after"],exports):
        base=name+"/"
        n=len(rows)-1
        hits=sum(("只给一星" in text or rank=="A")==(target=="1") for _,text,rank,target in rows[1:])
        accuracy=Decimal(hits)/n
        se=(accuracy*(1-accuracy)/n).sqrt()
        files[base+"features.csv"]=table(rows)
        files[base+"metrics.py"]=script
        files[base+"sample.csv"]=table([[r[0]] for r in rows])
        files[base+"reference.txt"]=f"N= {n}\nterm estimate se\naccuracy {accuracy:.12f} {se:.12f}\nEND MODEL\n".encode()
        files[base+"manifest.json"]=encoded(manifest(files[base+"features.csv"],script,version))
    # Only synthetic, deterministic constructors above and the pinned program are inputs.
    cli=Path(os.environ.get("ARIADNE_BIN") or root/"ariadne")
    if "ARIADNE_BIN" not in os.environ:
        subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
    for name,payload in files.items():
        path=root/name
        path.parent.mkdir(exist_ok=True)
        path.write_bytes(payload)
    for before in ("before","after"):
        path=root/before/"manifest.json"
        value=json.loads(path.read_bytes())
        checksum=subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
        value["confirmation"]=dict(by="synthetic-fixture",digest=checksum)
        files[before+"/manifest.json"]=encoded(value)
    return files


def verify_staged(root,files):
    # Include the final confirmations and check exactly what will be published.
    for name,payload in files.items():
        path=root/name
        if path.read_bytes()!=payload:
            path.write_bytes(payload)
    # Copy only the independent checker's dependencies. All data is newly built.
    for name in ("check","contracts","effects","events","premises","report","sampling"):
        shutil.copyfile(ROOT/(name+".py"),root/(name+".py"))
    env=dict(os.environ)
    env.setdefault("ARIADNE_BIN",str(root/"ariadne"))
    result=subprocess.run([sys.executable,"-I",root/"check.py"],env=env,text=True,capture_output=True)
    require(result.returncode==0,result.stderr.strip() or result.stdout.strip() or "check.py failed")


def publish(root,files):
    for name,data in files.items():
        path=root/name
        path.parent.mkdir(exist_ok=True)
        if not path.exists() or path.read_bytes()!=data:
            path.write_bytes(data)


def main():
    try:
        with tempfile.TemporaryDirectory() as tmp:
            files=build(Path(tmp))
            verify_staged(Path(tmp),files)
        publish(ROOT,files)
        print("PASS synthetic P11 generated",len(files))
    except (ValueError,OSError,subprocess.CalledProcessError) as exc:
        raise SystemExit(f"FAIL {exc}")


if __name__=="__main__":
    main()
