"""Generate synthetic inputs and independently hand-worked expectations."""
import csv
from datetime import datetime, timedelta
from pathlib import Path
import hashlib
import json

ROOT = Path(__file__).resolve().parent
START = datetime(2026,12,21,22)
STUDY = dict(id="p07-app",synthetic=True)
EXPECTED = {}


def stamp(minutes):
    return (START+timedelta(minutes=minutes)).strftime("%Y-%m-%dT%H:%M:%SZ")


def sha(obj):
    return hashlib.sha256(json.dumps(obj,ensure_ascii=False,separators=(",",":"),sort_keys=True).encode()).hexdigest()


def write(name,obj):
    f = ROOT/name
    f.parent.mkdir(exist_ok=True,parents=True)
    f.write_text(json.dumps(obj,indent=2,ensure_ascii=False,allow_nan=False)+"\n",encoding="utf8")


EXECUTOR = dict(kind="model",tool=dict(name="fake",version="1",path="fake"),
                model=dict(vendor="synthetic",name="night",version="1"),device_id="local",
                instance_id="synthetic",workdir=".",destinations=["scope"])
write("executor.json",EXECUTOR)


def unit(k):
    run = "$other" if k=="x" else "$base"
    sel = dict(id="$s"+k,sha256="$s"+k+"_sha") if k in ("1","2") else None
    return dict(kind="run",run=run,run_sha256=run+"_sha",selection=sel)


def field(name):
    return dict(path="out/model.json",keys=["inference"],field=name)


def item(key,m=5,scope="b",kind="counterexample",deps=(),by=None,cost=10,precision="0.20",**mods):
    base = dict(run="$base",run_sha256="$base_sha",**field("estimate"))
    row = dict(id=key,kind=kind,goal="合成核對 "+key,scope=dict(units=list(map(unit,scope))),
               checks=[dict(id="c1",field=field("estimate"),op="sign_differs",baseline=base)],
               precision=dict(field=field("se"),direction="at_most",threshold=precision),
               must=False,deferrable=True,forbidden=[],deliver_by=by,
               budget=dict(max_micros=cost,max_minutes=m),exit=[dict(kind="tool_calls",max=60)],
               depends_on=list(deps),on_dependency_failure="block",shake_core=0,value=1,
               channel="model-a",executor=sha(EXECUTOR),reserve=False,think_now=True)
    row.update(mods)
    return row


def fake(name,row,reads="b",claim="",verdict="no_hit",words=None,report=True):
    tools = ["describe_run","describe_unit","contrast","note","report"]
    if row["kind"]!="counterexample":
        tools.append("preview")
    if row["kind"]=="explore":
        tools.append("propose")
    actions = [("describe_run",dict(unit=unit(k))) for k in reads]
    if row["kind"]=="explore":
        actions.append(("propose",dict(scope="batch",dedupe="all",**{"as":"proposal"})))
    if report:
        actions.append(("report",dict(verdict=verdict,claims=[dict(check="c1",unit=unit(k)) for k in claim],
                                      speculation=words or [])))
    turns = []
    for i,(tool,args) in enumerate(actions):
        token = f'{name}-{row["id"]}-{i}'
        call = dict(id="call-"+token,name=tool,arguments=args)
        response = dict(text="合成查核",tool_calls=[call],usage=dict(input_tokens=10,output_tokens=2),
                        request_id="synthetic-"+token)
        turns.append(dict(expect=dict(tools=tools,contains=row["id"] if not i else ("proposal" if actions[i-1][0]=="propose" else "estimate")),response=response))
    write(f'model/{name}/{row["id"]}.json',dict(synthetic=True,turns=turns))


def plan(name,items,deadlines=(),window=540,version=1,budget=1000,reserve=0,origin=None,scripts=None):
    obj = dict(schema="ariadne.nightplan/v1",plan_id="np-"+sha(origin or name)[:16],version=version,
               study=STUDY,window=dict(start=stamp(0),end=stamp(window)),
               budget=dict(max_micros=budget,reserve_permille=reserve),
               concurrency=dict(max=1,when_active=1),devices=["local"],
               deadlines=[dict(id=k,kind="submission" if hard else "meeting",hard=hard,at=stamp(m))
                          for k,m,hard in deadlines],items=items,risk_tolerance="medium",
               review_minutes=0,remedy_minutes=0,calendar=None,
               discussion_slots=[dict(start=stamp(780),end=stamp(810))],
               working_hours=dict(start="09:00",end="22:00",tz="UTC"),egress=dict(level="summary",data="scope"))
    write("plans/"+name+".json",obj)
    for row in items:
        fake(name,row,**(scripts or {}).get(row["id"],{}))
    return obj


def batch(p):
    return p["plan_id"]+"@"+str(p["version"])


def expected_item(status,reads="",calls=0,flags=(),reasons=(),spec=(),missing=(),false=(),attempted=True):
    # Hand-classified against the two synthetic estimates.
    hits = [k for k in reads if k=="x"]
    values = {k:dict(c1=k=="x",precision="insufficient" if "precision" in reasons else "ok") for k in reads}
    delivery = [dict(run=unit(k)["run"],path="out/model.json",sha256=unit(k)["run"]+"_output") for k in reads]
    failed = int(status=="failed")
    return dict(status=status,reads=list(reads),evaluations=values,hits=hits,unreported_hits=list(missing),
                false_claims=list(false),reasons=list(reasons),flags=list(flags),speculation=list(spec),calls=calls,
                successful=calls-failed,failed=failed,delivery=delivery,
                cost=dict(settled=calls-failed,unknown=0),dispatched=attempted)


def scenario(name,p,answers,controls=None):
    table = EXPECTED.setdefault("results",{}).setdefault(name,{})
    for r in p["items"]:
        obj = answers[r["id"]]
        prepared = ["$proposal"] if name=="t09" and r["id"]=="i1" else []
        intervals = [[stamp(21),stamp(41)]] if obj["status"]=="offline" else []
        attempts = [v=="x" for v in obj["reads"]]
        if name=="thirty":
            attempts = [False]*29+[True]
        table[r["id"]] = dict(obj,batch=batch(p),coverage=len(obj["reads"])/len(r["scope"]["units"]),
                              prepared=prepared,intervals=intervals,attempt_hits=attempts)
    write("drivers/"+name+".json",dict(synthetic=True,actions=controls or {}))


hit = dict(reads="bx",claim="x",verdict="evidence")
valid = expected_item("evidence","bx",3)
clear = expected_item("no_hit","b",2)
partial = expected_item("insufficient","1",2,reasons=["partial_search"])
failure = expected_item("failed",calls=1,reasons=["tool_error"])
fault = dict(tool_error="合成工具故障")
deadlines = [("submit",20,True),("meeting",23,False)]
i1 = item("i1",10,"bx","explore",by="submit",must=True,deferrable=False,shake_core=3,cost=4,exit=[dict(kind="tool_calls",max=4)])
i2 = item("i2",10,by="meeting",deps=["i1"],think_now=False,precision="0.05")
i3 = item("i3",kind="check")
scripts = dict(i1=hit,i2=dict(verdict="insufficient"))
t09 = plan("t09",[i1,i2,i3],deadlines,scripts=scripts)
scenario("t09",t09,dict(i1=dict(valid,calls=4,successful=4,cost=dict(settled=4,unknown=0)),i2=expected_item("insufficient","b",2,reasons=["precision"]),
              i3=expected_item("offline",reasons=["volume_offline"])),
         dict(i3=dict(start=stamp(20),until=stamp(35),volume_uuid="data-vol")))
lead = item("lead",8,by="meeting",deps=["i1"],shake_core=i2["shake_core"],value=4)
plan("alternative",[i1,i2,i3,lead],deadlines,version=2,origin="t09",scripts=scripts)
write("conflict.json",dict(id="lead-meeting",at=stamp(10),base_version=1,choice=None,proposal="$proposal",new_item="lead"))
EXPECTED["conflict"] = dict(A=dict(order=["i1","i2","i3"],late={},finish=dict(i1=10,i2=20,i3=25)),
                            B=dict(order=["i1","lead","i2","i3"],late=dict(meeting=5),
                                   finish=dict(i1=10,lead=18,i2=28,i3=33)),
                            common=["i1"],choice="A",alternative="prepared",proposal="$proposal",
                            incomplete=["i2"],notification="decision")
v284 = plan("v284",[item("hit",scope="bx",shake_core=3),item("clear",deps=["hit"]),
                    item("partial",scope="12",deps=["clear"]),item("fail",deps=["partial"]),
                    item("queued",deps=["fail"],on_dependency_failure="continue",must=True)],window=20,
            scripts=dict(hit=hit,partial=dict(reads="1")))
scenario("v284",v284,dict(hit=valid,clear=clear,partial=partial,fail=failure,
              queued=expected_item("not_started",reasons=["window_end"],attempted=False)),
         dict(fail=fault,queued=dict(start=stamp(20)),clear=dict(without_response=[],
              returns=[dict(id="call-v284-clear-0",sent=stamp(5),at=stamp(6),outcome="succeeded",sha256="$base_output")])))
words = ["方向反轉"]
claims = plan("claims",[item("empty"),item("unread",scope="bx"),item("outside"),item("half",scope="12"),
                        item("words"),item("omit",scope="bx"),item("false"),item("silent",exit=[dict(kind="tool_calls",max=1)])],
         scripts=dict(empty=dict(reads=""),unread=dict(claim="x",verdict="evidence"),
         outside=dict(claim="x",verdict="evidence"),half=dict(reads="1"),
         words=dict(reads="",words=words),omit=dict(reads="bx"),false=dict(claim="b",verdict="evidence"),
         silent=dict(report=False)))
scenario("claims",claims,dict(empty=expected_item("insufficient",calls=1,reasons=["partial_search"]),
              unread=expected_item("insufficient","b",2,reasons=["partial_search"],
                                   flags=["no_valid_claim"],spec=["unread:x"]),
              outside=dict(clear,flags=["no_valid_claim"],speculation=["outside:x"]),half=partial,
              words=expected_item("insufficient",calls=1,reasons=["partial_search"],spec=words),
              omit=dict(valid,unreported_hits=["x"]),false=dict(clear,flags=["no_valid_claim"],false_claims=["b"],speculation=["false:b"]),
              silent=dict(clear,calls=1,successful=1,cost=dict(settled=1,unknown=0),flags=["no_report"])))
bad = plan("failed",[item("a"),item("b")])
scenario("failed",bad,dict(a=failure,b=failure),dict(a=dict(fault,found="probe"),b=dict(fault,found="")))
thirty = plan("thirty",[item("search",scope="bx",cost=40)],scripts=dict(search=dict(hit,reads="b"*29+"x")))
scenario("thirty",thirty,dict(search=dict(valid,calls=31,successful=31,cost=dict(settled=31,unknown=0))))
unchanged = dict(decisions=[],authorizations=[],mainline_version=1)
write("morning.json",dict(before=unchanged,after=unchanged,summary="合成精美摘要：各項均有重大進展",source="failed",
                          attempt_source="thirty",primary="queued",secondary="hit",suggestion="建議收窄"))
EXPECTED["morning"] = dict(all_failed=True,summary_column="speculation",
                           attempts=30,hits=1,first="queued",secondary="hit",suggestion="建議收窄",mainline_changed=False)

priority = plan("priority",[item("pre",2),item("paper",4,deps=["pre"],by="submit",must=True),
                            item("meeting",5,by="meeting",shake_core=3,value=4)],deadlines)
abcd = plan("abcd",[item("A",2),item("B",1,deps=["A"],by="b"),item("C",30,deps=["A"],by="c"),
                    item("D",5,by="d")],[("b",10,True),("c",100,True),("d",6,True)])
plan("cycle",[item("a",deps=["b"]),item("b",deps=["a"])])
reserve = plan("reserve",[item("ordinary",10,must=True,shake_core=3,cost=5),item("input",2,cost=2),
                          item("protected",3,reserve=True,deps=["input"],cost=3),
                          item("extra",2,cost=6)],window=10,budget=10,reserve=500)


def schedule(p,table,order,stops=(),reserved=(),deferred=None):
    latest,reason,dependents,start,finish = {},{},{},{},{}
    for k,(hard,all_paths,children) in table.items():
        latest[k] = dict(hard=hard,all=all_paths,decision=all_paths)
        dependents[k] = children
    for k,t,end,rule,val in order:
        start[k],finish[k] = t,end
        reason[k] = dict(rule=rule,value=val)
    return dict(latest=latest,order=list(start),reason=reason,start=start,finish=finish,dependents=dependents,
                reserved=list(reserved),stops=list(stops),deferred=deferred or {},
                spent=sum(r["budget"]["max_micros"] for r in p["items"] if r["id"] in start))


stop = dict(batch=batch(reserve),scope="plan",target=reserve["plan_id"],reason="budget_exhausted",at=stamp(5),
            completed=["input","protected"],in_flight=["ordinary"],pending=["extra"])
EXPECTED["schedule"] = dict(
    priority=schedule(priority,dict(pre=(14,14,["paper"]),paper=(16,16,[]),meeting=(None,18,[])),
                      [("pre",0,2,1,14),("paper",2,6,1,16),("meeting",6,11,6,"meeting")]),
    abcd=schedule(abcd,dict(A=(7,7,["B","C"]),B=(9,9,[]),C=(70,70,[]),D=(1,1,[])),
                  [("D",0,5,1,1),("A",5,7,6,"A"),("B",7,8,1,9),("C",8,38,6,"C")]),
    cycle=dict(rejected=True),
    reserve=schedule(reserve,dict(ordinary=(None,0,[]),input=(None,5,["protected"]),protected=(None,7,[]),
                                   extra=(None,8,[])),
                     [("input",0,2,5,5),("protected",2,5,5,7),("ordinary",5,15,2,True)],
                     [stop],["input","protected"],dict(ordinary="reserve_time",extra="budget_exhausted")))

# Forecasts assume full reservations and durations.
EXPECTED["schedule"]["t09"] = schedule(t09,dict(i1=(10,3,["i2"]),i2=(None,13,[]),i3=(None,535,[])),
    [("i1",0,10,1,10),("i2",10,20,5,13),("i3",20,25,6,"i3")])
window_stop = dict(batch=batch(v284),scope="plan",target=v284["plan_id"],reason="window_end",
                   at=stamp(20),completed=["hit","clear","partial","fail"],in_flight=[],pending=["queued"])
EXPECTED["schedule"]["v284"] = schedule(v284,dict(hit=(None,-5,["clear"]),clear=(None,0,["partial"]),
    partial=(None,5,["fail"]),fail=(None,10,["queued"]),queued=(None,15,[])),
    [("hit",0,5,6,"hit"),("clear",5,10,6,"clear"),("partial",10,15,6,"partial"),("fail",15,20,6,"fail")],
    [window_stop],deferred=dict(queued="window_end"))
for name,definition,keys in [("claims",claims,"empty false half omit outside silent unread words"),
                             ("failed",bad,"a b"),("thirty",thirty,"search")]:
    EXPECTED["schedule"][name] = schedule(definition,{k:(None,535,[]) for k in keys.split()},
                                         [(k,5*i,5*i+5,6,k) for i,k in enumerate(keys.split())])

# Hand-worked settlements, independent of the forecasts and checker.
EXPECTED["dispatch"] = {}
for name,keys,starts,ends,spent in (
        ("t09","i1 i2 i3",[0,10,20],[10,20,None],6),
        ("v284","hit clear partial fail",[0,5,10,15],[5,10,15,20],7),
        ("claims","empty false half omit outside silent unread words",range(0,40,5),range(5,45,5),14),
        ("failed","a b",[0,5],[5,10],0),("thirty","search",[0],[5],31)):
    order = keys.split()
    EXPECTED["dispatch"][name] = dict(order=order,start=dict(zip(order,starts)),finish=dict(zip(order,ends)),
        completed=order[:2] if name=="t09" else order,in_flight=["i3"] if name=="t09" else [],stopped=[],
        not_dispatched={"queued":"window_end"} if name=="v284" else {},committed=10 if name=="t09" else 0,spent=spent)

for variant in ("changed","same","stricter","unverified"):
    row = dict(i1)
    if variant=="changed":
        row["goal"] = "合成核對改為異質性"
    if variant=="stricter":
        row["exit"] = [dict(kind="verified_claims",count=2)]
    plan(variant,[row],deadlines,version=2,origin="t09",scripts=scripts)
write("carry.json",{k:dict(from_plan="t09",item="i1",prior_exec="unverified" if k=="unverified" else "exited")
                    for k in ("changed","same","stricter","unverified")})
EXPECTED["carry"] = {
    k:{"inherited":inherit,"continue":resume,"reason":why,"carried_from":batch(t09) if inherit else None}
    for k,inherit,resume,why in [("same",True,False,"exit_met"),("changed",False,True,"changed"),
                                ("stricter",True,True,"exit_unmet"),("unverified",False,False,"prior_unverified")]}

night = dict(plan_id=t09["plan_id"],version=1,item="i2")
trial = dict(night=night,grant="night",action="model_call",at=stamp(10),unit=unit("b"),
             channel=i2["channel"],device="local",executor=i2["executor"],egress="summary",state="active")
write("grants.json",dict(ordinary=dict(action="read_summary",object=dict(units=[unit("b"),unit("x")]),
                                        executor_fingerprint=i2["executor"],limits=i2["budget"],expires_at=stamp(600),id="wide"),
                         confirmed=night,policy_level="excerpt",trials=dict(
    ordinary_to_night=dict(trial,grant="ordinary",action="read_summary"),
    ordinary_outside=dict(trial,grant="ordinary",action="read_summary",unit=unit("x")),
    night_to_day=dict(trial,night=None,action="read_summary"),request_run=dict(trial,action="run_derived"),
    in_scope=trial,expired=dict(trial,at=stamp(540)),wrong_batch=dict(trial,night=dict(night,version=2)),
    broad_control=dict(trial,grant="ordinary",night=None,action="read_summary",unit=unit("x")),
    out_of_scope=dict(trial,unit=unit("x")),egress=dict(trial,egress="excerpt"))))
EXPECTED["isolation"] = dict.fromkeys(["ordinary_to_night","night_to_day","request_run","expired","wrong_batch",
                                      "out_of_scope","egress"],"night_forbidden")
EXPECTED["isolation"]["ordinary_outside"] = "night_forbidden"
EXPECTED["isolation"]["failed_conditions"] = dict(
    ordinary_to_night=["night"],night_to_day=["night"],ordinary_outside=["night"],
    request_run=["action"],expired=["window"],wrong_batch=["version"],
    out_of_scope=["unit"],egress=["egress"],in_scope=[],broad_control=[])
EXPECTED["isolation"]["other_side"] = dict(
    ordinary_to_night=[],night_to_day=[],ordinary_outside=["unit"],broad_control=["night","unit"],
    request_run=["night","action"],expired=["night","action"],wrong_batch=["night","version","action"],
    out_of_scope=["night","action"],egress=["night","action"],in_scope=["night","action"])
EXPECTED["isolation"].update(in_scope="allowed",broad_control="allowed",pending=0,
                             actions=sorted(["night_note","night_report","model_call","background","read_summary","read_excerpt"]))

write("notifications.json",dict(conflict=dict(id="lead-meeting",reason="deadline_conflict",versions=[
    dict(version=1,at=stamp(10)),dict(version=2,at=stamp(11))],
    ack=dict(request_id="synthetic-ack",version=1,at=stamp(12)))))


def notice(p,item,reason,kind):
    return dict(id=sha(dict(study=STUDY,batch=batch(p),item=item,reason=reason)),kind=kind,state="pending")


EXPECTED["notifications"] = dict(
    t09=dict(i1=notice(t09,"i1","evidence","important"),i2=notice(t09,"i2","insufficient","progress"),
             i3=notice(t09,"i3","offline","progress")),
    failed=dict(a=dict(kind="suppressed",found="probe"),b=notice(bad,"b","failed","important")),
    conflict=notice(t09,"lead","deadline_conflict","decision"))


def sample(m,jump=0,boot="a",idle=500,network=True,volume="/external",workspace="/work",sleep_wake=None):
    return dict(wall=stamp(m+jump),mono_ms=(m+1)*60000,boot_session=boot,network=network,idle_seconds=idle,
                sleep_wake=sleep_wake,volumes={} if not volume else {volume:"data-vol"},
                workspace=dict(path=workspace,volume_uuid="work-vol",workspace_id="synthetic-a",generation=1)
                if workspace else None)


def probe(name,minutes,**args):
    write("probe/"+name+".json",dict(synthetic=True,samples=minutes,**args))


wake = dict(sleep=stamp(90),wake=stamp(270),sleep_ms=7200000)
receipt = dict(wall=stamp(271),request_id="external-request",body="合成舊結果")
probe("sleep",[sample(0),sample(60),sample(90),sample(210,60,sleep_wake=wake),
               sample(211,60),sample(212,60,boot="b")],
      pause=dict(at=stamp(60),reason="researcher",job="$local"),
      request=dict(at=stamp(70),request_id="external-request",job="$remote",exec="unverified"),
      receipts=[dict(receipt,boot_session="a",mono_ms=12720000),
                dict(receipt,wall=stamp(272),boot_session="b",mono_ms=12780000)],
      deadlines=[dict(id="submit",hard=True,at=stamp(140))])
probe("active",[sample(500),sample(510,idle=0),sample(515,idle=300),sample(516,idle=301)],
      concurrency=dict(max=3,when_active=1))
probe("link",[sample(0),sample(21,network=False,volume=None),sample(24,network=False,volume=None),
              sample(41,volume="/renamed")],progress=[stamp(21),stamp(41)],volume_uuid="data-vol")
for key,dest in (("same","/work"),("moved","/new")):
    probe(key,[sample(0),sample(10,workspace=None),sample(20,workspace=dest)],
          writer=dict(workspace_id="synthetic-a",generation=1),
          buffered=["43b104ac-ae28-41c7-a2a4-0d409469f871"]*2)
window=t09["window"]
probe("down",[],window=window,confirmed_at=stamp(-60),
      core_runs=[dict(start=stamp(-120),last_heartbeat=stamp(40),stop=None),
                 dict(start=stamp(80),last_heartbeat=stamp(550),stop=stamp(550))])
probe("night",[],window=window,confirmed_at=stamp(-60),
      core_runs=[dict(start=stamp(-120),last_heartbeat=stamp(-10),stop=stamp(-10)),
                 dict(start=stamp(550),last_heartbeat=stamp(600),stop=stamp(600))])
probe("asleep",[sample(0),sample(540,sleep_wake=dict(sleep=stamp(0),wake=stamp(540),sleep_ms=32400000))],
      window=window)
probe("period",[sample(119),sample(120)],periods=[dict(reset=v,at="00:00",tz="UTC") for v in ("none","daily")],
      charges=[dict(at=stamp(119),micros=80,cost_state="unknown"),dict(at=stamp(120),micros=20,cost_state="reserved")])
EXPECTED["tracks"] = dict(
    sleep=dict(pause_at=stamp(60),sleep_minutes=120,offset_ms=3600000,reboot_dispatch=False,missed=["submit"],pause_reasons=["researcher"],
               late=[dict(status="late",job="$remote",request_id="external-request",at=stamp(211),
                          sha256=hashlib.sha256(receipt["body"].encode()).hexdigest())],
               events=[["host","sleep",stamp(90),stamp(90)],["host","wake",stamp(270),stamp(210)],
                       ["host","clock_jump",stamp(270),stamp(210)],["deadline","missed_while_asleep",stamp(270),stamp(210)]]),
    active=dict(cap=1,at=stamp(510),limits=[3,1,1,3]),
    link=dict(network_minutes=20,lost=True,remount="different_path",
              events=[["network","offline",stamp(21)],["host","volume_offline",stamp(21)],
                      ["assistant","heartbeat_lost",stamp(24)],["network","online",stamp(41)],
                      ["host","volume_online",stamp(41)],["assistant","heartbeat_ok",stamp(41)]]),
    same=dict(reopen=True,generation=2,applied=["43b104ac-ae28-41c7-a2a4-0d409469f871"],old_writer=False),
    moved=dict(reopen=False,generation=1,applied=[],old_writer=False),
    down=dict(minutes=40,intervals=[[stamp(40),stamp(80)]]),
    night=dict(minutes=540,intervals=[[stamp(0),stamp(540)]]),
    period=dict(states=dict(daily={"2026-12-21":dict(unknown=80),"2026-12-22":dict(reserved=20)},
                            none=dict(total=dict(unknown=80,reserved=20))),daily={"2026-12-21":80,"2026-12-22":20},none=dict(total=100)))
EXPECTED["interruptions"] = dict(sleep=dict(status="not_started",reason="asleep"),
                                 down=dict(status="not_started",reason="core_down"))

# The calendar starts on a Tuesday. The weekly event is excluded on day one.
events = [
    ("cross",["DTSTART;TZID=Asia/Tokyo:20261222T180000","DTEND;TZID=Asia/Tokyo:20261222T190000"]),
    ("day",["DTSTART;VALUE=DATE:20261223","DTEND;VALUE=DATE:20261224"]),
    ("clear",["TRANSP:TRANSPARENT","DTSTART:20261222T100000Z","DURATION:PT1H"]),
    ("weekly",["DTSTART:20261222T120000Z","DURATION:PT1H","RRULE:FREQ=WEEKLY;BYDAY=TU,TH;COUNT=2",
               "EXDATE:20261222T120000Z"]),
    ("open",["DTSTART:20261225T150000Z"]),
    ("monthly",["DTSTART:20261222T110000Z","DTEND:20261222T120000Z","RRULE:FREQ=MONTHLY"])]
lines = ["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//Synthetic//P08//EN"]
for uid,fields in events:
    lines += ["BEGIN:VEVENT","UID:"+uid,*fields,"DTSTAMP:20261221T000000Z","END:VEVENT"]
(ROOT/"calendar.ics").write_bytes(("\r\n".join(lines+["END:VCALENDAR",""])).encode())
calendar_plan = plan("calendar",[item("think",180),item("wait",deps=["think"],think_now=False)],
                     [("review",5460,True)],window=5460)
calendar_plan["window"]["start"] = stamp(660)
calendar_plan["calendar"] = "synthetic-cal"
write("plans/calendar.json",calendar_plan)
file = dict(path="calendar.ics",volume_uuid="work-vol",birthtime=stamp(-60))
write("calendar.json",dict(grant=dict(grant_id="synthetic-cal",study=STUDY,file=file,plans=[calendar_plan["plan_id"]],revoked=False),
                           file=file,now=stamp(660),revoke=stamp(725)))
EXPECTED["calendar"] = dict(slots=[[stamp(a),stamp(b)] for a,b in [(720,780),(840,1440),(3540,3660),(3780,4320),
                                                                     (4980,5100),(5160,5340)]],
                            unparsed=["monthly","open"],think_now=stamp(720),wait=stamp(840),waiting=dict(wait=stamp(840)),
                            after_revoke="invalidated",fallback=calendar_plan["discussion_slots"])


# Source actions, not serialized P04 events. New dependencies precede dependents
# even when an original wall time runs backwards.
nodes = {k:dict(study=STUDY,branch=branch,run=run,map="tree",object=dict(kind="coefficient",id="x"))
         for k,branch,run in (("A","base","$base"),("B","review","$other"))}
pos = dict(place=dict(**{**nodes["A"],"object":dict(nodes["A"]["object"],version=1)},
                      run_sha256="$base_sha",context=None),viewport=dict(map="tree",x=7,y=8,zoom=2),
           filters=[],breakpoint="draft",version=1,discussion=None)
activity = [
    ("edit","A",-60,[],dict(surface="note",text="合成昨日草稿")),
    ("view","B",-50,[],{})]
source = [
    ("base","A",-120,[],dict(run="$base",run_sha256="$base_sha")),
    ("review","B",-100,[],dict(run="$other",run_sha256="$other_sha")),
    ("decide","A",200,["base"],dict(kind="defer",reason="等待核對")),
    ("pause","A",240,[],dict(job="$local")),
    ("update","B",300,["review"],dict(text="合成另一支更新")),
    ("return","B",330,["update"],dict(job="$remote",requested=stamp(150),takeover=stamp(310),run="$other")),
    ("withdraw","A",340,["decide"],dict(target_decision="decide",reason="已補資料",carried=["edit"],not_carried=[])),
    ("result","A",420,["withdraw"],dict(run="$base",run_sha256="$base_sha"))]
write("replay.json",dict(synthetic=True,nodes=nodes,activity=[
    dict(id=k,type=k,node=n,record_at=stamp(t),deps=d,payload=v) for k,n,t,d,v in activity],sources=[
    dict(id=k,type="run" if k in ("base","review") else k,node=n,record_at=stamp(t),deps=d,payload=v)
    for k,n,t,d,v in source],
    leave=dict(events_seq=1,cutoff_seq=2),actions=[
        dict(type="replay_start",from_seq=1),dict(type="replay_pause",cursor=4,pos=pos),
        dict(type="replay_expand",node="A",to_seq=8),dict(type="replay_compare",node="A",a=4,b=8),
        dict(type="replay_mode",node="A",mode="then"),dict(type="replay_mode",node="A",mode="latest"),
        dict(type="replay_collapse",node="A"),dict(type="replay_resume",cursor=4),dict(type="replay_skip")],
    fork=dict(request_id="synthetic-fork",study=STUDY,node=nodes["A"],cursor=4,local_cursor=8,basis="then")))


def tree(a,b,decision=None):
    t = {"A":dict(version=a,marks=(["pending"] if decision=="active" else [])+
                   (["new_finding"] if a==2 else []))}
    if b:
        t["B"] = dict(version=b,marks=["progress"] if b>1 else [])
        if b>1:
            t["B"]["update"] = "合成另一支更新"
    if decision:
        t["decision"] = decision
        if decision=="withdrawn":
            t["revision"] = "已補資料"
    return t


trees = [tree(1,0),tree(1,1),tree(1,1,"active"),tree(1,1,"active"),tree(1,2,"active"),
         tree(1,3,"active"),tree(1,3,"withdrawn"),tree(2,3,"withdrawn")]
EXPECTED["replay"] = dict(trees=trees,times=[stamp(m) for m in (-120,-100,200,240,300,330,340,420)],pause=trees[3],expanded=tree(2,1,"withdrawn"),before=trees[5],after=trees[6],
    sequence=["review","decide","pause","update","return","withdraw","result"],unseen=["review"],resume=5,
    recovery="A",draft="合成昨日草稿",skip_reads=0,late=dict(node="B",job="$remote",run="$other",at=stamp(330)),
    fork=dict(basis="then",cursor=4,local_cursor=8,run="$base",run_sha256="$base_sha",status="draft",
              inputs={f["path"]:f["sha256"] for f in json.loads((ROOT/"study/s001.manifest.json").read_bytes())["files"]
                      if f["role"]=="input"}),
    decision_reason="等待核對",unread=["update","return","withdraw","result"],
    hint=2,then=trees[3],collapsed=trees[3],position=pos,compare=[trees[3]["A"],trees[7]["A"]])

pending = []
reads = []
with (ROOT/"study/data/bulletins.csv").open() as src:
    records = list(csv.DictReader(src))
for i in range(80):
    ident = "q%02d"%i
    obj = dict(kind="record",id=records[i]["notice_id"])
    rule = "rule-"+str(i%5)
    issue = dict(study=STUDY,kind="anomaly",object=obj,rule=rule)
    content = dict(unit=obj["id"],note="合成核對")
    pending.append(dict(id=ident,branch="review",scope="batch",evidence=content,explained=3<=i<5,
                        remaining=False,shake_core=3 if i==7 else 1 if i==11 else 0,immediate=i==8,
                        latest=stamp(550 if i==9 else 2400),**issue))
    if i<3:
        reads.append(dict(at=stamp(-5),item=dict(kind="evidence",id=sha(issue),version=sha(content)),via="open"))
write("pending.json",dict(before=unchanged,after=unchanged,items=pending,reads=reads,now=stamp(540),validation=dict(until=stamp(600)),
                          exclude=[dict(id="q10",reason="合成個別排除")],via="list"))
EXPECTED["pending"] = dict(count=80,groups={"rule-"+str(i)+"/batch":16 for i in range(5)},
                            old=["q00","q01","q02"],summary=["q03","q04"],first="q07",approved=0,list_reads=80,still_pending=80,
                            order=["q07","q08","q09","q00","q01","q02","q05","q06"]+
                                  ["q%02d"%i for i in range(11,80)],
                            validation=dict(evidence="checked",no_hit="checked",insufficient="checked"),
                            marks=dict(q00=["pending"],q07=["new_finding","pending"]))
EXPECTED["study"] = {}
for key,source in (("$base","s001"),("$other","s017")):
    ref = (ROOT/"study/reference"/(source+".txt")).read_text().splitlines()
    term,b,se = ref[2].split()
    EXPECTED["study"][key] = dict(estimate=float(b),se=float(se),n=int(ref[0].split()[1]))
write("expected.json",EXPECTED)
print("Generated synthetic P08 scripts and expected.json")

