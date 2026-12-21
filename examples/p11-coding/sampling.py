"""Synthetic P11 sampling, seals and audit derivation."""
from collections import defaultdict
from decimal import Decimal
from fractions import Fraction
import math
import re
from contracts import canonical, digest, need, integer, number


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


def high_risk(batch,limit,judgments):
    need(integer(limit,"audit.json.policy.high_risk")>=0,"audit.json.policy.high_risk","nonnegative")
    pool=[]
    used=set()
    order={"near":1,"low_confidence":2,"rare":3}
    for row in batch["candidates"]:
        need(isinstance(row,dict),"audit.json.candidates","candidate")
        item=integer(row["item"],"audit.json.candidates.item")
        need(1<=item<=batch["applied"] and item not in used,"audit.json.candidates.item","unique applied")
        used.add(item)
        fields={k:row[k] for k in ("item","by","reason")}
        if row["by"]=="assistant":
            review=row.get("review")
            if review is None:
                continue
            need(review["by"]=="researcher","audit.json.candidates.review.by","researcher")
            need(review["candidate_sha256"]==digest(canonical(fields)),
                 "audit.json.candidates.review.candidate_sha256","fixed candidate")
            need(review["decision"] in ("accept","reject"),"audit.json.candidates.review.decision","enum")
            if review["decision"]=="reject":
                continue
            priority=0
        else:
            need(row["by"]=="core" and row["reason"] in order,"audit.json.candidates.by/reason","core risk")
            priority=order[row["reason"]]
        pool.append((priority,dict(fields,judgment=judgments.get(item))))
    return [row for _,row in sorted(pool,key=lambda r:r[0])[:limit]]


def audit_series(policy,baseline,batches):
    p={k:number(v,"audit."+k) if isinstance(v,str) else v for k,v in policy.items()}
    rate=p["rate"]
    clean=[]
    output=[]
    high=p["high_risk"]["base"]
    for b in batches:
        count=b["applied"]
        need(0<=b["english"]<=count,"audit.json.english","population")
        size=min(count,max(p["min_n"],math.ceil(rate*count)))
        sample_ids=perm(count,b["seed"],0)[:size]
        random=[x+1 for x in sample_ids]
        positions={}
        for judgment in b["judgments"]:
            need(isinstance(judgment,dict),"audit.json.judgments","measurement")
            pos=integer(judgment["position"],"audit.json.judgments.position")
            need(1<=pos<=size,"audit.json.judgments.position","not selected")
            need(pos not in positions,"audit.json.judgments.position","duplicate or contradictory")
            outcome=judgment["outcome"]
            need(outcome in ("correct","error","unknown"),"audit.json.judgments.outcome","enum")
            positions[pos]=outcome
        errors=[i for i,v in positions.items() if v=="error"]
        unknown=[i for i,v in positions.items() if v=="unknown"]
        waiting=set(range(1,size+1))-positions.keys()
        links=[f"{b['seed']}#{i}" if i in positions else None for i in range(1,size+1)]
        risk=high_risk(b,high,dict(zip(random,links)))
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
                high=p["high_risk"]["on_raise"]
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
        output.append(dict(random=random,random_judgments=links,high_risk=risk,n=size,effective=effective,state=state,action=action,to=str(Fraction(rate)),
                           upper=bound,drift=str(drift)))
    return output


def audit(doc):
    results={}
    for k in ("large","small","pending","empty"):
        need(doc[k],"audit.json."+k,"nonempty batch series")
        reports=audit_series(doc["policy"],doc["baseline"],doc[k])
        results[k]=reports if len(reports)>1 else reports[0]
    big,small=results["large"],results["small"]
    need(len(big)==5 and len(small)==3 and big[2]["upper"] is not None and small[2]["upper"] is not None,
         "audit.json.large/small","three complete batches")
    need([r["n"] for r in big]==[40,40,40,20,40],"audit.json.large.n","batch sizes")
    need([r["action"] for r in big]==["hold","hold","lower","raise","hold"],"audit.json.large.action","policy")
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
    need(excluded<=accounts.keys(),"sample.json.prior","frame references")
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


def public_sample(doc):
    need(set(doc)==set("synthetic accounts prior translations strata seed random_n errors purposive zero public".split()),
         "sample.json","public fields")
    frame,members,_,_=groups(doc)
    need(set(doc["purposive"])<=set(frame) and len(doc["zero"])==len(doc["strata"]),
         "sample.json.purposive/zero","frame and strata")
    names=[s["id"] for s in doc["strata"]]
    counts=[integer(s["n"],"sample.json.strata.n") for s in doc["strata"]]
    need(names and len(names)==len(set(names)) and frame and
         all(0<=n<=len(members[key]) for n,key in zip(counts,names)),"sample.json.strata","frame")
    need(doc["public"],"sample.json.public","nonempty")
    for row in doc["public"]:
        public_projection(row)
        need(row["names"]==names and row["counts"]==counts and all(type(n) is int for n in row["counts"]),
             "sample.json.public.names/counts","frame allocation")


def draw(doc,seed):
    frame,members,_,_=groups(doc)
    random={frame[j] for j in perm(len(frame),seed,0)[:doc["random_n"]]}
    strata=set()
    for h,s in enumerate(doc["strata"],1):
        values=members[s["id"]]
        strata.update(values[j] for j in perm(len(values),seed,h)[:s["n"]])
    return sorted(strata|random),sorted(strata&random)


def verify_draws(doc,private):
    path="protected/draws.json"
    need(set(private)=={"synthetic","draws"} and private["synthetic"] is True and
         len(private["draws"])==len(doc["public"]),path,"one per projection")
    numbers=set()
    strings=set()
    def visit(x):
        if type(x) is int:
            numbers.add(x)
        elif isinstance(x,str):
            strings.add(x)
        elif isinstance(x,dict):
            strings.update(x)
            for val in x.values():
                visit(val)
        elif isinstance(x,list):
            for val in x:
                visit(val)
    visit(doc)
    for i in range(len(doc["public"])+1):
        strings.update((str(i),f"fixture salt {i}"))
    salts=strings|{digest(t.encode()) for t in strings}
    seeds=set()
    for i,(public,row) in enumerate(zip(doc["public"],private["draws"]),1):
        need(set(row)=={"seed","salt","items","excluded"},path,"fields")
        seed=integer(row["seed"],path+".seed")
        salt=row["salt"]
        need(0<=seed<2**64 and seed not in seeds and all(abs(seed-n)>1000 for n in numbers),
             path+".seed","independent uint64")
        need(isinstance(salt,str) and re.fullmatch("[a-f0-9]{64}",salt) and salt not in salts,
             path+".salt","independent 32 bytes")
        seeds.add(seed)
        salts.add(salt)
        items=[f"held-{i}-{k}" for k in draw(doc,seed)[0]]
        need(row["items"]==items,path+".items","reopened membership")
        need(row["excluded"]==groups(doc)[3],path+".excluded","frame")
        need(public["items_seal"]==digest((salt+":"+",".join(items)).encode()),
             "sample.json.public.items_seal","reopened content")


def sample(doc):
    frame,members,overlaps,excluded=groups(doc)
    strata=doc["strata"]
    random_n=doc["random_n"]
    pi={k:probability(s["n"],len(members[s["id"]]),random_n,len(frame))
        for s in strata for k in members[s["id"]]}
    need(len(doc["zero"])==len(strata),"sample.json.zero","strata")
    need(set(pi)==set(frame) and frame,"sample.pi","coverage")
    public_sample(doc)
    selected,both=draw(doc,integer(doc["seed"],"sample.json.seed"))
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
