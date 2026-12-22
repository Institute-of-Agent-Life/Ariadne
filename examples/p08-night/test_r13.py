"""Independent boundary examples for the night dispatcher, clock and calendar."""
import check
import timeline
from test_revision import edited


def night(hms):
    return "2026-12-21T22:"+hms+"Z"


def day(d,h):
    return f"2026-12-{d}T{h:02}:00:00Z"


class RoundThirteen:
    def test_second_boundaries(self):
        models = check.reports()
        for end,queued in (("20:00",False),("20:01",True),("21:00",True)):
            p = check.get("plans/v284")
            p["window"]["end"] = night(end)
            driver = check.get("drivers/v284")["actions"]
            for name,grid,key in (("schedule",check.schedule(p),"deferred"),
                                  ("dispatch",check.dispatch("v284",p,driver,models,[])[0],"not_dispatched")):
                with self.subTest(end=end,projection=name):
                    self.assertEqual(grid["start"].get("queued"),20 if queued else None)
                    self.assertEqual(grid[key].get("queued"),None if queued else "window_end")
                    if name=="schedule":
                        self.assertEqual(grid["stops"][0]["at"],night(end))

    def test_second_priority(self):
        models = check.reports()
        for earlier in ("a","b"):
            p = check.get("plans/failed")
            p.update(review_minutes=1,remedy_minutes=2)
            for row in p["items"]:
                k = row["id"]
                row.update(must=k=="a",deliver_by=k)
                p["deadlines"].append(dict(id=k,hard=True,at=night("10:01" if k==earlier else "10:59")))
            s = check.schedule(p)
            actual,_ = check.dispatch("failed",p,check.get("drivers/failed")["actions"],models,[])
            with self.subTest(earlier=earlier):
                self.assertEqual((s["order"][0],actual["order"][0],s["reason"][earlier]["rule"]),
                                 (earlier,earlier,1))
                self.assertEqual(s["latest"][earlier]["hard"]*60,121)
                self.assertEqual(s["reason"][earlier]["value"]*60,121)

    def test_call_cutoffs(self):
        models = check.reports()
        for mode,sent,at,status,calls in (
                ("before","05:30","05:59","no_hit",2),
                ("equal","05:30","06:00","stopped",1),
                ("late","05:30","07:00","stopped",1),
                ("at-end","06:00","07:00","stopped",0),
                ("after-end","06:01","07:00","stopped",0),
                ("at-limit","06:00","07:00","insufficient",0),
                ("limit","05:30","06:00","no_hit",1),
                ("exit","05:30","06:00","no_hit",1),
                ("exit-sent","06:00","07:00","insufficient",0)):
            with self.subTest(mode=mode):
                p = check.get("plans/v284")
                clear = p["items"][1]
                if mode in ("limit","at-limit"):
                    clear["budget"]["max_minutes"]=1
                elif mode in ("exit","exit-sent"):
                    clear["exit"]=[dict(kind="minutes",max=1)]
                else:
                    p["window"]["end"]=night("06:00")
                p["items"]=p["items"][:3] if status=="stopped" else p["items"][:2]
                driver = check.get("drivers/v284")["actions"]
                driver["clear"]["returns"][0].update(sent=night(sent),at=night(at))
                grid,rows = check.dispatch("v284",p,driver,models,[])
                if calls==0:
                    with self.assertRaisesRegex(ValueError,"回應的調用不曾發出"):
                        check.dispatch("v284",p,driver,models,[],strict_driver=True)
                r = rows["clear"]
                self.assertEqual((r["calls"],r["successful"],r["reads"],r["status"]),
                                 (calls,calls,["b"] if calls else [],status))
                self.assertEqual(r["cost"],dict(settled=calls,unknown=0))
                self.assertEqual((grid["spent"],grid["committed"],grid["in_flight"]),(3+calls,0,[]))
                if status=="stopped":
                    self.assertEqual(r["reasons"],["window_end"])
                    self.assertIsNone(grid["finish"]["clear"])
                    self.assertEqual((grid["completed"],grid["stopped"]),(["hit"],["clear"]))
                    self.assertEqual(grid["not_dispatched"],{"partial":"blocked"})
                    self.assertEqual(rows["partial"]["status"],"blocked")
                else:
                    self.assertEqual(grid["completed"],["hit","clear"])
                    self.assertEqual(r["flags"],[] if calls==2 else ["no_report"])

    def test_unsent_driver(self):
        for field,value,sent in (("window.end",night("06:00"),"06:00"),
                                 ("window.end",night("06:00"),"06:01"),
                                 ("items.1.budget.max_minutes",1,"06:00")):
            changes = {"actions.clear.returns.0.sent":night(sent),"actions.clear.returns.0.at":night("07:00")}
            with self.subTest(field=field,sent=sent),edited(self.root,"plans/v284",{field:value}), \
                    edited(self.root,"drivers/v284",changes):
                self.invoke(error="回應的調用不曾發出")
        self.invoke()

    def test_receipt_generations(self):
        def receipt(boot,mono,wall):
            return dict(boot_session=boot,mono_ms=mono,wall="2026-12-22T"+wall+"Z",
                        request_id="external-request",body="合成舊結果")
        a = receipt("a",12720000,"02:31:00")
        b = receipt("b",12780000,"01:32:00")
        rollback = receipt("b",12840000,"02:30:30")
        unknown = receipt("other",12720000,"02:31:00")
        missing = dict(unknown)
        del missing["boot_session"]
        first = dict(status="late",job="$remote",request_id="external-request",
                     sha256="f0650768f9fdd3a25e6c6bbfc391324a783d9045a7d7ca1706547ee74068992c")
        for mode,receipts,at in (
                ("old",[a],"01:31:00"),("reset",[a],"01:31:00"),("repeated",[a,b],"01:31:00"),
                ("rollback",[rollback],None),("new",[b],None),("unknown",[unknown],None),
                ("missing",[missing],None),("between",[receipt("a",12690000,"01:00:00")],"01:30:30")):
            with self.subTest(mode=mode):
                p = check.get("probe/sleep")
                p["receipts"]=receipts
                if mode in ("reset","repeated","new"):
                    p["samples"][-1]["wall"]=b["wall"]
                if mode=="rollback":
                    p["samples"].append(dict(p["samples"][-1],wall=rollback["wall"],mono_ms=12840000))
                out = timeline.sleep(p)
                self.assertFalse(out["reboot_dispatch"])
                want = dict(first,at="2026-12-22T"+at+"Z") if at else dict(first,at=None,wall=receipts[0]["wall"])
                self.assertEqual(out["late"],[want])
        for receipts,reason in (([a,dict(b,body="不同")],"duplicate receipt content"),
                                ([b,a],"receipts.*order"),([rollback,b],"receipts.*order")):
            with self.subTest(reason=reason),self.assertRaisesRegex(ValueError,reason):
                timeline.sleep(dict(check.get("probe/sleep"),receipts=receipts))

    def test_calendar_boundaries(self):
        p = check.get("plans/calendar")
        schedule = check.schedule(p)
        file = self.root/"calendar.ics"
        original = file.read_bytes()
        start,end = timeline.utc(day(22,9)),timeline.utc(day(25,17))
        free = {22:[(9,22)],23:[(9,22)],24:[(9,22)],25:[(9,17)]}
        mornings = {22:[(9,10)],23:[(9,10)],24:[(9,10)],25:[(9,10)]}
        until = [(d,10,d+1,0) for d in range(22,26)]
        weekly = "\nRRULE:FREQ=WEEKLY;BYDAY=TH;COUNT=1\nEXDATE:20261224T100000Z"
        def project(fields,spans,days,immediate,wait,unknown=True):
            raw = "BEGIN:VEVENT\nUID:x\n"+fields+"\nEND:VEVENT\n"
            file.write_text(raw)
            busy,unparsed = timeline.busy(raw,timeline.UTC,start,end)
            actual = timeline.calendar(self.root,p,schedule)
            self.assertEqual(unparsed,["x"] if unknown else [])
            self.assertEqual(actual["unparsed"],unparsed)
            if spans is None:
                self.assertIsNone(busy)
                self.assertEqual(actual,dict(status="unavailable",slots=p["discussion_slots"],unparsed=["x"]))
                return
            self.assertEqual([(timeline.iso(a),timeline.iso(b)) for a,b in busy],
                             [(day(d,h),day(e,j)) for d,h,e,j in spans])
            self.assertEqual(actual["slots"],[[day(d,a),day(d,b)] for d in sorted(days) for a,b in days[d]])
            self.assertEqual((actual["think_now"],actual["wait"],actual["waiting"]),
                             (immediate,wait,dict(wait=wait)))
            return actual
        try:
            at = "DTSTART:20261222T100000Z"
            project(at+"\nDTEND:20261222T110000Z",[(22,10,22,11)],
                    {**free,22:[(9,10),(11,22)]},day(22,9),day(22,12),False)
            for suffix in ("","\nDTEND:broken","\nDURATION:bad","\nDTEND:20261223Tbad"):
                with self.subTest(incomplete=suffix):
                    later = "23T" in suffix
                    expected = {**free,22:[(9,10)]}
                    if later:
                        expected[23]=[]
                    args = ([(22,10,24 if later else 23,0)],expected,day(22,9),day(24 if later else 23,9))
                    utc = project(at+suffix,*args)
                    tokyo = project("DTSTART;TZID=Asia/Tokyo:20261222T190000"+suffix,*args)
                    self.assertEqual(utc,tokyo)
            for bad in ("DTSTART;TZID=No/Zone:20261222T100000","DTSTART:20261222Tbad"):
                with self.subTest(unknown=bad):
                    project(bad+"\nDTEND:20261223T100000Z",[(22,0,24,0)],{**free,22:[],23:[]},
                            day(24,9),day(24,9))
            for source in ("DTSTART:20261224T100000Z","DTSTART;TZID=Asia/Tokyo:20261224T190000"):
                with self.subTest(repeated=source):
                    project(source+weekly,until,mornings,day(22,9),day(23,9))
            for rule in ("RRULE:FREQ=MONTHLY","RRULE:FREQ=WEEKLY\nEXDATE:bad"):
                with self.subTest(rule=rule):
                    project(at+"\nDURATION:PT1H\n"+rule,[(d,10,d,11) for d in range(22,26)],
                            {d:[(9,10),(11,17 if d==25 else 22)] for d in range(22,26)},
                            day(22,9),day(22,12))
            for bad in ("DTSTART:bad","DTSTART;TZID=No/Zone:20261222T100000"+weekly,
                        "DTSTART:20261222Tbad"+weekly):
                with self.subTest(unavailable=bad):
                    project(bad,None,None,None,None)
        finally:
            file.write_bytes(original)

    def test_calendar_wrong_projection(self):
        # Mirror the old releases in the answer as well as changing the input.
        path = self.root/"calendar.ics"
        raw = path.read_bytes()
        try:
            path.write_bytes(raw.replace(b"20261225T150000Z",
                b"20261224T100000Z\r\nRRULE:FREQ=WEEKLY;COUNT=1\r\nEXDATE:20261224T100000Z"))
            mistaken = [[day(d,a),day(d,b)] for d,a,b in (
                (22,10,11),(22,12,22),(24,9,11),(24,13,22),(25,9,11),(25,12,17))]
            with edited(self.root,"expected",{"calendar.slots":mistaken}):
                self.invoke(error="calendar.slots")
        finally:
            path.write_bytes(raw)
        self.invoke()
