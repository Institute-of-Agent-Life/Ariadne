"""Pure computations on synthetic scenario inputs, independent of scenario premises."""
from collections import Counter, defaultdict

from contracts import canonical, digest, number, require, unique, utc


def distribution(histograms):
    groups = [sorted(int(x) for x,n in g.items() for _ in range(n)) for g in histograms]
    require(groups and all(groups),"support.groups","nonempty")
    xs = sorted(v for g in groups for v in g)
    def quantile(i,d):
        j,m = divmod((len(xs)-1)*i,d)
        return xs[j] if not m else (xs[j]*(d-m)+xs[j+1]*m)/d
    grid = sorted({quantile(i,10) for i in range(11)})
    h = (quantile(3,4)-quantile(1,4))/10
    near,valid = [],[]
    for x in grid:
        counts = [sum(x-h<=v<=x+h for v in g) for g in groups]
        near.append(counts)
        if all(n>=5 and g[0]<=x<=g[-1] for n,g in zip(counts,groups)):
            valid.append(x)
    ref = quantile(1,2)
    flags = [g[0]<=ref<=g[-1] and sum(ref-h<=v<=ref+h for v in g)>=5 for g in groups]
    return dict(common_support=bool(valid),references=valid,reference_supported=flags,
                near=near,gap_positions=valid if all(flags) else [])


def coverage(doc,case):
    lever, = doc["levers"]
    values = unique(lever["values"],"coverage.values")
    legal = {}
    for value in values:
        if all(c["when"][lever["id"]]!=value or value in c["allow"][lever["id"]] for c in case["constraints"]):
            legal[value] = set()
    require(legal,"coverage.constraints","empty domain")
    if len(legal)>4096:
        return dict(legal=len(legal),enumerated=False)
    rejected = []
    for index,row in enumerate(case["observations"]):
        flag,value = row["argv"]
        diff = [k for k,v in doc["fixed"].items() if row.get(k)!=v]
        if flag!=lever["name"] or value not in legal:
            diff.append("argv")
        elif row["terms"]!=doc["flags"][value]["terms"]:
            diff.append("terms")
        if diff:
            rejected.append(dict(index=index,fields=diff))
            continue
        se = number(row["se"],"coverage.se")
        require(se>0,"coverage.se","positive")
        if row["estimate"] is not None:
            legal[value].add((row["estimate"],se))
    sign = {"positive":1,"negative":-1,"none":0}[case["direction"]]
    checked,states = [],{}
    for v,hits in legal.items():
        if not hits:
            states[v]="no_result"
        elif len(hits)>1:
            states[v]="conflict"
        else:
            b,_ = next(iter(hits))
            checked.append(b)
            if not b:
                states[v]="zero"
            elif sign:
                states[v]="same" if sign*b>0 else "opposite"
            else:
                states[v]="positive" if b>0 else "negative"
    worst = min(sign*v for v in checked) if sign and checked else None
    return dict(legal=len(legal),enumerated=True,checked=len(checked),states=states,not_comparable=rejected,
                counts=dict(Counter(states.values())),uncovered=[k for k,v in states.items() if v in ("conflict","no_result")],
                worst_checked=worst,worst_overall=worst if len(legal)==len(checked) else None,
                bounds=[min(checked),max(checked)] if not sign and checked else None)


def ancestors(graph,start):
    paths,cycles = [],set()
    stack = [(start,[])]
    while stack:
        node,path = stack.pop()
        if node in path:
            cycles.update(path[path.index(node):])
            paths.append(path[::-1])
            continue
        require(node in graph,"story.json.nodes.parent","reference")
        if not graph[node]:
            paths.append([node]+path[::-1])
        stack.extend((parent,path+[node]) for parent in graph[node])
    return paths,cycles


def obligation(kind,obj,step,raw):
    return dict(obligation=kind,object=obj,origin_step=step,binding_sha256=digest(raw))


def pending(items,notifications):
    merged = {}
    for obj in items:
        identity = canonical(obj)
        merged.setdefault(identity,dict(identity=obj,also_from=[]))
    for n in notifications:
        if n["kind"]!="decision":
            continue
        ref = canonical(n.get("refers_to"))
        if ref in merged:
            merged[ref]["also_from"].append(n["id"])
        else:
            merged[n["id"]] = dict(unknown=True,also_from=[])
    return merged


def rounds(data):
    states = []
    for r in data:
        if r["expanded"]:
            require(r["closed"],"story.json.rounds.expanded","closed first")
            if r["ruling"] is None:
                states.append("dispute")
        elif r["closed"] and r["protected"]:
            states.append("researcher_input")
    return states


def tree(data,items,dispatch):
    nodes = data["nodes"]
    unique([n["id"] for n in nodes],"story.json.nodes")
    graph = {n["id"]:[n["parent"]] if n["parent"] else [] for n in nodes}
    merge = data["merge"]
    graph[merge["cell"]] = unique(merge["parents"],"story.json.merge.parents")
    require(merge["common_base"] not in merge["parents"],"story.json.merge","common base")
    for parent in merge["parents"]:
        require(graph.get(parent)==[merge["common_base"]],"story.json.merge.parents","shared base")
    for node in merge["produced"]:
        require(graph[node]==[merge["cell"]],"story.json.merge.produced","proposal to run")
    conflicts = []
    alt = data["alternate"]
    if alt["parent"] not in graph[alt["child"]]:
        conflicts.append(alt["child"])
        graph[alt["child"]].append(alt["parent"])
    cycles = set()
    for k in graph:
        paths,found = ancestors(graph,k)
        cycles.update(found)
        require(paths and max(map(len,paths))<=len(nodes),"story.json.nodes","finite ancestors")
    seat = data["seat"]
    eligible = seat["role"]=="researcher" and seat["participated"] and not seat["exposed"]
    require(eligible,"story.json.seat","eligible decision maker")
    progress = defaultdict(int)
    for snapshot in data["progress"]:
        for path,seq in snapshot.items():
            progress[path] = max(progress[path],seq)
    away = data["away"]
    left,back = (utc(away[k],"story.json.away."+k) for k in ("left","returned"))
    require(left<back,"story.json.away","causality")
    unseen = [n for n,t in away["completions"].items() if left<utc(t,"story.json.away.completions")<back]
    active = [row["identity"]["obligation"] for row in pending(items,[]).values()]
    require(sorted(active)==sorted(rounds(data["rounds"])+data["decisions"]),"story.json.rounds","source obligations")
    req = dispatch["request"]
    require(req["proposal"] in graph,"dispatch.json.request.proposal","proposal reference")
    due = set(req["needs"])-set(req["granted"])
    active.extend(due)
    if req["available"] < req["amount"]:
        active.append("budget_confirm")
    unknown = 0
    for note in dispatch["notices"]:
        if not note or not note["same_step"] or note["requirement"] not in due:
            unknown += 1
        elif note["requirement"]=="run_authorization" and note["attempt"]!=req["preview_attempts"][-1]:
            unknown += 1
    paths = sorted(ancestors(graph,merge["produced"][0])[0])
    return dict(ancestor_paths=paths,parents=graph[merge["cell"]],cycles=sorted(cycles),conflicts=conflicts,
                rejected=sorted(k for k,reason in data["rejections"].items() if reason and k in graph),
                archived=sorted(set(data["archive"]) & graph.keys()),unseen=sorted(unseen),
                heartbeat=next((k for k in reversed(data["signals"]) if k in ("receipt","decision","edit","preview")),None),
                progress=dict(progress),groups=list(Counter(n["question"] for n in nodes).values()),
                pending=sorted(active),unknown=unknown)


def fold(log,clock):
    events,active,licenses = [],{},{}
    for seq,e in enumerate(log,1):
        at = utc(e["at"],"access.json.log.at")
        require(type(e["seq"]) is int and e["seq"]==seq and (not events or events[-1][0]<=at),
                "access.json.log.seq","causality")
        require(e["by"]=="researcher","access.json.log.by","eligible")
        events.append((at,e))
    now = None
    denied = []
    for t in clock:
        wall = utc(t,"access.json.clock")
        now = max(wall,now) if now else wall
        while events and events[0][0]<=now:
            _,e = events.pop(0)
            if e["kind"]=="license":
                licenses[e["subject"]] = e
            elif e["kind"]=="restore":
                require(e["settles"] in active,"access.json.log.settles","open revoke only")
                del active[e["settles"]]
            else:
                require(e["kind"]=="revoke","access.json.log.kind","action")
                active[e["seq"]] = e
        block = [*active.values()]
        for license in licenses.values():
            if license["expires_at"] and utc(license["expires_at"],"access.json.expires_at")<=now:
                block.append(license)
        denied.append(block)
    return denied


def impact(files,blocked):
    # Track provenance per path. Equal bytes alone never create an edge.
    provenance = defaultdict(set)
    for i,restriction in enumerate(blocked):
        provenance[restriction["subject"]].add(i)
    for _ in range(len(files)):
        for f in files:
            for parent in f["via"]:
                provenance[f["path"]].update(provenance[parent])
    verdicts = {}
    for f in files:
        k = f["path"]
        if not provenance[k]:
            continue
        live = [v for v in f["via"] if not provenance[v]]
        field = "keep_derived" if f["kind"]=="derived" else "keep_original"
        if live:
            verdicts[k] = "mixed" if f["mixed"] else "shared"
        elif any(blocked[i][field] for i in provenance[k]):
            verdicts[k] = "retained"
        else:
            verdicts[k] = "erasable"
    return verdicts


def erase(plan,files,current,events,stop=None):
    done = {e["path"] for e in events if e["state"]!="deleting"}
    for k in plan:
        if k in done:
            continue
        original = digest(files[k]["content"].encode())
        def append(state):
            events.append(dict(seq=len(events)+1,path=k,item=plan.index(k),sha256=original,state=state))
        recovery = bool(events and events[-1]["path"]==k and events[-1]["state"]=="deleting")
        if k in current and digest(current[k].encode())!=original:
            append("changed")
        elif k not in current:
            append("deleted" if recovery else "already_gone")
        else:
            if not recovery:
                append("deleting")
            del current[k]
            if stop==plan.index(k)+1:
                return
            append("deleted")


def confirmed(files,missing,events):
    return [k for k in missing if not any(e["path"]==k and e["state"] in ("deleted","already_gone")
            and e["sha256"]==digest(files[k]["content"].encode()) for e in events)]


def access(doc):
    captures = doc["captures"]
    unique([c["batch"] for c in captures],"access.json.captures")
    require(len({(c["record"],digest(c["text"].encode())) for c in captures})==1,
            "access.json.captures","shared version")
    blocks = fold(doc["log"],doc["clock"])
    denied = [{e["subject"] for e in b} for b in blocks]
    verdicts = impact(doc["files"],blocks[-1])
    files = {f["path"]:f for f in doc["files"]}
    unique(doc["erase"],"access.json.erase")
    for path in doc["erase"]:
        require(verdicts.get(path)=="erasable","access.json.erase."+path,"exclusive")
    current = {k:f["content"] for k,f in files.items()}
    current.update(doc["replacements"])
    events = []
    erase(doc["erase"],files,current,events,doc["interrupt"])
    def paths(state):
        return [e["path"] for e in events if e["state"]==state]
    interrupted = paths("deleted")
    erase(doc["erase"],files,current,events)
    length = len(events)
    erase(doc["erase"],files,current,events)
    require(length==len(events),"access.json.erase","idempotence")
    for k in doc["later_missing"]:
        current.pop(k,None)
    affected = {files[k]["content"] for k in verdicts}
    same = [k for k,v in files.items() if k not in verdicts and v["content"] in affected]
    desc,frontier = set(),{"base"}
    while frontier:
        frontier = {k for k,v in files.items() if frontier.intersection(v["via"])}-desc
        desc.update(frontier)
    used = set(doc["authorization"]["consumed"])
    require(used<=desc and len(used)<=doc["authorization"]["limit"],"access.json.authorization","usage")
    def keys(state):
        return sorted(k for k,v in verdicts.items() if v==state)
    # A separate erasure replay uses the same authorization with retention disabled.
    alternative = impact(doc["files"],[dict(e,keep_derived=False) for e in blocks[-1]])
    candidates = sorted(k for k in used if alternative[k]=="erasable")
    archive = {k:files[k]["content"] for k in used}
    journal = []
    erase(candidates,files,archive,journal)
    lost = used-archive.keys()
    require(not confirmed(files,lost,journal),"access.json.authorization","erasure evidence")
    receipts = [dict(run=k,erased=k in lost,rerun_allowed=k not in lost and k not in verdicts)
                for k in sorted(used)]
    during_expiry = impact(doc["files"],blocks[1])
    in_flight = sorted(verdicts.keys() & set(doc["running"]))
    before = dict(status="in_flight" if in_flight else "ready",quarantine=in_flight)
    return dict(proposal_after_erase=receipts,before=before,expired_only=sorted(during_expiry.keys()-verdicts.keys()),
                erasable=keys("erasable"),overlap=sum(e["kind"]=="revoke" for e in blocks[-1]),expired="paper" in denied[1],
                rollback="paper" in denied[2],renewed="paper" not in denied[3],shared=keys("shared"),
                mixed=keys("mixed"),changed=paths("changed"),interrupted=interrupted,recovered=paths("deleted"),
                missing=sorted(confirmed(files,files.keys()-current.keys(),events)),used=len(used),
                running=sorted(verdicts.keys() & set(doc["running"])),retained=keys("retained"),
                descendants=sorted(desc),same_content=sorted(same),
                **{c["batch"]:c["batch"] in denied[-1] for c in captures})
