"""Independent synthetic P14 oracle. No generator, test or product outputs as inputs."""
import argparse
from collections import Counter
from datetime import datetime, timedelta, timezone
from decimal import Decimal
from hashlib import sha256
from itertools import combinations
import json
from pathlib import Path
import re
import sys

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
from records import resolve, check_refs


def need(condition, rule):
    if not condition:
        raise ValueError(rule)


def parse(raw):
    def unique(pairs):
        obj = dict(pairs)
        need(len(obj)==len(pairs),"duplicate JSON key")
        return obj
    def invalid(x):
        raise ValueError("non-finite "+x)
    return json.loads(raw,object_pairs_hook=unique,parse_float=Decimal,parse_constant=invalid)


def read(path):
    try:
        return parse(path.read_bytes())
    except (ValueError,OSError) as exc:
        raise ValueError(path.name+" "+str(exc)) from exc


def canonical(x):
    return json.dumps(x,sort_keys=True,separators=(",",":"),ensure_ascii=False).encode()


def digest(x):
    return sha256(canonical(x)).hexdigest()


def integer(x):
    need(type(x) is int and x>=0,"nonnegative integer")
    return x


from functools import lru_cache


@lru_cache(maxsize=512)
def utc(s):
    need(isinstance(s,str) and re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z",s),
         "UTC time")
    return datetime.strptime(s,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


def compare(a,b,path):
    need(type(a) is type(b),path+" type")
    if isinstance(a,dict):
        need(a.keys()==b.keys(),path+" keys "+str(a.keys() ^ b.keys()))
        for k in a:
            compare(a[k],b[k],path+"."+k)
    elif isinstance(a,list):
        need(len(a)==len(b),path+" length")
        for i,(x,y) in enumerate(zip(a,b)):
            compare(x,y,path+"."+str(i))
    else:
        need(a==b,path+" derived value "+repr(a)+" differs from "+repr(b))


def pcg(seed,j,n):
    """Go math/rand/v2 PCG DXSM followed by Uint64N (64-bit)."""
    m = 1<<64
    need(0<n<=m-1 and 0<=seed<m and 0<=j<m,"PCG bounds")
    state = seed*m+j
    while True:
        state = (state*(2549297995355413924*m+4865540595714422341)
                 +6364136223846793005*m+1442695040888963407) % (m*m)
        hi,lo = divmod(state,m)
        hi = ((hi ^ (hi>>32))*0xda942042e4dd58b5) % m
        x = (hi ^ (hi>>48))*(lo|1) % m
        if n & (n-1)==0:
            return x & (n-1)
        value,remainder = divmod(n*x,m)
        if remainder>=m%n:
            return value


def compare_results(pairs,tolerance):
    need(pairs and re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:e-?[0-9]+)?",tolerance),
         "targets or tolerance")
    states = []
    for before,after in pairs:
        if before is None or after is None:
            states.append("missing")
        elif abs(Decimal(before)-Decimal(after))>Decimal(tolerance):
            states.append("different")
        else:
            states.append("same")
    return "changed" if "different" in states else "unchanged" if set(states)=={"same"} else "not_run"


def budget(total,quotas,locked,dropped):
    need(quotas and len(locked)==len(set(locked)) and len(dropped)==len(set(dropped)),"shares unique")
    if set(locked).intersection(dropped):
        return "locked"
    return "excess" if len(locked)+sum(map(integer,quotas))>integer(total) else "saved"


def allocate(total,shares):
    integer(total)
    need(shares and sum(map(integer,shares))>0,"shares")
    qr = [divmod(total*w,sum(shares)) for w in shares]
    counts = [q for q,r in qr]
    for i in sorted(range(len(shares)),key=lambda i:-qr[i][1])[:total-sum(counts)]:
        counts[i]+=1
    return counts


def combination_key(values):
    need(isinstance(values,dict) and values,"combination dimensions")
    return canonical([[key,values[key]] for key in sorted(values,key=lambda v:v.encode())])


def draw(counts,seed,uniform=False,start=0,limit=None,coordinates=None):
    need(0<len(counts)<=2**20,"too_many_candidates or empty")
    keys = {name:combination_key(coordinates[name] if coordinates is not None else {"decision":name})
            for name in counts}
    need(len(set(keys.values()))==len(counts),"duplicate combination")
    pool = sorted(counts,key=keys.get)
    rows = []
    for j in range(start,start+min(len(pool),len(pool) if limit is None else limit)):
        weights = []
        for name in pool:
            if uniform:
                weights.append(1)
            else:
                nums = counts[name]
                d = len(nums)
                need(d>0,"dimensions")
                weights.append(max(1,(d<<32)//(d+sum(map(integer,nums)))))
        r = pcg(seed,j,sum(weights))
        cumulative = 0
        for i,w in enumerate(weights):
            cumulative+=w
            if r<cumulative:
                rows.append(dict(candidates=pool[:], candidates_sha256=digest([parse(keys[x]) for x in pool]), weights=weights,
                                 seed=seed,j=j,r=r,combination=pool.pop(i)))
                break
    return rows


def target(results,attempts,missing,threshold=None):
    if not results:
        for a in ("running","awaiting","failed","cancelled"):
            if a in attempts:
                return a
        return "insufficient_data" if missing else "untried"
    if len({r[0] for r in results})>1:
        return "not_comparable"
    positive = negative = support = oppose = False
    for _,lo,hi in results:
        need(lo<=hi,"interval")
        positive |= lo>0
        negative |= hi<0
        if threshold is not None:
            support |= lo>=threshold
            oppose |= hi<=-threshold or lo==hi==0
    if support and oppose or positive and negative:
        return "conflicting"
    return "supported" if support else "not_supported" if oppose else "unresolved"


def mix(seq):
    need(seq,"states empty")
    return seq[0] if len(set(seq))==1 else "mixed"


def atlas(d):
    states = []
    for i,row in enumerate(d["targets"]):
        path = "targets."+str(i)
        limit = row["threshold"]
        need(limit is None or integer(limit)>0,path+" threshold")
        need(set(row["attempts"])<={"running","awaiting","failed","cancelled"} and
             set(row["missing"])<={"user","time","measurement"},path+" attempts missing")
        need(all(isinstance(r,list) and len(r)==3 for r in row["results"]),path+" results shape")
        for est,lo,hi in row["results"]:
            need(all(type(n) is int for n in (est,lo,hi)) and lo<=hi,path+" results interval")
        states.append(target(**row))
    groups = d["combinations"]
    need(all(len(r)==len(set(r)) and r and all(re.fullmatch(r"r[1-9][0-9]*",k) for k in r)
             for r in d["batches"]),"batches record keys")
    need(len(d["review"])==2 and all(r.split(":")[-1] in ("duplicate","different") for r in d["review"]),
         "review decision")
    need(d["mapping"],"mapping")
    need(groups and all(g and len(set(g))==len(g) and all(integer(j)<len(states) for j in g)
                        for g in groups),"combinations target")
    all_cells = [j for cell in d["cells"] for j in cell]
    need(all(d["cells"]) and sorted(all_cells)==list(range(len(groups))),"cells missing or duplicate combination")
    status,partial = [],[]
    full = total = 0
    for i,group in enumerate(groups):
        if i in d["forbidden"]+d["excluded"]:
            status.append("not_applicable")
            continue
        total+=1
        if i in d["locked"]:
            status.append("protected")
            continue
        status.append(mix([states[j] for j in group]))
        n = sum(bool(d["targets"][j]["results"]) for j in group)
        if n==len(group):
            full+=1
        elif n:
            partial.append([n,len(group)])
    cells = []
    for group in d["cells"]:
        visible = [status[j] for j in group if status[j]!="not_applicable"]
        cells.append(mix(visible) if visible else "not_applicable")
    setting = d["setting"]
    need(set(setting["input"])==set(setting["sample"]) and setting["script"]=="estimate.py" and
         setting["command"]=="indicator" and all(v in (0,1) for v in setting["input"].values()),"setting sample")
    specs = [digest([dict(setting,**d.get("variants",{}).get(str(i),{})),integer(seed)])
             for i,seed in enumerate(d["seeds"])]
    settings = {digest(dict(setting,**d.get("variants",{}).get(str(i),{}))) for i in range(len(specs))}
    for targets in d["mapping"].values():
        need(len(set(targets))==len(targets) and all(integer(i)<len(cells) for i in targets),"mapping cells")
        need(set.intersection(*[{states[t] for j in d["cells"][i] for t in groups[j]} for i in targets]),
             "mapping incomparable evidence")
    need(len(d["platforms"])>=2 and all(row and len(row)==len(set(row)) for row in d["platforms"]),"platforms members")
    a,b = map(set,d["platforms"][:2])
    records = []
    crossings = []
    for i,batch in enumerate(d["batches"],1):
        before = len(records)
        records.extend(batch)
        if before<d["minimum"]<=len(records):
            crossings.append((i,records[d["minimum"]-1]))
    history = [(utc(t),x) for t,x in d["history"]]
    need(len(d["selected"])==2 and all(i<len(history) for i in d["selected"]),"selected history")
    start,end = (history[i][0] for i in d["selected"])
    selected = [x for t,x in history if start<=t<=end]
    saved = parse(canonical(d["saved"]))
    need(len(saved)==len(d["map_entries"])==2,"map_entries pair")
    need(set(d["policies"])<={"include","ask"} and set(d["incoming"])<={s["group"] for s in saved},
         "policies incoming")
    first,second = saved
    session=d["session"]
    need(all(len(session[k])==2 for k in ("runs","main","versions")),"session versions pair")
    need(saved==session["reopened"],"session.reopened saved settings")
    opened=session["reopened"][0]
    need(session["source"]==d["presets"][0][0] and session["legend"]==opened["size"],"session.legend source")
    need(session["versions"][1]==session["versions"][0]+1 and session["runs"][0]==session["runs"][1],
         "session.versions drag without execution")
    first["layers"].extend(second["layers"])
    need(len(d["review"])==2 and d["review"][0].startswith("assistant:") and
         d["review"][1].startswith("researcher:"),"review actor")
    need(d["dispute"]==[] or set(d["dispute"])<={"platform","measurement","sample"},"dispute type")
    need(all(all(t in ("cleaning","sample","mechanism","moderator","model","test") for t in row)
             for row in d["presets"]),"presets dimensions")
    need(all(a[0]<b[0] for a,b in zip(history,history[1:])),"history time")
    labels = [("trial","untried"),("reviewed","pending"),("disputed","unknown"),
              ("mainline","branch"),("confirmed","unverified")]
    entries = [entry for actor,entry in d["map_entries"]]
    def property_of(t):
        if not t["results"]:
            return None
        _,lo,hi=t["results"][0]
        if lo<=0<=hi:
            return "contains_zero"
        if t["threshold"] is None:
            return "unregistered"
        return "below" if max(abs(lo),abs(hi))<t["threshold"] else "reached"
    threshold_gaps=[]
    for row in d["targets"]:
        if row["threshold"] is not None and row["results"]:
            threshold_gaps.append([lo-row["threshold"] for _,lo,hi in row["results"]])
    return dict(no_threshold_zero_distance=[min(abs(lo),abs(hi)) if lo*hi>0 else 0
                                             for t in d["targets"] if t["threshold"] is None
                                             for _,lo,hi in t["results"]],
                negative_gaps=[[hi+row["threshold"] for _,lo,hi in row["results"]]
                               for row in d["targets"] if row["threshold"] is not None and row["results"]],
                partial_states=[[states[t] for t in group] for group in groups if len(group)>1],
                sample_positive=sum(setting["input"].values()),threshold_gaps=threshold_gaps,registered=sum(t["threshold"] is not None for t in d["targets"]),
                mapped_cells=sum(len(set(x)) for x in d["mapping"].values()),
                all_platforms=len(set().union(*map(set,d["platforms"]))),
                excluded_incoming=len(d["incoming"])-d["incoming"].count(opened["group"]),
                seed_only=sum(x!=specs[0] for x in specs),snapshot_revoked=d["snapshot"]==[True,False],
                intervals=[property_of(t) for t in d["targets"]],
                combination_states=status,
                states=states,cell=cells,partial=partial[0] if partial else [],coverage=[full,total],
                progress=None if "protected" in cells else total,repeat=[len(specs),len(settings),len(set(specs))-1],
                overlap="%d/%d"%(len(a&b),len(a)),threshold_round=crossings[0][0] if crossings else None,
                mapped=len({k for k,vs in d["mapping"].items() for v in vs}),
                moderator=d["moderator"] or "none",disputed=bool(d["dispute"]),
                previous=d["review"][0].split(":")[1]!=d["review"][-1].split(":")[1],
                judgments=[v.split(":")[1] for v in d["review"]],raw=crossings[0][1] if crossings else None,presets=len(d["presets"]),
                saved=[d["presets"][0][0],opened["y"],opened["group"],opened["color"],opened["size"]],
                included=d["incoming"].count(opened["group"]),snapshot="visible" if all(d["snapshot"]) else "restricted",
                dynamic=["included" if mode=="include" else "pending" for mode in d["policies"]],
                layers=[names[not value] for names,value in zip(labels,d["layers"])],
                isolated=second==d["saved"][1] and first!=opened, hidden="protected" in cells,
                entries=entries[0]==entries[1] and [a for a,e in d["map_entries"]]==["manual","assistant"],
                takeover=session["control"]==["assistant","researcher"] and session["main"][0]==session["main"][1],
                unchanged=d["presets"]==session["before"] and d["presets"][0][1]!=opened["y"],at_one=[x for t,x in history if t<=start],
                changes=selected,resume=session["bookmark"]==d["selected"] and session["branch"]==session["resumed"])


def occupancy(actions,limit):
    spent = 0
    pending = {}
    done = set()
    counts = Counter()
    states = []
    for slot,action in actions:
        if action=="begin":
            if slot in pending or slot in done:
                states.append("occupied")
            elif spent>=limit:
                states.append("exploration_budget")
            else:
                counts[slot]+=1
                spent+=1
                pending[slot]=counts[slot]
                states.append(counts[slot])
        elif action=="reuse":
            need(slot not in pending,"reuse active")
            done.add(slot)
        else:
            need(slot in pending and action in ("done","failed","void"),"attempt predecessor")
            del pending[slot]
            if action=="done":
                done.add(slot)
            if action=="void":
                spent-=1
    return states


def explore(d):
    pool = ["".join(p) for p in combinations(d["dimensions"],2)]
    need(budget(d["budget"],d["quotas"],[],[])=="saved","quotas")
    need(budget(d["budget"],d["excess"],[],[])=="excess","excess accepted")
    need(budget(d["budget"],[0],pool[:d["required"]],[])=="excess","required accepted")
    quotas = allocate(d["budget"],d["quotas"])
    # Required and dropped controls are part of an expanded frame, independent of V93.
    frame = set(pool+d["locked"]+d["dropped"])
    eligible = frame-set(d["locked"]+d["dropped"])
    first = d["first"]
    need(len(first)==quotas[0] and set(first)<=eligible,"first eligible")
    discovery = d["discovery"]
    need(discovery["after"] in first,"discovery after first batch")
    free = draw(dict.fromkeys(eligible-set(first)),d["seed"],True,limit=quotas[-1])
    picked = [r["combination"] for r in free]
    next_pool = eligible-set(first+picked)
    order = sorted(d["planned"],key=lambda x:x!=discovery["priority"])
    adaptive = [x for x in order if x in next_pool][:quotas[1]]
    done = set(first+adaptive+picked)
    candidates = d["candidates"]
    need(candidates and len({len(v) for v in candidates.values()})==1,"candidates dimensions")
    coordinates = {name:{dim:name+dim for dim in ("cleaning","group","model")} for name in candidates}
    weighted = draw(candidates,d["seed"],coordinates=coordinates)
    class Blind(dict):
        reads = 0
        def __getitem__(self,key):
            self.reads+=1
            raise ValueError("uniform counts read")
    blind = Blind(candidates)
    uniform = draw(blind,d["seed"],True,coordinates=coordinates)
    def sequence(rows):
        return [[r["r"] for r in rows],"".join(r["combination"] for r in rows)]
    def pct(rows):
        w = rows[0]["weights"]
        need(min(w)>0 and sum(w)<2**53,"weights")
        return [100*x//sum(w) for x in w]
    same_pool=weighted[0]["candidates"]==uniform[0]["candidates"]
    old = weighted[0]["combination"]
    replacement = d["override"]
    need(replacement!=old and replacement in candidates,"override")
    cap,c1,c2 = d["caps"]
    from exploration import dispatch, evidence
    need(quotas==list(map(len,(first,adaptive,picked))),"quota counts")
    chosen=first+adaptive+picked
    need(len(set(chosen))==len(chosen) and not set(chosen)&set(d["locked"]+d["dropped"]),"locked dropped")
    need(d["discovery"]["evidence"] in ("edge","high",""),"discovery evidence")
    need(all(re.fullmatch("[a-z]{2}",k) for k in d["locked"]+d["dropped"]),"locked dropped key")
    need(len(d["why"])==len(first) and all(row and len(set(row))==len(row) and set(row)<={"literature","offset","weak"}
         for row in d["why"]),"first.why")
    need(set().union(*d["why"])=={"literature","offset","weak"},"first.why missing reason")
    need(d["resources"]["runs"]==d["budget"],"resources.runs")
    ledger=dispatch(d,chosen+[replacement])
    actual=ledger["done"].pop(len(chosen),None)
    finished=list(ledger["done"].values())
    done=set(finished)
    need(not done or discovery["after"] in done,"discovery.after completed")
    history=[d["review"]["plan"],adaptive if ledger["plan_version"]==2 else d["review"]["plan"]]
    caplog=dispatch(d,chosen,d["caps_actions"],
                    dict(d["resources"],cost=cap))
    need([c1,c2]==[r["cost"] for r in d["caps_actions"]],"caps reservation")
    out=dict(multiple_reasons=sum(len(row)>1 for row in d["why"]),
                withheld=len(frame-eligible),n=len(pool),allocation=quotas,first=[x for x in finished if x in first],changed=history[0]!=history[1],
                adaptive=[x for x in finished if x in adaptive],
                order=dict(planned=chosen,dispatched=ledger["sent"],completed=finished),freedom=picked[0] if picked[0] in done else None,counts=[len(done),len(set(pool)-done)],
                branch=bool(discovery["evidence"] and picked[0] in done),retained=history[0]==d["planned"] and history[0]!=history[1],
                weights=weighted[0]["weights"],percent=pct(weighted),uniform=pct(uniform),
                pool=same_pool,
                draws=sequence(weighted),equal=sequence(uniform),override=[old,replacement,actual],
                ten=100//(len(pool)-len(first)-len(adaptive)),reads=blind.reads,
                excess=max(0,sum(d["excess"])-d["budget"]), required=max(0,d["required"]-d["budget"]),
                locked=not eligible.intersection(d["locked"]) and
                budget(d["budget"],[0],d["locked"],d["locked"])=="locked",
                dropped=not eligible.intersection(d["dropped"]),
                cost=caplog["results"][-1],unknown=cap-c1,
                remaining=ledger["override_balance"],reserved_minutes=caplog["spent"][2],
                registrations=ledger["registrations"],spent=ledger["spent"],available=ledger["available"],dispatch=ledger["results"],
                stopped=ledger["results"][-1] if ledger["results"] else None,
                attempts=occupancy(d["retry"],d["budget"]),report=all(d["report"]) and len(d["report"])==2,
                **evidence(d))
    need(out["pool"],"V95 pool identity")
    return out


def grants_for(*args,**kwargs):
    from sharing import decide
    return decide(*args,**kwargs)


def local_copy(kind,edit,revoke,source=None,revision=None,probe=None):
    # Inputs here are operation descriptors, not fabricated P11 or P01 records.
    local,fields,check,stop = {
        "definition":("definition:parent",{"all"},"encode","no_auto"),
        "ruleset":("ruleset",{"scope","conditions","labels"},"apply","no_run"),
        "measure":("scale",{"language","score","items"},"units_language","no_measure"),
        "judgment_event":("borrowed_case",{"judgment"},"separate","disabled"),
        "script":("script_copy",{"content"},"preview","no_proposal"),
        "claim":("borrowed_claim",{"note"},"annotate","restricted")}[kind]
    if not set(edit.split())<=fields:
        return dict(edit="rejected")
    need(source and revision and probe,kind+" missing source, revision or check set")
    original = canonical(source)
    copy = parse(original)
    history = [canonical(copy)]
    if kind=="definition":
        ref = dict(study="乙",kind=kind,id=kind,version=1,sha256=digest(source))
        copy["parent"]=ref
        need(copy["parent"]["sha256"]==digest(source),"definition parent")
    if kind in ("judgment_event","claim"):
        forbidden = set(revision)&set(source)
        need(not forbidden and set(revision)==fields,kind+" read only")
        annotation = parse(canonical(revision))
        need(annotation and canonical(copy)==original,kind+" immutable original")
    else:
        need(set(revision)==fields or "all" in fields,kind+" revision fields")
        copy.update(revision)
        if kind=="measure":
            need(copy["language"]!=source["language"] and copy["units"]==source["units"]
                 and len(copy["items"])==len(copy["score"]),"scale unit and language")
        if kind in ("definition","ruleset"):
            field = "include" if kind=="definition" else "conditions"
            before = [source[field] in value for value in probe]
            after = [copy[field] in value for value in probe]
            need(before!=after and any(after) and not all(after),kind+" local check")
        if kind=="script":
            need(copy["path"]==source["path"] and copy.get("content"),"script_copy preview")
    history.append(canonical(copy))
    return dict(copy=[local,canonical(source)==original],edit=check,
                stop=[stop if revoke=="stop" else "keep",history[0]==original and len(history)>1])


def recover(events):
    from sharing import recovery
    state,_,_,dispatch=recovery(events)
    return dispatch if "dispatch" in events else state


def share(d):
    from sharing import derive
    return derive(d)


def align(a,b):
    table = [[[] for _ in range(len(b)+1)] for _ in range(len(a)+1)]
    for i,x in enumerate(a,1):
        for j,y in enumerate(b,1):
            table[i][j] = (table[i-1][j-1]+[x] if x==y else
                           max(table[i-1][j],table[i][j-1],key=len))
    return table[-1][-1]


def divergence(*args,**kwargs):
    from replay import divergence as compare_paths
    return compare_paths(*args,**kwargs)


def release(events):
    judged = forecast = False
    for e in events:
        if e=="judge":
            judged=True
        if e=="forecast":
            forecast=True
        if e in ("execute","release","receive"):
            if not judged or not forecast and e!="receive":
                return False
            judged = forecast = False
    return True


def retro(d):
    from replay import fold,context,fixed,paths
    start,now = utc(d["cut"]),utc(d["end"])
    need(all(len(row)==5 for row in d["sources"].values()),"sources row")
    for log in d["heads"]:
        seq=sorted(r[1] for r in d["sources"].values() if r[0]==log)
        need(seq==list(range(1,len(seq)+1)),"sources."+log+" sequence")
    need(d["sources"]["summary"][4]==[d["materials"]["comment"]],"sources.summary comment dependency")
    need(all(row[0] in d["heads"] for row in d["sources"].values()),"sources log")
    need(all(len(row)==3 for row in d["forecasts"]),"forecasts row")
    need(len(d["expensive"])==4 and all(integer(v)>0 for v in d["expensive"][:2]),"expensive budget")
    need(len(d["sample_keys"])==2 and len(d["methods"])==len(d["models"])==len(d["versions"])==2
         and all(len(row)==2 for row in d["models"]+d["methods"]+d["versions"]),"methods models versions pairs")
    need(all(len(r)==4 and (r[2] or not r[3]) and type(r[1]) is int and r[1]>0
             for r in d["papers"]),"papers version availability")
    need(len({tuple(s) for s in d["sessions"]})==len(d["sessions"]),"sessions duplicate")
    need(all(len(row)==len(set(row)) and row for row in d["logs"]),"logs.seq duplicate")
    need(all(t=="draft" for t,_ in d["methods"]),"methods draft evidence")
    need(d["models"][0][0]==d["models"][1][0],"models common baseline")
    need(len(d["retained"]["main"])==2,"retained.main")
    need(all(isinstance(ref,dict) for row in d["sources"].values() for ref in row[4]),"sources parents Ref")
    need(all(row[2] is None or type(row[2]) is int for row in d["forecasts"]),"forecasts observation")
    need(all(row and set(row)<={"A","B"} and len(set(row))==len(row) for row in d["sessions"]),"sessions modes")
    need(all(k in d["paths"] for k in d["exposure"]),"exposure arm")
    need(all(utc(t) for _,t in d["versions"]),"versions at")
    need(all(len(row)==2 and row[1]==(row[0]!="hypothetical") for row in d["findings"]) and
         "hypothetical" in dict(d["findings"]),"findings evidence")
    initial=context(d,start,"then",d["heads"])
    for key,ref in d["materials"].items():
        need(key==ref["id"] and resolve(d,ref,"sources."+key)==d["sources"][key],"sources."+key+" content")
    then,_=fold(d,"then")
    current,_=fold(d,"now")
    natural,scored=fold(d,"natural")
    fixed_state=fixed(d,initial)
    need(d["expensive"][2] or d["expensive"][3]=="hypothetical","expensive authorization")
    diffs,counts,endings=paths(d)
    retained=d["retained"]
    choices={name:resolve(d,row[0]["output"],"paths."+name)["value"]
             if row[0]["output"] and row[0]["status"] in ("executed","replayed") else None
             for name,row in d["paths"].items()}
    logs = ["absent" if log==list(range(1,max(log)+1)) else "missing" for log in d["logs"]]
    before,after = d["models"]
    methods = [len(set(d["users"]))>1 and flag for text,flag in d["methods"]]
    papers = [(k,v,utc(t),read) for k,v,t,read in d["papers"] if t]
    need(len({(k,v) for k,v,t,r in papers})==len(papers) and
         all(not read or t<=start for k,v,t,read in papers),"papers version historical read")
    for k in {row[0] for row in d["papers"]}:
        versions=sorted(v for name,v,t,r in d["papers"] if name==k)
        need(versions==list(range(1,len(versions)+1)),"papers version sequence")
    early = [k for k,v,t,r in papers if t<=start]
    historical = [(k,v) for k,v,t,read in papers if t<=start]
    later = [(k,v) for k,v,t,read in papers if t>start]
    forecasts = ["unanswered" if x is None else "supported" if x>=cut else "refuted"
                 for k,cut,x in d["forecasts"]]
    origins = Counter(k for k,v in d["findings"])
    unknown_steps={arm:[step["key"] for step in path if step["status"] not in ("replayed","executed")
                        or step["output"] is None] for arm,path in d["paths"].items()}
    return dict(unknown_steps=unknown_steps,cut_pending=sum(1 for log,seq,*_ in d["sources"].values() if seq>d["heads"][log]),
                budget_left=d["expensive"][0]-d["expensive"][1],
                missing_seq=[sorted(set(range(1,max(row)+1))-set(row)) for row in d["logs"]],
                compared_until=[max(row) for row in d["logs"]],
                unread=sum(not read for k,v,t,read in papers if t<=start),
                versions_count=len(set(d["revision"])),price_ok=d["expensive"][1]<=d["expensive"][0],
                start=initial,at_one=context(d,start,"then"),late=["late" in context(d,t,"then") for t in (start,now)],
                then=then,now=current[0],natural=[[]]+natural,scored=scored,fixed=fixed_state,
                opening=release([e["op"] for e in d["now"][1:]]),
                foreign=any(d["owners"][k] not in (None,"natural") for group in natural for k in group),
                expensive="executed" if d["expensive"][2] else "awaiting_authorization",
                saved=all(e.get("judgment") for arm in ("then","now","natural") for e in d[arm]
                          if e["op"] in ("execute","release","receive")),
                same_change=choices["then"] is not None and len({choices[a] for a in ("then","now","natural")})==1,
                first=[x.get("first") for x in diffs],categories=[x.get("category") for x in diffs],
                counts=counts,eligibility=[n>=d["threshold"] for n in counts],
                trace=[diffs[0].get("first"),"method",d["paths"]["origin"][-1]["key"]],endings=endings,
                original=choices["then"] is not None and choices["origin"]==retained["origin"]!=choices["then"],
                revision=len(set(d["revision"]))==len(d["revision"]) and retained["before"]==retained["after"],
                exposed_now="now" in d["exposure"],
                takeover=bool(d["exposure"]) and retained["take"]=="researcher",
                matched=align(*d["sample_keys"]),gaps=logs,
                time_equal=len({x[0] for x in d["versions"]})==1,
                human="human_change" if diffs[0]["human_change"] else "deletion",
                hypothetical="unknown" if not dict(d["findings"])["hypothetical"] else "executed",
                evidence=[counts[1],counts[1]]+methods,method=methods[0]!=methods[1],
                model=[before[1]-before[0],after[1]-before[1]],findings=[origins[k] for k in ("record","hypothetical","later")],
                initial=early,grouped=max(Counter(k for k,v,t,r in papers).values()),unknown=len(d["papers"])-len(papers),
                read_later=bool(set(historical)&set(later)),
                verdicts=forecasts,isolation=d["engine"]=="assistant",modes=len(d["sessions"]),
                prediction_first=utc(d["sealed"])<min(t for k,v,t,r in papers if t>start),
                branch=retained["branch"] in [r[0] for r in d["forecasts"] if r[2] is None],
                remaining=retained["forecast"]==d["forecasts"] and len(set(retained["main"]))==1,
                protected=all(d["owners"][k]!="now" for group in natural for k in group))


def paper(d):
    from reviews import derive
    return derive(d)


def derive(name,data):
    try:
        from structure import required
        required(name,data)
        need(data.get("synthetic") is True,"synthetic flag")
        answer=SOLVERS[name](data)
        check_refs(data)
        return answer
    except ValueError as exc:
        raise ValueError(name+".json "+str(exc)) from exc


SOLVERS = dict(share=share,atlas=atlas,explore=explore,retro=retro,paper=paper)


def solve(name,data):
    from premises import validate
    try:
        from structure import required
        required(name,data)
        validate(name,data)
    except ValueError as exc:
        raise ValueError(name+".json "+str(exc)) from exc
    return derive(name,data)


def check(root):
    from contract import verify
    verify(read(root/"contract.json"))
    computed = {k:solve(k,read(root/(k+".json"))) for k in SOLVERS}
    from premises import design
    design(computed)
    compare(computed,read(root/"expected.json"),"expected.json")
    return computed


if __name__=="__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--root",type=Path,default=ROOT)
    parser.add_argument("--json",type=Path)
    args = parser.parse_args()
    outcome = "passed"
    try:
        check(args.root)
        print("PASS synthetic P14",*SOLVERS,"contract")
    except (ValueError,OSError) as error:
        outcome="failed"
        print("FAIL",error,file=sys.stderr)
    if args.json:
        args.json.write_bytes(canonical(dict(kind="python",file="examples/p14-atlas/check.py",
                                             tests=[dict(name="check",outcome=outcome)])))
    sys.exit(int(outcome!="passed"))
