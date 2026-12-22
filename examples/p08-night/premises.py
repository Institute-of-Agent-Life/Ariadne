"""Hand-written §12 synthetic scenario premises. No generator or answer-file input."""
from datetime import timedelta
import re
from uuid import UUID

from study import InvalidFixture, canonical, require
from timeline import utc, iso


def stamp(minutes):
    return iso(utc("2026-12-21T22:00:00Z")+timedelta(minutes=minutes))


def text(v):
    return type(v) is str and bool(v.strip())


def identifier(v):
    return text(v) and bool(re.fullmatch("[A-Za-z0-9][A-Za-z0-9._-]{0,199}",v))


def natural(v):
    return type(v) is int and v>=0


def duration(v):
    return natural(v) and v>0


def uuid(v):
    try:
        return text(v) and str(UUID(v))==v
    except ValueError:
        return False


def match(actual,rule,path):
    """Tables use dictionaries for fields, lists for roles, tuples for enums,
    predicates for references/relations and strictly typed literals for fixed controls."""
    if isinstance(rule,str) and rule.startswith("2026-"):
        try:
            require(text(actual),path+" UTC timestamp")
            utc(actual)
        except InvalidFixture as exc:
            raise InvalidFixture(path+" "+str(exc)) from None
    if callable(rule):
        require(rule(actual),path+" "+rule.__name__)
    elif type(rule) is tuple:
        require(any(type(x) is type(actual) and x==actual for x in rule),path+" enum "+str(rule))
    elif type(rule) is dict:
        require(type(actual) is dict,path+" object")
        require(actual.keys()==rule.keys(),path+" fields "+str(sorted(actual.keys()^rule.keys())))
        for k,r in rule.items():
            match(actual[k],r,path+"."+k)
    elif type(rule) is list:
        require(type(actual) is list and len(actual)==len(rule),path+" list of "+str(len(rule))+" roles")
        for i,r in enumerate(rule):
            match(actual[i],r,path+"."+str(i))
    else:
        require(type(actual) is type(rule) and actual==rule,path+" fixed §12 "+repr(rule))


STUDY = dict(id="p07-app",synthetic=True)
CARRY = ("same","changed","stricter","unverified")
# Plan -> item roles. Model signatures are (ordered reads, claimed units, verdict).
ROLES = dict(t09="i1 i2 i3",alternative="i1 i2 i3 lead",priority="pre paper meeting",
             abcd="A B C D",cycle="a b",reserve="ordinary input protected extra",
             calendar="think wait",v284="hit clear partial fail queued",failed="a b",
             claims="empty unread outside half words omit false silent",thirty="search",
             **dict.fromkeys(CARRY,"i1"))
MODEL = dict(i1=("bx","x","evidence"),hit=("bx","x","evidence"),i2=("b","","insufficient"),
             search=("b"*29+"x","x","evidence"),empty=("","","no_hit"),words=("","","no_hit"),
             unread=("b","x","evidence"),outside=("b","x","evidence"),false=("b","b","evidence"),
             omit=("bx","","no_hit"),half=("1","","no_hit"),partial=("1","","no_hit"),silent=("b","",None))
# Item differences from the single-slot, five-minute read-only control.
T09 = dict(i1=dict(kind="explore",minutes=10,cost=4,units="bx",must=True,deferrable=False,
                   deliver_by="submit",shake_core=3,limit=4),
           i2=dict(minutes=10,deliver_by="meeting",depends_on=["i1"],think_now=False,threshold="0.05"),
           i3=dict(kind="check"))
ITEMS = dict(t09=T09,alternative=dict(T09,lead=dict(minutes=8,deliver_by="meeting",depends_on=["i1"],value=4)),
    priority=dict(pre=dict(minutes=2),paper=dict(minutes=4,depends_on=["pre"],deliver_by="submit",must=True),
                  meeting=dict(deliver_by="meeting",shake_core=3,value=4)),
    abcd=dict(A=dict(minutes=2),B=dict(minutes=1,depends_on=["A"],deliver_by="b"),
              C=dict(minutes=30,depends_on=["A"],deliver_by="c"),D=dict(deliver_by="d")),
    cycle=dict(a=dict(depends_on=["b"]),b=dict(depends_on=["a"])),
    reserve=dict(ordinary=dict(minutes=10,cost=5,must=True,shake_core=3),input=dict(minutes=2,cost=2),
                 protected=dict(minutes=3,cost=3,depends_on=["input"],reserve=True),extra=dict(minutes=2,cost=6)),
    v284=dict(hit=dict(units="bx",shake_core=3),clear=dict(depends_on=["hit"]),
              partial=dict(units="12",depends_on=["clear"]),fail=dict(depends_on=["partial"]),
              queued=dict(depends_on=["fail"],must=True,on_dependency_failure="continue")),
    claims=dict(unread=dict(units="bx"),omit=dict(units="bx"),half=dict(units="12"),silent=dict(limit=1)),
    thirty=dict(search=dict(units="bx",cost=40)),failed={},
    calendar=dict(think=dict(minutes=duration,think_now=(True,False)),
                  wait=dict(depends_on=["think"],think_now=(False,True))))
DUES = [("submit",20,True),("meeting",23,False)]
DEADLINES = dict(t09=DUES,alternative=DUES,priority=DUES,calendar=[("review",5460,True)],
                 abcd=[("b",10,True),("c",100,True),("d",6,True)],**dict.fromkeys(CARRY,DUES))


def unit(k):
    run = "$other" if k=="x" else "$base"
    return dict(kind="run",run=run,run_sha256=run+"_sha",
                selection=dict(id="$s"+k,sha256="$s"+k+"_sha") if k in "12" else None)


def model_rules(name,key,row):
    reads,claims,verdict = MODEL.get(key,("b","","no_hit"))
    calls = [("describe_run",dict(unit=unit(k))) for k in reads]
    if key=="i1":
        calls.append(("propose",dict(scope="batch",dedupe="all",**{"as":"proposal"})))
    if verdict:
        calls.append(("report",dict(verdict=verdict,speculation=["方向反轉"] if key=="words" else [],
                                    claims=[dict(check=row["checks"][0]["id"],unit=unit(k)) for k in claims])))
    # The fake adapter's allowed tools, preceding response and call ids are
    # additionally checked by validate_fake against the actual plan.
    turns = []
    for i,(tool,args) in enumerate(calls):
        token = f"{name}-{key}-{i}"
        tools = ["describe_run","describe_unit","contrast","note","report"]
        if row["kind"] in ("check","explore"):
            tools.append("preview")
        if row["kind"]=="explore":
            tools.append("propose")
        turns.append(dict(expect=dict(contains=key if not i else "proposal" if calls[i-1][0]=="propose" else "estimate",
                                       tools=tools),
                          response=dict(text=text,usage=dict(input_tokens=natural,output_tokens=natural),
                                        request_id="synthetic-"+token,tool_calls=[
                                            dict(id="call-"+token,name=tool,arguments=args)])))
    return dict(synthetic=True,turns=turns)


def plan_rules(name,plans,executor):
    variant = name in CARRY
    def later_version(v):
        return type(v) is int and v>plans["t09"]["version"]
    version = later_version if variant else 2 if name=="alternative" else 1
    source = "t09" if variant or name=="alternative" else name
    calendar = name=="calendar"
    end = dict(calendar=5460,reserve=10,v284=20).get(name,540)
    deadline = [dict(id=k,at=stamp(m),hard=h,kind="submission" if h else "meeting")
                for k,m,h in DEADLINES.get(name,[])]
    items = []
    for k in ROLES[name].split():
        if variant:
            old = plans["t09"]["items"][0]
            item = dict(old)
            if name=="stricter":
                item["exit"]=[dict(kind="verified_claims",count=2)]
            if name=="changed":
                item["goal"]="合成核對改為異質性"
            items.append(item)
            continue
        fields = dict(kind="counterexample",minutes=5,cost=10,units="b",limit=60,threshold="0.20",
                      depends_on=[],on_dependency_failure="block",must=False,deferrable=True,deliver_by=None,
                      shake_core=0,value=1,reserve=False,think_now=True)
        fields.update(ITEMS[name].get(k,{}))
        estimate = dict(path="out/model.json",keys=["inference"],field="estimate")
        check = dict(id=identifier,op="sign_differs",field=estimate,
                     baseline=dict(estimate,run="$base",run_sha256="$base_sha"))
        items.append(dict(id=k,goal=text,scope=dict(units=[unit(u) for u in fields.pop("units")]),
            checks=[check],precision=dict(field=dict(estimate,field="se"),direction="at_most",
                                         threshold=fields.pop("threshold")),
            budget=dict(max_minutes=fields.pop("minutes"),max_micros=fields.pop("cost")),
            exit=[dict(kind="tool_calls",max=fields.pop("limit"))],forbidden=[],
            channel="model-a",executor=canonical(executor),**fields))
    return dict(schema="ariadne.nightplan/v1",plan_id="np-"+canonical(source)[:16],version=version,study=STUDY,
                window=dict(start=stamp(660 if calendar else 0),end=stamp(end)),
                budget=dict(max_micros=(10,12) if name=="reserve" else 1000,
                            reserve_permille=500 if name=="reserve" else 0),
                concurrency=dict(max=1,when_active=1),devices=["local"],deadlines=deadline,items=items,
                risk_tolerance="medium",review_minutes=0,remedy_minutes=0,calendar="synthetic-cal" if calendar else None,
                discussion_slots=[dict(start=stamp(780),end=stamp(810))],
                working_hours=dict(start="09:00",end="22:00",tz="UTC"),egress=dict(level="summary",data="scope"))


DRIVERS = dict(t09=dict(i3=dict(start=stamp(20),until=stamp(35),volume_uuid="data-vol")),
    v284=dict(fail=dict(tool_error=text),queued=dict(start=stamp(20)),
              clear=dict(without_response=[],returns=[dict(id="call-v284-clear-0",sent=stamp(5),at=stamp(6),
                                                         outcome="succeeded",sha256="$base_output")])),
    failed=dict(a=dict(tool_error=text,found="probe"),b=dict(tool_error=text,found="")),thirty={},claims={})
TRIALS = "ordinary_to_night ordinary_outside night_to_day request_run in_scope expired wrong_batch broad_control out_of_scope egress"


def grant_rules(p):
    item = next(r for r in p["items"] if r["id"]=="i2")
    binding = dict(plan_id=p["plan_id"],version=p["version"],item=item["id"])
    trials = {}
    for k in TRIALS.split():
        ordinary = k in ("ordinary_to_night","ordinary_outside","broad_control")
        mark = None if k in ("night_to_day","broad_control") else binding
        if k=="wrong_batch":
            mark = dict(binding,version=binding["version"]+1)
        action = "read_summary" if ordinary or k=="night_to_day" else "run_derived" if k=="request_run" else "model_call"
        trials[k] = dict(night=mark,grant="ordinary" if ordinary else "night",action=action,state="active",
                         at=stamp(540 if k=="expired" else 10),channel=item["channel"],device="local",
                         executor=item["executor"],egress="excerpt" if k=="egress" else "summary",
                         unit=unit("x" if k in ("ordinary_outside","broad_control","out_of_scope") else "b"))
    return dict(ordinary=dict(id=identifier,action="read_summary",object=dict(units=[unit("b"),unit("x")]),
                              executor_fingerprint=item["executor"],limits=item["budget"],expires_at=stamp(600)),
                policy_level="excerpt",confirmed=binding,trials=trials)


# V282, Q1142. (continuous minutes, wall minutes, idle seconds). The reset
# boundary is a separate observation, not part of the preceding sleep.
SAMPLES = dict(active=[(500,500,500),(510,510,0),(515,515,300),(516,516,301)],
               sleep=[(0,0,500),(60,60,500),(90,90,500),(210,270,500),(211,271,500),(212,272,500)],
               link=[(0,0,500),(21,21,500),(24,24,500),(41,41,500)],
               period=[(119,119,500),(120,120,500)],asleep=[(0,0,500),(540,540,500)],
               same=[(0,0,500),(10,10,500),(20,20,500)],moved=[(0,0,500),(10,10,500),(20,20,500)],
               down=[],night=[])
WORK = dict(path="/work",volume_uuid="work-vol",workspace_id="synthetic-a",generation=1)
WINDOW = dict(start=stamp(0),end=stamp(540))
PROBES = dict(active=dict(concurrency=dict(max=3,when_active=1)),
    sleep=dict(pause=dict(at=stamp(60),job="$local",reason="researcher"),
               request=dict(at=stamp(70),request_id="external-request",job="$remote",exec="unverified"),
               receipts=[dict(wall=stamp(m),request_id="external-request",body=text,
                              boot_session=boot,mono_ms=mono)
                         for m,boot,mono in ((271,"a",12720000),(272,"b",12780000))],
               deadlines=[dict(id="submit",at=stamp(140),hard=True)]),
    link=dict(progress=[stamp(21),stamp(41)],volume_uuid="data-vol"),
    period=dict(periods=[dict(reset=k,at="00:00",tz="UTC") for k in ("none","daily")],
                charges=[dict(at=stamp(119),micros=80,cost_state=("unknown","settled")),
                         dict(at=stamp(120),micros=20,cost_state="reserved")]),
    asleep=dict(window=WINDOW),
    down=dict(window=WINDOW,confirmed_at=stamp(-60),core_runs=[
        dict(start=stamp(-120),last_heartbeat=stamp(40),stop=None),
        dict(start=stamp(80),last_heartbeat=stamp(550),stop=stamp(550))]),
    night=dict(window=WINDOW,confirmed_at=stamp(-60),core_runs=[
        dict(start=stamp(-120),last_heartbeat=stamp(-10),stop=stamp(-10)),
        dict(start=stamp(550),last_heartbeat=stamp(600),stop=stamp(600))]),
    **{k:dict(writer=dict(workspace_id=WORK["workspace_id"],generation=WORK["generation"]),
              buffered=[uuid,uuid]) for k in ("moved","same")})


def probe_rules(name):
    rows = []
    for i,(mono,wall,idle) in enumerate(SAMPLES[name]):
        workspace = WORK
        if name in ("same","moved") and i==1:
            workspace = None
        if name=="moved" and i==2:
            workspace = dict(WORK,path="/new")
        offline = name=="link" and i in (1,2)
        volume = "/renamed" if name=="link" and i==3 else "/external"
        wake = None
        if name=="sleep" and i==3:
            wake = dict(sleep=stamp(90),wake=stamp(270),sleep_ms=7200000)
        if name=="asleep" and i==1:
            wake = dict(sleep=stamp(0),wake=stamp(540),sleep_ms=32400000)
        rows.append(dict(workspace=workspace,boot_session="b" if name=="sleep" and i==5 else "a",
                         wall=text if name=="sleep" and i==4 else stamp(wall),mono_ms=(mono+1)*60000,
                         sleep_wake=wake,network=not offline,idle_seconds=idle,volumes={} if offline else {volume:"data-vol"}))
    return dict(synthetic=True,samples=rows,**PROBES[name])


# T06 / V166. Roles identify dependencies even when two tree entries have the
# same type. Position and fork are bound separately by the historical fold.
HISTORY = [
    ("base","run","A",-120,[],dict(run="$base",run_sha256="$base_sha")),
    ("review","run","B",-100,[],dict(run="$other",run_sha256="$other_sha")),
    ("decide","decide","A",200,["base"],dict(kind="defer",reason=text)),
    ("pause","pause","A",240,[],dict(job="$local")),
    ("update","update","B",300,["review"],dict(text=text)),
    ("return","return","B",330,["update"],dict(job="$remote",requested=stamp(150),takeover=stamp(310),run="$other")),
    ("withdraw","withdraw","A",340,["decide"],dict(target_decision="decide",reason=text,carried=["edit"],not_carried=[])),
    ("result","result","A",420,["withdraw"],dict(run="$base",run_sha256="$base_sha"))]
NODES = {k:dict(study=STUDY,branch=b,run=r,map="tree",object=dict(kind="coefficient",id="x"))
         for k,b,r in (("A","base","$base"),("B","review","$other"))}
POSITION = dict(place=dict(NODES["A"],run_sha256="$base_sha",context=None,
                           object=dict(NODES["A"]["object"],version=1)),
                viewport=dict(map="tree",x=natural,y=natural,zoom=natural),filters=[],
                breakpoint="draft",version=1,discussion=None)
REPLAY = dict(synthetic=True,nodes=NODES,
    sources=[dict(id=k,type=t,node=n,record_at=stamp(m),deps=d,payload=v) for k,t,n,m,d,v in HISTORY],
    activity=[dict(id="edit",type="edit",node="A",record_at=stamp(-60),deps=[],payload=dict(surface="note",text=text)),
              dict(id="view",type="view",node="B",record_at=stamp(-50),deps=[],payload={})],
    leave=dict(events_seq=1,cutoff_seq=2),
    actions=[dict(type="replay_start",from_seq=1),dict(type="replay_pause",cursor=4,pos=POSITION),
             dict(type="replay_expand",node="A",to_seq=8),dict(type="replay_compare",node="A",a=4,b=8),
             dict(type="replay_mode",node="A",mode="then"),dict(type="replay_mode",node="A",mode="latest"),
             dict(type="replay_collapse",node="A"),dict(type="replay_resume",cursor=4),dict(type="replay_skip")],
    fork=dict(request_id=identifier,study=STUDY,node=NODES["A"],cursor=4,local_cursor=8,basis="then"))
UNCHANGED = dict(authorizations=[],decisions=[],mainline_version=1)
MORNING = dict(before=UNCHANGED,after=UNCHANGED,source="failed",attempt_source="thirty",primary="queued",
               secondary="hit",summary=text,suggestion="建議收窄")
PENDING = dict(before=UNCHANGED,after=UNCHANGED,now=stamp(540),validation=dict(until=stamp(600)),via="list",
               reads=[dict(at=text,item=dict(kind="evidence",id=text,version=text),via="open") for _ in range(3)],
               exclude=[dict(id="q10",reason=text)],
               items=[dict(id="q%02d"%i,study=STUDY,branch="review",scope="batch",kind="anomaly",
                           object=dict(kind="record",id=text),rule="rule-"+str(i%5),
                           evidence=dict(unit=text,note=text),explained=3<=i<5,remaining=False,
                           shake_core={7:3,11:1}.get(i,0),immediate=i==8,latest=stamp(550 if i==9 else 2400))
                      for i in range(80)])
CALFILE = dict(path="calendar.ics",volume_uuid="work-vol",birthtime=stamp(-60))
TABLES = {
    "carry":{k:dict(from_plan="t09",item="i1",prior_exec="unverified" if k=="unverified" else "exited") for k in CARRY},
    "conflict":dict(id="lead-meeting",at=stamp(10),base_version=1,choice=None,proposal="$proposal",new_item="lead"),
    "notifications":dict(conflict=dict(id="lead-meeting",reason="deadline_conflict",
        versions=[dict(version=1,at=stamp(10)),dict(version=2,at=stamp(11))],
        ack=dict(request_id=identifier,version=1,at=stamp(12)))),
    "calendar":dict(grant=dict(grant_id="synthetic-cal",study=STUDY,file=CALFILE,
                               plans=["np-"+canonical("calendar")[:16]],revoked=False),
                    file=CALFILE,now=stamp(660),revoke=stamp(725)),
    "morning":MORNING,"pending":PENDING,"replay":REPLAY,
    "executor":dict(kind="model",tool=dict(name="fake",path="fake",version=text),device_id="local",
                    model=dict(vendor="synthetic",name=text,version=text),instance_id=text,
                    workdir=".",destinations=["scope"])}
TABLES.update({"drivers/"+name:dict(synthetic=True,actions=actions) for name,actions in DRIVERS.items()})
TABLES.update({"probe/"+name:probe_rules(name) for name in PROBES})


def relations(get,plans):
    g = get("grants")
    p = plans["t09"]
    levels = ["none","summary","excerpt","full"]
    for key in ("ordinary_to_night","night_to_day","ordinary_outside"):
        t = g["trials"][key]
        label = "grants.json trials."+key
        require(utc(p["window"]["start"])<=utc(t["at"])<min(utc(p["window"]["end"]),utc(g["ordinary"]["expires_at"])),
                label+".at both windows")
        require(levels.index(t["egress"])<=min(levels.index(p["egress"]["level"]),levels.index(g["policy_level"])),
                label+".egress both caps")
    require(utc(g["trials"]["expired"]["at"])>=utc(p["window"]["end"]),"grants.json trials.expired.at expiry")
    pre,paper,meeting = plans["priority"]["items"]
    require(paper["must"] and not pre["must"] and not meeting["must"] and pre["id"] in paper["depends_on"]
            and all(meeting[k]>max(paper[k],pre[k]) for k in ("shake_core","value")),
            "plans/priority.json paper.must, pre dependency and meeting scores")
    other = {r["id"]:r for r in plans["alternative"]["items"]}
    require(all(other["lead"][k]==other["i2"][k] for k in ("depends_on","deliver_by","must","shake_core"))
            and other["lead"]["value"]>other["i2"]["value"],"plans/alternative.json lead priority vs i2")
    conflict = get("conflict")
    require(utc(conflict["at"])>=utc(p["window"]["start"])+timedelta(minutes=other["i1"]["budget"]["max_minutes"]),
            "conflict.json at before proposal")
    for name in ("claims","v284"):
        row = next(r for r in plans[name]["items"] if r["id"] in ("half","partial"))
        require(len({u["selection"]["id"] for u in row["scope"]["units"]})==2,
                "plans/"+name+".json scope.units distinct selections")
    for k in SAMPLES:
        probe = get("probe/"+k)
        samples = probe["samples"]
        for i,(a,b) in enumerate(zip(samples,samples[1:]),1):
            if a["boot_session"]==b["boot_session"]:
                require(b["mono_ms"]>a["mono_ms"],f"probe/{k}.json samples.{i}.mono_ms increasing")
            if a["workspace"] is None:
                require(utc(b["wall"])>=utc(a["wall"]),f"probe/{k}.json samples.{i}.wall before offline")
        if k in ("same","moved"):
            require(len(set(probe["buffered"]))==1,f"probe/{k}.json buffered duplicate UUID")
    pending = get("pending")
    for i,x in enumerate(pending["reads"]):
        row = pending["items"][i]
        issue = canonical({key:row[key] for key in ("study","kind","object","rule")})
        require(x["item"]["id"]==issue and x["item"]["version"]==canonical(row["evidence"]),
                f"pending.json reads.{i}.item evidence reference")


def verify(get,plans,names,changed=None,*,can_start=None):
    expected = set(TABLES)|{"grants"}|{"plans/"+k for k in ROLES}
    expected.update("model/"+n+"/"+k for n,roles in ROLES.items() for k in roles.split())
    require(expected==names,"§12 script references "+str(sorted(expected^names)))
    def check(name,rules):
        if changed is None or name in changed:
            obj = get(name)
            if name=="drivers/v284" and can_start is not None:
                # Keep the fixed §12 send time, but report an impossible
                # return before a mere timestamp mismatch. Match validates
                # the containers before invoking this predicate.
                def sent(value):
                    start = utc(stamp(5))
                    plan = plans["v284"]
                    end = utc(plan["window"]["end"])
                    require(can_start(plan["items"][1],start,end,utc(value)),
                            name+".json.actions.clear.returns.sent 回應的調用不曾發出")
                    return value==stamp(5)
                actions = rules["actions"]
                clear = actions["clear"]
                reply = dict(clear["returns"][0],sent=sent)
                rules = dict(rules,actions=dict(actions,clear=dict(clear,returns=[reply])))
            match(obj,rules,name+".json")
    for name,rules in TABLES.items():
        check(name,rules)
    for name in ROLES:
        if changed is None or "plans/"+name in changed or ("plans/t09" in changed and name in CARRY):
            match(plans[name],plan_rules(name,plans,get("executor")),"plans/"+name+".json")
    for name in ROLES:
        for row in plans[name]["items"]:
            key = "model/"+name+"/"+row["id"]
            if changed is None or key in changed or "plans/"+name in changed:
                match(get(key),model_rules(name,row["id"],row),key+".json")
    match(get("grants"),grant_rules(plans["t09"]),"grants.json")
    relations(get,plans)


def outcomes(results):
    v = results["v284"]
    require(not v["queued"]["dispatched"] and v["hit"]["hits"],
            "morning.json primary queued undispatched / secondary hit verified")
