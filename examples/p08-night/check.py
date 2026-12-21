"""Independent synthetic P08 oracle. Inputs are scripts and study data only."""
from collections import namedtuple
from datetime import timedelta
from decimal import Decimal, InvalidOperation
from fractions import Fraction
from pathlib import Path
import math
import operator
import re
import sys

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import premises
from compare import compare
from study import Data, declarations, canonical, rebuild, flags_of, read, require
from timeline import check_state, zone, clock_minutes, utc, iso, tracks, calendar, replay, pending


def get(name):
    return read(ROOT/(name+".json"))


def integer(v,key):
    require(type(v) is int and v>=0,key+" integer")
    return v


def code(u):
    require(isinstance(u,dict) and set(u)=={"kind","run","run_sha256","selection"},"unit fields")
    run = u["run"]
    require(u["kind"]=="run" and run in ("$base","$other") and u["run_sha256"]==run+"_sha","run binding")
    sel = u["selection"]
    if sel is not None:
        require(isinstance(sel,dict) and set(sel)=={"id","sha256"} and run=="$base" and sel["id"] in ("$s1","$s2") and sel["sha256"]==sel["id"]+"_sha","selection")
        return sel["id"][-1]
    return "b" if run=="$base" else "x"


def reports(versions=None):
    manifests = {k:read(ROOT/"study"/(k+".manifest.json")) for k in ("s001","s017")}
    for manifest in manifests.values():
        declarations(ROOT/"study",manifest)
    data = Data(ROOT/"study")
    result = {}
    for alias,name in (("$base","s001"),("$other","s017")):
        m = manifests[name]
        flags = flags_of(m)
        result[alias] = rebuild(data,flags,m["target"]["term"],versions or {"r":"$r_version"})
    return result


def tools(r):
    allowed = {"describe_run","describe_unit","contrast","note","report"}
    if r["kind"] in ("check","explore"):
        allowed.add("preview")
    if r["kind"]=="explore":
        allowed.add("propose")
    return allowed-set(r["forbidden"])


def batch(p):
    return p["plan_id"]+"@"+str(p["version"])


def validate_fake(name,r):
    key = "results."+name+"."+r["id"]
    script = get("model/"+name+"/"+r["id"])
    turns = script["turns"]
    require(script["synthetic"] is True and isinstance(turns,list) and turns,key+" fake turns")
    requests,calls = set(),set()
    previous = None
    for index,turn in enumerate(turns):
        label = f"{key}.turns.{index}"
        exp,resp = turn["expect"],turn["response"]
        token = f'{name}-{r["id"]}-{index}'
        rid = resp.get("request_id")
        require(rid and rid not in requests and rid=="synthetic-"+token,label+" request_id")
        requests.add(rid)
        contains = r["id"] if previous is None else "proposal" if previous=="propose" else "estimate"
        require(previous!="report" and exp["contains"]==contains,label+" expect.contains")
        require(set(exp["tools"])==tools(r) and len(exp["tools"])==len(tools(r)),label+" allowed tools")
        for field in ("input_tokens","output_tokens"):
            integer(resp["usage"][field],label+" usage."+field)
        require(isinstance(resp["text"],str) and resp["text"].strip(),label+" response.text")
        require(len(resp["tool_calls"])==1,label+" tool_calls")
        action = resp["tool_calls"][0]
        tool,args = action["name"],action["arguments"]
        require(tool in tools(r) and action["id"]=="call-"+token and action["id"] not in calls,label+" tool id")
        calls.add(action["id"])
        previous = tool
        if tool=="describe_run":
            require(code(args["unit"]) in {code(u) for u in r["scope"]["units"]},label+" night_forbidden")
        elif tool=="propose":
            require(args["scope"]=="batch" and args["dedupe"]=="all" and args["as"]=="proposal",label+" proposal")
        else:
            require(tool=="report" and index==len(turns)-1,label+" report")
            require(type(args.get("claims")) is list and type(args.get("speculation")) is list,label+" claims/speculation list")
            for claim in args["claims"]:
                require(isinstance(claim,dict) and claim.get("check") in {c["id"] for c in r["checks"]},label+" check")
                code(claim["unit"])
            require(all(isinstance(x,str) and x.strip() for x in args["speculation"]),label+" speculation")
            require(args["speculation"]==(["方向反轉"] if r["id"]=="words" else []),label+" speculation")
            # These are assertions on the simulated model, never classification inputs.
            verdict = "evidence" if r["id"] in ("i1","hit","unread","outside","false","search") else (
                      "insufficient" if r["id"]=="i2" else "no_hit")
            require(args["verdict"]==verdict,label+" verdict")
            if r["id"]=="i1" and name in get("carry"):
                require([code(c["unit"]) for c in args["claims"]]==["x"],label+" carry claim")
    require((previous=="report")==(r["id"]!="silent"),key+" report missing")


def validate(name,p,models=None):
    models = reports() if models is None else models
    require(integer(p["version"],name+" version")>0,name+" version")
    require(p["schema"]=="ariadne.nightplan/v1" and p["study"]==dict(id="p07-app",synthetic=True)
            and p["study"]["synthetic"] is True and re.fullmatch("np-[a-f0-9]{16}",p["plan_id"]),name+" schema")
    start,end = map(utc,(p["window"]["start"],p["window"]["end"]))
    require(start<end,name+" window")
    require(p["risk_tolerance"] in ("low","medium","high"),name+" risk_tolerance")
    require(p["devices"]==[get("executor")["device_id"]],name+" devices")
    require(p["egress"]["level"] in ("none","summary","excerpt") and p["egress"]["data"]=="scope",name+" egress")
    require(0<p["concurrency"]["max"] and p["concurrency"]["when_active"]<=p["concurrency"]["max"]
            and p["budget"]["reserve_permille"]<=1000,name+" concurrency/budget")
    hours = p["working_hours"]
    zone(hours["tz"],name)
    require(clock_minutes(hours["start"])<clock_minutes(hours["end"]),name+" working_hours")
    if p["calendar"] is not None:
        require(p["calendar"]==get("calendar")["grant"]["grant_id"] and name=="calendar",name+" calendar grant")
    require(type(p["discussion_slots"]) is list,name+" discussion_slots list")
    for slot in p["discussion_slots"]:
        require(utc(slot["start"])<utc(slot["end"]),name+" discussion_slots")
    deadlines = set()
    for d in p["deadlines"]:
        require(isinstance(d,dict) and d.get("id") and d["id"] not in deadlines,name+" deadlines")
        deadlines.add(d["id"])
        utc(d["at"])
        require(type(d["hard"]) is bool and d["kind"] in ("submission","meeting"),name+" deadline kind/hard")
    require(name!="calendar" or deadlines,name+" deadlines")
    executor = canonical(get("executor"))
    ids = {row["id"] for row in p["items"]}
    require(ids and len(ids)==len(p["items"]),name+" items")
    for row in p["items"]:
        key = "results."+name+"."+row["id"]
        require(row["kind"] in ("counterexample","check","explore") and
                (name!="v284" or row["kind"]=="counterexample"),key+" kind")
        require(row["checks"] and row["executor"]==executor and row["channel"]=="model-a",key+" checks/channel/executor")
        require(isinstance(row["goal"],str) and row["goal"].strip(),key+" goal")
        require(row["deliver_by"] is None or row["deliver_by"] in deadlines,key+" deliver_by")
        require(all(type(row[k]) is bool for k in ("must","deferrable","reserve","think_now")),key+" boolean")
        forbidden = row["forbidden"]
        require(type(forbidden) is list and all(x in ("describe_run","describe_unit","contrast","note","report",
                "preview","propose","request_run") for x in forbidden),key+" forbidden tools")
        deps = row["depends_on"]
        require(type(deps) is list and all(type(d) is str for d in deps),key+" depends_on list")
        require(len(set(deps))==len(deps) and set(deps)<=ids-{row["id"]},key+" dependency")
        require(row["on_dependency_failure"] in ("block","continue"),key+" on_dependency_failure")
        require(row["budget"]["max_minutes"]>0 and row["exit"],key+" exit/budget")
        exit_limits(row,key)
        units = [code(u) for u in row["scope"]["units"]]
        require(units and len(units)==len(set(units)),key+" scope")
        prec = row["precision"]
        require(type(prec["threshold"]) is str and re.fullmatch(r"-?\d+(?:\.\d+)?",prec["threshold"])
                and prec["direction"] in ("at_least","at_most"),key+" precision")
        def numeric(field,run,interval=False):
            require(type(field["keys"]) is list and isinstance(number(models[run],field),list if interval else Decimal),
                    key+" model field "+str(field))
        require(all(isinstance(c,dict) and isinstance(c.get("id"),str) and c["id"].strip()
                    and c["id"]!="precision" for c in row["checks"]),key+" checks.id nonempty")
        require(len({c["id"] for c in row["checks"]})==len(row["checks"]),key+" checks")
        for c in row["checks"]:
            b = c["baseline"]
            require(any(b["run"]==u["run"] and b["run_sha256"]==u["run_sha256"] for u in row["scope"]["units"]),
                    key+" baseline")
            require(c["op"] in ("sign_differs","ci_excludes_zero","<","<=",">",">=","=","!="),key+" op")
            numeric(b,b["run"])
            for u in row["scope"]["units"]:
                numeric(c["field"],u["run"],c["op"]=="ci_excludes_zero")
                numeric(prec["field"],u["run"])
        validate_fake(name,row)


def number(data,field):
    if field["path"]!="out/model.json":
        return None
    for key in field["keys"]+[field["field"]]:
        if not isinstance(data,dict) or key not in data:
            return None
        data = data[key]
    if type(data) in (int,float) and math.isfinite(data):
        return Decimal(str(data))
    if type(data) is list and len(data)==2 and all(type(v) in (int,float) and math.isfinite(v) for v in data):
        return list(map(lambda x: Decimal(str(x)),data))
    return None


def evaluate(c,data,models):
    a = number(data,c["field"])
    b = number(models[c["baseline"]["run"]],c["baseline"])
    op = c["op"]
    if op=="ci_excludes_zero" and isinstance(a,list):
        return a[0]>0 or a[1]<0
    if not isinstance(a,Decimal) or not isinstance(b,Decimal):
        return "undecidable"
    if op=="sign_differs":
        return (a>0)-(a<0)!=(b>0)-(b<0)
    if op in ("=","!="):
        return (abs(a-b)<=Decimal("1e-9"))==(op=="=")
    return {"<":operator.lt,">":operator.gt,"<=":operator.le,">=":operator.ge}[op](a,b)


def exit_limits(row,label):
    limits = []
    require(type(row["exit"]) is list and row["exit"],label+" exit list")
    for e in row["exit"]:
        require(isinstance(e,dict) and e.get("kind") in ("verified_claims","tool_calls","micros","minutes"),
                label+" exit.kind")
        field = "count" if e["kind"]=="verified_claims" else "max"
        require(set(e)=={"kind",field} and integer(e[field],label+" exit."+field)>0,
                label+" exit."+e["kind"]+" requires only "+field)
        limits.append((e["kind"],e[field]))
    return limits


SECOND = timedelta(seconds=1)


def minutes(seconds):
    if seconds is None:
        return None
    return seconds//60 if seconds%60==0 else Fraction(seconds,60)


def project_times(times):
    return {k:minutes(v) for k,v in times.items()}


def reached(row,calls,claims,cost,seconds):
    used = dict(tool_calls=calls,verified_claims=claims,micros=cost,minutes=seconds)
    return (cost>=row["budget"]["max_micros"] or seconds>=60*row["budget"]["max_minutes"]
            or any(used[k]>=(60*limit if k=="minutes" else limit) for k,limit in exit_limits(row,row["id"])))


def can_start(row,start,end,now,calls=0,claims=0,cost=0):
    return now<end and not reached(row,calls,claims,cost,(now-start)//SECOND)


def classify(name,p,r,control,models,volumes,times,prior,*,strict_driver=False,unit=timedelta(minutes=1)):
    k = r["id"]
    scheduled = times["start"].get(k)
    start = (utc(p["window"]["start"])+unit*scheduled if scheduled is not None
             else utc(p["window"]["end"]))
    if scheduled is None:
        control = {}
    if "start" in control:
        require(utc(control["start"])==start,f"results.{name}.{k}.start")
    script = get("model/"+name+"/"+r["id"])
    scope = {code(u):u for u in r["scope"]["units"]}
    reads,values,flags,reasons,spec,hits,invalid = [],{},[],[],[],[],[]
    intervals,prepared,attempt_hits = [],[],[]
    label = f"results.{name}.{k}"
    responses = {}
    for v in control.get("returns",[]):
        require(v["id"] not in responses,label+" duplicate response")
        responses[v["id"]]=v
    missing = set(control.get("without_response",[]))
    require(missing<=responses.keys(),label+" without_response")
    now = start
    finish = utc(p["window"]["start"])+unit*times["finish"].get(k,0)
    for dep in r["depends_on"]:
        require(dep not in times["finish"] or scheduled is None or times["finish"][dep]<=scheduled,
                label+" dependency "+dep)
    calls = failed = pending = 0
    report = status = None
    end = utc(p["window"]["end"])
    attempted = start<end
    dependencies = [prior[key]["status"] for key in r["depends_on"]]
    if any(v in ("running","offline","blocked","not_started","stopped") for v in dependencies):
        attempted,status,reasons = False,"blocked",["dependency_pending"]
    elif r["on_dependency_failure"]=="block" and any(v not in ("evidence","no_hit","insufficient") for v in dependencies):
        attempted,status,reasons = False,"blocked",["dependency_failed"]
    elif not attempted:
        status,reasons = "not_started",[times["deferred"][k]]
    elif "volume_uuid" in control:
        stop = utc(control["until"])
        intervals = [[iso(a),iso(b)] for v,a,b in volumes if v==control["volume_uuid"] and start<stop and a<=stop<=b]
        require(intervals,label+".until must be in the offline interval after start")
        status,reasons = "offline",["volume_offline"]
    def allowed():
        return can_start(r,start,end,now,calls,len(hits),calls-failed)

    for turn in script["turns"]:
        if status or report or not allowed():
            break
        for action in turn["response"]["tool_calls"]:
            response = responses.get(action["id"])
            if response is not None:
                sent = utc(response["sent"])
                require(now<=sent,label+" response outside dispatch/completion")
                now = sent
            if not allowed():
                if response is not None:
                    require(not strict_driver,label+" 回應的調用不曾發出")
                    del responses[action["id"]]
                break
            calls += 1
            args = action["arguments"]
            if response is not None:
                require(action["name"]=="describe_run",label+" response tool")
                del responses[action["id"]]
                arrived = utc(response["at"])
                require(sent<=arrived<=finish,label+" response outside dispatch/completion")
                now = arrived
            elif "returns" in control and action["name"]=="describe_run":
                pending,status = 1,"running"
                break
            if control.get("tool_error") or (response and response["outcome"]=="failed"):
                failed,status,reasons = 1,"failed",["tool_error"]
                break

            if action["name"]=="propose":
                require(r["kind"]=="explore" and args["scope"]=="batch" and args["dedupe"]=="all","prepared proposal")
                prepared.append("$"+args["as"])
                continue
            if action["name"]=="report":
                report = args
                break
            require(action["name"]=="describe_run","read tool")
            u = code(args["unit"])
            require(u in scope,"night_forbidden")
            data = models[scope[u]["run"]]
            # Synchronous fake reads serve the reconstructed report. Timed replies
            # must also bind to the same verified run output as the requested unit.
            if response is not None:
                require(response["outcome"]=="succeeded",label+" response outcome")
                if action["id"] in missing or not response.get("sha256"):
                    continue
                require(response["sha256"]==scope[u]["run"]+"_output",label+" response sha256")
            if u in values:
                attempt_hits.append(any(v is True for v in values[u].values()))
                continue
            reads.append(u)
            row = values[u] = {}
            for c in r["checks"]:
                row[c["id"]] = evaluate(c,data,models)
                if row[c["id"]] is True:
                    hits.append((u,c["id"]))
            attempt_hits.append(any(v is True for v in row.values()))
            prec = r["precision"]
            x = number(data,prec["field"])
            bound = Decimal(prec["threshold"])
            cmp = {"at_most":operator.le,"at_least":operator.ge}[prec["direction"]]
            row["precision"] = "undecidable" if x is None else ("ok" if cmp(x,bound) else "insufficient")
    require(not responses,f"results.{name}.{r['id']} unmatched response")
    coverage = len(reads)/len(scope)
    verified = set()
    if report is not None:
        require(report["verdict"] in ("evidence","insufficient","no_hit"),"report verdict")
        spec.extend(report["speculation"])
        for claim in report["claims"]:
            u,k = code(claim["unit"]),claim["check"]
            if k not in {c["id"] for c in r["checks"]}:
                spec.append("unknown_check:"+k)
                continue
            if (u,k) in hits:
                verified.add((u,k))
                continue
            why = "outside" if u not in scope else "unread" if u not in reads else "unsupported"
            if values.get(u,{}).get(k) is False:
                invalid.append(u)
                why = "false"
            spec.append(why+":"+u)
        if report["claims"] and not verified:
            flags.append("no_valid_claim")
    if not status:
        if not report:
            if reached(r,calls,len(hits),calls-failed,(now-start)//SECOND):
                flags.append("no_report")
            elif now>=end:
                status,reasons = "stopped",["window_end"]
            else:
                status = "running"
        if not status:
            if hits:
                status = "evidence"
            else:
                if coverage<1:
                    reasons.append("partial_search")
                if any("undecidable" in v.values() for v in values.values()):
                    reasons.append("undecidable")
                if any(v["precision"]=="insufficient" for v in values.values()):
                    reasons.append("precision")
                status = "insufficient" if reasons else "no_hit"
    delivery = [dict(run=scope[u]["run"],path="out/model.json",sha256=scope[u]["run"]+"_output") for u in reads]
    return dict(status=status,reads=reads,coverage=coverage,evaluations=values,hits=[u for u,k in hits],
                unreported_hits=[u for u,k in hits if (u,k) not in verified],false_claims=invalid,reasons=reasons,
                flags=flags,speculation=spec,calls=calls,successful=calls-failed-pending,failed=failed,delivery=delivery,
                batch=batch(p),prepared=prepared,intervals=intervals,attempt_hits=attempt_hits,cost=dict(settled=calls-failed-pending,unknown=pending),dispatched=attempted)


def carry(plans,results):
    table = {}
    fields = "kind scope checks precision goal forbidden executor channel".split()
    def fingerprint(row):
        return canonical({k:row[k] for k in fields})
    for key,c in get("carry").items():
        label = "carry."+key
        source,item = c["from_plan"],c["item"]
        require(source in results and item in results[source],label+" origin_step")
        a,b = plans[source],plans[key]
        old = results[source][item]
        require(a["plan_id"]==b["plan_id"] and a["study"]==b["study"] and a["version"]<b["version"]
                and batch(a)==old["batch"],label+" plan_id/version/batch")
        def lookup(plan):
            rows = {r["id"]:r for r in plan["items"]}
            require(item in rows,label+" item")
            return rows[item]
        new = lookup(b)
        state = c["prior_exec"]
        require(state in ("registered","reserved","intent","started","exited","abandoned","unverified"),
                label+" prior_exec")
        blocked = state not in ("exited","abandoned")
        same = fingerprint(lookup(a))==fingerprint(new)
        inherit = same and not blocked and old["status"] in {"evidence","no_hit","insufficient","failed"}
        # Same precision is required for inheritance, so reuse the unit evaluations.
        met = reached(new,old["calls"],len(old["hits"]),0,0)
        waiting = bool(new["depends_on"])  # new batch, no completed prerequisites yet
        why = ("prior_unverified" if state=="unverified" else "prior_running" if blocked else
               "dependency" if waiting else "changed" if not inherit else "exit_met" if met else "exit_unmet")
        table[key] = {"inherited":inherit,"continue":not (blocked or waiting or (inherit and met)),
                      "reason":why,"carried_from":old["batch"] if inherit else None}
    return table


def actions_for(row):
    mapping = dict(describe_run="read_summary",describe_unit="read_excerpt",contrast="read_summary",
                   note="night_note",report="night_report",preview="preview",propose="propose")
    return {mapping[t] for t in tools(row)}|{"model_call","background"}


def failures(p,g,t):
    night = g["confirmed"]
    row = next(r for r in p["items"] if r["id"]==night["item"])
    ordinary = t["grant"]=="ordinary"
    o = g["ordinary"]
    levels = ["none","summary","excerpt","full"]
    cap = levels.index(g["policy_level"])
    if not ordinary:
        cap = min(cap,levels.index(p["egress"]["level"]))
    actual = t["night"]
    at = utc(t["at"])
    tests = {"night":(actual is None)==ordinary}
    if actual is not None:
        tests.update({k:actual.get(k)==night[k] for k in ("plan_id","version","item")})
    tests.update(action=t["action"] in ({o["action"]} if ordinary else actions_for(row)),
                 state=t["state"]=="active",channel=t["channel"]==row["channel"],
                 executor=t["executor"]==(o["executor_fingerprint"] if ordinary else row["executor"]),
                 device=t["device"] in p["devices"],
                 unit=t["unit"] in (o["object"] if ordinary else row["scope"])["units"],
                 egress=t["egress"] in levels[1:cap+1],
                 window=at<utc(o["expires_at"]) if ordinary else utc(p["window"]["start"])<=at<utc(p["window"]["end"]))
    return [k for k,v in tests.items() if not v]


def isolation(p):
    g = get("grants")
    night,o = g["confirmed"],g["ordinary"]
    rows = {v["id"]:v for v in p["items"]}
    require(night["plan_id"]==p["plan_id"] and night["version"]==p["version"] and night["item"] in rows,
            "grant batch/item")
    row = rows[night["item"]]
    require(o["action"]=="read_summary" and o["executor_fingerprint"]==row["executor"]
            and {code(u) for u in o["object"]["units"]}=={"b","x"}
            and all(o["limits"][k]>=v for k,v in row["budget"].items()),"ordinary grant scope/limits")
    require(g["policy_level"] in ("summary","excerpt","full"),"grant policy_level")
    result = dict(actions=sorted(actions_for(row)),pending=0,failed_conditions={},other_side={})
    targets = dict(ordinary_to_night="night",night_to_day="night",ordinary_outside="night",
                   request_run="action",expired="window",wrong_batch="version",out_of_scope="unit",egress="egress",
                   in_scope=None,broad_control=None)
    require(targets.keys()==g["trials"].keys(),"isolation trials")
    for key,t in g["trials"].items():
        label = "isolation."+key
        broad = key in ("ordinary_to_night","ordinary_outside","broad_control")
        require(t["grant"]==("ordinary" if broad else "night"),label+" grant")
        require(t["action"]==("run_derived" if key=="request_run" else "read_summary" if broad or key=="night_to_day" else "model_call"),
                label+" action")
        require(t["night"] is None or isinstance(t["night"],dict),label+" night")
        if key=="wrong_batch":
            require(t["night"] and t["night"]["version"]==p["version"]+1,label+" next version")
        code(t["unit"])
        outside = key in ("ordinary_outside","broad_control","out_of_scope")
        require((t["unit"] not in row["scope"]["units"])==outside,label+" unit")
        require(t["egress"] in ("summary","excerpt","full"),label+" egress")
        failed = failures(p,g,t)
        require(failed==([targets[key]] if targets[key] else []),label+" failed conditions "+str(failed))
        result["failed_conditions"][key]=failed
        opposite = "night" if broad else "ordinary"
        result["other_side"][key] = failures(p,g,dict(t,grant=opposite))
        result[key] = "night_forbidden" if failed else "allowed"
        if t["action"]=="run_derived" and not failed:
            result["pending"]+=1
    return result


PriorityGraph = namedtuple("PriorityGraph","rank origin end rows parents children duration price latest eff protected")


def priorities(p):
    """Reverse DAG pass. No dispatch times or cost reservations."""
    origin = utc(p["window"]["start"])
    end = (utc(p["window"]["end"])-origin)//SECOND
    rows = {i["id"]:i for i in p["items"]}
    require(len(rows)==len(p["items"]),"duplicate item")
    deadline = {d["id"]:d for d in p["deadlines"]}
    parents = {k:set(i["depends_on"]) for k,i in rows.items()}
    require(all(v<=rows.keys() for v in parents.values()),"missing dependency")
    children = {k:sorted(y for y in rows if k in parents[y]) for k in rows}
    duration = {k:60*i["budget"]["max_minutes"] for k,i in rows.items()}
    price = {k:i["budget"]["max_micros"] for k,i in rows.items()}
    latest,eff = {},{}
    protected = {k for k,i in rows.items() if i["reserve"]}
    infinity = math.inf
    while len(latest)<len(rows):
        ready = [k for k in rows if k not in latest and set(children[k])<=latest.keys()]
        if not ready:
            return None
        for k in ready:
            r = rows[k]
            d = deadline.get(r["deliver_by"])
            own = (utc(d["at"])-origin)//SECOND-60*(p["review_minutes"]+p["remedy_minutes"]) if d else end
            hard = bool(d and d["hard"])
            eff[k] = max([(hard,r["must"],r["shake_core"],r["value"])]+[eff[c] for c in children[k]])
            if k in protected:
                protected.update(parents[k])
            latest[k] = {}
            for name,limit in (("hard",own if hard else infinity),("all",own)):
                lf = min([limit]+[latest[c][name] for c in children[k]])
                latest[k][name] = lf-duration[k]
            latest[k]["decision"] = latest[k]["all"]

    def rank(k):
        return (latest[k]["hard"], *(-v for v in eff[k][1:]),latest[k]["all"],k)

    return PriorityGraph(rank,origin,end,rows,parents,children,duration,price,latest,eff,protected)


def schedule(p):
    """Forecast with full duration and cost for each scheduled item."""
    graph = priorities(p)
    if graph is None:
        return dict(rejected=True)
    rank,origin,end,rows,parents,children,duration,price,latest,eff,protected = graph
    infinity = math.inf

    def reason(k,ready):
        other = [x for x in ready if x!=k]
        i = next((j for j,(a,b) in enumerate(zip(rank(k),rank(other[0]))) if a!=b),5) if other else 5
        value = (latest[k]["hard"],*eff[k][1:],latest[k]["all"],k)[i]
        return dict(rule=i+1,value=minutes(value) if i in (0,4) else value)

    cap = p["budget"]["max_micros"]
    ordinary_cap = cap*(1000-p["budget"]["reserve_permille"])//1000
    require(sum(price[k] for k in protected)<=cap-ordinary_cap,"reserve conflict")
    slots = p["concurrency"]["max"]
    start,finish,order,reasons,deferred = {},{},[],{},{}
    stops = []
    spent = normal = now = 0

    def fits(k):
        # Simulate the remaining reserved closure with this ordinary dispatch.
        if k in protected or protected<=finish.keys():
            return True
        tentative = dict(finish)
        tentative[k] = now+duration[k]
        t = now
        while not protected<=tentative.keys():
            busy = [v for v in tentative.values() if v>t]
            ready = [x for x in protected-tentative.keys()
                     if all(tentative.get(a,infinity)<=t for a in parents[x])]
            if ready and len(busy)<slots:
                x = min(ready,key=rank)
                tentative[x] = t+duration[x]
            else:
                t = min(busy)
        return max(tentative[x] for x in protected)<=end

    while len(finish)<len(rows) or any(t>end for t in finish.values()):
        completed = [x for x in order if finish[x]<=now]
        running = [x for x in order if finish[x]>now]
        pending = sorted(rows.keys()-finish.keys())
        ready = sorted((x for x in pending if parents[x]<=set(completed)),key=rank)
        chosen = None
        if len(running)<slots and now<end:
            for k in ready:
                if spent+price[k]>cap or (k not in protected and not protected<=set(completed)
                                          and normal+price[k]>ordinary_cap):
                    deferred.setdefault(k,"budget_exhausted")
                elif not fits(k):
                    deferred.setdefault(k,"reserve_time")
                else:
                    chosen = k
                    break
        if chosen is None:
            if running and now<end and spent<cap:
                now = min(end,min(finish[k] for k in running))
                continue
            stops.append(dict(batch=batch(p),scope="plan",target=p["plan_id"],at=iso(origin+now*SECOND),
                              reason="window_end" if now>=end else "budget_exhausted",completed=completed,
                              in_flight=running,pending=pending))
            for k in pending:
                deferred.setdefault(k,stops[-1]["reason"])
            break
        k = chosen
        reasons[k] = reason(k,[x for x in ready if rank(x)>=rank(k)])
        order.append(k)
        start[k],finish[k] = now,now+duration[k]
        spent += price[k]
        if k not in protected:
            normal += price[k]
    for v in latest.values():
        if v["hard"]==infinity:
            v["hard"] = None
    return dict(order=order,latest={k:project_times(v) for k,v in latest.items()},
                start=project_times(start),finish=project_times(finish),reason=reasons,stops=stops,
                reserved=sorted(protected),deferred=deferred,spent=spent,dependents=children)


def dispatch(name,p,controls,models,volumes,*,strict_driver=False):
    """Settle actual replies before reserving the next item. Never consume a forecast."""
    graph = priorities(p)
    require(graph is not None,name+" dispatch dependency cycle")
    rows,parents,price = graph.rows,graph.parents,graph.price
    cap,slots = p["budget"]["max_micros"],p["concurrency"]["max"]
    start,finish,skipped,results = {},{},{},{}
    times = dict(start=start,finish=finish,deferred=skipped)
    done,flying,stopped = [],[],[]
    now = committed = spent = 0

    def ready(k):
        return (parents[k]<=set(done) and (rows[k]["on_dependency_failure"]=="continue" or
                all(results[d]["status"] in ("evidence","no_hit","insufficient") for d in parents[k])))

    while True:
        for k in flying[:]:
            if finish[k] is not None and finish[k]<=now:
                flying.remove(k)
                if results[k]["status"]=="stopped":
                    stopped.append(k)
                    finish[k] = None
                else:
                    done.append(k)
                committed -= price[k]
                spent += results[k]["cost"]["settled"]
        choices = [k for k in rows if k not in start and ready(k) and committed+spent+price[k]<=cap]
        if now<graph.end and len(flying)<slots and choices:
            k = min(choices,key=graph.rank)
            flying.append(k)
            start[k],finish[k] = now,now+graph.duration[k]
            committed += price[k]
            outcome = results[k] = classify(name,p,rows[k],controls.get(k,{}),models,volumes,times,results,
                                           strict_driver=strict_driver,unit=SECOND)
            if outcome["status"]=="stopped":
                # Keep its reservation until the window closes, even if other
                # slots become available before the last reply settles.
                finish[k] = graph.end
            elif outcome["status"] in ("offline","running"):
                finish[k] = None
            continue
        times_left = [finish[k] for k in flying if finish[k] is not None]
        if not times_left:
            break
        now = min(times_left)

    # Fill in skipped nodes in topological order, including children of skipped nodes.
    while len(results)<len(rows):
        for k in rows:
            if k in results or not parents[k]<=results.keys():
                continue
            skipped[k] = ("blocked" if not ready(k) else "window_end" if now>=graph.end or len(flying)>=slots
                          else "budget_exhausted")
            results[k] = classify(name,p,rows[k],{},models,volumes,times,results,unit=SECOND)
    for k,r in results.items():
        terminal = r["status"] in ("evidence","insufficient","failed","no_hit")
        require(r["dispatched"]==(k in start) and terminal==(k in done) and
                r["cost"]["settled"]+r["cost"]["unknown"]<=price[k] and
                (k not in skipped or not r["calls"]),f"dispatch.{name}.{k} status/cost")
    require(spent==sum(results[k]["cost"]["settled"] for k in done+stopped)
            and committed==sum(price[k] for k in flying) and spent+committed<=cap,
            f"dispatch.{name} committed/spent reconciliation")
    return dict(order=list(start),start=project_times(start),finish=project_times(finish),completed=done,
                in_flight=flying,stopped=stopped,not_dispatched=skipped,committed=committed,spent=spent),results


def conflict(plans):
    c = get("conflict")
    a,b = plans["t09"],plans["alternative"]
    require(a["version"]==c["base_version"]==b["version"]-1 and a["plan_id"]==b["plan_id"],"conflict version")
    require({k:v for k,v in a.items() if k not in ("version","items")}==
            {k:v for k,v in b.items() if k not in ("version","items")},"conflict plan fields")
    old,new = ({r["id"]:r for r in p["items"]} for p in (a,b))
    require(new.keys()-old.keys()=={c["new_item"]} and all(new.get(k)==v for k,v in old.items()),"conflict shared items")
    lead = new[c["new_item"]]
    require(lead["value"]>old["i2"]["value"] and lead["shake_core"]==old["i2"]["shake_core"],"conflict value")
    incomplete = []
    def simulate(p):
        s = schedule(p)
        hard = {d["id"] for d in p["deadlines"] if d["hard"]}
        late = {}
        for r in p["items"]:
            k,target = r["id"],r["deliver_by"]
            if target:
                d = next(x for x in p["deadlines"] if x["id"]==target)
                diff = 60*s["finish"][k]-(utc(d["at"])-utc(p["window"]["start"]))//SECOND
                if diff>0:
                    incomplete.append(k)
                    late[target] = max(late.get(target,0),minutes(diff))
        require(not hard.intersection(late),"conflict hard")
        return dict(order=s["order"],finish=s["finish"],late=late)
    A,B = simulate(a),simulate(b)
    require(not A["late"] and "meeting" in B["late"] and B["order"].index(c["new_item"])<B["order"].index("i2"),
            "conflict deadline")
    require(c["choice"] in (None,"A","B"),"conflict choice")
    shared = []
    for u,v in zip(A["order"],B["order"]):
        if u!=v:
            break
        costs = [r["budget"]["max_micros"] for r in a["items"]]
        r = next(r for r in a["items"] if r["id"]==u)
        if r["budget"]["max_micros"]*len(costs)<sum(costs):
            shared.append(u)
    require(c["new_item"] in set(B["order"])-set(A["order"]),"conflict lead")
    return dict(A=A,B=B,common=shared,choice=c["choice"] or "A",alternative="draft" if c["choice"]=="B" else "prepared",
                proposal=c["proposal"],incomplete=incomplete,notification="decision" if incomplete else "progress")


def morning(results):
    m = get("morning")
    require(m["source"] in results and m["attempt_source"] in results and
            {m["primary"],m["secondary"]}<=results["v284"].keys(),"morning source/primary/secondary")
    require(isinstance(m["summary"],str) and m["summary"].strip() and m["suggestion"]=="建議收窄","morning summary/suggestion")
    changed = check_state(m,"morning")
    failed = all(r["status"]=="failed" for r in results[m["source"]].values())
    runs = results[m["attempt_source"]].values()
    primary = results["v284"][m["primary"]]
    require(next(r["must"] for r in get("plans/v284")["items"] if r["id"]==m["primary"]),"morning primary")
    secondary = results["v284"][m["secondary"]]
    return dict(all_failed=failed,summary_column="speculation" if failed else "summary",
                attempts=sum(len(r["attempt_hits"]) for r in runs),hits=sum(sum(r["attempt_hits"]) for r in runs),
                first=m["primary"] if not primary["dispatched"] else None,
                secondary=m["secondary"] if secondary["hits"] else None,suggestion=m["suggestion"],mainline_changed=changed)


def notifications(plans,results,conflict):
    def issue(p,item,reason,kind):
        identity = dict(study=p["study"],batch=batch(p),item=item,reason=reason)
        return dict(id=canonical(identity),kind=kind,state="pending")

    notes = {}
    for name in ("t09","failed"):
        table = notes[name] = {}
        driver = get("drivers/"+name)["actions"]
        for k,result in results[name].items():
            status = result["status"]
            anomaly = status=="failed" or "no_valid_claim" in result["flags"]
            cause = driver.get(k,{}).get("found")
            if anomaly and cause:
                require(cause in ("probe","input","verification"),"local check")
                table[k] = dict(kind="suppressed",found=cause)
                continue
            urgent = anomaly or (status=="evidence" and next(r["shake_core"] for r in plans[name]["items"] if r["id"]==k)>=2)
            table[k] = issue(plans[name],k,status,"important" if urgent else "progress")
    c = get("notifications")["conflict"]
    require(c["reason"]=="deadline_conflict" and conflict["notification"]=="decision","decision without conflict")
    event = get("conflict")
    require(c["id"]==event["id"],"notifications.conflict id")
    versions = {}
    for r in c["versions"]:
        at = utc(r["at"])
        require(at>=utc(event["at"]) and r["version"]>max(versions,default=0) and
                (not versions or at>max(versions.values())),"notifications.conflict version time")
        versions[r["version"]]=at
    ack = c["ack"]
    require(ack["version"] in versions and utc(ack["at"])>=versions[ack["version"]],"ack before notice")
    notice = issue(plans["t09"],get("conflict")["new_item"],c["reason"],"decision")
    if ack["version"]==max(versions):
        notice["state"] = "delivered"
    notes["conflict"] = notice
    return notes


def strict(obj,path=""):
    if isinstance(obj,dict):
        for k,v in obj.items():
            if not path.startswith(("executor.json","pending.json.reads.item")) and k in ("version","base_version","mainline_version","count","max","max_micros","max_minutes","reserve_permille","mono_ms","idle_seconds",
                     "generation","shake_core","value","review_minutes","remedy_minutes","when_active","micros","sleep_ms",
                     "cursor","local_cursor","events_seq","cutoff_seq","to_seq","from_seq"):
                integer(v,path+"."+k)
            strict(v,path+"."+k)
    elif isinstance(obj,list):
        for v in obj:
            strict(v,path)
    elif isinstance(obj,str) and re.match(r"^\d{4}-\d\d-\d\dT",obj):
        utc(obj)


def sources():
    sources = [ROOT/(key+".json") for key in ("calendar","carry","conflict","executor","grants","morning","notifications","pending","replay")]
    for folder in ("plans","model","drivers","probe"):
        sources.extend((ROOT/folder).rglob("[A-Za-z]*.json"))
    return sources


def compute(models=None,paths=None,changed=None):
    paths = sources() if paths is None else paths
    plans = {f.stem:read(f) for f in paths if f.parent==ROOT/"plans"}
    def key(f):
        return f.relative_to(ROOT).as_posix()[:-5]
    premises.verify(get,plans,{key(f) for f in paths},None if changed is None else {key(f) for f in changed},
                    can_start=can_start)
    for path in paths:
        if changed is None or path in changed:
            strict(read(path),path.name)
    executor = get("executor")
    require(executor["kind"]=="model" and executor["tool"]["name"]=="fake" and
            executor["tool"]["path"]=="fake" and executor["model"]["vendor"]=="synthetic"
            and executor["destinations"]==["scope"] and executor["workdir"]==".","executor synthetic channel")
    models = models if models is not None else reports()
    scripts = {f for f in paths if f.parent.parent==ROOT/"model"}
    require(all(f.parent.name in plans for f in scripts),"model without plan")
    for name,p in plans.items():
        ids = {r["id"] for r in p["items"]}
        require(ids=={f.stem for f in scripts if f.parent.name==name},"schedule."+name+" item/script identity")
        validate(name,p,models)
        require(bool(schedule(p).get("rejected"))==(name=="cycle"),"schedule."+name+" dependency cycle")
    schedules = {key:schedule(plans[key]) for key in ("priority","abcd","cycle","reserve")}
    trace,interruptions,volumes = tracks(ROOT)
    results,actual = {},{}
    for f in (v for v in paths if v.parent==ROOT/"drivers"):
        name = f.stem
        require(read(f)["synthetic"] is True,"drivers."+name+".synthetic")
        control = read(f)["actions"]
        p = plans[name]
        if name=="v284":
            require("returns" in control.get("clear",{}),"results.v284.clear response script")
        grid = schedules[name] = schedule(p)
        require(not grid.get("rejected"),"schedule."+name)
        rows = {r["id"]:r for r in p["items"]}
        require(control.keys()<=rows.keys(),"drivers."+name+".actions")
        actual[name],results[name] = dispatch(name,p,control,models,volumes,strict_driver=True)
    premises.outcomes(results)
    choice = conflict(plans)
    require(choice["proposal"] in [v for r in results["t09"].values() for v in r["prepared"]],"conflict proposal")
    study = {k:dict(n=v["n"],estimate=v["inference"]["estimate"],se=v["inference"]["se"]) for k,v in models.items()}
    return dict(study=study,results=results,dispatch=actual,conflict=choice,notifications=notifications(plans,results,choice),schedule=schedules,isolation=isolation(plans["t09"]),
                carry=carry(plans,results),morning=morning(results),tracks=trace,interruptions=interruptions,
                replay=replay(get("replay"),ROOT/"study"),pending=pending(get("pending")),calendar=calendar(ROOT,plans["calendar"],schedule(plans["calendar"])))


if __name__=="__main__":
    try:
        actual = compute()
        try:
            compare(read(ROOT/"expected.json"),actual)
        except ValueError as exc:
            raise ValueError("projection: "+str(exc)) from None
        print("PASS synthetic P08 results, grants, schedules, tracks, replay, morning and calendar")
    except (KeyError,ValueError,TypeError,IndexError,OSError,InvalidOperation) as exc:
        sys.exit(f"FAIL {exc}")

