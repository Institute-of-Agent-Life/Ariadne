"""Independent synthetic clock, replay and calendar folds."""
from collections import Counter
from datetime import datetime, timedelta, timezone
import hashlib
import re
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from study import canonical, read, require

UTC = timezone.utc
FORMAT = "%Y-%m-%dT%H:%M:%SZ"
MIN = timedelta(minutes=1)
DAY = timedelta(days=1)


def utc(s):
    try:
        t = datetime.strptime(s,FORMAT).replace(tzinfo=UTC)
    except (TypeError,ValueError):
        raise ValueError("UTC "+str(s)) from None
    require(iso(t)==s,"UTC "+s)
    return t


def iso(t):
    return t.astimezone(UTC).strftime(FORMAT)


def effective(samples):
    anchor = None
    for s in samples:
        wall = utc(s["wall"])
        if not anchor:
            anchor = s
        if s["boot_session"]!=anchor["boot_session"]:
            yield s,None,None
            continue
        delta = s["mono_ms"]-anchor["mono_ms"]
        require(delta>=0,"mono_ms")
        derived = utc(anchor["wall"])+timedelta(milliseconds=delta)
        drift = (wall-derived)//timedelta(milliseconds=1)
        if abs(drift)>30000:
            yield s,derived,drift
        else:
            anchor = s
            yield s,wall,0


def sleep(p):
    events,missed,late = [],[],{}
    pauses = set()
    wake = jump = None
    pause = p["pause"]
    times = {}
    for s,at,offset in effective(p["samples"]):
        if at is None:
            continue
        times[utc(s["wall"])] = at
        if at>=utc(pause["at"]):
            pauses.add(pause["reason"])
        w = s["sleep_wake"]
        if w:
            start,wake = utc(w["sleep"]),at
            require(wake>start and (at-start)//timedelta(milliseconds=1)==w["sleep_ms"]
                    and w["wake"]==s["wall"],"tracks.sleep duration")
            events.extend([["host","sleep",w["sleep"],iso(start)],["host","wake",w["wake"],iso(at)]])
            jump = offset
            if offset:
                events.append(["host","clock_jump",s["wall"],iso(at)])
            for d in p["deadlines"]:
                if d["hard"] and start<utc(d["at"])<=wake:
                    missed.append(d["id"])
                    events.append(["deadline","missed_while_asleep",s["wall"],iso(at)])
    require(wake is not None,"tracks.sleep wake")
    req = p["request"]
    for r in p["receipts"]:
        when = utc(r["wall"])
        at = times.get(when,when-timedelta(milliseconds=jump))
        require(r["request_id"]==req["request_id"] and utc(req["at"])<=at,"receipt request")
        status = "late" if at>wake and req["exec"]=="unverified" else "on_time"
        late.setdefault(r["request_id"],dict(status=status,job=req["job"],request_id=r["request_id"],at=iso(at),
                         sha256=hashlib.sha256(r["body"].encode()).hexdigest()))
    invalid = bool(jump and p["samples"][-1]["boot_session"]!=p["samples"][0]["boot_session"])
    return dict(pause_at=pause["at"],sleep_minutes=(wake-start)//MIN,offset_ms=jump,reboot_dispatch=not invalid,missed=missed,
                pause_reasons=sorted(pauses),late=list(late.values()),events=events)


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


def recovery(p):
    before = p["samples"][0]["workspace"]
    after = p["samples"][-1]["workspace"]
    require(any(not x["workspace"] for x in p["samples"]),"workspace interruption")
    ok = all(after[k]==before[k] for k in ("workspace_id","volume_uuid","path"))
    gen = before["generation"]+int(ok)
    return dict(reopen=ok,generation=gen,applied=list(dict.fromkeys(p["buffered"])) if ok else [],
                old_writer=ok and gen==before["generation"])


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
        return read(root/"probe"/(key+".json"))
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
        tr[key] = recovery(probe(key))
    for key in ("down","night"):
        tr[key] = gaps(probe(key))
    period = probe("period")
    values = {}
    times = {s["wall"]:t for s,t,_ in effective(period["samples"])}
    for config in period["periods"]:
        mode = config["reset"]
        bills = Counter()
        for charge in period["charges"]:
            t = times[charge["at"]].astimezone(ZoneInfo(config["tz"]))
            h,m = map(int,config["at"].split(":"))
            key = (t-timedelta(hours=h,minutes=m)).date().isoformat() if mode=="daily" else "total"
            bills[key] += charge["micros"]
        values[mode] = dict(bills)
    tr["period"] = values
    interruptions = {}
    for key,source,why in (("down","night","core_down"),("sleep","asleep","asleep")):
        p = probe(source)
        a,b = utc(p["window"]["start"]),utc(p["window"]["end"])
        if why=="asleep":
            spans = [(utc(s["sleep_wake"]["sleep"]),at) for s,at,_ in effective(p["samples"]) if s["sleep_wake"]]
        else:
            spans = [(utc(x),utc(y)) for x,y in tr[source]["intervals"]]
        stopped = any(x<=a and b<=y for x,y in spans)
        interruptions[key] = dict(status="not_started" if stopped else "queued",reason=why if stopped else None)
    return tr,interruptions,volumes


def replay(p,study):
    # Consume causally available actions, never looking up a latest record during a historical query.
    src = {r["id"]:r for r in p["sources"]}
    require(len(src)==len(p["sources"]),"replay duplicate key")
    seq,trees,versions = [],[],Counter()
    roles = {r["type"]:r["id"] for r in src.values()}
    state,draft,target,late = None,None,None,None
    while len(seq)<len(src):
        ready = [s for k,s in src.items() if k not in seq and set(s["deps"])<=set(seq)]
        require(ready,"replay dependency")
        r = min(ready,key=lambda a:(utc(a["record_at"]),a["id"]))
        key,node,v = r["type"],r["node"],r["payload"]
        seq.append(r["id"])
        if key=="edit":
            draft,target = v["text"],node
        if key=="decide":
            state = "active"
        elif key=="withdraw":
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
        if state:
            snapshot["decision"] = state
        if state=="withdrawn":
            snapshot["revision"] = revision
        trees.append(snapshot)
    leave = p["leave"]
    cursor,cut = leave["events_seq"],leave["cutoff_seq"]
    out = dict(trees=trees,times=[src[k]["record_at"] for k in seq],sequence=seq[cursor:],unseen=seq[cursor:cut],draft=draft,recovery=target,late=late)
    out.update(anchors=[canonical(src[k]["payload"]) for k in seq],
               decision_reason=src[roles["decide"]]["payload"]["reason"])
    w = seq.index(roles["withdraw"])
    out.update(before=trees[w-1],after=trees[w])
    local = {}
    reads = set()
    for event in p["actions"]:
        op,n = event["type"],event.get("node")
        if op=="replay_start":
            require(cursor==event["from_seq"],"replay start")
        elif op=="replay_pause":
            reads.update(seq[cursor:event["cursor"]])
            cursor = event["cursor"]
            out.update(pause=trees[cursor-1],position=event["pos"])
        elif op=="replay_expand":
            local[n] = event["to_seq"]
            view = dict(trees[cursor-1])
            view[n] = trees[local[n]-1][n]
            for field in ("decision","revision"):
                if src[roles["decide"]]["node"]==n and field in trees[local[n]-1]:
                    view[field] = trees[local[n]-1][field]
            out["expanded"] = view
            out["hint"] = sum(src[k]["node"]==n for k in seq[cursor:])
            f = p["fork"]
            require(f["cursor"]==cursor and f["local_cursor"]==local[n] and f["node"]==p["nodes"][n],"replay fork")
            baseline = src[next(k for k in reversed(seq[:local[n]]) if src[k]["node"]==n and "run_sha256" in src[k]["payload"])]["payload"]
            manifest = {"$base":"s001","$other":"s017"}[baseline["run"]]
            inputs = {f["path"]:hashlib.sha256((study/f["path"]).read_bytes()).hexdigest()
                      for f in read(study/(manifest+".manifest.json"))["files"] if f["role"]=="input"}
            out["fork"] = dict(basis=f["basis"],cursor=cursor,local_cursor=local[n],status="draft",inputs=inputs,**baseline)
        elif op=="replay_mode":
            local[n] = cursor if event["mode"]=="then" else len(seq)
            if local[n]==cursor:
                out["then"] = trees[cursor-1]
        elif op=="replay_compare":
            out["compare"] = [trees[event[k]-1][n] for k in ("a","b")]
        elif op=="replay_collapse":
            del local[n]
            out["collapsed"] = trees[cursor-1]
        elif op=="replay_resume":
            require(not local and event["cursor"]==cursor,"replay resume")
            out["resume"] = cursor+1
        elif op=="replay_skip":
            original = set(reads)
            cursor = len(seq)
            out["skip_reads"] = len(reads-original)
            out["unread"] = [k for k in out["sequence"] if k not in reads]
    return out


def pending(p):
    seen = {(x["item"]["id"],x["item"]["version"]) for x in p["reads"] if x["item"]["kind"]=="evidence"}
    groups,old,summary,queue,marks = Counter(),[],[],[],{}
    excluded = {x["id"] for x in p["exclude"] if x["reason"]}
    now = utc(p["now"])
    for r in p["items"]:
        k = r["id"]
        groups[r["rule"]+"/"+r["scope"]] += 1
        issue = canonical({key:r[key] for key in ("study","kind","object","rule")})
        if (issue,canonical(r["evidence"])) in seen:
            old.append(k)
        if r["explained"] and not r["remaining"]:
            summary.append(k)
        elif k not in excluded:
            urgent = r["immediate"] or utc(r["latest"])<=now+DAY
            queue.append((0 if r["shake_core"]>=2 else 1 if urgent else 2,k))
        marks[k] = ([] if k in old else ["new_finding"])+["pending"]
    order = [k for _,k in sorted(queue)]
    mask = now<utc(p["validation"]["until"])
    return dict(count=len(p["items"]),groups=dict(groups),old=old,summary=summary,first=order[0],order=order,
                approved=sum(x.get("type")=="decide" for x in p["reads"]),
                validation={k:"checked" if mask else k for k in ("evidence","no_hit","insufficient")},
                marks={k:marks[k] for k in (old[0],order[0])})


def parse_when(entry,zone):
    params,value = entry
    if value.endswith("Z"):
        zone = UTC
    elif "TZID" in params:
        zone = ZoneInfo(params["TZID"])
    fmt = "%Y%m%d" if params.get("VALUE")=="DATE" else "%Y%m%dT%H%M%S"
    return datetime.strptime(value.rstrip("Z"),fmt).replace(tzinfo=zone)


def busy(text,zone,start,end):
    intervals,unknown = [],[]
    for block in text.split("BEGIN:VEVENT")[1:]:
        fields = {}
        for line in block.split("END:VEVENT")[0].strip().splitlines():
            prop,v = line.split(":",1)
            name,*params = prop.split(";")
            fields[name] = dict(k.split("=",1) for k in params),v
        if fields.get("TRANSP",({},None))[1]=="TRANSPARENT":
            continue
        uid = fields["UID"][1]
        rule = dict(k.split("=") for k in fields.get("RRULE",({},""))[1].split(";") if k)
        try:
            a = parse_when(fields["DTSTART"],zone)
        except (ValueError,KeyError,ZoneInfoNotFoundError):
            require(not rule,"calendar unavailable")
            try:
                day = datetime.strptime(fields["DTSTART"][1][:8],"%Y%m%d").replace(tzinfo=zone)
            except (ValueError,KeyError):
                raise ValueError("calendar unavailable") from None
            intervals.append((day,day+DAY))
            unknown.append(uid)
            continue
        if "DTEND" in fields:
            b = parse_when(fields["DTEND"],zone)
        elif "DURATION" in fields:
            duration = re.fullmatch(r"PT(?:(\d+)H)?(?:(\d+)M)?",fields["DURATION"][1])
            require(duration,"calendar duration")
            b = a+timedelta(hours=int(duration[1] or 0),minutes=int(duration[2] or 0))
        else:
            b = a.replace(hour=0,minute=0,second=0)+DAY
            if fields["DTSTART"][0].get("VALUE")!="DATE":
                unknown.append(uid)
        require(b>a,"calendar end")
        if not rule:
            intervals.append((a,b))
            continue
        fallback = rule.get("FREQ") not in ("DAILY","WEEKLY") or set(rule)-{"FREQ","BYDAY","COUNT","UNTIL"}
        if fallback:
            unknown.append(uid)
        excluded = set()
        if "EXDATE" in fields:
            params,dates = fields["EXDATE"]
            excluded = {parse_when((params,v),zone) for v in dates.split(",")}
        days = "MO TU WE TH FR SA SU".split()
        valid = rule.get("BYDAY",days[a.weekday()] if rule["FREQ"]=="WEEKLY" else ",".join(days)).split(",")
        left = int(rule.get("COUNT",1000000))
        until = parse_when(({},rule["UNTIL"]),zone) if "UNTIL" in rule else end
        t = datetime.combine(start.date(),a.timetz()) if fallback else a
        while t<end and (fallback or (left and t<=until)):
            if fallback or days[t.weekday()] in valid:
                if fallback or t not in excluded:
                    intervals.append((t,t+(b-a)))
                left -= 1
            t += DAY
    return intervals,sorted(set(unknown))


def calendar(root,p,schedule):
    c = read(root/"calendar.json")
    grant = c["grant"]
    require(grant["study"]==p["study"] and (grant["plans"]=="all" or p["plan_id"] in grant["plans"]),"calendar grant")
    require(p["calendar"]==grant["grant_id"],"calendar grant id")
    now,end = utc(c["now"]),min(utc(d["at"]) for d in p["deadlines"])
    hours = p["working_hours"]
    zone = ZoneInfo(hours["tz"])
    fallback = p["discussion_slots"]
    if grant["revoked"] or now>=utc(c["revoke"]) or grant["file"]!=c["file"]:
        return dict(status="invalidated",slots=fallback)
    require(c["file"]["path"]=="calendar.ics","calendar path")
    try:
        intervals,unparsed = busy((root/"calendar.ics").read_text(),zone,now,end)
    except ValueError as exc:
        if str(exc)=="calendar unavailable":
            return dict(status="unavailable",slots=fallback)
        raise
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
    delay = max((finish[k] for r in p["items"] if not r["think_now"] for k in r["depends_on"]),default=0)
    ready = utc(p["window"]["start"])+delay*MIN
    wait = next((iso(max(ready,utc(x))) for x,y in slots if ready<utc(y)),None)
    return dict(slots=slots,unparsed=unparsed,think_now=slots[0][0] if slots else None,wait=wait,
                after_revoke="invalidated" if utc(c["revoke"])<end else "valid",fallback=fallback)

