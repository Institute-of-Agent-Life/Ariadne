"""Synthetic r7 regression inputs. Tests change disposable copies only."""
from contextlib import contextmanager, nullcontext
from copy import deepcopy
import json

import check
import timeline
from study import read


@contextmanager
def edited(root, name, changes):
    path = root / (name+".json")
    raw = path.read_bytes()
    obj = read(path)
    for field, value in changes.items():
        row = obj
        for part in field.split(".")[:-1]:
            row = row[int(part) if isinstance(row,list) else part]
        k = field.split(".")[-1]
        if isinstance(row,list):
            k = int(k)
        if value is ...:
            del row[k]
        else:
            assert (type(row[k]),row[k]) != (type(value),value), field
            row[k] = value
    try:
        path.write_text(json.dumps(obj,ensure_ascii=False))
        yield obj
    finally:
        path.write_bytes(raw)


def regressions(root):
    g = read(root/"grants.json")
    for key in ("ordinary_to_night","night_to_day","request_run","expired","wrong_batch","out_of_scope","egress"):
        yield "F1","grants",{"trials."+key+".executor":"wrong"},"trials."+key
    yield "F1","grants",{"trials.request_run.action":"model_call","trials.request_run.state":"revoked"},"request_run"
    yield "F1","grants",{"trials.night_to_day.night":g["confirmed"],"trials.night_to_day.device":"other"},"night_to_day"
    outside = "ordinary_outside" if "ordinary_outside" in g["trials"] else "ordinary_to_night"
    yield "F1","grants",{"trials."+outside+".unit":g["trials"]["in_scope"]["unit"]},outside
    turn = "turns.0.response."
    yield "F2","model/claims/empty",{turn+"request_id":...},"empty"
    yield "F2","model/t09/i1",{"turns.1.response.request_id":"synthetic-t09-i1-0"},"i1"
    for k,n,v in (("empty",0,"evidence"),("half",1,"insufficient")):
        yield "F2","model/claims/"+k,{f"turns.{n}.response.tool_calls.0.arguments.verdict":v},k
    late = "2026-12-22T12:00:00Z"
    yield "F2","drivers/v284",{"actions.clear.returns.0.at":late},"clear"
    returns = read(root/"drivers/v284.json")["actions"]["clear"]["returns"]
    yield "F2","drivers/v284",{"actions.clear.returns":[dict(returns[0],at=late)]+returns},"returns"
    yield "F3","plans/v284",{"items.1.precision.field.field":"n"},"precision.field.field"
    for k,v in (("plan_id","np-0123456789abcdef"),("version",1),("items.0.depends_on",["i1"]),
                ("items.0.depends_on",["missing"])):
        yield "F4","plans/same",{k:v},"same"
    yield "F4","carry",{"same.prior_exec":"started"},"same"
    yield "F5","plans/priority",{"items.1.must":False},"priority"
    yield "F5","plans/priority",{"items.2.shake_core":0,"items.2.value":0},"priority"
    yield "F5","plans/alternative",{"items.3.value":0},"items.3.value"
    yield "F5","plans/alternative",{"items.0.goal":"changed"},"conflict"
    for k,v in (("1","2026-12-21T22:09:00Z"),("0","2026-12-21T21:00:00Z")):
        yield "F5","notifications",{"conflict.versions."+k+".at":v},"conflict"
    yield "F5","notifications",{"conflict.reason":"other"},"conflict.reason"
    yield "F5","notifications",{"conflict.id":"absent"},"conflict"
    yield "F2","drivers/v284",{"actions.clear.returns.0.id":"missing"},"returns"
    yield "F2","drivers/v284",{"actions.clear.returns.0.sha256":"$other_output"},"sha256"
    yield "F4","plans/same",{"study.synthetic":False},"same"
    yield "F4","carry",{"same.prior_exec":"invalid"},"prior_exec"
    for name,key,value in (("sleep","pause.job","$remote"),("sleep","receipts.1",...),
                           ("same","buffered.1",...),("same","samples.2.workspace.generation",77),
                           ("asleep","samples.1.sleep_wake.sleep_ms",0)):
        yield "F6","probe/"+name,{key:value},name
    for key,value in (("nodes.B.branch","base"),("nodes.B.object.id","y"),("nodes.B.run","$base"),
                      ("sources.7.payload.run_sha256","$other_sha")):
        yield "F7","replay",{key:value},"replay"
    for v in (False,0,-1,1.0,99):
        yield "F8","replay",{"actions.3.b":v},"replay"
    yield "F8","replay",{"fork.study.synthetic":False},"replay"
    for key,value in (("items.7.study.synthetic",False),("via",...),("via","open")):
        yield "F9","pending",{key:value},"pending"


class Revision:
    def test_illegal_inputs(self):
        for group,name,changes,why in regressions(self.root):
            with self.subTest(group=group,name=name,changes=changes), edited(self.root,name,changes):
                self.invoke(error=why)
        self.invoke()

    def projected(self, key, obj):
        """Legal input. Compare stale and corrected expectations, then restore."""
        old = read(self.root/"expected.json")[key]
        if old!=obj:
            self.invoke(error=key)
            with edited(self.root,"expected",{key:obj}):
                self.invoke()
        else:
            self.invoke()

    def test_response_and_exit(self):
        models = check.reports()
        p = check.get("plans/v284")
        def classify(i,control,models=models):
            return check.classify("v284",p,p["items"][i],control,models,[],check.schedule(p),
                                  {"hit":{"status":"evidence"}})
        for limit in ("exit.0.max","budget.max_micros"):
            with self.subTest(limit=limit), edited(self.root,"plans/v284",{"items.0."+limit:1}) as p:
                actual = classify(0,{})
                self.assertEqual((actual["calls"],actual["reads"],actual["cost"]["settled"],
                                  actual["status"],actual["flags"]),(1,["b"],1,"insufficient",["no_report"]))
                with edited(self.root,"expected",{"schedule.v284.spent":check.schedule(p)["spent"]}) if limit.startswith("budget") else nullcontext():
                    self.invoke(error="plans/v284.json.items.0."+limit)
                    self.assertEqual(actual["reasons"],["partial_search"])
                    self.assertEqual(actual["successful"],1)
                    self.assertFalse(actual["hits"])
                    # The reduced limit also removes the required secondary hit.
                    # Test the changed outcome through the unrestricted dispatch fold.
                    _,rows = check.dispatch("v284",p,check.get("drivers/v284")["actions"],models,[])
                    self.assertEqual(rows["hit"],actual)
        p = check.get("plans/v284")
        row = p["items"][1]
        for path,field in (([],"n"),(["inference"],"estimate")):
            row["precision"]["field"].update(keys=path,field=field)
            check.validate("v284",p)
            self.assertEqual(classify(1,{})["evaluations"]["b"]["precision"],
                             "insufficient" if field=="n" else "ok")
        row["precision"]["field"]["field"]="se"
        broken = deepcopy(models)
        del broken["$base"]["inference"]["se"]
        result = classify(1,{},broken)
        self.assertEqual(result["evaluations"]["b"]["precision"],"undecidable")
        self.assertEqual(result["reasons"],["undecidable"])
        for mode,status,calls,reads in (("success","no_hit",2,["b"]),("missing","insufficient",2,[]),
                                        ("failed","failed",1,[]),("pending","running",1,[])):
            c = deepcopy(check.get("drivers/v284")["actions"]["clear"])
            if mode=="missing":
                del c["returns"][0]["sha256"]
            elif mode=="failed":
                c["returns"][0]["outcome"]="failed"
            elif mode=="pending":
                c["returns"]=[]
            result = classify(1,c)
            self.assertEqual((result["status"],result["calls"],result["reads"]),(status,calls,reads))
            if mode=="pending":
                self.assertEqual(result["successful"],0)
                self.assertEqual(result["cost"],{"settled":0,"unknown":1})
        self.invoke()

    def test_window_and_clock(self):
        p = check.get("plans/reserve")
        p["budget"]["max_micros"]=12
        stop = check.schedule(p)["stops"][0]
        self.assertEqual((stop["reason"],stop["at"],stop["in_flight"]),
                         ("window_end","2026-12-21T22:10:00Z",["ordinary"]))
        self.assertEqual(stop["completed"],["input","protected"])
        self.assertEqual(stop["pending"],["extra"])
        with edited(self.root,"plans/reserve",{"budget.max_micros":12}):
            schedules = read(self.root/"expected.json")["schedule"]
            schedules["reserve"] = check.schedule(p)
            self.projected("schedule",schedules)
        samples = check.get("probe/sleep")["samples"]
        samples[4]["wall"]="2026-12-22T01:31:05Z"
        clock = list(timeline.effective(samples))
        self.assertEqual(timeline.iso(clock[4][1]),"2026-12-22T01:31:00Z")
        self.assertIsNone(clock[-1][1])
        self.reject("samples.3.boot_session","other","samples.3.boot_session","probe/sleep.json")
        with edited(self.root,"probe/sleep",{"samples.4.wall":samples[4]["wall"]}):
            self.projected("tracks",timeline.tracks(self.root)[0])
        with edited(self.root,"probe/period",{"charges.0.cost_state":"settled"}):
            tracks = timeline.tracks(self.root)[0]
            self.assertEqual(tracks["period"]["states"]["daily"]["2026-12-21"],{"settled":80})
            self.projected("tracks",tracks)
        self.invoke()

    def test_carry_exclusion(self):
        plans = {k:check.get("plans/"+k) for k in ("t09","same","unverified","changed","stricter")}
        results = check.compute()["results"]
        for state in ("registered","reserved","intent","started","unverified"):
            from unittest.mock import patch
            inputs = check.get("carry")
            inputs["same"]["prior_exec"]=state
            with patch.object(check,"get",return_value=inputs):
                record = check.carry(plans,results)["same"]
            self.assertFalse(record["continue"] or record["inherited"])
        self.assertTrue(check.carry(plans,results)["stricter"]["continue"])

    def test_writer_generation(self):
        p = check.get("probe/same")
        current = dict(p["samples"][2]["workspace"])
        self.assertTrue(timeline.can_write(p["writer"],current))
        current["generation"]+=1
        self.assertFalse(timeline.can_write(p["writer"],current))
        self.assertTrue(timeline.can_write(dict(current),current))
        self.assertFalse(timeline.can_write(dict(current,workspace_id="wrong"),current))
        self.assertEqual(timeline.recovery(p,"same")["applied"],p["buffered"][:1])
        self.reject("writer.generation",2,"writer","probe/same.json")
        self.invoke()

    def test_morning_scope(self):
        with edited(self.root,"pending",{"reads.0.at":"2026-12-25T00:00:00Z"}) as p:
            result = timeline.pending(p)
            self.assertNotIn("q00",result["old"])
            self.projected("pending",result)
        for name in ("morning","pending"):
            for k,v in (("authorizations",["unauthorized"]),("decisions",["adopt"]),("mainline_version",2)):
                self.reject("after."+k,v,name,name+".json")
        self.invoke()

    def test_calendar_conservative(self):
        f = self.root/"calendar.ics"
        old = f.read_bytes()
        p = check.get("plans/calendar")
        def project():
            return timeline.calendar(self.root,p,check.schedule(p))
        base = project()
        for token,value,uid in [(b"FREQ=MONTHLY",b"FREQ=WEEKLY;BYDAY=BAD","monthly"),
                                (b"FREQ=MONTHLY",b"FREQ=DAILY;COUNT=BAD","monthly"),
                                (b"FREQ=MONTHLY",b"FREQ=WEEKLY;UNTIL=BAD","monthly"),
                                (b"DTEND;TZID=Asia/Tokyo",b"DTEND;TZID=No/Zone","cross"),
                                (b"DTSTART;TZID=Asia/Tokyo",b"DTSTART;TZID=No/Zone","cross"),
                                (b"DTSTART:20261222T110000Z",b"DTSTART:bad","monthly")]:
            with self.subTest(value=value):
                try:
                    f.write_bytes(old.replace(token,value))
                    obj = project()
                    self.assertIn(uid,obj["unparsed"])
                    if value.endswith(b"BAD"):
                        self.assertEqual(obj,base)
                        self.assertFalse(any(a<"2026-12-22T12:00:00Z" and b>"2026-12-22T11:00:00Z" for a,b in obj["slots"]))
                    elif value.endswith(b"bad"):
                        self.assertEqual(obj["slots"],p["discussion_slots"])
                    else:
                        self.assertFalse(any(a.startswith("2026-12-22") for a,b in obj["slots"]))
                    self.projected("calendar",obj)
                finally:
                    f.write_bytes(old)
        with edited(self.root,"plans/calendar",{"items.0.think_now":False}) as p:
            obj = project()
            self.assertIsNone(obj["think_now"])
            self.assertEqual(obj["slots"],base["slots"])
            self.assertEqual(obj["wait"],"2026-12-22T12:00:00Z")
            self.assertEqual(obj["waiting"],dict(wait="2026-12-22T12:00:00Z",think="2026-12-22T10:00:00Z"))
            self.projected("calendar",obj)
        self.invoke()

    def test_grant_controls(self):
        g = check.get("grants")
        p = check.get("plans/t09")
        trials = g["trials"]
        for k,condition in dict(ordinary_to_night="night",night_to_day="night",request_run="action",
                                expired="window",wrong_batch="version",out_of_scope="unit",
                                egress="egress",ordinary_outside="night").items():
            with self.subTest(case=k):
                t = trials[k]
                self.assertEqual(check.failures(p,g,t),[condition])
                # Only the offending predicate changes, including the ordinary grant control.
                field = {"window":"at","version":"night"}.get(condition,condition)
                val = None if t["grant"]=="ordinary" else trials["in_scope"][field]
                repaired = dict(t,**{field:val})
                self.assertEqual(check.failures(p,g,repaired),[])
                with edited(self.root,"grants",{"trials."+k:repaired}):
                    self.invoke(error=k)
                with edited(self.root,"grants",{"trials."+k:dict(repaired,device="other")}):
                    self.invoke(error=k)
        self.invoke()

    def test_activity_and_history(self):
        r = check.get("replay")
        base = timeline.replay(r,check.ROOT/"study")
        r["activity"][0]["payload"]["text"]+="!"
        r["activity"].append(dict(r["activity"][1],id="view-again",record_at="2026-12-21T21:11:00Z"))
        after = timeline.replay(r,check.ROOT/"study")
        self.assertNotEqual(base["draft"],after["draft"])
        for k in ("trees","sequence","unseen","unread","times"):
            self.assertEqual(after[k],base[k])
        self.assertNotIn("update",after["expanded"]["B"])
        self.assertIn("update",after["trees"][4]["B"])
        self.assertEqual(after["expanded"]["B"],base["pause"]["B"])
        self.assertNotEqual(after["expanded"]["A"],base["pause"]["A"])
        self.reject("nodes.A.branch","review","replay","replay.json")
        self.reject("sources.7.payload.run_sha256",...,"run_sha256","replay.json")
        self.reject("sources.1.payload.run_sha256","$base_sha","run_sha256","replay.json")
        self.reject("fork.local_cursor",7,"fork.local_cursor","replay.json")
        self.reject("fork.node.run","$other","replay","replay.json")
        self.invoke()
