"""Independent synthetic P08 oracle. Inputs are scripts and study data only."""
from datetime import timedelta
from decimal import Decimal, InvalidOperation
from pathlib import Path
import math
import operator
import re
import sys

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
from compare import compare
from study import Data, canonical, fit, flags_of, read, require
from timeline import utc, iso, tracks, calendar, replay, pending


def get(name):
    return read(ROOT/(name+".json"))


def integer(v,key):
    require(type(v) is int and v>=0,key+" integer")
    return v


def code(u):
    run = u["run"]
    require(u["kind"]=="run" and run in ("$base","$other") and u["run_sha256"]==run+"_sha","run binding")
    sel = u["selection"]
    if sel is not None:
        require(run=="$base" and sel["id"] in ("$s1","$s2") and sel["sha256"]==sel["id"]+"_sha","selection")
        return sel["id"][-1]
    return "b" if run=="$base" else "x"


def reports():
    data = Data(ROOT/"study")
    result = {}
    for alias,name in (("$base","s001"),("$other","s017")):
        m = read(data.root/(name+".manifest.json"))
        flags = flags_of(m)
        terms = data.model["flags"]["--spec"][flags["spec"]]["terms"]
        result[alias] = dict(inference=fit(data.frame(flags),terms)[0])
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


def validate(name,p):
    integer(p["version"],"version")
    require(p["schema"]=="ariadne.nightplan/v1" and p["study"]==dict(id="p07-app",synthetic=True)
            and p["study"]["synthetic"] is True and re.fullmatch("np-[a-f0-9]{16}",p["plan_id"]),name+" schema")
    start,end = map(utc,(p["window"]["start"],p["window"]["end"]))
    require(start<end,name+" window")
    for d in p["deadlines"]:
        utc(d["at"])
        require(type(d["hard"]) is bool,name+" hard")
    executor = canonical(get("executor"))
    for row in p["items"]:
        key = name+"."+row["id"]
        require(row["kind"] in ("counterexample","check","explore") and
                (name!="v284" or row["kind"]=="counterexample"),key+" kind")
        require(row["checks"] and row["executor"]==executor,key+" checks/executor")
        units = [code(u) for u in row["scope"]["units"]]
        require(units and len(units)==len(set(units)),key+" scope")
        require(type(row["precision"]["threshold"]) is str and Decimal(row["precision"]["threshold"]).is_finite(),
                key+" precision")
        for c in row["checks"]:
            b = c["baseline"]
            require(any(b["run"]==u["run"] and b["run_sha256"]==u["run_sha256"] for u in row["scope"]["units"]),
                    key+" baseline")
        actions = get("model/"+name+"/"+row["id"])
        require(actions["synthetic"] is True and actions["turns"],key+" fake")
        seen = set()
        for turn in actions["turns"]:
            expect,resp = turn["expect"],turn["response"]
            require(expect["contains"] and set(expect["tools"])==tools(row),key+" allowed tools")
            for field in ("input_tokens","output_tokens"):
                integer(resp["usage"][field],key+" usage")
            for call in resp["tool_calls"]:
                require(call["name"] in tools(row) and call["id"] not in seen,key+" tool")
                seen.add(call["id"])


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


def classify(name,p,r,control,models,volumes,schedule,prior):
    k = r["id"]
    scheduled = schedule["start"].get(k)
    start = (utc(p["window"]["start"])+timedelta(minutes=scheduled) if scheduled is not None
             else utc(p["window"]["end"]))
    if "start" in control:
        require(utc(control["start"])==start,f"results.{name}.{k}.start")
    script = get("model/"+name+"/"+r["id"])
    scope = {code(u):u for u in r["scope"]["units"]}
    reads,values,flags,reasons,spec,hits,invalid = [],{},[],[],[],[],[]
    intervals,prepared,attempt_hits = [],[],[]
    responses = {v["id"]:v for v in control.get("returns",[])}
    calls = failed = 0
    report = status = None
    attempted = start<utc(p["window"]["end"])
    dependencies = [prior[key]["status"] for key in r["depends_on"]]
    if r["on_dependency_failure"]=="block" and any(v not in ("evidence","no_hit","insufficient") for v in dependencies):
        attempted,status,reasons = False,"blocked",["dependency_failed"]
    elif not attempted:
        status,reasons = "not_started",[schedule["deferred"][k]]
    elif "volume_uuid" in control:
        stop = utc(control["until"])
        require(start<=stop,"volume interval")
        intervals = [[iso(a),iso(b)] for v,a,b in volumes if v==control["volume_uuid"] and start<b and a<stop]
        if intervals:
            status,reasons = "offline",["volume_offline"]
    for turn in script["turns"]:
        if status or report:
            break
        for action in turn["response"]["tool_calls"]:
            calls += 1
            if control.get("tool_error"):
                failed,status,reasons = 1,"failed",["tool_error"]
                break
            args = action["arguments"]
            if action["id"] in responses:
                response = responses.pop(action["id"])
                require(start<=utc(response["sent"])<=utc(response["at"]),"response before request")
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
            # A simulated successful read has a response hash derived from the study.
            digest = None if action["id"] in control.get("without_response",[]) else canonical(data)
            if not digest:
                continue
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
            terminal = any((e["kind"]=="tool_calls" and calls>=e["max"]) or
                           (e["kind"]=="verified_claims" and len(hits)>=e["count"]) for e in r["exit"])
            if terminal:
                flags.append("no_report")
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
                flags=flags,speculation=spec,calls=calls,successful=calls-failed,failed=failed,delivery=delivery,
                batch=batch(p),instruction=r,prepared=prepared,intervals=intervals,attempt_hits=attempt_hits,cost=dict(settled=calls-failed,unknown=0),dispatched=attempted)


def carry(plans,results):
    table = {}
    fields = "kind scope checks precision goal forbidden executor channel".split()
    def fingerprint(row):
        return canonical({k:row[k] for k in fields})
    for key,c in get("carry").items():
        old = results[c["from_plan"]][c["item"]]
        new = next(r for r in plans[key]["items"] if r["id"]==c["item"])
        blocked = c["prior_exec"]=="unverified"
        same = fingerprint(old["instruction"])==fingerprint(new)
        inherit = same and not blocked and old["status"] in {"evidence","no_hit","insufficient","failed"}
        met = any((e["kind"]=="tool_calls" and old["calls"]>=e["max"]) or
                  (e["kind"]=="verified_claims" and len(old["hits"])>=e["count"]) for e in new["exit"])
        why = "prior_unverified" if blocked else "changed" if not inherit else "exit_met" if met else "exit_unmet"
        table[key] = {"inherited":inherit,"continue":not blocked and not (inherit and met),
                      "reason":why,"carried_from":old["batch"] if inherit else None}
    return table


def isolation(p):
    g = get("grants")
    night = g["confirmed"]
    require(batch(p)==night["plan_id"]+"@"+str(night["version"]),"grant batch")
    r = next(v for v in p["items"] if v["id"]==night["item"])
    mapping = dict(describe_run="read_summary",describe_unit="read_excerpt",contrast="read_summary",
                   note="night_note",report="night_report",preview="preview",propose="propose")
    actions = {mapping[t] for t in tools(r)}|{"model_call","background"}
    result = dict(actions=sorted(actions),pending=0)
    levels = ["none","summary","excerpt","full"]
    cap = min(levels.index(x) for x in (p["egress"]["level"],g["policy_level"]))
    for key,t in g["trials"].items():
        moment = utc(t["at"])
        if t["grant"]=="ordinary":
            o = g["ordinary"]
            ok = (t["night"] is None and t["action"]==o["action"] and t["unit"] in o["object"]["units"]
                  and t["executor"]==o["executor_fingerprint"] and moment<utc(o["expires_at"]))
        else:
            ok = (canonical(t["night"])==canonical(night) and t["action"] in actions and t["state"]=="active"
                  and t["channel"]==r["channel"] and t["executor"]==r["executor"] and t["device"] in p["devices"]
                  and t["unit"] in r["scope"]["units"] and 0<levels.index(t["egress"])<=cap
                  and utc(p["window"]["start"])<=moment<utc(p["window"]["end"]))
        result[key] = "allowed" if ok else "night_forbidden"
        if t["action"]=="run_derived" and t["night"] is None:
            result["pending"] += 1
    return result


def schedule(p):
    """Reverse DAG pass, then list scheduling in relative minutes."""
    origin = utc(p["window"]["start"])
    minute = timedelta(minutes=1)
    end = (utc(p["window"]["end"])-origin)//minute
    rows = {i["id"]:i for i in p["items"]}
    require(len(rows)==len(p["items"]),"duplicate item")
    deadline = {d["id"]:d for d in p["deadlines"]}
    parents = {k:set(i["depends_on"]) for k,i in rows.items()}
    require(all(v<=rows.keys() for v in parents.values()),"missing dependency")
    children = {k:sorted(y for y in rows if k in parents[y]) for k in rows}
    duration = {k:i["budget"]["max_minutes"] for k,i in rows.items()}
    price = {k:i["budget"]["max_micros"] for k,i in rows.items()}
    latest,eff = {},{}
    protected = {k for k,i in rows.items() if i["reserve"]}
    infinity = math.inf
    while len(latest)<len(rows):
        ready = [k for k in rows if k not in latest and set(children[k])<=latest.keys()]
        if not ready:
            return dict(rejected=True)
        for k in ready:
            r = rows[k]
            d = deadline.get(r["deliver_by"])
            own = (utc(d["at"])-origin)//minute-p["review_minutes"]-p["remedy_minutes"] if d else end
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

    def reason(k,ready):
        other = [x for x in ready if x!=k]
        i = next((j for j,(a,b) in enumerate(zip(rank(k),rank(other[0]))) if a!=b),5) if other else 5
        return dict(rule=i+1,value=(latest[k]["hard"],*eff[k][1:],latest[k]["all"],k)[i])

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

    while len(finish)<len(rows):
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
                now = min(finish[k] for k in running)
                continue
            stops.append(dict(batch=batch(p),scope="plan",target=p["plan_id"],at=iso(origin+now*minute),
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
    return dict(order=order,latest=latest,start=start,finish=finish,reason=reasons,stops=stops,
                reserved=sorted(protected),deferred=deferred,spent=spent,dependents=children)


def conflict(plans):
    c = get("conflict")
    a,b = plans["t09"],plans["alternative"]
    require(a["version"]==c["base_version"]==b["version"]-1 and a["plan_id"]==b["plan_id"],"conflict version")
    incomplete = []
    def simulate(p):
        s = schedule(p)
        hard = {d["id"] for d in p["deadlines"] if d["hard"]}
        late = {}
        for r in p["items"]:
            k,target = r["id"],r["deliver_by"]
            if target:
                d = next(x for x in p["deadlines"] if x["id"]==target)
                diff = s["finish"][k]-(utc(d["at"])-utc(p["window"]["start"]))//timedelta(minutes=1)
                if diff>0:
                    incomplete.append(k)
                    late[target] = max(late.get(target,0),diff)
        require(not hard.intersection(late),"conflict hard")
        return dict(order=s["order"],finish=s["finish"],late=late)
    A,B = simulate(a),simulate(b)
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
    failed = all(r["status"]=="failed" for r in results[m["source"]].values())
    runs = results[m["attempt_source"]].values()
    primary = results["v284"][m["primary"]]
    require(primary["instruction"]["must"],"morning primary")
    secondary = results["v284"][m["secondary"]]
    return dict(all_failed=failed,summary_column="speculation" if failed else "summary",summary=m["summary"],
                attempts=sum(len(r["attempt_hits"]) for r in runs),hits=sum(sum(r["attempt_hits"]) for r in runs),
                first=m["primary"] if not primary["dispatched"] else None,
                secondary=m["secondary"] if secondary["hits"] else None,suggestion=m["suggestion"],mainline_changed=False)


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
            urgent = anomaly or (status=="evidence" and result["instruction"]["shake_core"]>=2)
            table[k] = issue(plans[name],k,status,"important" if urgent else "progress")
    c = get("notifications")["conflict"]
    require(c["reason"]=="deadline_conflict" and conflict["notification"]=="decision","decision without conflict")
    versions = {r["version"]:utc(r["at"]) for r in c["versions"]}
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
            if not path.startswith(("executor.json","pending.json.reads.item")) and k in ("version","count","max","max_micros","max_minutes","reserve_permille","mono_ms","idle_seconds",
                     "generation","shake_core","value","review_minutes","remedy_minutes","when_active","micros","sleep_ms",
                     "cursor","local_cursor","events_seq","cutoff_seq","to_seq","from_seq"):
                integer(v,path+"."+k)
            strict(v,path+"."+k)
    elif isinstance(obj,list):
        for v in obj:
            strict(v,path)
    elif isinstance(obj,str) and re.match(r"^\d{4}-\d\d-\d\dT",obj):
        utc(obj)


def compute():
    sources = [ROOT/(key+".json") for key in ("calendar","carry","conflict","executor","grants","morning","notifications","pending","replay")]
    for folder in ("plans","model","drivers","probe"):
        sources.extend((ROOT/folder).rglob("[a-z]*.json"))
    for path in sources:
        strict(read(path),path.name)
    plans = {f.stem:read(f) for f in (ROOT/"plans").glob("[a-z]*.json")}
    for name,p in plans.items():
        validate(name,p)
    schedules = {key:schedule(plans[key]) for key in ("priority","abcd","cycle","reserve")}
    trace,interruptions,volumes = tracks(ROOT)
    models = reports()
    results = {}
    for f in (ROOT/"drivers").glob("[a-z]*.json"):
        name = f.stem
        control = read(f)["actions"]
        p = plans[name]
        grid = schedules[name] = schedule(p)
        require(not grid.get("rejected"),"schedule."+name)
        rows = {r["id"]:r for r in p["items"]}
        outcomes = results[name] = {}
        for k in grid["order"]+sorted(rows.keys()-grid["start"].keys()):
            outcomes[k] = classify(name,p,rows[k],control.get(k,{}),models,volumes,grid,outcomes)
    choice = conflict(plans)
    require(choice["proposal"] in [v for r in results["t09"].values() for v in r["prepared"]],"conflict proposal")
    study = {k:{f:v["inference"][f] for f in ("estimate","se","n")} for k,v in models.items()}
    return dict(study=study,results=results,conflict=choice,notifications=notifications(plans,results,choice),schedule=schedules,isolation=isolation(plans["t09"]),
                carry=carry(plans,results),morning=morning(results),tracks=trace,interruptions=interruptions,
                replay=replay(get("replay"),ROOT/"study"),pending=pending(get("pending")),calendar=calendar(ROOT,plans["calendar"],schedule(plans["calendar"])))


if __name__=="__main__":
    try:
        actual = compute()
        compare(read(ROOT/"expected.json"),actual)
        print("PASS synthetic P08 results, grants, schedules, tracks, replay, morning and calendar")
    except (KeyError,ValueError,TypeError,IndexError,OSError,InvalidOperation) as exc:
        sys.exit(f"FAIL {exc}")

