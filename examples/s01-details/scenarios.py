"""Pure computations on synthetic scenario inputs, independent of scenario premises."""
from collections import Counter, defaultdict
import contracts as c

from contracts import Invalid, equal, parse, canonical, digest, number, require, unique, utc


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
    c.shape(doc,c.COVERAGE,"coverage.json")
    if not any(case is obj for obj in doc["cases"].values()):
        c.shape(case,c.CASE,"coverage.json.case")
    require(doc.get("synthetic") is True,"coverage.json.synthetic","simulation only")
    require(len(doc["levers"])==1,"coverage.json.levers","one command axis")
    lever, = doc["levers"]
    require(lever["target"]=="command_flag","coverage.json.levers.target","command flag")
    for constraint in case["constraints"]:
        require(isinstance(constraint,dict) and lever["id"] in constraint["when"] and
                lever["id"] in constraint["allow"],"coverage.json.constraints","lever reference")
        require(set(unique(constraint["allow"][lever["id"]],"coverage.json.constraints.allow"))<=set(lever["values"]),
                "coverage.json.constraints.allow","lever values")
    values = unique(lever["values"],"coverage.values")
    require(set(values)==doc["flags"].keys(),"coverage.json.flags","all command values")
    legal = {}
    for value in values:
        if all(c["when"][lever["id"]]!=value or value in c["allow"][lever["id"]] for c in case["constraints"]):
            legal[value] = set()
    require(legal,"coverage.constraints","empty domain")
    if len(legal)>4096:
        return dict(legal=len(legal),enumerated=False)
    rows = case["observations"]
    unique([r["run"] for r in rows],"coverage.json.observations.run")
    for i,r in enumerate(rows):
        require(type(r["argv"]) is list and len(r["argv"])==2 and all(type(x) is str for x in r["argv"]),
                f"coverage.json.observations.{i}.argv","flag and value")
    base = case["base"]
    anchors = [r for r in rows if r["run"]==base["run"]]
    require(len(anchors)==1,"coverage.json.base.run","unique observation")
    anchor = anchors[0]
    require(base["sha256"]==canonical({k:v for k,v in anchor.items() if k!="base"}),
            "coverage.json.base.sha256","observation reference")
    selected = doc["flags"].get(anchor["argv"][1],{}).get("terms",[])
    require(anchor["term"]==doc["term"] and doc["term"] in selected and doc["term"] in anchor["terms"],
            "coverage.json.base.term","target must be selected")
    sign = (anchor["estimate"]>0)-(anchor["estimate"]<0)
    rejected = []
    for index,row in enumerate(case["observations"]):
        flag,value = row["argv"]
        expected = dict(doc["fixed"],term=doc["term"],base=base)
        expected["changes"] = [] if row is anchor else [dict(lever=lever["id"],old=anchor["argv"][1],new=value)]
        diff = [k for k,v in expected.items() if canonical(row.get(k))!=canonical(v)]
        if flag!=lever["name"] or value not in legal:
            diff.append("argv")
        elif row["terms"]!=doc["flags"][value]["terms"]:
            diff.append("terms")
        elif row["term"] not in row["terms"] and "term" not in diff:
            diff.append("term")
        if diff:
            rejected.append(dict(index=index,fields=diff))
            continue
        se = number(row["se"],"coverage.se")
        require(se>0,"coverage.se","positive")
        if row["estimate"] is not None:
            legal[value].add((row["estimate"],se))
    require(not any(rows[r["index"]] is anchor for r in rejected),"coverage.json.base","incomparable anchor")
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
    """Key obligations by identity and unknown notices by ("unknown",id), so neither replaces the other."""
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
            merged["unknown",n["id"]] = dict(unknown=True,also_from=[])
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


class Obligations(list):
    """Keep the source state of settled rounds too, even when no item is due.

    notice_ids holds every source notification. notices holds only those that
    create no obligation and still have to be matched by identity.
    """
    def __init__(self):
        super().__init__()
        self.rounds = {}
        self.notices = []
        self.notice_ids = []


SOURCES = {"question.json","plan.json","pending.json","source.json","feed.csv","log.jsonl",
           "authorization.json","authorization-use.json","archives.json"}
KEYED_SOURCES = {"round.json","round_events.jsonl","ruling.json","notification.json","batch.json",
                 "captures.jsonl","coverage.json"}


def source_items(raw):
    """Resolve synthetic P07 rounds and P08 plan records at their actual versions."""
    c.shape(raw,c.mapping(bytes),"sources")
    for path in raw:
        key,_,suffix = path.partition(".")
        require(path in SOURCES or (key and suffix in KEYED_SOURCES),"sources/"+path,"unexpected file name")
    def get(name):
        require(name in raw,"sources/"+name,"missing record")
        value = parse(raw[name],"sources/"+name)
        rules = {"question.json":dict(study=c.STUDY,request_id=str,question=str),
                 "plan.json":dict(study=c.STUDY,request_id=str,deadline="utc")}
        sub = rules.get(name,c.ROUND if name.endswith(".round.json") else
                        c.RULING if name.endswith(".ruling.json") else c.NOTICE)
        c.shape(value,sub,"sources/"+name)
        return value
    def ref(kind,name,path,version):
        data = get(path)
        return dict(study=data["study"],kind=kind,id=name,version=version,sha256=digest(raw[path]))
    issue = get("question.json")
    question = ref("question",issue["request_id"],"question.json",1)
    def same_study(record,path):
        equal(record["study"],issue["study"],"sources/"+path+".study","study of the question")
    items = Obligations()
    for path in raw:
        if path.endswith((".round_events.jsonl",".ruling.json")):
            require(path.split(".")[0]+".round.json" in raw,"sources/"+path,"missing round")
    for path in sorted(raw):
        if not path.endswith(".round.json"):
            continue
        key = path.split(".")[0]
        row = get(path)
        same_study(row,path)
        equal(row["question"],question,"sources/"+path+".question","question ref")
        c.alias(row["request_id"],"round-"+key,"sources/"+path+".request_id")
        events,ruling = key+".round_events.jsonl",key+".ruling.json"
        state = dict(id=key,protected=row["protected"],closed=row["closed"],expanded=events in raw,ruling=None)
        items.rounds[key]=state
        if events in raw:
            where = "sources/"+events
            require(row["closed"],where,"close before expansion")
            lines = raw[events].splitlines()
            require(len(lines)==1,where,"one expansion")
            event=parse(lines[0],where)
            c.shape(event,dict(type=c.enum("expanded"),request_id=str),where+".0")
            c.alias(event["request_id"],"reveal-"+key,where+".0.request_id")
            if ruling not in raw:
                items.append(obligation("dispute",row["question"],"",raw[path]))
            else:
                decision=get(ruling)
                c.alias(decision["request_id"],"rule-"+key,"sources/"+ruling+".request_id")
                require(decision["base_version"]==0,"sources/"+ruling+".base_version","first ruling")
                state["ruling"]=decision["outcome"]
        else:
            require(ruling not in raw,"sources/"+ruling,"expand before ruling")
            if row["closed"] and row["protected"]:
                items.append(obligation("researcher_input",ref("round",key,path,0),"",raw[path]))
    schedule = get("plan.json")
    same_study(schedule,"plan.json")
    plan = ref("plan",schedule["request_id"],"plan.json",1)
    for path in sorted(raw):
        if path.endswith(".notification.json"):
            note = get(path)
            same_study(note,path)
            items.notice_ids.append(note["id"])
            if note["kind"]=="decision" and note["status"]=="pending":
                if note["reason"] in ("deadline","conflict"):
                    expected = obligation(note["reason"],plan,"",raw["plan.json"])
                    equal(note["refers_to"],expected,"sources/"+path+".refers_to","plan binding")
                    items.append(note["refers_to"])
                else:
                    items.notices.append(dict(id=note["id"],refers_to=note["refers_to"]))
    return items


def details(data,items,dispatch):
    requests = [n for n in data["nodes"] if n["kind"]=="proposal"]
    unique([canonical(n["request"]) for n in requests],"story.json.nodes.request")
    for n in requests:
        request = n["request"]
        where = "story.json.nodes."+n["id"]+".request"
        require(request["base"] in dispatch["pending"]["bases"],where+".base","case reference")
        unique([r["lever"] for r in request["changes"]],where+".changes")
        for r in request["changes"]:
            allowed = dispatch["pending"]["bases"][request["base"]]
            require(r["lever"] in allowed and r["old"]==allowed[r["lever"]]["old"] and
                    r["new"] in allowed[r["lever"]]["values"] and r["new"]!=r["old"],where+".changes","lever binding")
        equal(request,dispatch["pending"]["requests"].get(n["id"]),where,"observed proposal")
    require(dispatch["synthetic"] is True,"dispatch.json.synthetic","simulation only")
    req,source = dispatch["request"],dispatch["pending"]
    require(all(type(v) is str for v in req["granted"]+req["needs"]) and set(req["granted"])<=set(req["needs"]),"dispatch.json.request.granted","unknown grant")
    require(len(data["notifications"])==len(dispatch["notices"]),"story.json.notifications","notice keys")
    notice_ids = data["notifications"]+items.notice_ids
    require(len(set(notice_ids))==len(notice_ids),"story.json.notifications","unique among all notices")
    key = req["proposal"]
    require(key==source["proposal"] and key in [n["id"] for n in requests],
            "dispatch.json.request.proposal","pending.json proposal alias")
    equal(req["needs"],source["required"],"dispatch.json.request.needs","pending requirements")
    equal(req["preview_attempts"],source["previews"],"dispatch.json.request.preview_attempts","preview order")
    due = set(req["needs"])-set(req["granted"])
    obligations = list(items)
    require(sorted(i["obligation"] for i in items)==sorted(rounds(data["rounds"])+data["decisions"]),
            "story.json.rounds","source obligations")
    def identity(kind,step,attempt):
        if kind=="budget_confirm":
            obj,binding = "budget","budget/job"
        else:
            obj = key
            binding = key+"/preview/"+str(attempt) if attempt is not None else key+"/pending"
        return dict(obligation=kind,object=obj,origin_step=step,binding_sha256=binding)
    for kind in due:
        attempt = req["preview_attempts"][-1] if kind=="run_authorization" else None
        obligations.append(identity(kind,source["origin_step"],attempt))
    if req["available"]<req["amount"]:
        obligations.append(identity("budget_confirm","budget",None))
    notes = []
    for i,n in enumerate(dispatch["notices"]):
        note = dict(kind="decision",id=data["notifications"][i])
        if n is not None:
            require(type(n) is dict and n["requirement"] in req["needs"],"dispatch.json.notices","requirement ref")
            require(n["attempt"] is None or n["attempt"] in source["previews"],"dispatch.json.notices","preview ref")
            step = source["origin_step"] if n["same_step"] else "heartbeat"
            note["refers_to"]=identity(n["requirement"],step,n["attempt"])
        notes.append(note)
    notes.extend(dict(n,kind="decision") for n in items.notices)
    merged = pending(obligations,notes)
    fields = ("question","options","reason","decide_by","evidence")
    rows = [dict(row,obligation=row["identity"]["obligation"],**dict.fromkeys(fields))
            for row in merged.values() if "identity" in row]
    rows.sort(key=lambda row:tuple(canonical(row["identity"][k]) if k=="object" else row["identity"][k]
              for k in ("obligation","object","origin_step","binding_sha256")))
    return rows,sum(bool(r.get("unknown")) for r in merged.values())


def tree(data,items,dispatch):
    c.shape(data,c.STORY,"story.json")
    c.shape(dispatch,dict(c.DISPATCH,pending=c.PENDING),"dispatch.json")
    require(isinstance(items,Obligations),"sources/rounds","resolved obligations")
    c.shape(list(items),[c.OBLIGATION],"sources/obligations")
    ids=unique([r["id"] for r in data["rounds"]],"story.json.rounds")
    for i,row in enumerate(data["rounds"]):
        here=f"story.json.rounds.{i}"
        require(row["id"] in items.rounds,here+".id","missing round source")
        equal(row,items.rounds[row["id"]],here,"round source")
    require(set(ids)==items.rounds.keys(),"story.json.rounds","all round sources")
    require(data["synthetic"] is True,"story.json.synthetic","simulation only")
    nodes = data["nodes"]
    for i,n in enumerate(nodes):
        require(n["kind"] in ("branch","proposal","run") and (n["kind"]=="proposal")==("request" in n),
                f"story.json.nodes.{i}.kind","typed graph")
    require(set(data["signals"])<={"heartbeat","receipt","decision","edit","preview"},"story.json.signals","events")
    unique([n["id"] for n in nodes],"story.json.nodes")
    graph = {n["id"]:[n["parent"]] if n["parent"] else [] for n in nodes}
    kinds = {n["id"]:n["kind"] for n in nodes}
    merge = data["merge"]
    cell,common = merge["cell"],merge["common_base"]
    parents = unique(merge["parents"],"story.json.merge.parents")
    produced = unique(merge["produced"],"story.json.merge.produced")
    require({cell,common,*parents,*produced}<=graph.keys(),"story.json.merge","reference")
    require(kinds[cell]=="proposal","story.json.merge.cell","proposal")
    require(kinds[common]=="run","story.json.merge.common_base","run")
    require(len(parents)==2 and all(kinds[p]=="proposal" for p in parents),
            "story.json.merge.parents","two proposals")
    require(not graph[cell],f"story.json.nodes.{list(graph).index(cell)}.parent","only merge.parents may name parents")
    for parent in parents:
        require(graph[parent]==[common],"story.json.merge.parents","shared base")
    require(set(produced)=={n["id"] for n in nodes if n["kind"]=="run" and n["parent"]==cell},
            "story.json.merge.produced","every run of the merge cell")
    graph[cell] = list(parents)
    conflicts = []
    alt = data["alternate"]
    require(set(alt.values())<=graph.keys(),"story.json.alternate","node reference")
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
    unseen=[]
    for node,event in away["completions"].items():
        path="story.json.away.completions."+node
        require(node in graph,path,"node reference")
        c.alias(event["source"],"jobs/"+node+"/events.jsonl",path+".source")
        require(utc(event["at"],path+".at")<=back,path+".at","no later than return")
        if event["seq"]>progress.get(event["source"],0):
            unseen.append(node)
    detail,unknown = details(data,items,dispatch)
    paths = sorted(path for node in produced for path in ancestors(graph,node)[0])
    return dict(ancestor_paths=paths,parents=graph[cell],cycles=sorted(cycles),conflicts=conflicts,
                rejected=sorted(k for k,reason in data["rejections"].items() if reason and k in graph),
                archived=sorted(set(data["archive"]) & graph.keys()),unseen=sorted(unseen),
                heartbeat=next((k for k in reversed(data["signals"]) if k in ("receipt","decision","edit","preview")),None),
                progress=dict(progress),groups=list(Counter(n["question"] for n in nodes).values()),
                pending=sorted(r["obligation"] for r in detail),unknown=unknown,details=detail)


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


def consumption(records):
    """Count consumed requests, never authorization item numbers or retry attempts."""
    seen = {}
    for row in records:
        key = (row["use"]["authorization"],row["use"]["request_id"])
        require(all(type(v) is str and v for v in key),"sources/authorization-use.json.request_id","request key")
        equal(seen.setdefault(key,row),row,"sources/authorization-use.json.use","replay changed")
    return len(seen)


def resolve_account(record,grant,files,archives):
    """Resolve the grant, then every run from the archive registry, before any erasure."""
    c.shape(record,c.USAGE,"sources/authorization-use.json")
    c.shape(grant,c.AUTH,"sources/authorization.json")
    c.shape(archives,c.ARCHIVES,"sources/archives.json")
    path = "sources/authorization-use.json."
    req,use,receipt = record["request"],record["use"],record["receipt"]
    require(record["synthetic"],path+"synthetic","synthetic projection")
    require(req["item"]<len(grant["items"]),path+"request.item","authorization index")
    bound=grant["items"][req["item"]]
    proposal=bound["proposal"]
    c.alias(grant["id"],"authorization/"+proposal,"sources/authorization.json.id")
    c.alias(req["authorization"],grant["id"],path+"request.authorization")
    for field in bound:
        equal(req[field],bound[field],path+"request."+field,"authorization item")
    c.alias(req["content_sha256"],proposal+"/content",path+"request.content_sha256")
    c.alias(req["preview"]["sha256"],proposal+"/preview/"+str(req["preview"]["version"]),
            path+"request.preview.sha256")
    for key,value in req.items():
        equal(use.get(key),value,path+"use."+key,"request binding")
    equal(record["receipt_sha256"],canonical(receipt),path+"receipt_sha256","receipt binding")
    equal(receipt["request_id"],req["request_id"],path+"receipt.request_id","request binding")
    equal(use["result"],{k:receipt[k] for k in ("run","run_sha256","status")},path+"use.result","receipt")
    equal(record["base"],dict(run=req["base_run"],run_sha256=req["base_run_sha256"],status="succeeded"),
          path+"base","frozen baseline")
    require(receipt["status"]=="succeeded",path+"receipt.status","terminal")
    equal(record["limit"],grant["limit"],path+"limit","authorization")
    base=bound["base_run"]
    c.alias(bound["base_run_sha256"],base+"/run.json",path+"request.base_run_sha256")
    c.alias(receipt["run_sha256"],receipt["run"]+"/run.json",path+"receipt.run_sha256")
    child=receipt["run"]
    require(child!=base,path+"receipt.run","new run")
    require(archives["synthetic"],"sources/archives.json.synthetic","synthetic projection")
    unique([r["run"] for r in archives["runs"]],"sources/archives.json.runs.run")
    frozen={r["run"]:r for r in archives["runs"]}
    for name,ref,where in ((base,record["base"],path+"base"),(child,receipt,path+"receipt")):
        require(name in frozen,where+".run","not in the archive registry")
        for key in ("run_sha256","status"):
            equal(frozen[name][key],ref[key],"sources/archives.json."+name+"."+key,"registered run")
    index={f["path"]:i for i,f in enumerate(files)}
    for i,run in enumerate(archives["runs"]):
        where=f"sources/archives.json.runs.{i}"
        # Only the run this receipt names may claim a derivation, and it must be this request.
        equal(run["derivation"],{k:req[k] for k in c.DERIVATION} if run["run"]==child else None,
              where+".derivation","request binding")
        require(run["run"] in index,where+".run","missing archived file")
        file=files[index[run["run"]]]
        where=f"access.json.files.{index[run['run']]}"
        require(file["kind"]==("derived" if run["derivation"] else "original"),where+".kind","archived run")
        if run["derivation"]:
            equal(file["via"],[run["derivation"]["base_run"]],where+".via","direct base only")
        equal(digest(file["content"].encode()),run["content_sha256"],where+".content","registered content")
    return frozen


def account(record,deleted,frozen,limit,state):
    """A rerun needs the base archive in state, still holding its registered bytes."""
    req,receipt=record["request"],record["receipt"]
    base=req["base_run"]
    intact=(base in frozen and base in state and
            digest(state[base].encode())==frozen[base]["content_sha256"])
    c.shape(deleted,[dict(c.RUN,seq="positive",state=c.enum("deleted"))],"access.json.deletions")
    erased = set()
    for i,entry in enumerate(deleted):
        where = f"access.json.deletions.{i}"
        require(type(entry) is dict and type(entry.get("run")) is str,where+".run","run reference")
        matches = [r for r in frozen.values() if r["run"]==entry["run"]]
        require(len(matches)==1 and entry["run"] not in erased,where+".run","unique frozen run")
        require(entry.get("state")=="deleted" and type(entry.get("seq")) is int and entry["seq"]>0,
                where+".state","completed deletion")
        for key in ("run_sha256","status"):
            equal(entry.get(key),matches[0][key],where+"."+key,"pre-deletion binding")
        erased.add(entry["run"])
    return [dict(run=receipt["run"],erased=receipt["run"] in erased,
                 rerun_allowed=intact and not erased.intersection((receipt["run"],base)) and
                               consumption([record])<limit)]


def barrier(doc,subjects):
    terminals = {}
    for i,step in enumerate(doc["steps"]):
        if step["action"]=="delete":
            break
        if step["action"]=="terminal":
            state = step["outcome"],step["quarantined"]
            require(terminals.setdefault(step["id"],state)==state,f"access.json.steps.{i}","contradictory terminal")
    leases = {r["id"]:r for r in doc["running"] if r["input"] in subjects}
    stopped = set()
    initial = sorted(leases)
    refused = None
    for step in doc["steps"]:
        op = step["action"]
        require(op in ("request","delete","stop","terminal","release"),"access.json.steps.action","operation")
        if op=="delete":
            break
        if op=="request":
            refused = dict(status="in_flight" if leases else "ready",running=sorted(leases),events=[])
            continue
        key = step["id"]
        if key not in leases or not refused:
            continue
        lease = leases[key]
        if op=="stop" and lease["kind"]=="job":
            stopped.add(key)
        elif op=="terminal" and key in stopped and step["outcome"]=="access_revoked" and step["quarantined"]:
            del leases[key]
        elif op=="release" and lease["kind"]=="export":
            del leases[key]
    else:
        raise Invalid("access.json.steps: missing delete")
    require(refused is not None,"access.json.steps","request before delete")
    return initial,refused,dict(status="in_flight" if leases else "ready",running=sorted(leases),events=[])


def alternative_plan(erase,files,verdicts,freed):
    """Keep the chosen order, then add only files that disabling retention newly frees."""
    return erase+[f["path"] for f in files
                  if verdicts.get(f["path"])=="retained" and freed.get(f["path"])=="erasable"]


def access(doc):
    from contracts import shape,ACCESS,RUN
    shape(doc,dict(ACCESS,usage=dict,grant=dict,archives=dict),"access.json")
    record,grant=doc["usage"],doc["grant"]
    frozen=resolve_account(record,grant,doc["files"],doc["archives"])
    equal(grant["limit"],doc["authorization"]["limit"],"access.json.authorization.limit","grant")
    require(doc["synthetic"] is True,"access.json.synthetic","simulation only")
    require(len(doc["clock"])>=4,"access.json.clock","expiry, rollback and renewal observations")
    captures = doc["captures"]
    batches = unique([c["batch"] for c in captures],"access.json.captures.batch")
    files = unique([f["path"] for f in doc["files"]],"access.json.files.path")
    allowed = set(batches+files+["other","paper"])
    for i,f in enumerate(doc["files"]):
        path = f"access.json.files.{i}"
        require(f["kind"] in ("original","fragment","copy","derived"),path+".kind","file type")
        require(set(unique(f["via"],path+".via"))<=allowed,path+".via","input reference")
    for i,e in enumerate(doc["log"]):
        require("subject" not in e or e["subject"] in allowed,f"access.json.log.{i}.subject","policy ref")
    if doc["running"]:
        unique([r["id"] for r in doc["running"]],"access.json.running.id")
    for i,r in enumerate(doc["running"]):
        require(r["id"] not in files and r["id"] not in frozen,f"access.json.running.{i}.id","already archived")
        require(r["input"] in batches and r["kind"] in ("job","export"),"access.json.running","lease input")
    require(len({(c["record"],digest(c["text"].encode())) for c in captures})==1,
            "access.json.captures","shared version")
    for i,c in enumerate(captures):
        where = f"access.json.captures.{i}.collected_at"
        at = utc(c["collected_at"],where)
        require(all(at<=utc(e["at"],where) for e in doc["log"] if e.get("subject")==c["batch"]),
                where,"capture before policy")
    blocks = fold(doc["log"],doc["clock"])
    denied = [{e["subject"] for e in b} for b in blocks]
    initial,refused,after = barrier(doc,denied[-1])
    before = dict(status=refused["status"],quarantine=initial)
    if after["running"]:
        return dict(before=before,refused=refused,after_terminal=after,recovered=[],interrupted=[],
                    changed=[],missing=[],proposal_after_erase=[])
    verdicts = impact(doc["files"],blocks[-1])
    files = {f["path"]:f for f in doc["files"]}
    unique(doc["erase"],"access.json.erase")
    for path in doc["erase"]:
        require(verdicts.get(path)=="erasable","access.json.erase."+path,"exclusive")
    current = {k:f["content"] for k,f in files.items()}
    require(doc["replacements"].keys()<=files.keys(),"access.json.replacements","file reference")
    current.update(doc["replacements"])
    archive=current.copy()
    events = after["events"]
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
    desc,frontier = set(),{record["base"]["run"]}
    while frontier:
        frontier = {k for k,v in files.items() if frontier.intersection(v["via"])}-desc
        desc.update(frontier)
    def deletion_log(log):
        return [dict({k:frozen[e["path"]][k] for k in RUN},seq=e["seq"],state=e["state"]) for e in log
                if e["state"]=="deleted" and e["path"] in frozen]
    after["runs"]=deletion_log(events)
    saved = account(record,after["runs"],frozen,grant["limit"],current)
    used = {r["run"] for r in saved}
    require(record["limit"]==doc["authorization"]["limit"],"sources/authorization-use.json.limit","authorization")
    require(used<=desc and len(used)<=doc["authorization"]["limit"],"access.json.authorization","usage")
    def keys(state):
        return sorted(k for k,v in verdicts.items() if v==state)
    # A separate erasure replay uses the same authorization with retention disabled.
    alternative = impact(doc["files"],[dict(e,keep_derived=False) for e in blocks[-1]])
    candidates=alternative_plan(doc["erase"],doc["files"],verdicts,alternative)
    journal=[]
    erase(candidates,files,archive,journal,doc["interrupt"])
    erase(candidates,files,archive,journal)
    lost = used-archive.keys()
    require(not confirmed(files,lost,journal),"access.json.authorization","erasure evidence")
    after["alternative_runs"]=deletion_log(journal)
    receipts = account(record,after["alternative_runs"],frozen,grant["limit"],archive)
    changed=list(dict.fromkeys(e["path"] for e in events+journal if e["state"]=="changed"))
    during_expiry = impact(doc["files"],blocks[1])
    citations = sorted({e["subject"] for group in blocks for e in group if e.get("keep_citation")})
    return dict(proposal_retained=saved,refused=refused,after_terminal=after,citations=citations,
                proposal_after_erase=receipts,before=before,expired_only=sorted(during_expiry.keys()-verdicts.keys()),
                erasable=keys("erasable"),overlap=sum(e["kind"]=="revoke" for e in blocks[-1]),expired="paper" in denied[1],
                rollback="paper" in denied[2],renewed="paper" not in denied[3],shared=keys("shared"),
                mixed=keys("mixed"),changed=changed,interrupted=interrupted,recovered=paths("deleted"),
                missing=sorted(confirmed(files,files.keys()-current.keys(),events)),used=consumption([record]),
                running=initial,retained=keys("retained"),
                descendants=sorted(desc),same_content=sorted(same),
                **{c["batch"]:c["batch"] in denied[-1] for c in captures})
