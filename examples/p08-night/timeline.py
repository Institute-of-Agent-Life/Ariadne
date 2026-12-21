"""Independent synthetic clock, replay and calendar folds."""
from collections import Counter
from datetime import datetime, timedelta, timezone
from functools import lru_cache
import csv
import hashlib
from pathlib import Path
import re
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from study import InvalidFixture, canonical, read, require

UTC = timezone.utc
FORMAT = "%Y-%m-%dT%H:%M:%SZ"
MIN = timedelta(minutes=1)
DAY = timedelta(days=1)


@lru_cache(maxsize=2048)
def utc(s):
    try:
        t = datetime.strptime(s,FORMAT).replace(tzinfo=UTC)
    except (TypeError,ValueError):
        raise InvalidFixture("UTC "+str(s)) from None
    require(iso(t)==s,"UTC "+s)
    return t


def iso(t):
    return t.astimezone(UTC).strftime(FORMAT)


def zone(name,label):
    try:
        return ZoneInfo(name)
    except (ZoneInfoNotFoundError,ValueError):
        raise InvalidFixture(label+" timezone "+name) from None


def clock_minutes(s):
    require(re.fullmatch(r"(?:[01]\d|2[0-3]):[0-5]\d",s),"clock HH:MM")
    return int(s[:2])*60+int(s[3:])


def effective(samples):
    # Mono includes sleep. Only a new trusted anchor can end a period of distrust.
    anchor = previous = None
    trusted = True
    for s in samples:
        wall = utc(s["wall"])
        if previous and previous["boot_session"]!=s["boot_session"]:
            if trusted:
                anchor = None
            else:
                yield s,None,None
                continue
        if previous and previous["boot_session"]==s["boot_session"]:
            require(s["mono_ms"]>previous["mono_ms"],"mono_ms order")
        if not anchor:
            anchor = s
        delta = s["mono_ms"]-anchor["mono_ms"]
        derived = utc(anchor["wall"])+timedelta(milliseconds=delta)
        if not trusted and "request_id" in s:
            # A receipt cannot restore trust or revise the host clock anchor.
            previous = s
            yield s,derived,None
            continue
        drift = (wall-derived)//timedelta(milliseconds=1)
        trusted = trusted and abs(drift)<=30000
        if trusted:
            anchor = s
        previous = s
        yield s,wall if trusted else derived,0 if trusted else drift


def sleep_interval(samples,i,label):
    s = samples[i]
    w = s["sleep_wake"]
    starts = [v for v in samples[:i] if v["wall"]==w["sleep"] and v["boot_session"]==s["boot_session"]]
    require(starts and w["wake"]==s["wall"] and w["sleep_ms"]>0 and
            s["mono_ms"]-starts[-1]["mono_ms"]==w["sleep_ms"],label+" sleep_ms/boot_session")
    return w["sleep_ms"]


def sleep_clock(samples,receipts):
    # A receipt may share a clock reading with a host sample. Fold that
    # instant once, without replacing the sample's sleep/wake information.
    boots = {}
    readings = {}
    for s in samples:
        boot = s["boot_session"]
        key = boots.setdefault(boot,len(boots)),s["mono_ms"]
        require(not readings or key>next(reversed(readings)),"tracks.sleep samples mono_ms order")
        readings[key] = s
    arrivals = []
    previous = None
    for r in receipts:
        generation = boots.get(r.get("boot_session"))
        if generation is None:
            arrivals.append(None)
            continue
        key = generation,r["mono_ms"]
        require(previous is None or previous<=key,"tracks.sleep receipts boot_session/mono_ms order")
        previous = key
        readings.setdefault(key,r)
        arrivals.append(key)
    keys = sorted(readings)
    clock = dict(zip(keys,effective(readings[k] for k in keys)))
    host = [clock[boots[s["boot_session"]],s["mono_ms"]] for s in samples]
    return host,[clock[k][1] if k is not None else None for k in arrivals]


def sleep(p):
    events,missed,late = [],[],{}
    pauses = {"$local":set(),"$remote":set()}
    wake = jump = None
    pause,req = p["pause"],p["request"]
    require(pause["job"]=="$local" and pause["reason"]=="researcher" and req["job"]=="$remote",
            "tracks.sleep pause.job/request.job")
    require(req["exec"]=="unverified","tracks.sleep request.exec")
    times = {}
    samples = p["samples"]
    host,arrivals = sleep_clock(samples,p["receipts"])
    for i,(s,at,offset) in enumerate(host):
        if at is None:
            continue
        times[utc(s["wall"])] = at
        if at==utc(pause["at"]):
            pauses[pause["job"]].add(pause["reason"])
        w = s["sleep_wake"]
        if w:
            elapsed = sleep_interval(samples,i,"tracks.sleep")
            start,wake = times[utc(w["sleep"])],at
            require(utc(pause["at"])<start and utc(req["at"])<=start,"tracks.sleep pause/request order")
            pauses["$local"].add("sleep")
            events.extend([["host","sleep",w["sleep"],iso(start)],["host","wake",w["wake"],iso(at)]])
            pauses["$local"].remove("sleep")
            jump = offset
            if offset:
                events.append(["host","clock_jump",s["wall"],iso(at)])
            for d in p["deadlines"]:
                if d["hard"] and start<utc(d["at"])<=wake:
                    missed.append(d["id"])
                    events.append(["deadline","missed_while_asleep",s["wall"],iso(at)])
    require(wake is not None and jump,"tracks.sleep wake/clock_jump")
    for r,arrived in zip(p["receipts"],arrivals):
        require(r["request_id"]==req["request_id"],"tracks.sleep receipt request_id")
        digest = hashlib.sha256(r["body"].encode()).hexdigest()
        if r["request_id"] in late:
            require(late[r["request_id"]]["sha256"]==digest,"tracks.sleep duplicate receipt content")
            continue
        # After reboot the old monotonic anchor no longer describes this clock.
        entry = dict(status="late",job=req["job"],request_id=r["request_id"],sha256=digest)
        if arrived is None:
            entry.update(wall=r["wall"],at=None)
        else:
            require(utc(req["at"])<=wake<arrived,"receipt request/wake")
            entry.update(at=iso(arrived))
        late[r["request_id"]] = entry
    return dict(pause_at=pause["at"],sleep_minutes=elapsed//60000,offset_ms=jump,reboot_dispatch=at is not None,
                missed=missed,pause_reasons=sorted(pauses["$local"]),late=list(late.values()),events=events)


def link(p):
    events,volumes = [],[]
    online,present,timeout = True,True,False
    total = 0
    previous,remount = None,None
    uuid = p["volume_uuid"]
    for s,t,_ in effective(p["samples"]):
        path = next((k for k,v in s["volumes"].items() if v==uuid),None)
        if s["network"]!=online:
            online = s["network"]
            events.append(["network","online" if online else "offline",iso(t)])
            if not online:
                down = t
            else:
                total += (t-down)//MIN
        if bool(path)!=present:
            present = bool(path)
            events.append(["host","volume_online" if present else "volume_offline",iso(t)])
            if not present:
                gone = t
            else:
                volumes.append((uuid,gone,t))
                remount = "different_path" if path!=previous else "unchanged"
        if path:
            previous = path
        last = max((utc(v) for v in p["progress"] if utc(v)<=t),default=t)
        lost = (t-last).total_seconds()>120
        if lost!=timeout:
            events.append(["assistant","heartbeat_lost" if lost else "heartbeat_ok",iso(t)])
            timeout = lost
    return dict(network_minutes=total,lost=any(e[1]=="heartbeat_lost" for e in events),
                remount=remount,events=events),volumes


def can_write(writer,current):
    return all(writer[k]==current[k] for k in ("workspace_id","generation"))


def recovery(p,label):
    before = p["samples"][0]["workspace"]
    after = p["samples"][-1]["workspace"]
    require(before and after,label+" workspace return")
    require(any(not x["workspace"] for x in p["samples"]),"workspace interruption")
    ok = all(after[k]==before[k] for k in ("workspace_id","volume_uuid","path"))
    require(after["generation"]==before["generation"],label+" workspace.generation")
    require(can_write(p["writer"],before),label+" writer")
    require(len(p["buffered"])>len(set(p["buffered"])),label+" duplicate UUID")
    gen = after["generation"]+int(ok)
    return dict(reopen=ok,generation=gen,applied=list(dict.fromkeys(p["buffered"])) if ok else [],
                old_writer=ok and can_write(p["writer"],dict(after,generation=gen)))


def gaps(p):
    cursor = max(utc(p["confirmed_at"]),utc(p["window"]["start"]))
    end = utc(p["window"]["end"])
    intervals = []
    for run in sorted(p["core_runs"],key=lambda r:utc(r["start"])):
        a,b = utc(run["start"]),utc(run["stop"] or run["last_heartbeat"])
        require(a<=utc(run["last_heartbeat"])<=b,"core heartbeat order")
        if a>cursor and cursor<end:
            intervals.append((cursor,min(a,end)))
        cursor = max(cursor,b)
    if cursor<end:
        intervals.append((cursor,end))
    return dict(minutes=sum((b-a)//MIN for a,b in intervals),intervals=[[iso(a),iso(b)] for a,b in intervals])


def tracks(root):
    def probe(key):
        p = read(root/"probe"/(key+".json"))
        require(p["synthetic"] is True,"probe."+key+" synthetic")
        for s in p["samples"]:
            require(isinstance(s,dict) and type(s.get("network")) is bool and s.get("boot_session"),
                    "probe."+key+" samples")
            require(all(k.startswith("/") and v==p.get("volume_uuid","data-vol")
                        for k,v in s["volumes"].items()),"probe."+key+" volumes")
        return p
    active = probe("active")
    c = active["concurrency"]
    n,limits,at = c["max"],[],None
    for s,t,_ in effective(active["samples"]):
        if s["idle_seconds"]<60:
            n,at = c["when_active"],iso(t)
        if s["idle_seconds"]>300:
            n = c["max"]
        limits.append(n)
    tr = dict(sleep=sleep(probe("sleep")),active=dict(cap=min(limits),at=at,limits=limits))
    tr["link"],volumes = link(probe("link"))
    for key in ("same","moved"):
        tr[key] = recovery(probe(key),"tracks."+key)
    for key in ("down","night"):
        tr[key] = gaps(probe(key))
    period = probe("period")
    values = dict(states={})
    times = {s["wall"]:t for s,t,_ in effective(period["samples"])}
    for config in period["periods"]:
        mode = config["reset"]
        require(mode in ("none","daily") and mode not in values,"tracks.period reset")
        bills = Counter()
        states = values["states"][mode] = {}
        for charge in period["charges"]:
            require(charge["at"] in times,"tracks.period charge.at")
            t = times[charge["at"]].astimezone(zone(config["tz"],"tracks.period"))
            h,m = divmod(clock_minutes(config["at"]),60)
            state = charge["cost_state"]
            require(state in ("settled","committed","reserved","unknown"),"tracks.period cost_state")
            key = (t-timedelta(hours=h,minutes=m)).date().isoformat() if mode=="daily" else "total"
            bills[key] += charge["micros"]
            states.setdefault(key,Counter())[state]+=charge["micros"]
        values[mode] = dict(bills)
        values["states"][mode] = {k:dict(v) for k,v in states.items()}
    tr["period"] = values
    interruptions = {}
    for key,source,why in (("down","night","core_down"),("sleep","asleep","asleep")):
        p = probe(source)
        a,b = utc(p["window"]["start"]),utc(p["window"]["end"])
        if why=="asleep":
            spans = []
            for i,(s,at,_) in enumerate(effective(p["samples"])):
                if s["sleep_wake"]:
                    ms = sleep_interval(p["samples"],i,"interruptions.sleep asleep")
                    spans.append((at-timedelta(milliseconds=ms),at))
        else:
            spans = [(utc(x),utc(y)) for x,y in tr[source]["intervals"]]
        stopped = any(x<=a and b<=y for x,y in spans)
        interruptions[key] = dict(status="not_started" if stopped else "queued",reason=why if stopped else None)
    return tr,interruptions,volumes


STUDY = dict(id="p07-app",synthetic=True)


def check_nodes(nodes,study):
    require(set(nodes)=={"A","B"} and nodes["A"]["branch"]!=nodes["B"]["branch"],"replay branches")
    for key,name in (("A","s001"),("B","s017")):
        n = nodes[key]
        manifest = read(study/(name+".manifest.json"))
        path, = [f["path"] for f in manifest["files"] if f["role"]=="support" and f["path"].endswith(".lineage.json")]
        d = read(study/path)
        require(n["study"]==STUDY and n["study"]["synthetic"] is d["synthetic"] is True and
                n["study"]["id"]==d["study"]["id"] and n["branch"]==d["branch"]["id"] and
                n["map"]=="tree" and n["run"]==("$base" if key=="A" else "$other") and
                n["object"]==dict(kind="coefficient",id=d["coefficient"]["term"]) and
                n["object"]["id"]==manifest["target"]["term"],"replay nodes."+key+" lineage")


def replay(p,study,views=None):
    # Consume causally available actions, never looking up a latest record during a historical query.
    require(p["synthetic"] is True,"replay synthetic")
    check_nodes(p["nodes"],study)
    if views is None:
        views = {}
    activities = p["activity"]
    require(len({a["id"] for a in activities})==len(activities),"replay activity.id unique")
    pauses = [a for a in p["sources"] if a["type"]=="pause"]
    require(len(pauses)==1,"replay pause source")
    cutoff = utc(pauses[0]["record_at"])
    draft = target = None
    edits = set()
    last = None
    for a in activities:
        moment = utc(a["record_at"])
        require(last is None or last<=moment,"replay activity order")
        require(moment<=cutoff,"replay activity.record_at after recovery")
        last = moment
        require(a["node"] in p["nodes"] and a["type"] in ("edit","view"),"replay activity")
        if a["type"]=="edit":
            require(a["payload"]["surface"]=="note","replay edit surface")
            edits.add(a["id"])
            draft,target = a["payload"]["text"],a["node"]
        else:
            require(target and target!=a["node"] and not a["payload"],"replay view after edit")
        require(not a["deps"],"replay activity not tree dependency")
    require(p["activity"] and p["activity"][-1]["type"]=="view","replay view B after edit")
    src = {r["id"]:r for r in p["sources"]}
    require(len(src)==len(p["sources"]),"replay duplicate key")
    seq,trees,versions = [],[],Counter()
    roles = {r["type"]:r["id"] for r in src.values()}
    state,late = None,None
    require(set(roles)=={"run","decide","pause","update","return","withdraw","result"}
            and {s["node"] for s in src.values() if s["type"]=="run"}==p["nodes"].keys(),
            "replay source types/run nodes")
    def cursor_value(k,v):
        require(type(v) is int and 1<=v<=len(src),"replay cursor "+k)
    for event in p["actions"]+[p["leave"],p["fork"]]:
        for k in ("a","b","cursor","local_cursor","events_seq","cutoff_seq","to_seq","from_seq"):
            if k in event:
                cursor_value(k,event[k])
    while len(seq)<len(src):
        ready = [s for k,s in src.items() if k not in seq and set(s["deps"])<=set(seq)]
        require(ready,"replay dependency")
        r = min(ready,key=lambda a:(utc(a["record_at"]),a["id"]))
        key,node,v = r["type"],r["node"],r["payload"]
        seq.append(r["id"])
        require(node in p["nodes"],"replay source node")
        if key in ("run","result"):
            require(v.get("run")==p["nodes"][node]["run"] and v.get("run_sha256")==v["run"]+"_sha",
                    "replay historical run/sha256")
        if key=="update":
            require(v.get("text") and node!=target,"replay other branch update")
        if key=="pause":
            require(v["job"]=="$local" and node==target,"replay pause job/node")
        if key=="decide":
            require(v["kind"]=="defer","replay decision kind")
            state = "active"
        elif key=="withdraw":
            require(set(v["carried"])==edits and not v["not_carried"],"replay withdrawal carried")
            require(state=="active" and v["target_decision"]==roles["decide"] and v["target_decision"] in seq[:-1] and
                    v["target_decision"] in r["deps"],"replay withdrawal")
            state,revision = "withdrawn",v["reason"]
        elif key!="pause":
            versions[node] += 1
        if key=="return":
            require(utc(v["requested"])<utc(v["takeover"])<utc(r["record_at"]),"replay takeover order")
            require(v["run"]==p["nodes"][node]["run"],"replay original run")
            late = dict(node=node,job=v["job"],run=v["run"],at=r["record_at"])
        snapshot = {}
        for n,count in versions.items():
            marks = []
            if state=="active" and n==src[roles["decide"]]["node"]:
                marks.append("pending")
            if roles["result"] in seq and n==src[roles["result"]]["node"]:
                marks.append("new_finding")
            if any(src[k]["type"] in ("update","return") and n==src[k]["node"] for k in seq):
                marks.append("progress")
            snapshot[n] = dict(version=count,marks=marks)
            update = src[roles["update"]]
            if roles["update"] in seq and n==update["node"]:
                snapshot[n]["update"] = update["payload"]["text"]
        if state:
            snapshot["decision"] = state
        if state=="withdrawn":
            snapshot["revision"] = revision
        trees.append(snapshot)
    leave = p["leave"]
    cursor,cut = leave["events_seq"],leave["cutoff_seq"]
    require(cursor<=cut,"replay unseen cutoff")
    out = dict(trees=trees,times=[src[k]["record_at"] for k in seq],sequence=seq[cursor:],unseen=seq[cursor:cut],draft=draft,recovery=target,late=late)
    out["decision_reason"] = src[roles["decide"]]["payload"]["reason"]
    w = seq.index(roles["withdraw"])
    out.update(before=trees[w-1],after=trees[w])
    local = {}
    def local_tree(node,at):
        view = dict(trees[cursor-1])
        view[node] = trees[at-1][node]
        if node==src[roles["decide"]]["node"]:
            for field in ("decision","revision"):
                if field in trees[at-1]:
                    view[field] = trees[at-1][field]
        return view

    reads = set()
    for event in p["actions"]:
        op,n = event["type"],event.get("node")
        require(n is None or n in p["nodes"],"replay action node")
        if op=="replay_start":
            require(cursor==event["from_seq"],"replay start")
            views["start"] = trees[cursor-1]
        elif op=="replay_pause":
            require(cursor<=event["cursor"] and seq[event["cursor"]-1]==roles["pause"],"replay pause order")
            pos = event["pos"]
            place = pos["place"]
            node = p["nodes"][target]
            require(place["study"]["synthetic"] is True and type(place["object"]["version"]) is int and all(place[k]==node[k] for k in ("study","branch","map","run")) and
                    place["object"]==dict(node["object"],version=trees[event["cursor"]-1][target]["version"]) and
                    pos["viewport"]["map"]==node["map"] and pos["breakpoint"]=="draft" and
                    place["context"] is None and pos["discussion"] is None and pos["version"]==len(edits),"replay position binding")
            require(target and place["run"]==p["nodes"][target]["run"] and
                    place["run_sha256"]==place["run"]+"_sha","replay pause position")
            reads.update(seq[cursor:event["cursor"]])
            cursor = event["cursor"]
            views["pause"] = trees[cursor-1]
            out.update(pause=trees[cursor-1],position=event["pos"])
        elif op=="replay_expand":
            require(event["to_seq"]>=cursor,"replay expand cursor")
            local[n] = event["to_seq"]
            views["expand"] = out["expanded"] = local_tree(n,local[n])
            out["hint"] = sum(src[k]["node"]==n for k in seq[cursor:])
            f = p["fork"]
            require(f["study"]==STUDY and f["study"]["synthetic"] is True and
                    f["basis"]=="then" and f["request_id"],"replay fork study/basis")
            require(f["cursor"]==cursor and f["local_cursor"]==local[n] and f["node"]["study"]["synthetic"] is True and f["node"]==p["nodes"][n],"replay fork")
            version = src[seq[local[n]-1]]
            baseline = version["payload"]
            require(version["node"]==n and baseline.get("run")==f["node"]["run"] and
                    baseline.get("run_sha256")==f["node"]["run"]+"_sha","replay fork historical version")
            manifest = {"$base":"s001","$other":"s017"}[baseline["run"]]
            inputs = {}
            for entry in read(study/(manifest+".manifest.json"))["files"]:
                if entry["role"]=="input":
                    digest = hashlib.sha256((study/entry["path"]).read_bytes()).hexdigest()
                    require(digest==entry["sha256"],"replay fork historical input "+entry["path"])
                    inputs[entry["path"]]=digest
            out["fork"] = dict(basis=f["basis"],cursor=cursor,local_cursor=local[n],status="draft",inputs=inputs,**baseline)
        elif op=="replay_mode":
            require(n in local and event["mode"] in ("then","latest"),"replay mode")
            local[n] = cursor if event["mode"]=="then" else len(seq)
            if local[n]==cursor:
                views["then"] = out["then"] = trees[cursor-1]
            else:
                views["latest"] = local_tree(n,local[n])
        elif op=="replay_compare":
            require(event["a"]==cursor and event["b"]==local.get(n),"replay compare cursors")
            out["compare"] = [trees[event[k]-1][n] for k in ("a","b")]
        elif op=="replay_collapse":
            require(n in local,"replay collapse")
            del local[n]
            views["collapse"] = out["collapsed"] = trees[cursor-1]
        elif op=="replay_resume":
            require(not local and event["cursor"]==cursor,"replay resume")
            views["resume"] = trees[cursor-1]
            out["resume"] = cursor+1
        elif op=="replay_skip":
            original = set(reads)
            cursor = len(seq)
            out["skip_reads"] = len(reads-original)
            out["unread"] = [k for k in out["sequence"] if k not in reads]
        else:
            raise InvalidFixture("replay action "+op)
    return out


def check_state(p,label):
    a,b = p["before"],p["after"]
    for state in (a,b):
        require(type(state["mainline_version"]) is int and state["mainline_version"]>=0
                and all(isinstance(state[k],list) for k in ("authorizations","decisions")),label+" state")
    changed = a["mainline_version"]!=b["mainline_version"] or set(a["decisions"])!=set(b["decisions"])
    require(not changed and set(a["authorizations"])==set(b["authorizations"]),label+" decision/mainline/authorization")
    return changed


def pending(p):
    with (Path(__file__).parent/"study/data/bulletins.csv").open(encoding="utf8") as data:
        records = {r["notice_id"] for r in csv.DictReader(data)}
    for r in p["items"]:
        label = "pending.json items."+r["id"]
        require(r["object"]["id"] in records and r["evidence"]["unit"]==r["object"]["id"],
                label+" object.id/evidence.unit missing from study")
        try:
            utc(r["latest"])
        except InvalidFixture as exc:
            raise InvalidFixture(label+" latest "+str(exc)) from None
    now = utc(p["now"])
    seen = set()
    require(p.get("via")=="list","pending via list")
    require(all(type(x[k]) is bool for x in p["items"] for k in ("immediate","explained","remaining")),
            "pending boolean")
    check_state(p,"pending")
    for x in p["reads"]:
        require(x["via"] in ("open","list","replay","reveal") and x["item"]["kind"]=="evidence","pending reads")
        if utc(x["at"])<=now:
            seen.add((x["item"]["id"],x["item"]["version"]))
    groups,old,summary,queue,marks = Counter(),[],[],[],{}
    excluded = {x["id"] for x in p["exclude"] if x["reason"]}
    require(len(excluded)==len(p["exclude"]) and excluded<={r["id"] for r in p["items"]},"pending exclude")
    opened = {}
    for r in p["items"]:
        require(r["study"]==STUDY and r["study"]["synthetic"] is True,"pending study "+r["id"])
        require(r["branch"]=="review" and r["object"]["kind"]=="record" and
                r["object"]["id"]==r["evidence"]["unit"] and r["kind"]=="anomaly","pending object/evidence")
        k = r["id"]
        groups[r["rule"]+"/"+r["scope"]] += 1
        issue = canonical({key:r[key] for key in ("study","kind","object","rule")})
        version = canonical(r["evidence"])
        opened[k] = dict(at=p["now"],via=p["via"],item=dict(kind="evidence",id=issue,version=version))
        if (issue,version) in seen:
            old.append(k)
        if r["explained"] and not r["remaining"]:
            summary.append(k)
        elif k not in excluded:
            urgent = r["immediate"] or utc(r["latest"])<=now+DAY
            queue.append((0 if r["shake_core"]>=2 else 1 if urgent else 2,k))
        marks[k] = ([] if k in old else ["new_finding"])+["pending"]
    order = [k for _,k in sorted(queue)]
    mask = now<utc(p["validation"]["until"])
    require(order and len(marks)==len(p["items"]),"pending items")
    list_reads = {(v["item"]["id"],v["item"]["version"]) for v in opened.values() if v["via"]=="list"}
    after = {k:[mark for mark in ms if mark!="new_finding"] for k,ms in marks.items()}
    return dict(count=len(p["items"]),list_reads=len(list_reads),still_pending=sum("pending" in v for v in after.values()),groups=dict(groups),old=old,summary=summary,first=order[0],order=order,
                approved=len(set(p["after"]["authorizations"])-set(p["before"]["authorizations"])),
                validation={k:"checked" if mask else k for k in ("evidence","no_hit","insufficient")},
                marks={k:marks[k] for k in old[:1]+order[:1]})


def parse_when(entry,zone):
    params,value = entry
    if "TZID" in params:
        zone = ZoneInfo(params["TZID"])
    if value.endswith("Z"):
        zone = UTC

    fmt = "%Y%m%d" if params.get("VALUE")=="DATE" else "%Y%m%dT%H%M%S"
    raw = value.removesuffix("Z")
    result = datetime.strptime(raw,fmt).replace(tzinfo=zone)
    require(result.strftime(fmt)==raw,"calendar datetime")
    return result


def event_day(entry,zone):
    # Prefer a converted instant. When only the written date can be
    # recovered, reserve that calendar date in the working timezone.
    if entry is None:
        return None
    try:
        value = parse_when(entry,zone).astimezone(zone)
    except (ValueError,OverflowError,ZoneInfoNotFoundError):
        raw = entry[1][:8]
        try:
            value = datetime.strptime(raw,"%Y%m%d").replace(tzinfo=zone)
        except ValueError:
            return None
        if value.strftime("%Y%m%d")!=raw:
            return None
    return value.replace(hour=0,minute=0,second=0)


def busy(text,zone,start,end):
    intervals,unknown = [],[]

    def daily(a,b):
        # A prior day's occurrence can still cover the start of the query.
        t = datetime.combine(start.astimezone(zone).date(),a.astimezone(zone).timetz())
        while t-DAY+(b-a)>start:
            t -= DAY
        while t<end:
            intervals.append((t,t+(b-a)))
            t += DAY

    for block in text.split("BEGIN:VEVENT")[1:]:
        fields = {}
        for line in block.split("END:VEVENT")[0].strip().splitlines():
            prop,v = line.split(":",1)
            name,*params = prop.split(";")
            fields[name] = dict(k.split("=",1) for k in params),v
        if fields.get("TRANSP",({},None))[1]=="TRANSPARENT":
            continue
        uid = fields["UID"][1]
        recurring = "RRULE" in fields
        a = b = None
        try:
            a = parse_when(fields["DTSTART"],zone)
            if "DTEND" in fields:
                b = parse_when(fields["DTEND"],zone)
            elif "DURATION" in fields:
                duration = re.fullmatch(r"PT(?:(\d+)H)?(?:(\d+)M)?",fields["DURATION"][1])
                require(duration,"calendar duration")
                b = a+timedelta(hours=int(duration[1] or 0),minutes=int(duration[2] or 0))
            elif fields["DTSTART"][0].get("VALUE")=="DATE":
                b = a+DAY
            require(b is not None and b>a,"calendar end")
        except (KeyError,ValueError,OverflowError,ZoneInfoNotFoundError) as exc:
            unknown.append(uid)
            if a is None or isinstance(exc,ZoneInfoNotFoundError):
                dates = [event_day(fields.get(k),zone) for k in ("DTSTART","DTEND")]
                dates = [d for d in dates if d is not None]
                if recurring or not dates:
                    return None,sorted(set(unknown))
                intervals.append((min(dates),max(dates)+DAY))
                continue
            a = a.astimezone(zone)
            day = a.replace(hour=0,minute=0,second=0)
            if recurring:
                daily(a,day+DAY)
                continue
            b = max(day,event_day(fields.get("DTEND"),zone) or day)+DAY
        if not recurring:
            intervals.append((a,b))
            continue
        days = "MO TU WE TH FR SA SU".split()
        excluded = set()
        try:
            parts = fields["RRULE"][1].split(";")
            rule = dict(k.split("=") for k in parts)
            require(len(rule)==len(parts) and rule.get("FREQ") in ("DAILY","WEEKLY")
                    and set(rule)<={"FREQ","BYDAY","COUNT","UNTIL"},"calendar RRULE")
            default = days[a.weekday()] if rule["FREQ"]=="WEEKLY" else ",".join(days)
            valid = rule.get("BYDAY",default).split(",")
            require(set(valid)<=set(days) and len(set(valid))==len(valid),"calendar BYDAY")
            require(re.fullmatch(r"[1-9][0-9]*",rule.get("COUNT","1")),"calendar COUNT")
            left = int(rule.get("COUNT",1000000))
            if "UNTIL" in rule:
                value = rule["UNTIL"]
                until = (parse_when(({"VALUE":"DATE"},value),zone)+DAY-timedelta(seconds=1)
                         if len(value)==8 else parse_when(({},value),a.tzinfo))
            else:
                until = end
            if "EXDATE" in fields:
                params,dates = fields["EXDATE"]
                excluded = {parse_when((params,v),zone) for v in dates.split(",")}
        except (ValueError,OverflowError,ZoneInfoNotFoundError):
            # An incomplete event and an unsupported rule have the same
            # daily fallback. No exclusions or recurrence limits apply.
            unknown.append(uid)
            daily(a,b)
            continue
        t = a
        while t<end and left and t<=until:
            if days[t.weekday()] in valid:
                if t not in excluded:
                    intervals.append((t,t+(b-a)))
                left -= 1
            t += DAY
    return intervals,sorted(set(unknown))


def calendar(root,p,schedule):
    c = read(root/"calendar.json")
    grant = c["grant"]
    ids = grant["plans"]
    require(grant["study"]==p["study"] and (ids=="all" or (type(ids) is list and
            all(type(k) is str and re.fullmatch("np-[0-9a-f]{16}",k) for k in ids) and p["plan_id"] in ids)),
            "calendar.json grant.plans all or matching plan array")
    require(p["calendar"]==grant["grant_id"],"calendar grant id")
    now,end = utc(c["now"]),min(utc(d["at"]) for d in p["deadlines"])
    hours = p["working_hours"]
    zone = ZoneInfo(hours["tz"])
    fallback = p["discussion_slots"]
    require(type(grant["revoked"]) is bool and grant["study"]["synthetic"] is True,"calendar grant type")
    if grant["revoked"] or now>=utc(c["revoke"]) or grant["file"]!=c["file"]:
        return dict(status="invalidated",slots=fallback)
    require(c["file"]["path"]=="calendar.ics","calendar path")
    intervals,unparsed = busy((root/"calendar.ics").read_text(),zone,now,end)
    if intervals is None:
        return dict(status="unavailable",slots=fallback,unparsed=unparsed)
    slots = []
    day = now.astimezone(zone).replace(hour=0,minute=0,second=0)
    while day<end:
        def boundary(k):
            h,m = map(int,hours[k].split(":"))
            return day.replace(hour=h,minute=m)
        left,right = max(now,boundary("start")),min(end,boundary("end"))
        for a,b in sorted(intervals):
            if a>=right or b<=left:
                continue
            if a>left:
                slots.append([iso(left),iso(a)])
            left = max(left,b)
        if left<right:
            slots.append([iso(left),iso(right)])
        day += DAY
    finish = schedule["finish"]
    waiting = {}
    for r in p["items"]:
        if r["think_now"]:
            continue
        if not set(r["depends_on"])<=finish.keys():
            waiting[r["id"]]=None
            continue
        delay = max((finish[k] for k in r["depends_on"]),default=0)
        ready = utc(p["window"]["start"])+delay*MIN
        waiting[r["id"]] = next((iso(max(ready,utc(x))) for x,y in slots if ready<utc(y)),None)
    immediate = any(r["think_now"] for r in p["items"])
    return dict(slots=slots,unparsed=unparsed,think_now=slots[0][0] if slots and immediate else None,
                wait=waiting.get("wait"),waiting=waiting,
                after_revoke="invalidated" if utc(c["revoke"])<end else "valid",fallback=fallback)
