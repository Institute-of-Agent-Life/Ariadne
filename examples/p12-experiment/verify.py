"""Synthetic projections for protocol operations, not job or authorization files."""
from datetime import datetime, timezone
from hashlib import sha256
import json
from decimal import Decimal
import re

from check import require


def utc(text):
    require(isinstance(text,str) and re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ",text),"UTC timestamp")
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


def public_events(dispatch,publish,ordinary,finished):
    stream = sorted([(dispatch,"dispatch"),(publish,"slot_ended"),(ordinary,"ordinary")])
    public = [[i,k,at] for i,(at,k) in enumerate(stream,1)]
    return public,[len(public)+1,"finished",finished]


def public_view(row,now,publish,token,n,channel):
    # Project before computing any externally visible digest.
    phase = "running" if now<publish else "ended"
    info = dict(snapshot=dict(ref_token=token),published_n=n)
    result = dict(slot=row["slot"],kind="confirm_run",phase=phase,note="protected",publish_at=publish)
    visible = {"color":phase,"order":["main","alt"],"notification":None if now<publish else "slot_ended",
               "count":n,"role":"seat-1","judgment":"sealed_round"}.get(channel)
    return dict(result=result,surface=visible,info=info,binding_sha256=digest(info),
                retry="not_yet" if now<publish else "status_protected")


def twins(t):
    end = 60*t["publish_minutes"]
    times = sorted({0,*t["elapsed"],t["ordinary_at"],end,end+1})
    def projection(row,channel):
        return wire([public_view(row,time,end,t["token"],t["published_n"],channel) for time in times])
    result = {}
    for key,pair in t["pairs"].items():
        channel = pair["channel"]
        a,b = [dict(r,raw=raw_channel(channel,r)) for r in pair["inputs"]]
        different = wire(a["raw"])!=wire(b["raw"])
        equal = projection(a,channel)==projection(b,channel)
        require(different and equal,"twins.json "+key+" raw/neutral channel")
        result[key] = dict(raw_different=different,neutral_equal=equal)
    slow,fast = [dict(a,elapsed=n) for n in t["elapsed"]]
    ok,bad = [dict(a,outcome=s) for s in t["statuses"]]
    pub,back = zip(*(public_events(0,end,t["ordinary_at"],x) for x in t["elapsed"]))
    require(pub[0]==pub[1],"twins.json public sequence")
    return dict(result,duration=projection(slow,"log")==projection(fast,"log"),
                success_failure=projection(ok,"log")==projection(bad,"log"),
                status=public_view(bad,end,end,t["token"],t["published_n"],"log")["retry"],
                sealed=next(k for k in ["sealed_round","sealed_set","protocol","validation"] if k in t["protected"]),
                public=pub[0],backfill=list(back))


def trace(arms,events):
    states = {r["id"]:"ready" for r in arms}
    transition = {("ready","authorize"):"authorized",("authorized","dispatch"):"running",
                  ("running","done"):"done",("running","fail"):"ready",
                  ("authorized","abandon"):"abandoned",("ready","abandon"):"abandoned"}
    n = 0
    last = None
    for i,event in enumerate(events):
        arm,action = event["arm"],event["action"]
        at = utc(event["at"])
        key = states.get(arm),action
        require(key in transition and (last is None or last<=at),
                f"protocol.json events.{i} {arm} {action} invalid transition/time")
        states[arm] = transition[key]
        last = at
        n += action=="dispatch"
    unique = set(states.values())
    phase = ("completed" if unique<={"done","abandoned"} and "done" in unique else
             "running" if n else "locked")
    return dict(phase=phase,attempts=n)


def phase(state,worse):
    return "ready" if worse and state in ("authorized","ready") else state


def eligibility(keys,seen,outcome,shown,verified):
    if not verified:
        return "unverified"
    return "overlap" if outcome==shown and set(keys).intersection(seen) else "new"


def affected(target,seen):
    if not seen.get("complete",True):
        return "unverified"
    if target["identity"]!=seen["identity"]:
        return "new"
    if target["snapshot"]==seen["snapshot"] and target["term"]==seen["term"]:
        return "overlap"
    return eligibility(target["keys"],seen["keys"],target["outcome"],seen["outcome"],True)


def exposure_id(path,event,line,original=None):
    if "seq" in event:
        return path+"#"+str(event["seq"])
    return path+"#"+str(line)+"@"+digest(original if original is not None else event)


def recover(state,started,receipt,live):
    if started is None:
        return dict(state="unknown",charged=1,reason="unreadable")
    if not started:
        return dict(state="released",charged=0,reason="not_started")
    require(state=="consumed","protocol.json recovery started without consume")
    if receipt:
        return dict(state="settled",charged=1,reason="receipt")
    if live:
        return dict(state=state,charged=1,reason="running")
    return dict(state="settled",charged=1,reason="interrupted")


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


def can_lock(arm,simulation,results):
    return ("primary" not in arm and arm["analysis"]==simulation["analysis"] and
            results["total"]=="pass" and set(results["results"])=={s["id"] for s in simulation["scenarios"]})


def correct(selected,observed):
    require(selected!=observed["analysis"],"protocol.json correction requires wrong analysis")
    return dict(preserved=dict(observed),affected=list(observed["visible"]),analysis=selected)


def reveal_allowed(state,required,submitted,sealed,changed):
    return state=="completed" and not sealed and not changed and set(required)<=set(submitted)


def resolve_attempt(state,worse,confirmed,sealed):
    after = phase(state,worse)
    return dict(state=after,held=after in ("running","done","completed"),
                reveal=reveal_allowed(after,[],[],sealed,worse and not confirmed))


def acknowledge(state,worse,actor):
    done = state in ("completed","done")
    accepted = worse and actor=="researcher" and done
    return dict(reveal=done and (not worse or accepted),rerun=phase(state,worse)=="ready",
                acknowledged=accepted)


def confirmed(manifest,settled,receipt):
    candidate = manifest.get("confirm")
    return bool(candidate and settled and receipt and settled["state"]=="settled"
                and settled["request_id"]==candidate["request_id"] and settled["job"]==receipt["job"]
                and receipt["confirm_sha256"]==digest(candidate) and receipt["run"]==settled["run"])


def lockable(arm,summary):
    return ("primary" not in arm and summary["analysis"]==arm["analysis"] and
            summary["verdict"]=="pass" and bool(summary["scenarios"]))


def allocate(requests,attempts):
    ledger = {}
    for key in requests:
        if key in ledger:
            continue
        if len(ledger)<attempts:
            ledger[key] = "reserved"
    return ledger


def workflow(data,raw,simulation):
    t = data["protocol"]
    main,alt = t["arms"]
    a,b = data["analysis"],data["alternative"]
    changes = t["changes"]
    require(can_lock(main,data["simulation"],simulation),"protocol.json main simulation lock")
    result = dict(analysis_swap=can_lock(alt,data["simulation"],simulation),
                  override=can_lock(dict(main,primary=changes["override"]),data["simulation"],simulation))
    result["lock_allowed"] = all(lockable(arm,data[arm["simulation_result"]["id"]]) for arm in t["arms"])
    result["forged_simulation"] = lockable(alt,data[main["simulation_result"]["id"]])
    snap = raw[t["snapshot"]]
    locked = dict(arms=t["arms"],stop_rule=t["stop_rule"],caps=t["caps"])
    result["lock_edit"] = digest(locked)==digest(dict(locked,arms=[alt]))
    binding = dict(study=t["study"],protocol=digest(locked),version=1,arm=main["id"],purpose="confirm",
                   data=digest(snap),analysis=main["analysis"],code=digest(raw["analyze.py"]),caps=t["caps"])
    for field in ("code","data","caps"):
        change = dict(t["caps"],cost_micros=changes[field]) if field=="caps" else digest(raw[changes[field]])
        result[field] = digest(binding)==digest(dict(binding,**{field:change}))
    result["same_size"] = prestart(snap,snap[:-2]+b"7\n")
    actions = t["operations"]
    result["copy_revoke"] = advance("consumed",actions["copy_revoke"])
    pos = actions["status"].index
    result["status_peek"] = peek_status(pos("preview")<pos("expose"),pos("expose")<pos("read_status"))
    ledger = allocate(t["requests"],t["caps"]["attempts"])
    result["double"] = len(ledger)
    result["cost_retry"] = t["requests"][-1] in ledger
    candidate = dict(a["manifest"])
    candidate[t["candidate"]["field"]] = dict(protocol=dict(id=t["revision"]["root"],version=binding["version"],
        sha256=digest(raw["protocol.json"])),arm=main["id"],authorization="unissued",
        snapshot=dict(id=t["snapshot"],sha256=binding["data"]),
        analysis={k:main["analysis"][k] for k in ("id","version","sha256")},request_id=t["requests"][0])
    result["hand_confirm"] = confirmed(candidate,None,None)
    for out,key in [("stagger","events"),("abandon","abandon"),("retry","retry")]:
        result[out] = trace(t["arms"],t[key])
    rounds = t["rounds"]
    required = [rounds["required"]]
    completed = result["stagger"]["phase"]
    result["unrelated"] = reveal_allowed(completed,required,rounds["submitted"],False,False)
    result["sealed_reveal"] = reveal_allowed(completed,required,required,
                                              bool(set(t["sealed"]) & data[t["snapshot"]].keys()),False)
    rev = t["revision"]
    criteria = t["revision_criteria"]
    result["mechanical"] = {k["arm"]:test_metric(k,dict(estimate=rev["result"][k["arm"]])) for k in criteria}
    result["recovery"] = {name:recover(**row) for name,row in t["recovery"].items()}
    actor = next(x for x in t["actors"] if x["name"]==t["peek"]["actor"])
    def context(who,file):
        return dict(identity=who["identity"],snapshot=digest(raw[file]),keys=list(data[file]),
                    term=a["primary"]["contrast"]["term"],outcome=a["primary"]["outcome"])
    viewed = context(actor,t["views"][t["peek"]["via"]])
    def risk(who,file):
        return affected(context(who,file),viewed)
    for key,r in zip(("peek","rename","window","reset"),t["actors"]):
        result[key] = risk(r,t["snapshot"])
    result["B"] = phase("authorized",risk(actor,t["views"]["B"])!="new")
    result["C"] = risk(actor,t["views"]["C"])
    ext = t["external"]
    result["manual"] = eligibility(data[t["snapshot"]],ext["keys"],a["primary"]["outcome"],ext["outcome"],
                                   actor["identity"]==ext["identity"])
    correction = t["correction"]
    refs = {arm["id"]:arm["analysis"] for arm in t["arms"]}
    observed = dict(analysis=refs[correction["used"]],visible=correction["viewed_by"],
                    snapshot=digest(snap),reason=correction["reason"])
    amend = correct(refs[correction["selected"]],observed)
    result["preserved"] = amend["preserved"]==observed and amend["analysis"]!=observed["analysis"]
    result["wrong_version"] = (risk(actor,t["snapshot"]) if actor["identity"] in amend["affected"] else "new")
    done = result["stagger"]["phase"]
    worse = result["peek"]!="new"
    result["active_held"] = resolve_attempt("running",worse,False,False)["held"]
    require(actions["late_peek"].index("done")<actions["late_peek"].index("peek")
            <actions["late_peek"].index("acknowledge")<actions["late_peek"].index("reveal"),
            "protocol.json operations.late_peek causal order")
    result["completed"] = acknowledge(done,worse,None)
    after = acknowledge(done,worse,"researcher")
    result["completed"]["acknowledged"] = after["acknowledged"] and after["reveal"] and not after["rerun"]
    locked,shown,amended = (utc(rev[k]) for k in ("locked","shown","amended"))
    e = t["exposure"]
    source = exposure_id(e["source"],e,1)
    history = {source:utc(e["recorded_at"])}
    result["delayed"] = order(locked,history[source])
    result["manual_order"] = order(locked,utc(e["imported_at"]),manual=True,seen=utc(e["seen_at"]))
    result["clock_revision"] = revision([order(locked,shown,False)],True)
    result["unknown"] = order(locked,shown,False)
    def identity(primary,k):
        return criterion(rev["root"],primary,primary["contrast"],k)
    first = criteria[0]
    original = identity(a["primary"],first)
    changed = dict(first,test=dict(first["test"],value=changes["threshold"]))
    def when(key):
        return order(locked if key==original else amended,shown)
    result["new_analysis"] = when(identity(b["primary"],first))
    old,new = when(original),when(identity(a["primary"],changed))
    for label,cases in [("original",[old]),("changed",[new]),("both",[old,new])]:
        result[label] = revision(cases,result["mechanical"][first["arm"]])
    return result
