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
    states = [target(**t) for t in d["targets"]]
    status,partial = [],[]
    full = total = 0
    for i,group in enumerate(d["combinations"]):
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
    specs = [digest(["panel","indicator",seed]) for seed in d["seeds"]]
    settings = {digest(["panel","indicator"]) for _ in specs}
    a,b = map(set,d["platforms"][:2])
    records = []
    crossings = []
    for i,batch in enumerate(d["batches"],1):
        before = len(records)
        records.extend(batch)
        if before<d["minimum"]<=len(records):
            crossings.append((i,records[d["minimum"]-1]))
    history = [(utc(t),x) for t,x in d["history"]]
    start,end = (history[i][0] for i in d["selected"])
    selected = [x for t,x in history if start<=t<=end]
    saved = parse(canonical(d["saved"]))
    first,second = saved
    opened = parse(canonical(first))
    first["layers"].extend(second["layers"])
    labels = [("trial","untried"),("reviewed","pending"),("disputed","unknown"),
              ("mainline","branch"),("confirmed","unverified")]
    entries = [entry for actor,entry in d["map_entries"]]
    return dict(widths=[hi-lo for t in d["targets"] for _,lo,hi in t["results"]],
                states=states,cell=cells,partial=partial[0],coverage=[full,total],
                progress=None if "protected" in cells else total,repeat=[len(specs),len(settings),len(set(specs))-1],
                overlap="%d/%d"%(len(a&b),len(a)),threshold_round=crossings[0][0],
                mapped=len({k for k,vs in d["mapping"].items() for v in vs}),
                moderator=d["moderator"] or "none",disputed=bool(d["dispute"]),
                previous=d["review"][0]!=d["review"][-1],raw=crossings[0][1],presets=len(d["presets"]),
                saved=[d["presets"][0][0],opened["y"],opened["group"],opened["color"],opened["size"]],
                included=d["incoming"].count(opened["group"]),snapshot="visible" if all(d["snapshot"]) else "restricted",
                dynamic=["included" if mode=="include" else "pending" for mode in d["policies"]],
                layers=[names[not value] for names,value in zip(labels,d["layers"])],
                isolated=second==d["saved"][1] and first!=opened, hidden="protected" in cells,
                entries=entries[0]==entries[1],takeover=bool(set(entries[0])&set(entries[1])),
                unchanged=d["presets"][0][1]!=opened["y"],at_one=[x for t,x in history if t<=start],
                changes=selected,resume=parse(canonical([selected,opened]))==[selected,opened])


def attention(people,records,window,listed):
    if not people or {r[0] for r in records}!=set(people) or listed!=records:
        return "cannot_verify"
    return "already_seen" if any(r[2]==window for r in records) else "confirmed"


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


def dispatch(actions,cap):
    occupied = set()
    stopped = False
    result = []
    for row in actions:
        slot = row[0]
        if slot=="stop":
            stopped=True
        elif stopped:
            result.append("exploration_stopped")
        elif slot in occupied:
            result.append("occupied")
        elif len(occupied)>=cap:
            result.append("exploration_budget")
        else:
            occupied.add(slot)
            result.append("registered")
    return result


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
    need(discovery["after"]==first[-1],"discovery after first batch")
    free = draw(dict.fromkeys(eligible-set(first)),d["seed"],True,limit=quotas[-1])
    picked = [r["combination"] for r in free]
    next_pool = eligible-set(first+picked)
    order = sorted(d["planned"],key=lambda x:x!=discovery["priority"])
    adaptive = [x for x in order if x in next_pool][:quotas[1]]
    done = set(first+adaptive+picked)
    candidates = d["candidates"]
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
    old = weighted[0]["combination"]
    replacement = d["override"]
    need(replacement!=old and replacement in candidates,"override")
    cap,c1,c2 = d["caps"]
    events = dispatch(d["actions"],d["budget"])
    people,records,c = d["people"],d["attention"],d["challenge"]
    def offer(challenge):
        return bool(challenge["test"].strip() and challenge["falsifier"].strip())
    def check_scope(rows,window):
        return attention(people,rows,window,rows)
    completed = [i for i in first if i in eligible]
    history = [d["planned"][:],adaptive[:]]
    need(quotas==list(map(len,(completed,adaptive,picked))),"quota counts")
    return dict(n=len(pool),allocation=quotas,first=completed,changed=history[0]!=history[1],
                adaptive=adaptive,freedom=picked[0],counts=[len(done),len(set(pool)-done)],
                branch=bool(discovery["evidence"] and picked),retained=history[0]==d["planned"] and history[0]!=history[1],
                weights=weighted[0]["weights"],percent=pct(weighted),uniform=pct(uniform),
                pool=weighted[0]["candidates"]==uniform[0]["candidates"],
                draws=sequence(weighted),equal=sequence(uniform),override=[old,replacement,replacement],
                ten=100//(len(pool)-len(first)-len(adaptive)),reads=blind.reads,
                excess=max(0,sum(d["excess"])-d["budget"]), required=max(0,d["required"]-d["budget"]),
                locked=not eligible.intersection(d["locked"]) and
                budget(d["budget"],[0],d["locked"],d["locked"])=="locked",
                dropped=not eligible.intersection(d["dropped"]),
                cost="exploration_budget" if c1+c2>cap else "ok",unknown=cap-c1,
                registrations=events.count("registered"),stopped=events[-1],
                setup="needs_setup" if not d["setup"][1] else "direct",
                attempts=occupancy(d["retry"],d["budget"]),
                challenge=offer(c),untestable=offer(dict(c,test="")),
                attention=[check_scope(records,c["window"]),check_scope(records[:-1],c["window"]),
                           check_scope(records,records[0][2])],
                scope=attention(people,records,c["window"],records[1:]),
                monthly={r[2] for r in records}=={"month"},
                days=[(utc(t)-utc(c["release"])).days for t in c["comments"]],
                authorized=[p and offer(c) for p in d["permissions"]],
                back=bool(c["comments"] and c["release"]),modified=c["edit"]>1,
                draft=offer(c) and c["edit"]>0,report=len(d["report"])==2)


def grants_for(d,viewer,ref,use,field,revoked=False,local=False):
    allowed = []
    for grant in d["grants"]:
        if grant["to"]!=viewer or grant["from"]!=ref["study"]:
            continue
        if revoked or utc(grant["expires_at"])<=utc(d["at"]):
            if not local or grant["after_revoke"]!="keep" or use in ("borrow","export"):
                continue
        for item in grant["items"]:
            select=item["select"]
            matches=(select.get("ref")==ref or select.get("kind")==ref["kind"] and
                     (select.get("all") is True or select.get("id")==ref["id"] and select.get("versions")=="all"))
            if not matches or use not in item["uses"]:
                continue
            if use in ("borrow","compare","run") and item["level"]!="full":
                continue
            if item["level"]=="full" or field in ("title","construct","status") or (
                    field=="excerpt" and item["level"]=="excerpt"):
                allowed.append(grant)
    return allowed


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
        ref = dict(study="甲",kind=kind,id=kind,version=1,sha256=digest(source))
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
    rights,prepared,committed = True,False,False
    state = None
    for event in events:
        if event=="prepare":
            prepared=True
        if event=="revoke":
            rights=False
        if event=="commit":
            committed=prepared and rights
            state="committed" if committed else "void"
        if event=="io_error":
            state="pending"
        if event=="recover" and committed:
            state="published"
        if event=="dispatch":
            state="running" if committed and rights else "blocked"
    return state


def share(d):
    refs = {}
    for name,obj in d["objects"].items():
        refs[name] = {k:v for k,v in obj.items() if k!="content"}
        refs[name]["sha256"]=digest(obj["content"])
    def can(s,key,use,f="text"):
        return bool(grants_for(d,s,refs[key],use,f))
    results, stages = {},{}
    for study,a in d["adoptions"].items():
        need(can(study,"甲R1","borrow"),"adoptions old version")
        if not can(study,"甲R2","borrow"):
            results[study]="restricted"
        elif not a["approved"] or not a["authorized"] or not can(study,"甲R2","run"):
            results[study]="not_run"
            stages[study]="待授權" if a["approved"] else "待採用"
        else:
            left,right = [Decimal(sum(row))/len(row) for row in a["samples"]]
            results[study]=compare_results([(left,right)],"1e-9")
    # Every shared step of the withdrawn version counts, even if its replacement keeps it.
    withdrawn = set(d["objects"]["甲R1"]["content"]["steps"])
    inherited = [bool(withdrawn.intersection(f)) for f in d["forks"]]
    targets = {digest([dataset,fork])[:40] for dataset in d["datasets"] for fork in d["forks"]}
    fields = d["fragments"]
    version_events = d["version_events"]
    for events in d["phases"]:
        need(events.index("prepare")<events.index("commit"),"phases commit before prepare")
    owners = {"s"+sha256((s+"\0"+req).encode()).hexdigest()[:40]:s for s,req in d["requests"]}
    nested = d["objects"]["甲A1"]["content"]["nested"]
    visible = sorted({o["study"] for k,o in refs.items() if can("甲",k,"search","title")})
    from twins import projections
    twin = projections(d,True)
    base = projections(d,False)
    return dict(borrow={k:local_copy(k,v,d["reason"],d["samples"][k],d["revisions"][k],d["probe"])
                        for k,v in d["edits"].items()},
                requests=len(owners),owner=list(owners.values()),
                nested=bool(grants_for(d,"乙",nested,"see","text")),visible=visible,
                denied=[can("甲","丙D1",u) for u in ("similar","borrow","see")],
                similar=[can("戊","乙B1","similar","title"),can("戊","乙B1","see")],
                after=[f for f in fields if grants_for(d,"乙",refs["甲A1"],"see",f,revoked=True,local=True)],
                fields=[len(grants_for(d,"乙",refs["甲A1"],"see",f)) for f in fields],
                propagation=results,stages=stages,summary="not_run" if stages else "complete",
                old_only=can("丙","甲R2","borrow"),effects=[recover(e) for e in d["phases"]],
                independent="丁" not in results,inherited=inherited,targets=len(targets),
                other_label=d["labels"]["乙"][-1],new_only="version" in version_events and "revoke" not in version_events,
                private_equal=canonical(twin)==canonical(base),direct_equal=twin["direct"]==twin["missing"],
                detail=sorted(twin["detail"]),hidden_count="restricted" in twin["list"],
                locks=sorted(["access","coding","share"],key=["coding","share","access"].index),
                announcement="latest" in twin["detail"])


def align(a,b):
    table = [[[] for _ in range(len(b)+1)] for _ in range(len(a)+1)]
    for i,x in enumerate(a,1):
        for j,y in enumerate(b,1):
            table[i][j] = (table[i-1][j-1]+[x] if x==y else
                           max(table[i-1][j],table[i][j-1],key=len))
    return table[-1][-1]


def divergence(origin,arm):
    left,right = dict(origin),dict(arm)
    keys = align(list(left),list(right))
    need(keys and len(origin)==len(left) and len(arm)==len(right),"paths unique keys")
    out = {"human_change":[],"data":[],"choice":[],"result":[],"reordered":[]}
    for k in dict.fromkeys(list(left)+list(right)):
        if k in left and k in right and k not in keys:
            out["reordered"].append(k)
        if left.get(k)!=right.get(k):
            category = ("human_change" if k=="change" else "data" if k=="data"
                        else "result" if k=="result" else "choice")
            out[category].append(k)
            if category!="human_change":
                out.setdefault("first",k)
    return out


def visible_at(sources,heads,at):
    def available(name,stack):
        need(name in sources and name not in stack,"sources dependency "+name)
        log,seq,recorded,arrived,parents = sources[name]
        if heads is not None and seq>heads.get(log,0):
            return False
        if not recorded or (not arrived and not parents) or utc(recorded)>at:
            return False
        if arrived and utc(arrived)>at:
            return False
        for p in parents:
            if not available(p,stack+[name]):
                return False
        return True
    return sorted(name for name in sources if available(name,[]))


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
    start,now = utc(d["cut"]),utc(d["end"])
    def visible(t,heads=None):
        return visible_at(d["sources"],heads,t)
    initial = visible(start,d["heads"])
    prior = set(initial)
    then = []
    clock=start
    for action,ts in d["then"]:
        need(clock<=utc(ts)<=now,"then causal order")
        clock=utc(ts)
        if action=="release":
            batch = set(visible(utc(ts)))-prior
            prior.update(batch)
            then.append(sorted(batch))
    paths = d["paths"]
    diffs = [divergence(paths["origin"],paths[name]) for name in ("then","now","natural")]
    counts = [len(set(d["units"])),len(d["units"])]
    logs = ["absent" if log==list(range(1,max(log)+1)) else "missing" for log in d["logs"]]
    before,after = d["models"]
    methods = [len(set(d["users"]))>1 and flag for text,flag in d["methods"]]
    papers = [(k,v,utc(t),read) for k,v,t,read in d["papers"] if t]
    early = [k for k,v,t,r in papers if t<=start]
    historical = [(k,v) for k,v,t,read in papers if t<=start]
    later = [(k,v) for k,v,t,read in papers if t>start]
    forecasts = ["unanswered" if x is None else "supported" if x>=cut else "refuted"
                 for k,cut,x in d["forecasts"]]
    def natural(events):
        if events[:4]!=["judge","raise","approve","receive"] or not release(events):
            return []
        source,k = d["need"]
        return [k] if d["sources"][k][0]==source and not d["owners"][k] and k in visible(now) else []
    origins = Counter(k for k,v in d["findings"])
    return dict(start=initial,at_one=visible(start),late=["late" in visible(t) for t in (start,now)],
                then=then,now=visible(now),natural=[natural([]),natural(d["natural"])],
                opening=release(d["now"][1:]),foreign=d["owners"]["other"] in ("natural",None),
                expensive="executed" if d["expensive"][2] else "awaiting_authorization",
                saved=release([a for a,t in d["then"]]) and release(d["now"]),
                same_change=len({dict(paths[a])["change"] for a in ("then","now","natural")})==1,
                first=[x["first"] for x in diffs],counts=counts,eligibility=[n>=d["threshold"] for n in counts],
                trace=[diffs[0]["first"],"method",paths["origin"][-1][0]],
                endings=[not diff["result"] for diff in diffs[:2]],
                original=paths["origin"][0]!=paths["then"][0],revision=len(set(d["revision"]))==len(d["revision"]),
                takeover=bool(d["exposure"]),matched=align(*d["sample_keys"]),gaps=logs,
                time_equal=len({x[0] for x in d["versions"]})==1,
                human="human_change" if diffs[0]["human_change"] else "deletion",
                hypothetical="unknown" if not dict(d["findings"])["hypothetical"] else "executed",
                evidence=[counts[1],counts[1]]+methods,method=methods[0]!=methods[1],
                model=[before[1]-before[0],after[1]-before[1]],findings=[origins[k] for k in ("record","hypothetical","later")],
                initial=early,grouped=max(Counter(k for k,v,t,r in papers).values()),unknown=len(d["papers"])-len(papers),
                read_later=bool(set(historical)&set(later)),
                verdicts=forecasts,isolation=d["engine"]=="assistant",modes=len(d["sessions"]),
                prediction_first=utc(d["sealed"])<min(t for k,v,t,r in papers if t>start),
                branch="unanswered" in forecasts,remaining="refuted" in forecasts,
                protected=all(d["owners"][k]!="now" for k in natural(d["natural"])))


def paper(d):
    options = {o["id"]:o for o in d["destinations"]}
    participants = set(d["seats"])
    reviews = {}
    for seat,kind,submitted,opened,opinions in d["initial"]:
        need(seat in participants and kind in d["structures"],"initial reviewer")
        need((seat,kind) not in reviews and set(opinions)==set(d["structures"][kind]),"initial missing paper")
        need(utc(submitted)<utc(opened),"initial timing")
        reviews[seat,kind]=opinions
    need(reviews and len(reviews)==len(participants)*len(d["structures"]),"initial coverage")
    sealed = max(utc(r[2]) for r in d["initial"]) < min(utc(r[3]) for r in d["initial"])
    returned = [key for key in reviews if list(key)!=d["absent"]]
    need(len(returned)<len(reviews),"absent reviewer")
    merged = d["structures"]["merged"]["p1"]
    split = d["structures"]["split"]
    lost = [k for k,v in d["needs"].items() if k in merged and not set(v)<=set(merged)-{d["moved"]}]
    end = utc(d["deadline"])
    changed_work = parse(canonical(d["work"]))
    changed_work["split"][-1]+=d["change"]
    pairs = [digest([d["structures"],jobs,d["goals"],d["deadline"]]) for jobs in (d["work"],changed_work)]
    work = [max(sum(v) for v in jobs.values()) for jobs in (d["work"],changed_work)]
    old,new,a,b = d["reopen"]
    reviewer,claim,basis,reason = d["reply"]
    return dict(groups=len(set(map(tuple,d["arms"]))),
                distinguish=any(x!=y for x,y in d["feelings"]),retained=len(set(d["mechanisms"])),
                destinations=[options[i]["kind"] for i in d["decisions"]],
                costs=[options[i]["cost"] for i in d["decisions"]],waiting=not d["confirmed"],
                defer=not d["confirmed"] and bool(d["follow"]),reviews=len(reviews),
                split_opinions=sum(len(v) for (s,k),v in reviews.items() if k=="split"),
                sealed=sealed,
                reply=bool((reviewer,"merged") in reviews and claim in merged and basis in merged and reason),
                absent=len(reviews)-len(returned),unsupported=lost,stale=claim in lost,
                changed=d["goals"][0]!=d["goals"][-1],old=d["moved"] in merged,
                figures=[row.index("plot")+1 for row in d["figures"]],
                units=[d["unit"][-1] for row in d["figures"] if "plot" in row],
                leak=any(set(items)&set(d["synthesis"]) for items in split.values()),
                minutes=work,decide_by=[(end-timedelta(minutes=t)).strftime("%Y-%m-%dT%H:%M:%SZ") for t in work],
                reuse=pairs[0]==pairs[-1],reopen=utc(new)>utc(old) and a!=b and digest(d["restored"])==d["lost"],
                placeholder=d["placeholder"].startswith("["))


SOLVERS = dict(share=share,atlas=atlas,explore=explore,retro=retro,paper=paper)


def solve(name,data):
    from premises import validate
    try:
        validate(name,data)
        return SOLVERS[name](data)
    except ValueError as exc:
        raise ValueError(name+".json "+str(exc)) from exc


def check(root):
    from contract import verify
    verify(read(root/"contract.json"))
    computed = {k:solve(k,read(root/(k+".json"))) for k in SOLVERS}
    compare(computed,read(root/"expected.json"),"expected.json")
    from premises import design
    design(computed)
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
