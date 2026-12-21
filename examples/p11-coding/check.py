"""Recompute synthetic P11 conclusions. No imports from the generator or tests."""
from collections import Counter, defaultdict
from datetime import timedelta
from decimal import Decimal
from fractions import Fraction
from functools import lru_cache
import csv
import hashlib
import io
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
from contracts import Invalid, need, integer, number, utc
from premises import validate, TABLE, walk, RAW_ROWS
from report import options, save


def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(x):
    return json.dumps(x,ensure_ascii=False,sort_keys=True,separators=(",",":"),allow_nan=False).encode()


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


def complete_token(text,quote):
    # A quoted number must include its sign, decimal part and percent suffix.
    numeric=re.compile(r"[+−-]?[0-9]+(?:\.[0-9]+)?[%％]?")
    for match in re.finditer(re.escape(quote),text):
        if quote and not any(n.start()<edge<n.end() for n in numeric.finditer(text)
                             for edge in match.span()):
            return True
    return False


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
    events=[]
    cov={}
    sources={}
    for b in doc["batches"]:
        name=b["id"]
        cov[name]=coverage(b["expected_pages"],b["received_pages"],b["truncated"],b["failures"])
        collected,arrived=[utc(b[k],"raw.json."+k) for k in ("collected_at","arrived_at")]
        need(arrived>=collected,"raw.json.arrived_at","causality")
        sources[name]=set()
        for idx,path in enumerate([b["file"]]+b["extra"]):
            for line,row in enumerate(data[path],2):
                need(list(row)==["id","text","date","quantity"],path,"columns")
                rid=row["id"] or f"tmp:{name}:{idx}:{line}"
                need(rid not in sources[name],path+".id","duplicate")
                sources[name].add(rid)
                events.append(dict(record=rid,batch=name,time=(collected,arrived,len(events)),row=row))
    frozen=doc["frozen"]
    def replay(rows,binding):
        schema=doc["schemas"][binding["schema"]-1]
        chosen=asof(rows,binding["batches"],utc(binding["as_of"],"raw.json.as_of"))
        return canonical({k:dict(text=v["row"]["text"],missing=schema["missing_codes"].get(v["row"]["quantity"]))
                          for k,v in chosen.items()})
    before=replay([e for e in events if e["batch"] in frozen["batches"]],frozen)
    after=replay(events,frozen)
    revised=replay(events,dict(batches=frozen["batches"]+["late"],schema=len(doc["schemas"]),
                               as_of=doc["batches"][-1]["arrived_at"]))
    old,new=[decode(x,"measurement") for x in (after,revised)]
    def share(snapshot):
        return str(sum("閃退" in v["text"] for v in snapshot.values()))+"/"+str(len(snapshot))
    need(old and new and before==after!=revised,"raw.json.frozen","frozen/revised snapshot")
    initial=data["may.csv"]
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
    deleted=deletions(sources["may"],sources["june"],doc["batches"][1]["mode"],cov["may"],cov["june"])
    need(missing and not deleted,"raw.json.partial","missing page cannot prove deletion")
    products=doc["product"]
    months=sorted({e["time"][0].strftime("%Y-%m") for e in events})
    latest=asof(events,sources,max(e["time"][1] for e in events))
    return dict(identifiers=ids,ambiguous=possible,
        missing=sorted({r["quantity"] for r in initial if r["quantity"] in doc["schemas"][0]["missing_codes"]}),
        coverage=cov,partial=dict(deleted=sorted(deleted),not_seen=sorted(missing-deleted)),
        segments=1+sum(a!=b for a,b in zip(products,products[1:])),
        counts=[len(traces),len(set(traces)),int(ids[0] in latest)],same_content=initial==data["june.csv"],
        temporary_count=sum(k.startswith("tmp:") for k in latest),replay_equal=before==after,
        month_added=months[1:],alignment=align(traces[0],traces[-1]),
        old_missing={k:v["missing"] for k,v in old.items()},new_missing={k:v["missing"] for k,v in new.items()},
        old_share=share(old),new_share=share(new),
        latest_added=sorted(sources["late"]-set(decode(before,"measurement"))))


def windows(d):
    left=dict(d["left"])
    right=d["right"]
    need(len(left)==len(d["left"]) and all(left.get(k)==carry for k,carry,_ in right),
         "windows.json.right","join keys and carry")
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
    pre={k:len(records) for k,records in d["units"].items()}
    key,a,b=d["merge"]
    need(a!=b and {a,b}<=set(d["units"][key]),"windows.merge","members")
    post=dict(pre)
    post[key]-=1
    passes=lambda n:n>=threshold["value"] if threshold["op"]==">=" else n>threshold["value"]
    return dict(swapped=swapped,expansion=len(right)-len(left),pairs=[f"{k}:{v}" for k,_,v in right],
        rolling=dict(start=str(t),days=len(days)-len(missing),missing=missing,
                     assumption=bool(missing and d["partial"]=="include_as_assumption")),
        calendar=dict(start=str(start),end=str(first)),full=dict(start=str(first),end=str(next_month(first))),
        pre=list(pre.values()),post=list(post.values()),
        dropped=[f"{key}:{b}"] if passes(pre[key]) and not passes(post[key]) else [])


def measure(labels,group,mode):
    rep=group["representative"]
    remove=set()
    if mode=="merge":
        need(group["duplicate_capture"]=="yes" and rep in group["members"],"labels.group","merge basis")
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
    layers=doc["versions"]
    ans={f"{m}{i}":measure(v,doc["group"],m) for m in ("keep","merge","exclude")
         for i,v in enumerate(layers[:2],1)}
    alt={**layers[1],**doc["variant"]}
    counts=Counter(alt.values())
    changes=sorted(k for k,v in layers[0].items() if layers[2][k]!=v)
    ans.update(variant=dict(positive=counts["positive"],negative=counts["negative"],
                            unknown=[k for k in alt if alt[k]=="undetermined"]),
               timeline=["resolved" if "修好" in t else "persisting" for t in doc["timeline"]],
               changed=changes,offsetting=bool(changes) and Counter(layers[0].values())==Counter(layers[2].values()))
    equal([ans[k]["share"] for k in ("merge1","keep1","exclude1","merge2","keep2","exclude2")],
          ["2/7","3/8","1/6","1/7",None,"0/6"],"T02.cells")
    need(ans["keep2"]["gap"]==["r2"] and counts=={"positive":1,"negative":6,"undetermined":1},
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
    for case in doc["cases"]:
        valid=[]
        for c in case["constraints"]:
            item=c["item"]
            basis=c["basis"]
            if c["kind"]=="fixed":
                decision=doc["decisions"][item]
                start,end=decision["span"]
                ok=(basis=="researcher" and decision["value"]==c["value"] and
                    doc["text"][item][start:end]==decision["quote"] and
                    complete_token(doc["text"][item],decision["quote"]))
            else:
                ok=basis=="normalized_text" and norm(doc["text"][item])==norm(doc["text"][c["other"]])
            need(ok,"bounds.json."+case["id"]+".basis","§0.13")
            valid.append({k:v for k,v in c.items() if k!="basis"})
        cases.append(dict(id=case["id"],constraints=valid))
    rows=core_bounds(canonical(dict(schema="ariadne.bounds/v1",synthetic=True,groups=doc["groups"],cases=cases)))
    fields="legal a_more tie b_more min_pp max_pp".split()
    result={r["id"]:[r[k] for k in fields] for r in rows}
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
    pool=[]
    for r in d["rows"]:
        if r["language"]!=d["language"]:
            route="out_of_scope"
        elif r["item"] in d["exceptions"]:
            route="exception"
        elif d["drop"] in r["text"]:
            route="filtered"
        else:
            pool.append(r)
            continue
        queues[route].append(r["item"])
    representatives={}
    for r in sorted(pool,key=lambda r:(-(r["score"] or 0),r["item"])):
        representatives.setdefault(r["group"],r["item"])
    for r in pool:
        matched={label for word,label in zip(d["labels"],d["exclusive"]) if word in r["text"]}
        if representatives[r["group"]]!=r["item"]:
            route="merged"
        elif r["score"] is None:
            route="ambiguous"
        elif set(d["exclusive"])<=matched:
            route="conflict"
        elif matched:
            route="applied"
        else:
            route="no_match"
        queues[route].append(r["item"])
    return dict(queues)


def effect(actions):
    approved=withdrawn=committed=False
    writes=[]
    for action in actions:
        if action=="approve":
            need(not withdrawn,"rules.actions","withdrawn")
            approved=True
        elif action=="prepare":
            need(approved,"rules.actions","approval")
        elif action=="withdraw":
            withdrawn=True
        elif action=="commit":
            need(approved and not withdrawn,"rules.actions","rule_withdrawn")
            committed=True
        elif action=="publish" and committed:
            writes.append("yi")
    return writes


def trial(d,minimum):
    routes=destinations(d)
    candidates=set(routes.get("applied",[])+routes.get("no_match",[]))
    return sorted(r["item"] for r in d["rows"] if r["item"] in candidates and r["score"]>=minimum)


def revise(d,accept):
    hits={k for k,t in d["comments"].items() if d["labels"][0] in t}
    locked=d["locked"]
    approved=set(d["manual"])
    need(approved<=hits and locked["item"] in hits-approved,"rules.manual","locked exception")
    active=approved if accept=="items" else hits-{locked["item"]}
    return dict(accepted=sorted(approved),next_batch=sorted(active&set(d["later"])),
                locked_reason=locked["reason"])


def corrections(d):
    seen=set()
    for adoption in d["adoptions"]:
        key=adoption["study"]
        need(key not in seen and adoption["version"]==d["version"] and adoption["preview"],
             "rules.adoptions","unique study, preview and version")
        seen.add(key)
    need(seen and seen==set(d["studies"])==d["corrections"].keys(),"rules.studies","adopted")
    need("withdraw" in d["actions"] and d["actions"].index("approve")<d["actions"].index("withdraw"),
         "rules.withdraw","correction requires withdrawal")
    err=d["misuse"]
    need(err["version"]==d["version"] and err["actual"]!=err["reviewed"],"rules.misuse","version/label")
    branch=dict(parent=err["version"],version=err["version"]+1,items=[err["item"]])
    accepted=sorted(k for k in seen if d["corrections"][k]=="accept_correction")
    return dict(branch=branch,corrected=accepted,original_preserved=bool(seen-set(accepted)))


def rules(d):
    q=destinations(d)
    need(len(q)==8 and set(map(len,q.values()))=={1} and sum(map(len,q.values()))==len(d["rows"]),"rules.destinations","eight routes")
    steps=[d["steps"][i] for i in d["order"]]
    a=execute_order(d["swap"],steps)
    b=execute_order(d["swap"],[steps[1],steps[0]]+steps[2:])
    first=next((i for i,(x,y) in enumerate(zip(a,b),1) if x!=y),None)
    order=dict(original=a[-1],swapped=b[-1],first=first,same=a[-1]==b[-1],
               changed=sorted(set(a[-1])^set(b[-1])))
    need(first==1 and a[-1]==["C"] and b[-1]==["B"],"rules.order","equal totals different items")
    script=trial(d,d["script"]["min_score"])
    diff=sorted(set(q["applied"])^set(script))
    need(len(diff)==1,"rules.script","one mismatch")
    writes=effect(d["actions"])
    return dict(destinations=q,order=order,**revise(d,d["accept"]),
                script=dict(changed=diff,same=not diff,authoritative=script),
                after_withdraw=writes,**corrections(d))


def perm(n,seed,stream):
    # Independent port of Rand.Perm, PCG-DXSM, and unbiased Uint64N on 64-bit Go.
    state=(seed<<64)|stream
    mask=(1<<64)-1
    mul=(2549297995355413924<<64)+4865540595714422341
    inc=(6364136223846793005<<64)+1442695040888963407
    order=list(range(n))
    for bound in range(n,1,-1):
        while True:
            state=(state*mul+inc)%(1<<128)
            x=state>>64
            x=(x^(x>>32))*0xda942042e4dd58b5&mask
            x=(x^(x>>48))*(state|1)&mask
            if bound&(bound-1)==0:
                j=x&(bound-1)
                break
            if (x*bound&mask)>=(1<<64)%bound:
                j=(x*bound)>>64
                break
        i=bound-1
        order[i],order[j]=order[j],order[i]
    return order


def upper(errors,n):
    integer(errors,"audit.errors")
    integer(n,"audit.n")
    need(0<=errors<=n and n>0,"audit.upper","effective denominator")
    z=Decimal("1.96")
    p=Decimal(errors)/n
    return (p+z*z/(2*n)+z*(p*(1-p)/n+z*z/(4*n*n)).sqrt())/(1+z*z/n)


def audit_series(policy,baseline,batches):
    p={k:number(v,"audit."+k) if isinstance(v,str) else v for k,v in policy.items()}
    rate=p["rate"]
    clean=[]
    output=[]
    for b in batches:
        count=b["applied"]
        size=min(count,max(p["min_n"],math.ceil(rate*count)))
        sample_ids=perm(count,b["seed"],0)[:size]
        errors,unknown,waiting=(set(b[k]) for k in ("errors","unknown","unjudged"))
        need(len(errors|unknown|waiting)==len(errors)+len(unknown)+len(waiting)
             and (errors|unknown|waiting)<=set(range(1,len(sample_ids)+1)),"audit","random judgments")
        effective=size-len(unknown)-len(waiting)
        drift=abs(Fraction(b["english"],count)-Fraction(baseline["english"],baseline["total"])) if count else Fraction()
        action="hold"
        bound=None
        if waiting:
            state="pending"
        elif not count:
            state="empty"
        elif not effective:
            state="no_evidence"
        elif Fraction(len(unknown),size)>p["max_undetermined"]:
            state="unclean"
            clean.clear()
        else:
            state="complete"
            if Fraction(len(errors),effective)>p["max_error"] or drift>p["max_drift"]:
                rate=min(p["max_rate"],max(rate,p["raise_to"]))
                action="raise"
                clean.clear()
            else:
                clean.append((len(errors),effective))
                clean=clean[-p["clean_batches"]:]
                if len(clean)==p["clean_batches"]:
                    bound=upper(sum(x for x,_ in clean),sum(y for _,y in clean))
                    lower=max(p["min_rate"],p["lower_to"])
                    if bound<=p["max_error"] and lower<rate:
                        action="lower"
                        rate=lower
                        clean.clear()
        output.append(dict(random=[i+1 for i in sample_ids],n=size,effective=effective,state=state,action=action,to=str(Fraction(rate)),
                           upper=bound,drift=str(drift)))
    return output


def audit(doc):
    results={}
    for k in ("large","small","pending","empty"):
        reports=audit_series(doc["policy"],doc["baseline"],doc[k])
        results[k]=reports if len(reports)>1 else reports[0]
    big,small=results["large"],results["small"]
    equal([r["n"] for r in big],[40,40,40,20,40],"audit.large.n")
    equal([r["action"] for r in big],["hold","hold","lower","raise","hold"],"audit.large.action")
    need(sum(r["effective"] for r in big[:3])==120 and sum(r["effective"] for r in small)==30 and
         abs(big[2]["upper"]-Decimal(".031"))<Decimal(".001") and
         abs(small[2]["upper"]-Decimal(".114"))<Decimal(".001") and
         big[3]["drift"]=="3/10" and small[2]["action"]=="hold","audit","Wilson and drift")
    return results


def probability(nh,Nh,n,N):
    for count in (nh,Nh,n,N):
        integer(count,"sample.count")
    need(0<=nh<=Nh<=N and 0<=n<=N and Nh>0,"sample","frame")
    return 1-Fraction(Nh-nh,Nh)*Fraction(N-n,N)


def groups(doc):
    excluded=set(doc["prior"])
    accounts=doc["accounts"]
    while True:
        connected={k for k in accounts if any(accounts[k]==accounts[x] or doc["translations"].get(k)==x
                     or doc["translations"].get(x)==k for x in excluded)}
        if connected<=excluded:
            break
        excluded.update(connected)
    frame=sorted(set(accounts)-excluded)
    members=defaultdict(list)
    overlaps={}
    for k in frame:
        ids=[s["id"] for s in doc["strata"] if k in s["members"]]
        members[ids[0] if ids else "other"].append(k)
        if len(ids)>1:
            overlaps[k]=ids[1:]
    return frame,members,overlaps,sorted(excluded)


def public_projection(public):
    fields={"names","counts","role","items_seal"}
    need(set(public)==fields and public["role"]=="check" and
         re.fullmatch("[0-9a-f]{64}",public["items_seal"]),"sample.json.public","§0.4 sealed projection")


def sample(doc):
    frame,members,overlaps,excluded=groups(doc)
    strata=doc["strata"]
    random_n=doc["random_n"]
    pi={k:probability(s["n"],len(members[s["id"]]),random_n,len(frame))
        for s in strata for k in members[s["id"]]}
    need(set(pi)==set(frame) and frame,"sample.pi","coverage")
    for i,public in enumerate([None]+doc["public"]):
        seed=doc["seed"]+i
        random={frame[j] for j in perm(len(frame),seed,0)[:random_n]}
        stratified=set()
        for h,s in enumerate(strata,1):
            values=members[s["id"]]
            stratified.update(values[j] for j in perm(len(values),seed,h)[:s["n"]])
        union=stratified|random
        if public is None:
            selected=sorted(union)
            both=sorted(stratified&random)
        else:
            public_projection(public)
            salt=digest(("fixture salt "+str(i)).encode())
            keys=",".join(f"held-{i}-{k}" for k in sorted(union))
            seal=digest((salt+":"+keys).encode())
            need(public["items_seal"]==seal,"sample.json.public.items_seal","salted draw")
    total=sum(1/pi[k] for k in selected)
    estimate=sum(int(k in doc["errors"])/pi[k] for k in selected)/total
    need(pi["a"]==Fraction(2,3) and pi["d"]==Fraction(3,4) and estimate==Fraction(35,53),
         "sample.main.pi","hand-weighted ratio")
    missing=[s["id"] for s,n in zip(strata,doc["zero"]) if not probability(n,len(members[s["id"]]),0,len(frame))]
    zero_prob={s["id"]:probability(n,len(members[s["id"]]),random_n,len(frame))
               for s,n in zip(strata,doc["zero"]) if n==0}
    need(len(zero_prob)==1 and missing==list(zero_prob),"sample.zero","one unsampled stratum")
    return dict(main=dict(pi={k:str(v) for k,v in pi.items()},selected=selected,both=both,
                          estimate=str(estimate),overlap=overlaps),zero=dict(estimable=not missing,missing=missing,with_random=str(zero_prob[missing[0]])),
                purpose=dict(estimable=not bool(doc["purposive"])),excluded=excluded,protected=len(doc["public"]))


def event_line(a,seq,definitions):
    """Expand a synthetic window action to a single §0.6 dataset event."""
    version=a["definition"]
    need(1<=version<=len(definitions),"journal.definition","existing version")
    definition=definitions[version-1]
    ref=dict(study=dict(id="p11",synthetic=True),kind="definition",id="tone",version=version,
             sha256=digest(canonical(definition)))
    def child(action):
        kind=action["type"]
        item=action["item"]
        body=dict(definition=ref)
        if kind=="judged":
            label=action["label"]
            need(label in {x["id"] for x in definition["labels"]},"journal.label","definition")
            span=dict(span=[0,len(action["quote"])],quote=action["quote"])
            roles=dict(speaker="author",reporter="author",target="app",behaviour="review",stance=label)
            claim=dict(label=label,count=1,roles=roles,spans=[span])
            body.update(labels=[claim],reason="原句",undetermined_reason=None,reason_code="text",evidence=[span])
        elif kind=="returned":
            body.update(reason="重判")
        else:
            need(kind=="seen","journal.type","operation")
            body=dict(suggestion="suggest-"+item)
        return dict(item=item,type=kind,prev=action.get("prev",0),body=body)
    common=dict(seq=seq,set=None,request_id=a["request_id"],at=a["at"],by="researcher")
    if a["type"]=="batch":
        return dict(common,type="batch",events=[child(v) for v in a["items"]])
    return dict(common,**child(a))


def fold(attempts,text,definitions):
    saved={}
    states={}
    seen=set()
    conflicts=torn=0
    previous=None
    for a in attempts:
        stamp=utc(a["at"],"journal.at")
        need(previous is None or stamp>=previous,"journal.at","order")
        previous=stamp
        request=a["request_id"]
        if request in saved:
            need(saved[request]==a,"journal.request_id","retry differs")
            continue
        definition=integer(a["definition"],"journal.definition")
        if a["type"]=="seen":
            need((a["item"],definition) in states,"journal.seen","judge first")
            event_line(a,len(saved)+1,definitions)
            seen.add(a["item"])
        else:
            changes=a["items"] if a["type"]=="batch" else [a]
            need(changes and len({v["item"] for v in changes})==len(changes),"journal.batch","unique keys")
            for v in changes:
                need(v["by"]=="researcher" and v["item"] in text and v["quote"]==text[v["item"]],
                     "journal.by/quote","evidence")
            if any(states.get((v["item"],definition),(0,None))[0]!=v["prev"] for v in changes):
                conflicts+=1
                continue
            # A batch is a single newline-delimited commit. A torn append never
            # changes any key, even when a complete child fits in the first half.
            line=canonical(event_line(a,len(saved)+1,definitions))+b"\n"
            if a.get("delivery")=="torn":
                line=line[:len(line)//2]
            if not line.endswith(b"\n"):
                torn+=1
                continue
            record=decode(line,"journal.line")
            for v in record.get("events",[record]):
                value=v["body"]["labels"][0]["label"] if v["type"]=="judged" else None
                states[v["item"],v["body"]["definition"]["version"]]=(record["seq"],value)
        saved[request]=a
    active={k for (k,v),(_,label) in states.items() if label is not None}
    return states,dict(conflicts=conflicts,torn=torn,persisted=len(saved),remaining=len(text)-len(active),
                       seen=sorted(seen),recovered=sorted(active))


def journal(doc):
    states,result=fold(doc["attempts"],doc["text"],doc["definitions"])
    examples={e["record"] for e in doc["definitions"][doc["revision"]-1]["examples"]}
    conflict=[]
    counts={"used":Counter(correct=0,n=0),"unused":Counter(correct=0,n=0)}
    for s in doc["suggestions"]:
        k=s["item"]
        key=(k,doc["revision"]-1)
        need(key in states and complete_token(doc["text"][k],s["quote"]),"journal.suggestions.quote","evidence")
        matches=states[key][1]==s["label"]
        if not matches and number(s["confidence"],k)>=number(doc["threshold"],"threshold"):
            conflict.append(k)
        counts["used" if k in examples else "unused"].update(correct=int(matches),n=1)
    return dict(result,conflict=conflict,**{k:dict(v) for k,v in counts.items()})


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
        h=doc["history"][k][:doc["used"][k]+1]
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
    return data


def derive(data):
    for name in TABLE:
        validate(name,data[name+".json"])
    for name,rows in RAW_ROWS.items():
        path=name+".csv"
        header="id text date quantity".split()
        walk(data[path],[dict(zip(header,r)) for r in rows],path,True)
        walk(data[path],[dict(zip(header,r)) for r in rows],path,False)
    ans=dict(synthetic=True,raw=raw(data["raw.json"],data))
    for fn,name in ((t02,"labels"),(t03,"bounds"),(windows,"windows"),(rules,"rules"),
                    (audit,"audit"),(sample,"sample"),(journal,"journal")):
        ans[fn.__name__]=fn(data[name+".json"])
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
