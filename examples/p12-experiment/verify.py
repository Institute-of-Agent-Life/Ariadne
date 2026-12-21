"""Synthetic projections for protocol operations, not job or authorization files."""
from datetime import datetime, timezone, timedelta
from hashlib import sha256
import json
from decimal import Decimal
import re

from check import require
from contracts import decision, fields, lockable, fixture_registry


def utc(text):
    require(isinstance(text,str) and re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ",text),"story.json UTC timestamp")
    return datetime.strptime(text,"%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


def wire(obj):
    return json.dumps(obj,ensure_ascii=False,sort_keys=True,separators=(",",":"),default=str).encode()


def digest(obj):
    return sha256(obj if isinstance(obj,bytes) else wire(obj)).hexdigest()


def raw_channel(channel,row):
    pos = row["direction"]>0
    return {"color":"green" if pos else "red","size":180 if pos else 220,
            "order":["main","alt"] if pos else ["alt","main"],
            "notification":"increase" if pos else "decrease",
            "note":"支持" if pos else "反對","arrow":"↑" if pos else "↓",
            "count":23 if pos else 21,"judgment":"agree" if pos else "disagree",
            "role":"supporter" if pos else "skeptic","log":"t=2" if pos else "t=-2"}[channel]


def public_events(events,revealed=False):
    """A public cursor is assigned only on publication, including backfill."""
    public,hidden = [],[]
    for i,e in enumerate(events,1):
        require(i==e["seq"],"twins.json seq gap")
        if e["protected"]:
            hidden.append(e)
        else:
            public.append([len(public)+1,e["op"],e["at"]])
    if revealed:
        for e in hidden:
            public.append([len(public)+1,e["op"],e["at"],True])
    return public


def guarded(now,publish):
    return "not_yet" if now<publish else "status_protected"


def public_view(row,now,publish,token,n,channel):
    # Project before computing any externally visible digest.
    phase = "running" if now<publish else "ended"
    info = dict(snapshot=dict(ref_token=token),published_n=n)
    result = dict(slot=row["slot"],kind="confirm_run",phase=phase,note="protected",publish_at=publish)
    visible = {"color":phase,"order":["main","alt"],"notification":"slot_ended" if now==publish else None,
               "count":n,"role":"seat-1","judgment":"sealed_round"}.get(channel)
    return dict(result=result,surface=visible,info=info,binding_sha256=digest(info),
                retry=guarded(now,publish))


def twins(t):
    end = 60*t["publish_minutes"]
    times = sorted({0,*t["elapsed"],t["ordinary_at"],end,end+1})
    def projection(row,channel,key):
        visible = []
        for now in times:
            out = public_view(row,now,end,t["token"],t["published_n"],channel)
            status = "running" if now<end else "ended"
            info = dict(snapshot=dict(ref_token=t["token"]),published_n=t["published_n"])
            wanted = dict(color=status,count=t["published_n"],order=["main","alt"],role="seat-1",
                          judgment="sealed_round",notification="slot_ended" if now==end else None)
            require(out==dict(result=dict(slot=row["slot"],kind="confirm_run",phase=status,
                              note="protected",publish_at=end),surface=wanted.get(channel),info=info,
                              binding_sha256=digest(info),retry="not_yet" if now<end else "status_protected"),
                    "twins.json "+key+" "+channel+" public fields or notification at "+str(now))
            visible.append(out)
        return wire(visible)
    result = {}
    for key,pair in t["pairs"].items():
        channel = pair["channel"]
        a,b = pair["inputs"]
        require(wire(raw_channel(channel,a))!=wire(raw_channel(channel,b)),"twins.json "+key+" raw direction")
        for variants in ([a,b],[dict(a,elapsed=x) for x in t["elapsed"]],[dict(a,outcome=x) for x in t["statuses"]]):
            require(len({projection(r,channel,key) for r in variants})==1,"twins.json "+key+" neutral projection")
        result[key] = dict(raw_different=True,neutral_equal=True)
    streams,back = [],[]
    for left,right in [((599,"succeeded",-1),(599,"succeeded",1)),
                       tuple((x,"succeeded",1) for x in t["elapsed"]),
                       tuple((599,x,1) for x in t["statuses"])]:
        for finished,outcome,sign in (left,right):
            events = [dict(at=at,op=op,protected=op=="finished")
                      for at,op in ((0,"dispatch"),(finished,"finished"),(t["ordinary_at"],"ordinary"),(end,"slot_ended"))]
            events[1].update(outcome=outcome,direction=sign)
            internal = [dict(e,seq=i) for i,e in enumerate(sorted(events,key=lambda e:e["at"]),1)]
            # Compare the complete observable response and check for hidden writes.
            state = dict(branches={"main":dict(state="done" if outcome=="succeeded" else "ready",
                         publish_at=end,slot="main-1",released=False,settled=True,
                         direction=sign,finished=finished)},seen=set(),attempts=1)
            calls = []
            for now in (120,720):
                for op in ("reveal","dispatch","authorize","abandon","acknowledge","stop","query"):
                    args = dict(before="new",after="overlap",by="researcher") if op=="acknowledge" else {}
                    before = wire(state)
                    calls.append(entry(state,"main",op,now,dict(when="manual"),**args))
                    require(wire(state)==before,"twins.json "+op+" side effect")
            pub = public_events(internal)
            full = public_events(internal,True)
            require(pub==[[1,"dispatch",0],[2,"ordinary",t["ordinary_at"]],[3,"slot_ended",end]] and
                    full==pub+[[4,"finished",finished,True]],"twins.json public pub backfill original time")
            streams.append(wire([pub,calls]))
            if finished not in [e[2] for e in back]:
                back.append(full[-1])
    require(len(set(streams))==1,"twins.json public stream")
    return dict(result,duration=True,success_failure=True,status=guarded(end,end),
                sealed=next(k for k in ["sealed_round","sealed_set","protocol","validation"] if k in t["protected"]),
                public=pub,backfill=back)


def phase(state,worse):
    return "ready" if worse and state in ("authorized","ready") else state


def eligibility(keys,seen,outcome,shown,verified):
    if not verified:
        return "unverified"
    return "overlap" if outcome==shown and set(keys).intersection(seen) else "new"


def affected(target,seen,participants=None):
    from design import align
    if participants is not None:
        require(target["identity"] in participants and seen["identity"] in participants,
                "story.json participants unregistered identity")
    if not seen.get("complete",True) or not target.get("complete",True):
        return "unverified"
    if target["identity"]!=seen["identity"]:
        return "new"
    keys = align(target.get("domain"),seen.get("domain"),target.get("normalize","exact"),
                 target["keys"],seen["keys"])
    if keys is None:
        return "unverified"
    same_result = (target["outcome"]==seen["outcome"] and target["term"]==seen["term"] and
                   target["snapshot"]==seen["snapshot"] and seen["snapshot"] is not None)
    if (same_result or set(seen.get("runs",[])) & set(target.get("runs",[])) or
            set(seen.get("judgments",[])) & set(target.get("sealed",[])) or
            (keys and target["outcome"] in [seen["outcome"],*seen.get("derived_from",[])])):
        return "overlap"
    return "new"


def exposure_id(path,event,line,original=None):
    if "seq" in event:
        return path+"#"+str(event["seq"])
    return path+"#"+str(line)+"@"+digest(original if original is not None else event)


def ordered(events,path):
    require(isinstance(events,list) and events,path+" events required")
    last = None
    for i,e in enumerate(events,1):
        require(isinstance(e,dict) and {"seq","at","by","op"}<=e.keys(),path+" seq at by op required")
        at = utc(e["at"])
        require(type(e["seq"]) is int and e["seq"]==i and (last is None or last<=at),
                path+" causal order seq/at "+str(i))
        last = at
        yield e,at


def recover(window,cost):
    path = "story.json recovery"
    ops = []
    for event,_ in ordered(window["events"],path):
        require(event["by"]=="core" and event["arm"]==window["events"][0]["arm"],path+" job identity")
        ops.append(event["op"])
    stages = ["reserve","consume","copy","start","receipt"]
    revoke = ops[-1] in ("revoked","stopped","expired","access_revoked","snapshot_changed")
    require((ops[:-1]==stages[:3] if revoke else ops==stages[:len(ops)]),path+" interrupt prefix")
    state = "consumed" if "consume" in ops else "reserved"
    if not window["readable"]:
        state,reason = "unknown","unreadable"
    elif "receipt" in ops:
        state,reason = "settled","receipt"
    elif window["live"] or not window["lock_free"]:
        reason = "running"
    elif "start" in ops:
        state,reason = "settled","interrupted"
    else:
        state,reason = "released",ops[-1] if revoke else "not_started"
    charged = int(state!="released")
    actual = window["events"][-1].get("cost_actual",cost) if state=="settled" else cost
    return dict(state=state,charged=charged,cost=charged*actual,reason=reason,copied="copy" in ops)


def peek_status(requested,durable):
    exposed = requested and durable
    return dict(retry="check_remaining" if exposed else "status_protected",
                exposure="execution_status" if exposed else None,estimate_visible=False)


def advance(state,events):
    require(state=="consumed","protocol.json start before consume")
    copied = False
    for action in events:
        if action in ("revoked","stopped","expired","access_revoked","snapshot_changed"):
            return dict(started=False,reason=action,preflight=copied)
        if action=="copy":
            copied = True
        if action=="start":
            require(copied,"protocol.json start without verified copy")
            return dict(started=True,reason=None,preflight=True)
    return dict(started=False,reason="not_started",preflight=copied)


def prestart(original,current,revoked=False):
    same_meta = len(original)==len(current)
    reason = ("snapshot_changed" if digest(original)!=digest(current) else
              "revoked" if revoked else None)
    return dict(preflight=same_meta,reason=reason,started=reason is None)


def criterion(root,primary,comparison,k):
    return digest([root,k["arm"],digest(primary),comparison,{n:v for n,v in k.items() if n!="id"}])


def order(locked,recorded,clock=True,manual=False,seen=None):
    if not clock or (manual and seen is None and recorded>=locked):
        return "unverified"
    first = min(recorded,seen) if seen else recorded
    return "after" if first<=locked else "before"


def revision(orders,met):
    if not orders:
        return "undetermined"
    kinds = set(orders)
    if "unverified" in kinds:
        return "order_unverified"
    if kinds=={"before","after"}:
        return "both"
    if kinds=={"after"}:
        return "criteria_added"
    return "criteria_met" if met else "undetermined"


def test_metric(k,report):
    import operator
    test = k["test"]
    op = {">=":operator.ge,"<=":operator.le,">":operator.gt,"<":operator.lt}[test["op"]]
    return op(Decimal(str(report[test["metric"]])),Decimal(test["value"]))


def correct(selected,observed):
    require(selected!=observed["analysis"],"protocol.json correction requires wrong analysis")
    return dict(preserved=dict(observed),affected=list(observed["visible"]),analysis=selected)


def acknowledge(before,after,by):
    require(by=="researcher" and after!=before,"story.json acknowledge researcher change")
    return dict(eligibility_sha256=digest(after),changes=[before,after])


def reveal_allowed(state,rule,now,submitted=(),sealed=(),changed=False,actor="researcher"):
    branches = list(state["branches"].values())
    reasons,absent = [],[]
    if not branches or all(b["state"]=="abandoned" for b in branches):
        return decision("close")
    for b in branches:
        if b["publish_at"] is None:
            if b["state"]!="abandoned":
                reasons.append("not_dispatched")
        elif now<b["publish_at"]:
            reasons.append("not_yet")
        elif not (b["settled"] or b["released"] and b["state"]=="abandoned"):
            reasons.append("unsettled")
    if rule["when"]=="all_judged":
        required = {(r["round"]["id"],s) for r in rule["required"] for s in r["seats"]}
        missing = required-set(map(tuple,submitted))
        if not required or missing:
            if required and rule["absent"]=="proceed_after" and now>utc(rule["absent_after"]):
                absent = sorted(missing)
            else:
                reasons.append("required seats")
    elif rule["when"]=="at":
        if now<utc(rule["at"]):
            reasons.append("reveal.at")
    elif rule["when"]!="manual" or actor!="researcher":
        reasons.append("manual researcher")
    reasons.extend(sealed)
    if changed:
        reasons.append("eligibility_changed")
    return dict(decision(*reasons),absent=absent)


def entry(state,arm,op,now,rule,**kwargs):
    b = state["branches"][arm]
    if op=="acknowledge":
        return acknowledge(kwargs["before"],kwargs["after"],kwargs["by"])
    if op=="reveal":
        return reveal_allowed(state,rule,now,**kwargs)
    published = b["publish_at"]
    if op=="stop":
        return dict(recorded=True)
    if op=="query":
        return dict(phase="not_started" if published is None or b["released"] else
                    "running" if now<published else "ended")
    require(op in ("authorize","dispatch","abandon"),"story.json op")
    if published and not b["released"] and b["slot"] not in state["seen"]:
        return decision(guarded(now,published))
    if b["state"] in ("done","running","abandoned"):
        return decision("not_rerunnable")
    return decision()


def fold(p,events):
    branches = {a["id"]:dict(state="ready",slot=None,count=0,publish_at=None,settled=False,released=False)
                for a in p["arms"]}
    result = dict(branches=branches,attempts=0,seen=set())
    previews,exposed = set(),set()
    for e,at in ordered(events,"story.json events"):
        require(isinstance(e.get("arm"),str),"story.json events arm required")
        arm,op = e["arm"],e["op"]
        where = "story.json events "+str(e["seq"])+" "+arm+" "+op
        require(arm in branches,where+" unknown arm")
        b = branches[arm]
        require(e["by"]==("researcher" if op in ("authorize","abandon","peek","preview") else "core"),
                where+" by identity")
        if op in ("authorize","dispatch","abandon"):
            check = entry(result,arm,op,at,p["reveal"])
            require(check["allowed"],where+" "+str(check["reasons"]))
        if op=="authorize":
            require(b["state"]=="ready",where+" invalid authorization")
            b["state"]="authorized"
        elif op=="dispatch":
            require(b["state"]=="authorized",where+" not authorized")
            result["attempts"] += 1
            b["count"] += 1
            b.update(state="running",slot=arm+"-"+str(b["count"]),settled=False,released=False,
                     publish_at=at+timedelta(minutes=p["caps"]["minutes"]))
        elif op=="abandon":
            require(e.get("reason","").strip(),where+" reason")
            b["state"]="abandoned"
        elif op in ("done","fail","release"):
            require(b["state"]=="running",where+" invalid transition")
            if op=="release":
                evidence = recover(e["window"],p["caps"]["cost_micros"])
                prefix = e["window"]["events"]
                require(prefix[0]["arm"]==arm,where+" release arm mismatch")
                start = b["publish_at"]-timedelta(minutes=p["caps"]["minutes"])
                require(start<=utc(prefix[0]["at"])<=utc(prefix[-1]["at"])<=at,where+" release time")
                require(evidence["state"]=="released",where+" no release evidence")
            b.update(state="done" if op=="done" else "ready",settled=op!="release",released=op=="release")
        else:
            require(op in ("preview","expose","peek") and e.get("scope")=="execution_status"
                    and b["slot"] and b["slot"]==e.get("slot") and at>=b["publish_at"],where+" slot or not_yet")
            slot = e["slot"]
            if op=="preview":
                previews.add(slot)
            elif op=="expose":
                require(slot in previews,where+" preview required")
                exposed.add(slot)
            else:
                require(slot in exposed,where+" exposure required")
                result["seen"].add(slot)
    states = {r["state"] for r in branches.values()}
    result["phase"] = ("completed" if states<={"done","abandoned"} and "done" in states else
                       "running" if result["attempts"] else "locked")
    return result


def allocate(ledger,request,attempts,authorized=True,eligible=True):
    key = request["request_id"]
    checksum = digest(request)
    if key in ledger:
        row = ledger[key]
        return row["receipt"] if row["request_sha256"]==checksum else decision("request_conflict")
    if not authorized or not eligible:
        return decision("authorization_stale" if not authorized else "eligibility_changed")
    if sum(row["state"]!="released" for row in ledger.values())>=attempts:
        return decision("attempts_exhausted")
    receipt = dict(decision(),slot=request["arm"]+"-"+str(len(ledger)+1))
    ledger[key] = dict(request_sha256=checksum,state="reserved",receipt=receipt)
    return receipt


def confirmed(manifest,settled,receipt,authorization,request,run,verified):
    c = manifest.get("confirm")
    if not verified:
        return decision("archive")
    if not isinstance(c,dict) or "simulated" in manifest or "derivation" in manifest:
        return decision("confirm exclusive")
    if authorization.get("by")!="researcher" or authorization.get("op")!="authorize":
        return decision("authorization researcher")
    reasons = []
    if authorization.get("purpose")!="confirm":
        reasons.append("authorization purpose")
    ref = authorization.get("authorization",{})
    payload = {k:v for k,v in authorization.items() if k!="authorization"}
    content = (json.dumps(payload,ensure_ascii=False,indent=2)+"\n").encode()
    if ref.get("sha256")!=digest(content):
        reasons.append("authorization.sha256")
    if set(c)!={"protocol","snapshot","analysis","authorization","request_id","arm"}:
        reasons.append("confirm fields")
    for key in ("protocol","snapshot","analysis"):
        target = authorization.get(key,{})
        cols = ("id","sha256") if key=="snapshot" else ("id","version","sha256")
        if (target.get("kind")!=key or target.get("study")!=ref.get("study") or
                type(target.get("version")) is not int or not target.get("id") or
                not re.fullmatch("[a-f0-9]{64}",str(target.get("sha256"))) or
                wire(c.get(key))!=wire({k:target.get(k) for k in cols})):
            reasons.append("confirm."+key)
    if ref.get("kind")!="authorization" or not ref.get("id") or c.get("authorization")!=ref.get("id"):
        reasons.append("confirm.authorization")
    if (not c.get("arm") or c.get("arm")!=authorization.get("arm") or request.get("arm")!=c.get("arm")
            or request.get("authorization")!=ref or type(request.get("version")) is not int
            or request.get("version")!=authorization.get("protocol",{}).get("version")):
        reasons.append("request binding")
    if (c.get("request_id")!=request["request_id"] or settled.get("request_id")!=request["request_id"]
            or settled.get("request_sha256")!=digest(request)):
        reasons.append("request binding")
    if settled.get("state")!="settled" or settled.get("authorization")!=authorization.get("authorization"):
        reasons.append("settled authorization")
    if (not receipt.get("job") or receipt["job"]!=settled.get("job") or receipt.get("run")!=run
            or settled.get("run")!=run or receipt.get("confirm_sha256")!=digest(c)):
        reasons.append("receipt run")
    return decision(*reasons)


def authorized(frozen,current,eligibility):
    reasons = ["authorization_stale "+key for key in sorted(frozen.keys()|current.keys())
               if key not in frozen or key not in current or wire(frozen[key])!=wire(current[key])]
    if not eligibility:
        reasons.append("eligibility_changed")
    return decision(*reasons)


def binding_case(protocol,p,request,run,authorization):
    """Inputs to the future Confirmed predicate. No P01 or P04 archive is fabricated."""
    arm = next(a for a in p["arms"] if a["id"]==request["arm"])
    fields = dict(op="authorize",by="researcher",protocol=protocol,purpose="confirm",arm=arm["id"],
                  snapshot=p["data"]["snapshot"],analysis=arm["analysis"],caps=p["caps"])
    confirm = dict(arm=arm["id"],request_id=request["request_id"],authorization=authorization["id"])
    for key in ("protocol","analysis","snapshot"):
        names = ("id","sha256") if key=="snapshot" else ("id","version","sha256")
        confirm[key] = {name:fields[key][name] for name in names}
    ledger = dict(state="settled",request_id=request["request_id"],request_sha256=digest(request),
                  job="synthetic",run=run,authorization=authorization)
    return dict(manifest=dict(confirm=confirm),settled=ledger,request=request,run=run,verified=True,
                authorization=dict(fields,authorization=authorization),
                receipt=dict(job=ledger["job"],run=run,confirm_sha256=digest(confirm)))


def prior_samples(data):
    ex = data["experiment"]
    domain = data["domain"]
    confirm = data["domain_confirmed"]
    complete = (domain["confirmed_by"]==confirm["by"]=="researcher" and confirm["target"]==ex["domain"]
                and confirm["kind"]=="unit_domain_confirmed" and confirm["value"] is True and
                all(r in [s["source"] for s in domain["sources"]] for r in (ex["source"],ex["pilot"])))
    return [dict(domain=ex["domain"],formal_domain=ex["domain"],normalize=domain["normalize"],
                 source=ex["pilot"],complete=complete,keys=data["pilot"]["keys"],formal_keys=list(data["formal.csv"]))]


def revise(cites,history,shown,reports,confirmations=(),adopt=None,clock=True,target=None):
    orders,met = [],[]
    for ref in cites:
        matches = [v for v in history if v["version"]==ref["version"] and v["criterion"]["id"]==ref["id"]]
        require(len(matches)==1,"story.json revision cites version/id")
        item = current = matches[0]
        versions = []
        while current:
            require(current not in versions and current["root"]==item["root"],"story.json revision amends lineage")
            key = criterion(current["root"],current["primary"],current["comparison"],current["criterion"])
            if not versions:
                require(key==ref["criterion_sha256"],"story.json revision criterion_sha256 mismatch")
            if key!=ref["criterion_sha256"]:
                break
            versions.append(current)
            parent = current.get("amends")
            if parent is None:
                break
            candidates = [v for v in history if v["version"]==parent and v["locked"]<=current["locked"]
                          and v["criterion"]["arm"]==item["criterion"]["arm"]]
            require(len(candidates)==1,"story.json revision amends parent")
            current = candidates[0]
        k = item["criterion"]
        orders.append(order(min(v["locked"] for v in versions),shown,clock))
        if k["kind"]=="mechanical":
            met.append(test_metric(k,reports[k["arm"]]))
        else:
            protocol = item.get("protocol")
            fields(protocol,"study kind id version sha256","story.json revision protocol")
            require(protocol["kind"]=="protocol" and type(protocol["version"]) is int and
                    protocol["version"]==item["version"],"story.json revision protocol version")
            criterion_ref = dict(protocol,kind="criterion",sha256=ref["criterion_sha256"],
                                 id="/".join((protocol["id"],k["arm"],k["id"])))
            met.append(any(d.get("by")=="researcher" and d.get("kind")=="criterion_confirmed"
                           and wire(d.get("target"))==wire(criterion_ref) for d in confirmations))
    return dict(kind=revision(orders,all(met) if met else False),
                adopted=bool(target and target.get("kind")=="revision" and adopt and adopt.get("target")==target
                             and adopt["by"]=="researcher" and adopt["kind"]=="revision_adopted"))


def workflow(data,raw,simulation):
    t,p = data["story"],data["protocol"]
    registry = fixture_registry(data,raw)
    seen = prior_samples(data)
    main,alt = p["arms"]
    a,b = data["analysis"],data["alternative"]
    changes = t["changes"]
    def lock(**edits):
        return lockable(dict(p,**edits),registry,seen,for_authorization=True)
    allowed = lock()
    require(allowed["allowed"],"protocol.json lock "+str(allowed["reasons"]))
    result = dict(lock_allowed=allowed["allowed"],
        unconfirmed=lock(pilot_overlap=[dict(p["pilot_overlap"][0],decision=None)]),
        analysis_swap=lock(arms=[dict(main,analysis=alt["analysis"]),alt])["allowed"],
        override=lock(primary=changes["override"])["allowed"],
        forged_simulation=lock(arms=[main,dict(alt,simulation_result=main["simulation_result"])])["allowed"])
    file = data["snapshot"]["files"][0]["path"]
    snap = raw[file]
    result["lock_edit"] = authorized(p,dict(p,arms=[alt]),True)["allowed"]
    auth = registry.resolve(t["authorization"],"authorization","story.json authorization")
    require(auth["by"]=="researcher" and auth["protocol"]==t["protocol"] and auth["op"]=="authorize" and
            auth["purpose"]=="confirm" and auth["snapshot"]==p["data"]["snapshot"] and
            auth["arm"]==main["id"] and auth["analysis"]==main["analysis"] and auth["caps"]==p["caps"],
            "authorization.json researcher binding")
    binding = dict(authorization=t["authorization"],data=digest(snap),code=digest(raw["analyze.py"]),caps=p["caps"])
    for field in ("code","data","caps"):
        change = dict(p["caps"],cost_micros=changes[field]) if field=="caps" else digest(raw[changes[field]])
        result[field] = authorized(binding,dict(binding,**{field:change}),True)["allowed"]
    result["same_size"] = prestart(snap,snap[:-2]+b"7\n")
    actions = t["operations"]
    result["copy_revoke"] = advance("consumed",actions["copy_revoke"])
    pos = actions["status"].index
    result["status_peek"] = peek_status(pos("preview")<pos("expose"),pos("expose")<pos("read_status"))
    ledger = {}
    for req in t["requests"]:
        allocation = allocate(ledger,req,p["caps"]["attempts"])
    result["double"] = len(ledger)
    result["cost_retry"] = allocation["allowed"]
    case = binding_case(t["protocol"],p,t["requests"][0],digest(t["revision"]["result"]),t["authorization"])
    require(confirmed(**case)["allowed"],"story.json confirm binding")
    for field in (t["candidate"]["field"],"simulated"):
        candidate = dict(case["manifest"]["confirm"],authorization="unissued")
        result["hand_"+field] = confirmed(**dict(case,manifest={field:candidate}))["allowed"]
    states = {}
    for out,key in [("stagger","events"),("abandon","abandon"),("retry","retry")]:
        state = states[out] = fold(p,t[key])
        result[out] = {k:state[k] for k in ("phase","attempts")}
    rev = t["revision"]
    shown = utc(rev["shown"])
    required = [[r["round"]["id"],seat] for r in p["reveal"]["required"] for seat in r["seats"]]
    def reveal(submitted,sealed=()):
        return reveal_allowed(states["stagger"],p["reveal"],shown,submitted,sealed)
    result["unrelated"] = reveal(t["rounds"]["submitted"])["allowed"]
    result["sealed_reveal"] = reveal(required,["sealed_set"] if set(t["sealed"])&data[file].keys() else [])["allowed"]
    require(all(utc(e["at"])<=shown for e in t["events"]),"story.json revision.shown before settlement")
    require(reveal(required)["allowed"],"story.json revision.shown before publish_at or locked reveal")
    criteria = p["revision_criteria"]
    reports = {k:dict(estimate=y) for k,y in rev["result"].items()}
    result["mechanical"] = {k["arm"]:test_metric(k,reports[k["arm"]]) for k in criteria}
    result["recovery"] = {name:recover(row,p["caps"]["cost_micros"]) for name,row in t["recovery"].items()}
    view_log = list(ordered(t["exposures"],"story.json exposures"))
    for row,when in view_log:
        require(row["identity"] in t["participants"] and row["by"]=="researcher" and
                row["op"] in ("peek","external") and when<=shown,
                "story.json exposures identity operation time")
    by_type = {row["op"]:row for row,_ in view_log}
    require(len(by_type)==len(view_log) and set(by_type)=={"peek","external"} and
            by_type["external"]["identity"]==t["external"]["identity"],"story.json exposures identity coverage")
    actor = next((x for x in t["actors"] if x["name"]==t["peek"]["actor"]),None)
    require(actor and by_type["peek"]["identity"]==actor["identity"] and all(r["identity"] in t["participants"] for r in t["actors"]),"story.json actors identity")
    def context(who,name):
        return dict(identity=who["identity"],snapshot=digest(raw[name]),keys=list(data[name]),
                    term=a["primary"]["contrast"]["term"],outcome=a["primary"]["outcome"],
                    domain=seen[0]["domain"],normalize=seen[0]["normalize"],complete=seen[0]["complete"])
    viewed = context(actor,t["views"][t["peek"]["via"]])
    def risk(who,name):
        return affected(context(who,name),viewed,t["participants"])
    for key,r in zip(("peek","rename","window","reset"),t["actors"]):
        result[key] = risk(r,file)
    result["B"] = phase("authorized",risk(actor,t["views"]["B"])!="new")
    result["C"] = risk(actor,t["views"]["C"])
    result["manual"] = affected(context(actor,file),dict(viewed,**t["external"],snapshot=None),t["participants"])
    correction = t["correction"]
    refs = {arm["id"]:arm["analysis"] for arm in p["arms"]}
    observed = dict(analysis=refs[correction["used"]],visible=correction["viewed_by"],
                    snapshot=digest(snap),reason=correction["reason"])
    amend = correct(refs[correction["selected"]],observed)
    result["preserved"] = amend["preserved"]==observed and amend["analysis"]!=observed["analysis"]
    result["wrong_version"] = risk(actor,file) if actor["identity"] in amend["affected"] else "new"
    worse = result["peek"]!="new"
    result["active_held"] = phase("running",worse)=="running"
    require(actions["late_peek"].index("done")<actions["late_peek"].index("peek")
            <actions["late_peek"].index("acknowledge")<actions["late_peek"].index("reveal"),
            "story.json operations.late_peek causal order")
    ack = acknowledge("new",result["peek"],"researcher")
    result["completed"] = dict(rerun=phase(states["stagger"]["phase"],worse)=="ready",
        reveal=reveal_allowed(states["stagger"],p["reveal"],shown,required,changed=worse)["allowed"],
        acknowledged=ack["eligibility_sha256"]==digest(result["peek"]))
    locked,amended = utc(rev["locked"]),utc(rev["amended"])
    stamps = list(ordered(t["order"],"story.json order"))
    require([(e["op"],e["by"],at) for e,at in stamps]==[
            ("lock","researcher",locked),("reveal","researcher",shown),("amend","researcher",amended)],
            "story.json order op by times")
    require(locked<shown<amended,"story.json revision locked shown amended causal order")
    e = t["exposure"]
    require(type(e["seq"]) is int and e["seq"]>0 and e["source"].endswith(".jsonl") and
            utc(e["seen_at"])<=utc(e["recorded_at"])<=utc(e["imported_at"]),
            "story.json exposure source seq order")
    source = exposure_id(e["source"],e,1)
    history = {source:utc(e["recorded_at"])}
    result["delayed"] = order(locked,history[source])
    result["manual_order"] = order(locked,utc(e["imported_at"]),manual=True,seen=utc(e["seen_at"]))
    result["unknown"] = order(locked,shown,False)
    require(rev["root"].strip(),"story.json revision.root lineage")
    first = criteria[0]
    changed = dict(first,test=dict(first["test"],value=changes["threshold"]))
    chain,cites = [],[]
    for i,(k,primary) in enumerate(((first,a["primary"]),(changed,a["primary"]),(first,b["primary"])),1):
        chain.append(dict(root=rev["root"],version=i,amends=1 if i>1 else None,primary=primary,comparison=primary["contrast"],
                          criterion=k,locked=locked if i==1 else amended))
        cites.append(dict(version=i,id=k["id"],criterion_sha256=criterion(rev["root"],primary,primary["contrast"],k)))
    result["new_analysis"] = order(locked if cites[2]["criterion_sha256"]==cites[0]["criterion_sha256"] else amended,shown)
    for label,rows in [("original",cites[:1]),("changed",cites[1:2]),("both",cites[:2]),("clock_revision",cites[:1])]:
        result[label] = revise(rows,chain,shown,reports,clock=label!="clock_revision")["kind"]
    return result
