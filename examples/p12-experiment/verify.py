"""Synthetic projections for protocol operations, not job or authorization files."""
from datetime import datetime, timezone, timedelta
from hashlib import sha256
import itertools
import json
from functools import lru_cache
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


@lru_cache(maxsize=32)
def public_binding(token,n):
    return digest(dict(snapshot=dict(ref_token=token),published_n=n))


def public_view(row,now,publish,token,n,channel):
    # Project before computing any externally visible digest.
    phase = "running" if now<publish else "ended"
    info = dict(snapshot=dict(ref_token=token),published_n=n)
    result = dict(slot=row["slot"],kind="confirm_run",phase=phase,note="protected",publish_at=publish)
    visible = {"color":phase,"order":["main","alt"],"notification":"slot_ended" if now==publish else None,
               "count":n,"role":"seat-1","judgment":"sealed_round"}.get(channel)
    return dict(result=result,surface=visible,info=info,binding_sha256=public_binding(token,n),
                retry=guarded(now,publish))


def twins(t):
    end = 60*t["publish_minutes"]
    info = dict(snapshot=dict(ref_token=t["token"]),published_n=t["published_n"])
    binding = digest(info)
    result,records = {},{}
    for key,pair in t["pairs"].items():
        channel = pair["channel"]
        a,b = pair["inputs"]
        require(wire(raw_channel(channel,a))!=wire(raw_channel(channel,b)),"twins.json "+key+" raw direction")
        # Every direction meets every duration and outcome, so no leak can hide in one combination.
        for row,elapsed,outcome in itertools.product(pair["inputs"],t["elapsed"],t["statuses"]):
            full = dict(row,elapsed=elapsed,outcome=outcome)
            records[wire(full)] = full
        result[key] = dict(raw_different=True,neutral_equal=True)
    streams,back = [],[]
    wanted = {}
    for now in (0,end,end+1):
        status = "running" if now<end else "ended"
        values = dict(color=status,count=t["published_n"],order=["main","alt"],role="seat-1",
                      judgment="sealed_round",notification="slot_ended" if now==end else None)
        wanted[now] = {pair["channel"]:wire(dict(result=dict(slot="main-1",kind="confirm_run",phase=status,
            note="protected",publish_at=end),surface=values.get(pair["channel"]),info=info,
            binding_sha256=binding,retry="not_yet" if now<end else "status_protected")) for pair in t["pairs"].values()}
    for row in records.values():
        finished,outcome = row["elapsed"],row["outcome"]
        events = [dict(at=at,op=op,protected=op=="finished")
                  for at,op in ((0,"dispatch"),(finished,"finished"),(t["ordinary_at"],"ordinary"),(end,"slot_ended"))]
        events[1].update(row)
        internal = [dict(e,seq=i) for i,e in enumerate(sorted(events,key=lambda e:e["at"]),1)]
        pub = [[1,"dispatch",0],[2,"ordinary",t["ordinary_at"]],[3,"slot_ended",end]]
        for n in range(1,len(internal)+1):
            prefix = internal[:n]
            visible = [e for e in pub if e[2]<=prefix[-1]["at"] and any(x["op"]==e[1] for x in prefix)]
            require(wire(public_events(prefix))==wire(visible),"twins.json public prefix "+str(n))
        full = public_events(internal,True)
        require(wire(full)==wire(pub+[[4,"finished",finished,True]]),"twins.json public pub backfill original time")
        if finished not in [e[2] for e in back]:
            back.append(full[-1])
        branch = dict(row,state="done" if outcome=="succeeded" else "ready",
                      publish_at=end,released=False,settled=True,finished=finished)
        state = dict(branches={"main":branch},seen=set(),attempts=1)
        before = wire(state)
        calls = []
        for now in range(end+2):
            for channel,expected in wanted[0 if now<end else now].items():
                value = public_view(row,now,end,t["token"],t["published_n"],channel)
                if wire(value)!=expected:
                    raise ValueError("twins.json "+channel+" "+outcome+" elapsed "+str(finished)+" public fields at "+str(now))
            for op in ("reveal","dispatch","authorize","abandon","acknowledge","stop","query"):
                args = dict(before="new",after="overlap",by="researcher") if op=="acknowledge" else {}
                calls.append(entry(state,"main",op,now,dict(when="manual"),**args))
            require(wire(state)==before,"twins.json entry side effect")
        streams.append(wire([pub,calls]))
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
    if not target.get("domain") or not seen.get("domain"):
        return "unverified"
    if seen.get("scope")=="status":
        return "new"
    if target["identity"]!=seen["identity"]:
        return "new"
    keys = align(target.get("domain"),seen.get("domain"),target.get("normalize","exact"),
                 target["keys"],seen["keys"])
    if keys is None:
        return "unverified"
    same_result = (target["outcome"]==seen["outcome"] and target["term"]==seen["term"] and
                   target.get("contrast")==seen.get("contrast") and
                   target["snapshot"]==seen["snapshot"] and seen["snapshot"] is not None)
    # On shared units the outcome, the primary comparison or anything derived from them is enough.
    informative = (target["outcome"]==seen["outcome"] or target["outcome"] in seen.get("derived_from",[]) or
                   seen["term"] is not None and target["term"]==seen["term"])
    sample = eligibility(keys,keys,True,informative,True)
    if (same_result or set(seen.get("runs",[])) & set(target.get("runs",[])) or
            set(seen.get("judgments",[])) & set(target.get("sealed",[])) or sample=="overlap"):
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
    def money(x):
        require(type(x) is int and x>=0,path+" cost_actual nonnegative")
        return x
    money(cost)
    for event,_ in ordered(window["events"],path):
        require("cost_actual" not in event or event["op"]=="receipt",path+" cost_actual requires receipt")
        require(event["by"]=="core" and event["arm"]==window["events"][0]["arm"],path+" job identity")
        ops.append(event["op"])
    stages = ["reserve","consume","copy","start","receipt"]
    revoke = ops[-1] in ("revoked","stopped","expired","access_revoked","snapshot_changed")
    require((ops[:-1]==stages[:3] if revoke else ops==stages[:len(ops)]),path+" interrupt prefix")
    state = "consumed" if "consume" in ops else "reserved"
    for key in ("live","lock_free","readable"):
        require(key in window and (type(window[key]) is bool or window[key] is None),path+" "+key+" boolean or null")
    # Only a receipt can replace the reserved amount.
    actual = money(window["events"][-1].get("cost_actual",cost))
    if not window["readable"] or window["live"] is None or window["lock_free"] is None:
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
    return dict(state=state,charged=charged,cost=charged*(actual if state=="settled" else cost),reason=reason,copied="copy" in ops)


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
    if not test or not report or report.get(test["metric"]) is None:
        return None
    op = {">=":operator.ge,"<=":operator.le,">":operator.gt,"<":operator.lt}[test["op"]]
    return op(Decimal(str(report[test["metric"]])),Decimal(test["value"]))


def correct(selected,observed):
    require(selected!=observed["analysis"],"protocol.json correction requires wrong analysis")
    return dict(preserved=dict(observed),affected=list(observed["visible"]),analysis=selected)


def acknowledge(before,after,by):
    require(by=="researcher" and after!=before,"story.json acknowledge researcher change")
    return dict(eligibility_sha256=digest(after),changes=[before,after])


def reveal_allowed(state,rule,now,log=None,actor="researcher"):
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
    submitted,opened,unsealed = set(),set(),set()
    sets = state.get("sets",{})
    exposures = [r for r in state.get("exposures",[]) if utc(r["at"])<=now]
    acknowledged = False
    if log is None:
        log = state.get("reveal_log",[])
    for e,at in ordered(log,"story.json reveal_log") if log else ():
        if at>now:
            break
        op = e["op"]
        require(e["by"]=="researcher","story.json reveal_log by")
        if op in ("submitted","round_opened"):
            ref = e["round"]
            require(ref in state["rounds"],"story.json reveal_log required seats round")
            if op=="submitted":
                require(ref["id"] not in opened,"story.json reveal_log submission after open")
                submitted.add((ref["id"],e["seat"]))
            else:
                opened.add(ref["id"])
        elif op=="set_unsealed":
            require(e["set"] in sets,"story.json reveal_log unknown set "+str(e["set"]))
            unsealed.add(e["set"])
        else:
            require(op=="acknowledged" and e["reason"].strip(),"story.json reveal_log acknowledged reason")
            acknowledged = (digest(exposures)==e["eligibility_sha256"] and
                            all(utc(r["at"])<at for r in exposures))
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
    for ref in state.get("rounds",[]):
        if ref["id"] not in opened:
            reasons.append("sealed_round "+ref["id"])
    for name in state.get("sealed",[]):
        if name not in unsealed:
            reasons.append("sealed_set "+name)
    if any(at<=now for at in state.get("changed",[])) and not acknowledged:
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


def authority(registry,ref,arm):
    auth = registry.resolve(ref,"authorization","story.json authorization")
    path = ref["id"]+".json "
    fields(auth,"by op purpose arm analysis snapshot caps protocol",path)
    require(auth["by"]=="researcher" and auth["op"]=="authorize",path+"authorization researcher")
    require(auth["purpose"]=="confirm",path+"authorization purpose")
    p = registry.resolve(auth["protocol"],"protocol",path+"protocol")
    require(auth["protocol"]==registry.data["story"]["protocol"],path+"protocol binding")
    require(auth["arm"]==arm and any(a["id"]==arm and a["analysis"]==auth["analysis"] for a in p["arms"]),
            path+"arm analysis")
    require(auth["snapshot"]==p["data"]["snapshot"],path+"snapshot")
    for name in ("snapshot","analysis"):
        registry.resolve(auth[name],name,path+name)
    fields(auth["caps"],"attempts cost_micros minutes",path+"caps")
    require(all(type(x) is int and int(k!="cost_micros")<=x<=p["caps"][k] for k,x in auth["caps"].items()),
            path+"caps exceed lock")
    return auth


def context(registry,identity,file,analysis):
    """What one person learns, or needs unseen, about one data file under one analysis."""
    frame,primary = prior_samples(registry.data)[0],analysis["primary"]
    return dict(identity=identity,snapshot=digest(registry.raw[file]),keys=list(registry.data[file]),
                term=primary["contrast"]["term"],contrast=primary["contrast"],outcome=primary["outcome"],
                domain=frame["domain"],normalize=frame["normalize"],complete=frame["complete"])


def views(registry,p):
    """The content of each recorded view, built only from the record of that view."""
    t = registry.data["story"]
    arms = {a["id"]:registry.resolve(a["analysis"],"analysis","protocol.json analysis") for a in p["arms"]}
    main = arms[p["arms"][0]["id"]]
    actor = next((x for x in t["actors"] if x["name"]==t["peek"]["actor"]),None)
    require(actor and all(r["identity"] in t["participants"] for r in t["actors"]),"story.json actors identity")
    seen = dict(peek=dict(context(registry,actor["identity"],t["views"][t["peek"]["via"]],main),scope=t["peek"]["scope"]))
    formal = context(registry,actor["identity"],snapshot_file(registry,p),main)
    # An outside report names units and an outcome, no file and no comparison.
    seen["external"] = dict(dict(formal,snapshot=None,term=None,contrast=None),**t["external"])
    wrong = t["correction"]
    require(wrong["viewed_by"] and set(wrong["viewed_by"])<=set(t["participants"]),
            "story.json correction viewed_by unregistered identity")
    seen["correction"] = dict(formal,**{k:arms[wrong["used"]]["primary"][k] for k in ("outcome","contrast")},
                              term=arms[wrong["used"]]["primary"]["contrast"]["term"])
    return actor,arms,seen


def exposure_effects(registry,p):
    """Every recorded view with its effect on each arm, in the order it was recorded."""
    t = registry.data["story"]
    actor,arms,seen = views(registry,p)
    rows = []
    for row,at in ordered(t["exposures"],"story.json exposures"):
        require(row["identity"] in t["participants"] and row["by"]=="researcher" and row["op"] in ("peek","external") and
                row["op"] not in [r["op"] for r in rows] and row["identity"]==seen[row["op"]]["identity"],
                "story.json exposures identity operation")
        rows.append(dict(op=row["op"],at=at,effect={arm:affected(
            context(registry,row["identity"],snapshot_file(registry,p),a),seen[row["op"]],t["participants"])
            for arm,a in arms.items()}))
    require({r["op"] for r in rows}=={"peek","external"},"story.json exposures identity coverage")
    return rows


def snapshot_file(registry,p):
    return registry.resolve(p["data"]["snapshot"],"snapshot","protocol.json snapshot")["files"][0]["path"]


def fold(p,events,registry):
    """Replay grants, views, reservations, releases and settlements in one time order."""
    from design import align
    branches = {a["id"]:dict(state="ready",slot=None,count=0,publish_at=None,settled=False,released=False,
                               arm=a["id"],stale=[]) for a in p["arms"]}
    story = registry.data["story"]
    sealed = registry.data["sealed_sets"]
    require(sealed["snapshot"]==p["data"]["snapshot"],"sealed_sets.json snapshot")
    sets = {}
    for row in sealed["sets"]:
        require(row["set"] not in sets and row["owner"] in ("P07","P11") and row["items"] and
                len(set(row["items"]))==len(row["items"]),"sealed_sets.json set owner items")
        sets[row["set"]] = row["items"]
    formal = prior_samples(registry.data)[0]
    def overlapping(items):
        keys = align(formal["domain"],formal["formal_domain"],formal["normalize"],formal["formal_keys"],items)
        return keys is None or not formal["complete"] or bool(keys)
    viewed = exposure_effects(registry,p)
    ledger = {}
    result = dict(branches=branches,attempts=0,seen=set(),ledger=ledger,sets=sets,
                  sealed=[name for name,items in sets.items() if overlapping(items)],
                  changed=[r["at"] for r in viewed if set(r["effect"].values())!={"new"}],
                  rounds=[r["round"] for r in p["reveal"]["required"]],
                  reveal_log=story["reveal_log"],exposures=story["exposures"])
    previews,exposed = set(),set()
    for e,at in ordered(events,"story.json events"):
        require(isinstance(e.get("arm"),str),"story.json events arm required")
        arm,op = e["arm"],e["op"]
        where = "story.json events "+str(e["seq"])+" "+arm+" "+op
        require(arm in branches,where+" unknown arm")
        b = branches[arm]
        require(e["by"]==("researcher" if op in ("authorize","abandon","peek","preview") else "core"),
                where+" by identity")
        require(at>=utc(story["revision"]["locked"]),where+" before locked")
        for r in branches.values():
            # Records in separate logs with one timestamp have no known order. Assume the view came first.
            if r["state"]=="authorized" and any(r["granted"]<=x["at"]<=at and x["effect"][r["arm"]]!="new" for x in viewed):
                r.update(state=phase(r["state"],True),stale=r["stale"]+[r["authorization"]])
        if op in ("authorize","dispatch","abandon"):
            check = entry(result,arm,op,at,p["reveal"])
            require(check["allowed"],where+" "+str(check["reasons"]))
        if op!="done":
            require("report" not in e,where+" report requires done")
        if op=="authorize":
            require(b["state"]=="ready",where+" invalid authorization")
            auth = authority(registry,e.get("authorization"),arm)
            require(b["stale"] or b["count"] or arm!=p["arms"][0]["id"] or e["authorization"]==story["authorization"],
                    where+" first authorization is not story.json authorization")
            require(e["authorization"] not in b["stale"],where+" authorization_stale eligibility_changed")
            require(sum(r["authorization"]==e["authorization"] and r["state"]!="released"
                        for r in ledger.values())<auth["caps"]["attempts"],where+" attempts_exhausted")
            b.update(state="authorized",authorization=e["authorization"],caps=auth["caps"],granted=at)
        elif op=="dispatch":
            stale = b["state"]=="ready" and e.get("authorization") in b["stale"]
            require(b["state"]=="authorized" or stale,where+" not authorized")
            require(e.get("authorization")==b["authorization"],where+" authorization binding")
            authority(registry,e["authorization"],arm)
            req = dict(arm=arm,version=story["protocol"]["version"],authorization=e["authorization"],
                       request_id=e.get("request_id"))
            held = set(ledger)
            receipt = allocate(ledger,req,b["caps"]["attempts"],eligible=not stale)
            require(receipt["allowed"],where+" "+str(receipt["reasons"]))
            # The same request gets the same reply, which is not a second reservation.
            require(req["request_id"] not in held,where+" request_id already reserved")
            result["attempts"] += 1
            b["count"] += 1
            b.update(state="running",slot=receipt["slot"],request_id=req["request_id"],settled=False,released=False,
                     publish_at=at+timedelta(minutes=b["caps"]["minutes"]))
        elif op=="abandon":
            require(e.get("reason","").strip(),where+" reason")
            b["state"]="abandoned"
        elif op in ("done","fail","release"):
            require(b["state"]=="running",where+" invalid transition")
            require(e.get("request_id")==b["request_id"],where+" request_id settlement")
            if op=="release":
                evidence = recover(e["window"],b["caps"]["cost_micros"])
                prefix = e["window"]["events"]
                require(prefix[0]["arm"]==arm,where+" release arm mismatch")
                start = b["publish_at"]-timedelta(minutes=b["caps"]["minutes"])
                require(start<=utc(prefix[0]["at"])<=utc(prefix[-1]["at"])<=at,where+" release time")
                require(evidence["state"]=="released",where+" no release evidence")
            ledger[b["request_id"]]["state"] = "released" if op=="release" else "settled"
            if op=="done":
                require("report" in e,where+" report missing")
                if e["report"] is not None:
                    obj = registry.resolve(e["report"],"run_report",where+" report")
                    require(obj["arm"]==arm and obj["analysis"]==authority(registry,b["authorization"],arm)["analysis"]
                            and obj["snapshot"]==p["data"]["snapshot"],where+" report arm analysis snapshot")
                b["report"] = e["report"]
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
    key = request.get("request_id")
    if not isinstance(key,str) or not key.strip():
        return decision("request_id")
    checksum = digest(request)
    if key in ledger:
        row = ledger[key]
        return row["receipt"] if row["request_sha256"]==checksum else decision("request_conflict")
    if not authorized or not eligible:
        return decision("authorization_stale" if not authorized else "eligibility_changed")
    if not request.get("authorization") or not request.get("arm"):
        return decision("request binding")
    auth,arm = request["authorization"],request["arm"]
    if sum(row["authorization"]==auth and row["state"]!="released" for row in ledger.values())>=attempts:
        return decision("attempts_exhausted")
    index = 1+sum(row["arm"]==arm for row in ledger.values())
    receipt = dict(decision(),slot=arm+"-"+str(index))
    ledger[key] = dict(request_sha256=checksum,state="reserved",receipt=receipt,authorization=auth,arm=arm)
    return receipt


def confirmed(manifest,settled,receipt,authorization,request,run,verified,registry):
    c = manifest.get("confirm")
    if verified is not True:
        return decision("archive")
    if not isinstance(c,dict) or "simulated" in manifest or "derivation" in manifest:
        return decision("confirm exclusive")
    reasons = []
    ref = authorization
    try:
        authorization = authority(registry,ref,request.get("arm"))
    except ValueError as exc:
        return decision(str(exc))
    for name,values in (("request_id",[row.get("request_id") for row in (request,c,settled,receipt)]),
                        ("run",[run,settled.get("run"),receipt.get("run")]),
                        ("job",[settled.get("job"),receipt.get("job")])):
        if not all(isinstance(x,str) and x.strip() for x in values):
            reasons.append(name+" required")
        elif len(set(values))>1:
            reasons.append("receipt "+name+" mismatch")
    if set(request)!={"arm","version","authorization","request_id"}:
        reasons.append("request binding")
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
    if settled.get("request_sha256")!=digest(request):
        reasons.append("request binding")
    if settled.get("state")!="settled" or settled.get("authorization")!=ref:
        reasons.append("settled authorization")
    if receipt.get("confirm_sha256")!=digest(c):
        reasons.append("receipt confirm_sha256")
    return decision(*reasons)


def authorized(frozen,current,eligibility):
    reasons = ["authorization_stale "+key for key in sorted(frozen.keys()|current.keys())
               if key not in frozen or key not in current or wire(frozen[key])!=wire(current[key])]
    if not eligibility:
        reasons.append("eligibility_changed")
    return decision(*reasons)


def binding_case(protocol,p,request,run,authorization):
    """Inputs to the future Confirmed predicate. No P01 or P04 archive is fabricated."""
    arms = [a for a in p["arms"] if a["id"]==request["arm"]]
    require(len(arms)==1,"story.json request arm")
    arm = arms[0]
    fields = dict(protocol=protocol,snapshot=p["data"]["snapshot"],analysis=arm["analysis"])
    confirm = dict(arm=arm["id"],request_id=request["request_id"],authorization=authorization["id"])
    for key in ("protocol","analysis","snapshot"):
        names = ("id","sha256") if key=="snapshot" else ("id","version","sha256")
        confirm[key] = {name:fields[key][name] for name in names}
    ledger = dict(state="settled",request_id=request["request_id"],request_sha256=digest(request),
                  job="synthetic",run=run,authorization=authorization)
    return dict(manifest=dict(confirm=confirm),settled=ledger,request=request,run=run,verified=True,
                authorization=authorization,
                receipt=dict(request_id=request["request_id"],job=ledger["job"],run=run,confirm_sha256=digest(confirm)))


def prior_samples(data):
    ex = data["experiment"]
    domain = data["domain"]
    ref = ex["confirmation"]
    confirm = data.get(ref["id"],{})
    require(confirm.get("kind")=="unit_domain_confirmed" and confirm.get("target")==ex["domain"]
            and confirm.get("by")=="researcher","experiment.json confirmation unit_domain_confirmed")
    complete = (domain["confirmed_by"]==confirm["by"]=="researcher" and confirm["target"]==ex["domain"]
                and confirm["kind"]=="unit_domain_confirmed" and confirm["value"] is True and
                all(r in [s["source"] for s in domain["sources"] if s["columns"]==["observe_unit"]] for r in (ex["source"],ex["pilot"])))
    return [dict(domain=ex["domain"],formal_domain=ex["domain"],normalize=domain["normalize"],
                 source=ex["pilot"],complete=complete,keys=data["pilot"]["keys"],formal_keys=list(data["formal.csv"]))]


def revise(cites,history,shown,reports,confirmations=(),adopt=None,clock=True,target=None):
    orders,met,studies = [],[],[]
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
        studies.append(item.get("protocol",{}).get("study"))
        report = reports.get(k["arm"])
        orders.append(order(min(v["locked"] for v in versions),shown,clock))
        if k["kind"]=="mechanical":
            met.append(test_metric(k,report))
        else:
            protocol = item.get("protocol")
            fields(protocol,"study kind id version sha256","story.json revision protocol")
            require(protocol["kind"]=="protocol" and type(protocol["version"]) is int and
                    protocol["version"]==item["version"],"story.json revision protocol version")
            criterion_ref = dict(protocol,kind="criterion",sha256=ref["criterion_sha256"],
                                 id="/".join((protocol["id"],k["arm"],k["id"])))
            # A researcher judges evidence, so there must be a settled report to judge.
            met.append(None if not report else any(d.get("by")=="researcher" and d.get("kind")=="criterion_confirmed"
                           and d.get("value") is True and wire(d.get("target"))==wire(criterion_ref) for d in confirmations))
    # A revision is identified by the criteria it cites, in the study of their protocols.
    return dict(kind="undetermined" if None in met else revision(orders,all(met) if met else False),
                adopted=bool(target and set(target)=={"id","kind","study","version","sha256"} and
                             target["kind"]=="revision" and type(target["version"]) is int and target["version"]>0 and
                             isinstance(target["id"],str) and target["id"].strip() and target["sha256"]==digest(cites) and
                             studies and all(study and study==target["study"] for study in studies) and
                             adopt and adopt.get("value") is True and wire(adopt.get("target"))==wire(target)
                             and adopt["by"]=="researcher" and adopt["kind"]=="revision_adopted"))


def reports_for(state,p,refs,registry):
    from design import sample,included
    import math
    results = {}
    require(set(refs)==set(state["branches"]),"story.json revision.result arm coverage")
    for item in p["arms"]:
        arm = item["id"]
        branch = state["branches"][arm]
        results[arm] = None
        if not branch["settled"] or branch["state"]!="done":
            require(refs[arm] is None,"story.json revision.result "+arm+" without done")
            continue
        ref = branch["report"]
        require(ref==refs[arm],"story.json revision.result "+arm+" report mismatch")
        if ref is None:
            continue
        obj = registry.resolve(ref,"run_report","story.json report "+arm)
        path = ref["id"]+".json "
        fields(obj,"arm analysis snapshot basis estimate se ci_low ci_high n",path)
        require(obj["arm"]==arm and obj["analysis"]==item["analysis"] and obj["snapshot"]==p["data"]["snapshot"],
                path+"arm analysis snapshot")
        def numeric(field):
            return type(obj[field]) in (float,int,Decimal) and math.isfinite(obj[field])
        require(numeric("estimate"),path+"estimate")
        # The only executed run is the complete case main arm. Every other arm is a synthetic contrast.
        main = arm==p["arms"][0]["id"]
        if obj["basis"]=="synthetic":
            require(not main,path+"basis synthetic cannot support the main arm")
            require(all(obj[k] is None for k in ("se","ci_low","ci_high","n")),path+"synthetic estimate only")
        else:
            require(obj["basis"]=="real_run" and all(map(numeric,("se","ci_low","ci_high"))) and
                    obj["se"]>0 and obj["ci_low"]<=obj["estimate"]<=obj["ci_high"],path+"basis se ci")
            count = included(sample(registry.data,item["analysis"])[1][2])
            require(type(obj["n"]) is int and obj["n"]==count,path+"n "+str(obj["n"])+" expected "+str(count))
            analysis = registry.resolve(item["analysis"],"analysis",path+"analysis")
            require(main and analysis["missing"]=="complete_case",path+"basis real_run was never executed for "+arm)
        results[arm] = obj
    return results


def workflow(data,raw,simulation):
    t,p = data["story"],data["protocol"]
    registry = fixture_registry(data,raw)
    seen = prior_samples(data)
    main,alt = p["arms"]
    a,b = (registry.resolve(arm["analysis"],"analysis","protocol.json analysis") for arm in p["arms"])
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
    auth = authority(registry,t["authorization"],main["id"])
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
        allocation = allocate(ledger,req,auth["caps"]["attempts"],
                              authorized=req["arm"]==auth["arm"] and req["authorization"]==t["authorization"])
    result["double"] = len(ledger)
    result["cost_retry"] = allocation
    case = binding_case(t["protocol"],p,t["requests"][0],digest(t["revision"]["result"]),t["authorization"])
    case["registry"]=registry
    require(confirmed(**case)["allowed"],"story.json confirm binding")
    for field in (t["candidate"]["field"],"simulated"):
        candidate = dict(case["manifest"]["confirm"],authorization="unissued")
        result["hand_"+field] = confirmed(**dict(case,manifest={field:candidate}))["allowed"]
    states = {}
    for out,key in [("stagger","events"),("abandon","abandon"),("retry","retry")]:
        state = states[out] = fold(p,t[key],registry)
        result[out] = {k:state[k] for k in ("phase","attempts")}
    rev = t["revision"]
    shown = utc(rev["shown"])
    require(all(utc(e["at"])<=shown for e in t["events"]),"story.json revision.shown before settlement")
    require(all(utc(e["at"])<=shown for e in t["exposures"]),"story.json exposures at after revision.shown")
    actor,_,content = views(registry,p)
    state = states["stagger"]
    log = t["reveal_log"]
    require(all(utc(e["at"])<shown for e in log),"story.json revision.shown reveal_log time")
    def reveal(rows):
        return reveal_allowed(state,p["reveal"],shown,[dict(e,seq=i) for i,e in enumerate(rows,1)])
    formal = reveal_allowed(state,p["reveal"],shown)
    require(formal["allowed"],"story.json revision.shown before publish_at or locked reveal "+str(formal["reasons"]))
    unrelated = set(map(tuple,t["rounds"]["submitted"]))
    result["unrelated"] = reveal([e for e in log if e["op"]!="submitted" or
                                   (e["round"]["id"],e["seat"]) in unrelated])["allowed"]
    result["sealed_reveal"] = reveal([e for e in log if e["op"]!="set_unsealed"])["allowed"]
    criteria = p["revision_criteria"]
    reports = reports_for(state,p,rev["result"],registry)
    result["mechanical"] = {k["arm"]:test_metric(k,reports[k["arm"]]) for k in criteria}
    for k in criteria:
        if k["test"] and result["mechanical"][k["arm"]] is None:
            result.setdefault("missing_metrics",{})[k["arm"]] = k["test"]["metric"]
    result["recovery"] = {name:recover(row,p["caps"]["cost_micros"]) for name,row in t["recovery"].items()}
    covered = {(row["events"][-1]["op"],result["recovery"][name]["reason"]) for name,row in t["recovery"].items()}
    for stage,reason in (("reserve","not_started"),("consume","not_started"),("copy","not_started"),
                         ("start","running"),("start","interrupted"),("start","unreadable"),("receipt","receipt")):
        require((stage,reason) in covered,"story.json recovery missing "+stage+" "+reason)
    def risk(who,name,view="peek"):
        return affected(context(registry,who["identity"],name,a),content[view],t["participants"])
    for key,r in zip(("peek","rename","window","reset"),t["actors"]):
        result[key] = risk(r,file)
    if t["peek"]["scope"]=="status":
        result["peek"] = "已知執行狀態，未見估計"
    result["B"] = phase("authorized",risk(actor,t["views"]["B"])!="new")
    result["C"] = risk(actor,t["views"]["C"])
    result["manual"] = risk(actor,file,"external")
    correction = t["correction"]
    refs = {arm["id"]:arm["analysis"] for arm in p["arms"]}
    observed = dict(analysis=refs[correction["used"]],visible=correction["viewed_by"],
                    snapshot=digest(snap),reason=correction["reason"])
    amend = correct(refs[correction["selected"]],observed)
    result["preserved"] = amend["preserved"]==observed and amend["analysis"]!=observed["analysis"]
    result["wrong_version"] = risk(actor,file,"correction") if actor["identity"] in amend["affected"] else "new"
    effects = {risk(actor,file),result["manual"]}
    after = next((x for x in ("unverified","overlap") if x in effects),"new")
    worse = after!="new"
    result["active_held"] = phase("running",worse)=="running"
    require(actions["late_peek"].index("done")<actions["late_peek"].index("peek")
            <actions["late_peek"].index("acknowledge")<actions["late_peek"].index("reveal"),
            "story.json operations.late_peek causal order")
    result["completed"] = dict(rerun=phase(states["stagger"]["phase"],worse)=="ready",
        reveal=reveal([e for e in log if e["op"]!="acknowledged"])["allowed"],
        acknowledged=worse and acknowledge("new",after,"researcher")["eligibility_sha256"]==digest(after))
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
    changed = (dict(first,test=dict(first["test"],value=changes["threshold"])) if first["test"]
               else dict(first,evidence=first["evidence"]+" revised"))
    chain,cites = [],[]
    for i,(k,primary) in enumerate(((first,a["primary"]),(changed,a["primary"]),(first,b["primary"])),1):
        chain.append(dict(protocol=dict(t["protocol"],version=i),root=rev["root"],version=i,amends=1 if i>1 else None,primary=primary,comparison=primary["contrast"],
                          criterion=k,locked=locked if i==1 else amended))
        cites.append(dict(version=i,id=k["id"],criterion_sha256=criterion(rev["root"],primary,primary["contrast"],k)))
    result["new_analysis"] = order(locked if cites[2]["criterion_sha256"]==cites[0]["criterion_sha256"] else amended,shown)
    for label,rows in [("original",cites[:1]),("changed",cites[1:2]),("both",cites[:2]),("clock_revision",cites[:1])]:
        result[label] = revise(rows,chain,shown,reports,clock=label!="clock_revision")["kind"]
    return result
