"""Synthetic scenario invariants and independent controls for the generic folds."""
from datetime import timedelta
import subprocess
import sys

import check
import timeline
from test_revision import edited
from study import read


def cases(root):
    for key,value in (("ordinary_to_night.at","2026-12-22T07:10:00Z"),
                      ("ordinary_to_night.egress","excerpt"),("expired.at","2026-12-21T21:59:59Z")):
        yield "F1","grants",{"trials."+key:value}
    for key,v in (("returns",[]),("returns.0.outcome","failed"),("returns.0.sha256",...)):
        yield "F2","drivers/v284",{"actions.clear."+key:v}
    for cap in (9,12,13):
        yield "F2","plans/v284",{"budget.max_micros":cap}
    yield "F2","plans/claims",{"budget.max_micros":25,"concurrency.max":3}
    for v in ("2026-12-22T12:00:00Z","2026-12-21T22:20:30Z","2026-12-21T22:41:01Z"):
        yield "F2","drivers/t09",{"actions.i3.until":v}
    for k in ("micros","minutes","tool_calls"):
        yield "F3","plans/v284",{"items.0.exit.0":dict(kind=k,max=1,count=60)}
    args = "turns.{}.response.tool_calls.0.arguments."
    yield "F4","model/alternative/i1",{args.format(3)+"claims":[]}
    yield "F4","model/same/i1",{args.format(1)+"unit":check.get("plans/t09")["items"][0]["scope"]["units"][0]}
    claim = check.get("model/v284/hit")["turns"][-1]["response"]["tool_calls"][0]["arguments"]["claims"]
    yield "F4","model/v284/queued",{args.format(1)+"claims":claim}
    for name,key,v in (("stricter","exit",[dict(kind="tool_calls",max=60)]),
                       ("same","exit.0.max",1),("unverified","goal","changed")):
        yield "F4","plans/"+name,{"items.0."+key:v}
    yield "F5","plans/priority",{"items.1.shake_core":3,"items.1.value":4}
    yield "F5","plans/priority",{"items.2.must":True}
    for k,v in (("must",True),("depends_on",[]),("deliver_by",None)):
        yield "F5","plans/alternative",{"items.3."+k:v}
    yield "F5","conflict",{"choice":"A"}
    yield "F5","conflict",{"at":"2026-12-20T22:10:00Z"}
    for path in sorted((root/"probe").glob("[a-z]*.json")):
        name = "probe/"+path.stem
        for i,s in enumerate(read(path)["samples"]):
            prefix = f"samples.{i}."
            yield "F6",name,{prefix+"boot_session":"b" if s["boot_session"]=="a" else "a"}
            yield "F6",name,{prefix+"workspace":...}
            if s["workspace"] is None:
                yield "F6",name,{prefix+"workspace":{}}
            else:
                for k,v in dict(path="/other",generation=77,workspace_id="other",volume_uuid="other").items():
                    yield "F6",name,{prefix+"workspace."+k:v}
    yield "F6","probe/same",{"samples.2.mono_ms":1}
    yield "F6","probe/same",{"samples.2.wall":"2026-12-21T22:09:00Z"}
    yield "F6","probe/moved",{"samples.2.workspace.path":"/work","samples.2.workspace.workspace_id":"other"}
    yield "F6","probe/sleep",{"deadlines.0.hard":1}
    yield "F6","probe/same",{"buffered":[1,1]}
    for k,v in (("sources.3.node","B"),("actions.0",...),("actions.5",...),("actions.5.mode","then"),
                ("sources.7.deps",[]),("sources.5.deps",[]),("activity.1.id","edit"),
                ("fork.node.study.synthetic",1),("actions.1.pos.place.study.synthetic",1)):
        yield "F7","replay",{k:v}
    yield "F7","replay",{f"activity.{i}.record_at":f"2026-12-25T10:0{i}:00Z" for i in range(2)}
    yield "F8","pending",{"items.7.object.id":"absent","items.7.evidence.unit":"absent"}
    for i in (8,3,10):
        yield "F8","pending",{f"items.{i}.latest":"bad"}
    yield "F8","plans/v284",{"items.0.must":True}
    yield "F9","calendar",{"grant.plans":"prefix"+check.get("plans/calendar")["plan_id"]}
    for path in sorted((root/"plans").glob("[a-z]*.json")):
        name = "plans/"+path.stem
        for k,v in (("plan_id","np-fedcba9876543210"),("items.0.checks.0.id",""),("items.0.checks.0.id",None),
                    ("items.0.forbidden",["bogus"]),("items.0.depends_on",""),("discussion_slots",{}),
                    ("items.0.scope.units.0.selection","oops")):
            yield "F10",name,{k:v}
        if path.stem not in check.get("carry"):
            yield "F10",name,{"version":99}
    yield "F10","model/claims/empty",{args.format(0)+"claims":{}}
    for name,i in (("claims",3),("v284",2)):
        yield "F10","plans/"+name,{f"items.{i}.scope.units.1.selection":None}


class RoundEleven:
    def test_scenario_premises(self):
        for group,name,changes in cases(self.root):
            with self.subTest(group=group,name=name,changes=changes), edited(self.root,name,changes):
                proc = subprocess.run([sys.executable,"-I",self.root/"check.py"],capture_output=True,text=True)
                self.assertNotEqual(proc.returncode,0,proc.stdout)
                self.assertIn(name+".json",proc.stderr)
                # List length or a missing key can be reported on the parent container.
                self.assertTrue(any(path.split(".")[0] in proc.stderr for path in changes),proc.stderr)
                self.assertNotIn("Traceback",proc.stderr)
                self.assertIn("FAIL",proc.stderr)
        self.invoke()

    def test_trial_sides(self):
        g = check.get("grants")
        p = check.get("plans/t09")
        cases = {
            "ordinary_to_night":(["night"],[]), "ordinary_outside":(["night"],["unit"]),
            "night_to_day":(["night"],[]), "broad_control":([],["night","unit"]),
            "in_scope":([],["night","action"]), "request_run":(["action"],["night","action"]),
            "expired":(["window"],["night","action"]), "wrong_batch":(["version"],["night","version","action"]),
            "egress":(["egress"],["night","action"]), "out_of_scope":(["unit"],["night","action"])}
        result = check.isolation(p)
        self.assertEqual(set(cases),set(g["trials"]))
        for key,expected in cases.items():
            with self.subTest(trial=key):
                self.assertEqual((result["failed_conditions"][key],result["other_side"][key]),expected)
        self.assertEqual(result["pending"],0)

    def test_exit_shape(self):
        for kind in ("tool_calls","micros","minutes","verified_claims"):
            p = check.get("plans/v284")
            p["items"][0]["exit"]=[dict(kind=kind,max=1,count=60)]
            with self.subTest(kind=kind),self.assertRaisesRegex(ValueError,"exit."+kind):
                check.validate("v284",p)

    def test_cross_midnight(self):
        f = self.root/"calendar.ics"
        original = f.read_bytes()
        p = check.get("plans/calendar")
        with edited(self.root,"calendar",{"grant.plans":"all"}):
            self.assertEqual(timeline.calendar(self.root,p,check.schedule(p)),check.get("expected")["calendar"])
        with edited(self.root,"calendar",{"grant.plans":"prefix"+p["plan_id"]}):
            with self.assertRaisesRegex(ValueError,"grant.plans"):
                timeline.calendar(self.root,p,check.schedule(p))
        for old,new,uid in [(b"20261222T110000Z",b"20261221T230000Z","monthly"),
                            (b"TZID=Asia/Tokyo:20261222T180000",b"TZID=No/Zone:20261221T180000","cross")]:
            with self.subTest(uid=uid):
                try:
                    f.write_bytes(original.replace(old,new))
                    obj = timeline.calendar(self.root,p,check.schedule(p))
                    if uid=="monthly":
                        slots = [["2026-12-22T12:00:00Z","2026-12-22T22:00:00Z"],
                                 ["2026-12-24T13:00:00Z","2026-12-24T22:00:00Z"]]
                        self.assertEqual(obj["unparsed"],["monthly","open"])
                    else:
                        slots = [["2026-12-24T09:00:00Z","2026-12-24T11:00:00Z"],
                                 ["2026-12-24T13:00:00Z","2026-12-24T22:00:00Z"]]
                        self.assertEqual(obj["unparsed"],["cross","monthly","open"])
                        slots.append(["2026-12-25T09:00:00Z","2026-12-25T11:00:00Z"])
                    slots.append(["2026-12-25T12:00:00Z","2026-12-25T15:00:00Z"])
                    self.assertEqual(obj["slots"],slots)
                    self.assertEqual((obj["think_now"],obj["wait"],obj["waiting"]),
                                     (slots[0][0],slots[0][0],{"wait":slots[0][0]}))
                    self.projected("calendar",obj)
                finally:
                    f.write_bytes(original)

    def test_dispatch_and_budget(self):
        models = check.reports()
        def run(name,p,driver):
            return check.dispatch(name,p,driver,models,[])
        order = ["hit","clear","partial","fail"]
        p = check.get("plans/v284")
        for mode,cap,n,spent,reason in [
                ("success",1000,4,7,"window_end"),("missing",1000,4,7,"window_end"),
                ("pending",1000,2,3,"blocked"),("failed",1000,2,3,"blocked"),
                ("budget",9,0,0,"budget_exhausted"),("budget",12,1,3,"budget_exhausted"),
                ("budget",13,2,5,"budget_exhausted")]:
            with self.subTest(mode=mode,cap=cap):
                p["budget"]["max_micros"]=cap
                driver = check.get("drivers/v284")["actions"]
                responses = driver["clear"]["returns"]
                if mode=="missing":
                    del responses[0]["sha256"]
                if mode=="failed":
                    responses[0]["outcome"]="failed"
                if mode=="pending":
                    responses.clear()
                dispatch,results = run("v284",p,driver)
                keys = order+["queued"]
                blocked = dict.fromkeys(keys[n:],"blocked")
                blocked[keys[n]]=reason
                pending = mode=="pending"
                self.assertEqual(dispatch,dict(order=keys[:n],start={k:5*i for i,k in enumerate(keys[:n])},
                    finish={k:None if pending and k=="clear" else 5*i for i,k in enumerate(keys[:n],1)},
                    completed=keys[:n-int(pending)],in_flight=["clear"] if pending else [],
                    stopped=[],not_dispatched=blocked,committed=10 if pending else 0,spent=spent))
                if mode!="budget":
                    self.assertEqual(results["clear"]["status"],dict(success="no_hit",missing="insufficient",
                                                                    pending="running",failed="failed")[mode])
                    self.assertEqual(results["clear"]["reads"],["b"] if mode=="success" else [])
                self.assertEqual({k for k,r in results.items() if not r["dispatched"]},set(blocked))
                if cap==13:
                    self.assertEqual(check.schedule(p)["order"],["hit"])
        p = check.get("plans/claims")
        p["budget"]["max_micros"]=25
        p["concurrency"]["max"]=3
        keys = "empty false half omit outside silent unread words".split()
        starts = dict(zip(keys,[0,0,5,5,10,15,20,25]))
        self.assertEqual(run("claims",p,{})[0],dict(order=keys,start=starts,finish={k:t+5 for k,t in starts.items()},
                        completed=keys,in_flight=[],stopped=[],not_dispatched={},committed=0,spent=14))
        for kind in ("tool_calls","micros"):
            p = check.get("plans/v284")
            hit = p["items"][0]
            hit["exit"]=[dict(kind=kind,max=1)]
            result = run("v284",p,check.get("drivers/v284")["actions"])[1]["hit"]
            self.assertEqual((result["calls"],result["reads"],result["cost"]["settled"]),(1,["b"],1))

    def test_generic_priority(self):
        p = check.get("plans/failed")
        a,b = p["items"]
        b.update(shake_core=3,value=9)
        for inherited in (False,True):
            if inherited:
                p["items"].append(dict(a,id="z",value=0,must=False))
                a["depends_on"]=["z"]
            for must in (False,True):
                a["must"]=must
                s = check.schedule(p)
                first = ["z","a"] if inherited else ["a"]
                self.assertEqual(s["order"],first+["b"] if must else ["b"]+first)
                self.assertEqual(s["reason"][s["order"][0]]["rule"],2 if must else 3)
        p = check.get("plans/alternative")
        for value,k,rule in ((4,"lead",4),(1,"i2",5)):
            p["items"][-1]["value"]=value
            s = check.schedule(p)
            self.assertEqual((s["order"][1],s["reason"][k]["rule"]),(k,rule))

    def test_generic_bindings(self):
        p = check.get("plans/priority")
        p.update(plan_id="np-0123456789abcdef",version=99)
        p["items"][0]["checks"][0]["id"]="custom"
        check.validate("priority",p)
        with edited(self.root,"plans/same",{"version":8}):
            self.invoke()
        plans = {k:check.get("plans/"+k) for k in ("t09",*check.get("carry"))}
        results = check.compute()["results"]
        row = plans["same"]["items"][0]
        plans["same"]["items"].append(dict(row,id="prerequisite"))
        row["depends_on"]=["prerequisite"]
        self.assertEqual(check.carry(plans,results)["same"]["reason"],"dependency")
        row["depends_on"]=[]
        row["exit"]=[dict(kind="tool_calls",max=8)]
        self.assertTrue(check.carry(plans,results)["same"]["continue"])
        g = check.get("grants")
        g["ordinary"]["expires_at"]="2026-12-24T00:00:00Z"
        self.assertEqual(check.failures(plans["t09"],g,g["trials"]["broad_control"]),[])
        results["v284"]["hit"]["hits"]=[]
        results["v284"]["queued"]["dispatched"]=True
        m = check.morning(results)
        self.assertIsNone(m["first"])
        self.assertIsNone(m["secondary"])

    def test_reboot_receipts(self):
        for minute,second in ((31,31),(32,32),(33,34),(31,33)):
            with self.subTest(first=minute,duplicate=second):
                p = check.get("probe/sleep")
                for r,m in zip(p["receipts"],(minute,second)):
                    r.update(wall=f"2026-12-22T02:{m}:00Z",boot_session="a" if m<32 else "b",
                             mono_ms=12720000+(m-31)*60000)
                result = timeline.sleep(p)
                self.assertFalse(result["reboot_dispatch"])
                self.assertEqual(len(result["late"]),1)
                first = result["late"][0]
                self.assertEqual(first["status"],"late")
                self.assertEqual(first["at"],"2026-12-22T01:31:00Z" if minute<32 else None)
                if minute>=32:
                    self.assertEqual(first["wall"],p["receipts"][0]["wall"])
        s = check.get("probe/active")["samples"]
        s.append(dict(s[-1],wall="2026-12-22T06:37:00Z",mono_ms=s[-1]["mono_ms"]+60000))
        self.assertEqual(timeline.iso(list(timeline.effective(s))[-1][1]),s[-1]["wall"])

    def test_replay_views(self):
        views = {}
        r = timeline.replay(check.get("replay"),check.ROOT/"study",views)
        for mode,versions in dict(start=(1,None),pause=(1,1),expand=(2,1),then=(1,1),
                                  latest=(2,1),collapse=(1,1),resume=(1,1)).items():
            with self.subTest(mode=mode):
                self.assertEqual(tuple(views[mode].get(n,{}).get("version") for n in "AB"),versions)
        self.assertEqual(views["latest"],r["expanded"])
        self.assertEqual(views["resume"],r["pause"])
        self.assertEqual(r["resume"],5)

    def test_calendar_isolated(self):
        start = timeline.utc("2026-12-22T00:00:00Z")
        end = start+3*timeline.DAY
        def spans(text):
            intervals,unknown = timeline.busy(text,timeline.UTC,start,end)
            return [(int((max(start,a)-start)/timedelta(hours=1)),int((min(end,b)-start)/timedelta(hours=1)))
                    for a,b in intervals if b>start and a<end],unknown
        blocks = (self.root/"calendar.ics").read_text().split("BEGIN:VEVENT")[1:]
        events = {b.split("UID:")[1].splitlines()[0]:"BEGIN:VEVENT"+b for b in blocks}
        for key,before,after,normal,early in [
            ("cross","20261222T180000","20261221T180000",[(9,10)],[(0,10)]),
            ("day","20261223","20261221",[(24,48)],[(0,48)]),
            ("clear","20261222T100000","20261221T230000",[],[]),
            ("weekly","20261222T120000","20261215T120000",[(60,61)],[]),
            ("open","20261225","20261221",[],[]),
            ("monthly","20261222T110000","20261221T230000",[(11,12),(35,36),(59,60)],
             [(0,12),(23,36),(47,60),(71,72)])]:
            with self.subTest(event=key):
                raw = events[key]
                bad = [key] if key in ("monthly","open") else []
                self.assertEqual(spans(raw),(normal,bad))
                self.assertEqual(spans(raw.replace(before,after,1)),(early,bad))
        self.assertEqual(spans(events["open"].replace("20261225","20261222")),([(15,24)],["open"]))
        unknown = events["cross"].replace("Asia/Tokyo:20261222T180000","No/Zone:20261221T180000")
        self.assertEqual(spans(unknown),([(0,24)],["cross"]))
