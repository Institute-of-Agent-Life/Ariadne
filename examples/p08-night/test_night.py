"""Synthetic P08 regression cases. Only mutate disposable copies."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def load(path):
    return json.loads(path.read_bytes())


def save(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False))


def copy(target):
    shutil.copytree(ROOT, target, ignore=shutil.ignore_patterns(".*", "__pycache__"),
                    copy_function=shutil.copyfile)


def hashes(root):
    return {f.relative_to(root): hashlib.sha256(f.read_bytes()).hexdigest()
            for f in root.rglob("*") if f.is_file() and not f.name.startswith(".")}


from test_revision import Revision, edited


class Night(Revision, unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root = Path(tmp.name)/"night"
        copy(cls.root)

    def setUp(self):
        start = time.monotonic()
        self.addCleanup(lambda: print(f"{self._testMethodName} {time.monotonic()-start:.3f}s"))

    def invoke(self, script="check.py", *args, error=None):
        p = subprocess.run([sys.executable, "-I", self.root/script, *args],
                           capture_output=True, text=True, timeout=45)
        log = p.stdout + p.stderr
        if error is None:
            self.assertEqual(p.returncode, 0, log)
            self.assertIn("PASS", log)
        else:
            self.assertNotEqual(p.returncode, 0, log)
            self.assertIn("FAIL", log)
            self.assertIn(error, log)

    def reject(self, path, value, error, file="expected.json", script="check.py"):
        with self.subTest(path=path, file=file, error=error):
            f = self.root/file
            raw = f.read_bytes()
            obj = load(f)
            row = obj
            for field in path.split(".")[:-1]:
                row = row[int(field) if isinstance(row, list) else field]
            key = path.split(".")[-1]
            key = int(key) if isinstance(row, list) else key
            try:
                if value is ...:
                    del row[key]
                else:
                    self.assertNotEqual((type(value), value), (type(row[key]), row[key]))
                    row[key] = value
                save(f, obj)
                self.invoke(script, error=error)
            finally:
                f.write_bytes(raw)

    def cases(self, *rows):
        for path, value in rows:
            self.reject(path, value, path)
        self.invoke()

    def test_baseline_bindings(self):
        import verify
        with tempfile.TemporaryDirectory() as tmp:
            import compare
            bindings = verify.exercise(Path(tmp))
            actual = load(Path(tmp)/"bound/plans/claims.json")
            self.assertEqual(compare.project({"projection":actual},bindings),load(self.root/"plans/claims.json"))
            replay = load(Path(tmp)/"bound/replay.json")
            self.assertEqual(compare.project({"projection":replay},bindings),load(self.root/"replay.json"))
            for name,node in replay["nodes"].items():
                run = Path(tmp)/"runs"/node["run"]
                for source in replay["sources"]:
                    payload = source["payload"]
                    if source["node"]==name and "run_sha256" in payload:
                        self.assertEqual(payload["run_sha256"],verify.digest(run/"run.json"))
            # P01 must reject a corrupted input declaration.
            source = self.root/"study/s017.manifest.json"
            raw_manifest = source.read_bytes()
            try:
                obj = load(source)
                entry = obj["files"][0]
                entry["sha256"]=obj["reference"]["file_sha256"][entry["path"]]="0"*64
                save(source,obj)
                runs = Path(tmp)/"invalid"
                proc = subprocess.run([verify.CLI,"baseline","run","-manifest",source,"-runs",runs],
                                      text=True,capture_output=True,timeout=90)
                self.assertEqual(proc.returncode,2,proc.stderr)
                archive, = runs.glob("*/run.json")
                refused = load(archive)
                self.assertEqual(refused["status"],"refused")
                self.assertEqual(refused["refusal"]["kind"],"hash_mismatch")
                self.assertEqual(refused["refusal"]["paths"],[entry["path"]])
                print("baseline tamper",proc.returncode,refused["status"],refused["refusal"]["kind"])
            finally:
                source.write_bytes(raw_manifest)
            run = Path(tmp)/"runs"/bindings["$base"]
            # A reason field is not part of the coefficient comparison.
            f = run/"outputs/out/membership.csv"
            raw = f.read_bytes()
            def check_files():
                verify.artifacts(run,verify.Data(verify.ROOT),verify.flags_of(load(run/"manifest.json")),"x")
            try:
                f.write_bytes(raw.replace(b"duplicate_text",b"kept",1))
                with self.assertRaisesRegex(ValueError,"membership reason"):
                    check_files()
            finally:
                f.write_bytes(raw)
            check_files()

    def test_census(self):
        from test_census import census
        census(self)

    def test_regenerate(self):
        with tempfile.TemporaryDirectory() as tmp:
            clean = Path(tmp)/"copy"
            copy(clean)
            before = hashes(clean)
            for _ in range(2):
                subprocess.run([sys.executable, "-I", clean/"generate.py"], check=True)
                self.assertEqual(hashes(clean), before)
        self.invoke()

    def test_study_values(self):
        self.cases(("study.$base.n",94),("study.$other.estimate",0.2))
        f = self.root/"study/data/panel.csv"
        data = f.read_bytes()
        import csv
        with f.open() as src:
            rows = list(csv.DictReader(src))
        rows[0]["y"] = str(float(rows[0]["y"])+2)
        try:
            with f.open("w",newline="") as out:
                writer = csv.DictWriter(out,fieldnames=list(rows[0]))
                writer.writeheader()
                writer.writerows(rows)
            from contextlib import ExitStack
            with ExitStack() as stack:
                for spec in ("s001","s017"):
                    name = "study/"+spec+".manifest"
                    m = load(self.root/(name+".json"))
                    checksum = hashlib.sha256(f.read_bytes()).hexdigest()
                    for entry in m["files"]:
                        if entry["path"]=="data/panel.csv":
                            entry["sha256"]=checksum
                    m["reference"]["file_sha256"]["data/panel.csv"]=checksum
                    stack.enter_context(edited(self.root,name,{"files":m["files"],"reference":m["reference"]}))
                self.invoke(error="study.$base.estimate")
        finally:
            f.write_bytes(data)
        self.invoke()

    def test_t09(self):
        self.cases(("results.t09.i1.status","no_hit"), ("results.t09.i2.status","no_hit"),
                   ("results.t09.i3.status","failed"), ("conflict.choice","B"),
                   ("conflict.alternative","active"), ("conflict.B.late.meeting",0))
        with edited(self.root,"plans/alternative",{"items.1.precision.threshold":"1"}):
            self.reject("items.1.precision.threshold","1","results.t09.i2","plans/t09.json")

    def test_v284(self):
        for item in ("hit","clear","partial","fail","queued"):
            self.reject("results.v284."+item+".status","blocked","results.v284."+item)
        self.reject("items.0.kind","explore","v284","plans/v284.json")
        self.invoke()

    def test_claims_and_reads(self):
        self.cases(("results.claims.empty.status","no_hit"), ("results.claims.unread.status","evidence"),
                   ("results.claims.outside.status","evidence"), ("results.claims.half.status","no_hit"),
                   ("results.claims.words.status","evidence"), ("results.claims.omit.unreported_hits",[]),
                   ("results.claims.false.false_claims",[]), ("results.claims.silent.flags",[]))
        self.reject("turns.0.response.tool_calls",[],"results.v284.clear","model/v284/clear.json")

    def test_summary_and_thirty(self):
        self.cases(("morning.all_failed",False), ("morning.summary_column","evidence"),
                   ("results.thirty.search.reads",[]), ("results.thirty.search.calls",29),
                   ("morning.hits",30))

    def test_grants(self):
        self.cases(("isolation.ordinary_to_night","allowed"), ("isolation.night_to_day","allowed"),
                   ("isolation.request_run","allowed"), ("isolation.pending",1),
                   ("isolation.in_scope","night_forbidden"), ("isolation.expired","allowed"),
                   ("isolation.wrong_batch","allowed"))

    def test_carry(self):
        self.cases(("carry.changed.inherited",True), ("carry.same.inherited",False),
                   ("carry.stricter.continue",False), ("carry.unverified.reason","completed"))

    def test_dependency(self):
        self.cases(("schedule.priority.order.0","meeting"), ("schedule.cycle.rejected",False),
                   ("schedule.abcd.order.0","A"), ("schedule.abcd.latest.A.hard",68),
                   ("schedule.abcd.latest.D.all",5), ("schedule.priority.reason.pre.rule",3))
        self.reject("items.0.depends_on",["B"],"abcd","plans/abcd.json")

    def test_reserve_and_stops(self):
        self.cases(("schedule.reserve.order.0","ordinary"), ("schedule.reserve.reserved",[]),
                   ("schedule.reserve.stops.0.reason","window_end"),
                   ("schedule.reserve.stops.0.pending",[]), ("schedule.reserve.spent",0))

    def test_host(self):
        self.cases(("tracks.sleep.sleep_minutes",60), ("tracks.sleep.offset_ms",0),
                   ("tracks.sleep.reboot_dispatch",True), ("tracks.sleep.missed",[]),
                   ("tracks.sleep.pause_reasons",[]), ("tracks.sleep.late.0.status","on_time"),
                   ("tracks.active.cap",3), ("interruptions.sleep.status","no_hit"))
        self.reject("receipts.0.wall","2026-12-21T22:00:00Z","receipt","probe/sleep.json")

    def test_network_volume(self):
        self.cases(("tracks.link.network_minutes",0), ("tracks.link.lost",False),
                   ("tracks.link.remount","unchanged"), ("tracks.same.reopen",False),
                   ("tracks.same.generation",1), ("tracks.moved.reopen",True),
                   ("tracks.same.applied",[]))
        self.reject("samples.2.workspace.workspace_id","other","tracks.same","probe/same.json")

    def test_shutdown_period(self):
        self.cases(("tracks.down.minutes",0), ("interruptions.down.status","no_hit"),
                   ("tracks.period.daily.2026-12-21",0), ("tracks.period.none.total",0),
                   ("tracks.period.daily.2026-12-22",100))

    def test_replay(self):
        self.cases(("replay.pause.B.version",2), ("replay.expanded.B.version",2),
                   ("replay.expanded.A.version",1), ("replay.late.node","A"),
                   ("replay.before.decision","withdrawn"), ("replay.after.decision","active"),
                   ("replay.recovery","B"), ("replay.resume",0), ("replay.skip_reads",1),
                   ("replay.fork.basis","latest"), ("replay.sequence",[]), ("replay.trees.0",{}))

    def test_pending(self):
        self.cases(("pending.count",79), ("pending.groups",[]), ("pending.old",[]),
                   ("pending.summary",[]), ("pending.approved",80), ("pending.first","last"),
                   ("pending.order",[]), ("pending.validation.evidence","evidence"))
        self.reject("items.0.rule","extra","pending.groups","pending.json")

    def test_calendar(self):
        self.cases(("calendar.unparsed",[]), ("calendar.slots",[]), ("calendar.after_revoke","free"),
                   ("calendar.wait",None))
        f = self.root/"calendar.ics"
        orig = f.read_bytes()
        for uid in ("cross","day","clear","weekly","open","monthly"):
            with self.subTest(uid=uid):
                try:
                    token = b"UID:"+uid.encode()+b"\r\n"
                    self.assertIn(token,orig)
                    f.write_bytes(orig.replace(token,token+b"TRANSP:TRANSPARENT\r\n")
                                  if uid!="clear" else orig.replace(token+b"TRANSP:TRANSPARENT\r\n",token))
                    self.invoke(error="calendar")
                finally:
                    f.write_bytes(orig)
        self.invoke()

    def test_script_evidence(self):
        # Change just the evidence or instruction, never the outer digest.
        for file,field,new,reason in [
            ("model/t09/i1","turns.3.response.tool_calls.0.arguments.claims",[],"results.t09.i1.unreported_hits"),
            ("drivers/t09","actions.i3.volume_uuid","other","results.t09.i3"),
            ("drivers/v284","actions.queued.start","2026-12-21T22:19:00Z","results.v284.queued"),
            ("drivers/v284","actions.fail.tool_error","","results.v284.fail"),
            ("model/claims/unread","turns.1.response.tool_calls.0.arguments.claims.0.check","none","unread"),
            ("model/claims/outside","turns.1.response.tool_calls.0.arguments.claims.0.unit.run_sha256","wrong","run binding"),
            ("model/claims/half","turns.0.response.tool_calls.0.arguments.unit.selection",None,"night_forbidden"),
            ("model/claims/words","turns.0.response.tool_calls.0.arguments.speculation",[],"results.claims.words"),
            ("model/claims/empty","turns.0.response.tool_calls",[],"results.claims.empty"),
            ("model/thirty/search","turns.3",...,"results.thirty.search.turns.3"),
            ("drivers/failed","actions.b.tool_error","","results.failed.b"),
            ("plans/changed","items.0.goal","合成核對 i1","carry.changed"),
            ("plans/same","items.0.goal","其他目標","carry.same"),
            ("plans/stricter","items.0.exit.0.count",1,"carry.stricter"),
            ("carry","unverified.prior_exec","exited","carry.unverified"),
            ("grants","trials.ordinary_to_night.night",None,"isolation.ordinary_to_night"),
            ("grants","trials.night_to_day.night",load(self.root/"grants.json")["confirmed"],"isolation.night_to_day"),
            ("grants","trials.request_run.action","model_call","isolation.request_run")]:
            self.reject(field,new,reason,file+".json")
        self.invoke()

    def test_probe_inputs(self):
        for file,field,new,reason in [
            ("sleep","pause.at","2026-12-21T22:59:00Z","tracks.sleep"),
            ("sleep","deadlines.0.at","2026-12-21T23:00:00Z","tracks.sleep"),
            ("sleep","samples.5.boot_session","a","tracks.sleep"),
            ("sleep","request.exec","exited","tracks.sleep"),
            ("active","samples.1.idle_seconds",60,"tracks.active"),
            ("link","samples.2.network",True,"tracks.link"),
            ("link","samples.3.volumes",{"/external":"data-vol"},"tracks.link.remount"),
            ("moved","samples.2.workspace.path","/work","tracks.moved"),
            ("down","core_runs.0.last_heartbeat","2026-12-21T22:39:00Z","tracks.down"),
            ("night","core_runs.1.start","2026-12-22T06:00:00Z","tracks.night"),
            ("asleep","samples.1.sleep_wake.sleep","2026-12-21T22:01:00Z","interruptions.sleep"),
            ("period","periods.1.at","00:01","tracks.period")]:
            self.reject(field,new,reason,"probe/"+file+".json")
        self.invoke()

    def test_result_schedules(self):
        for key in ("t09","v284","claims","failed","thirty"):
            self.reject(f"schedule.{key}.order.0","missing",f"schedule.{key}.order")
        self.reject("actions.i3.start","2026-12-21T22:01:00Z","results.t09.i3.start","drivers/t09.json")
        self.reject("actions.clear.returns.0.sent","2026-12-21T22:01:00Z","response","drivers/v284.json")
        self.reject("items.4.on_dependency_failure","block","results.v284.queued","plans/v284.json")
        self.invoke()

    def test_schedule_inputs(self):
        for name,path,value,why in [
            ("plans/abcd","deadlines.2.at","2026-12-21T22:30:00Z","schedule.abcd"),
            ("plans/priority","items.1.depends_on",[],"schedule.priority"),
            ("plans/cycle","items.1.depends_on",[],"schedule.cycle"),
            ("plans/reserve","items.2.reserve",False,"schedule.reserve"),
            ("plans/reserve","budget.max_micros",12,"schedule.reserve"),
            ("conflict","choice","B","conflict"),
            ("plans/alternative","items.3.budget.max_minutes",2,"conflict")]:
            self.reject(path,value,why,name+".json")
        self.invoke()

    def test_history_inputs(self):
        for field,new,why in [
            ("activity.0.payload.text","其他稿","draft"),
            ("sources.4.record_at","2026-12-22T03:01:00Z","replay"),
            ("sources.5.payload.takeover","2026-12-22T04:00:00Z","takeover"),
            ("sources.6.payload.target_decision","update","withdrawal"),
            ("sources.7.record_at","2026-12-22T05:01:00Z","replay"),
            ("leave.cutoff_seq",1,"unseen"),("actions.1.cursor",5,"replay")]:
            self.reject(field,new,why,"replay.json")
        self.reject("reads.0",...,"pending.old","pending.json")
        self.reject("items.3.remaining",True,"pending.summary","pending.json")
        self.reject("items.7.shake_core",0,"pending.first","pending.json")
        self.reject("grant.revoked",True,"calendar","calendar.json")
        self.reject("file.volume_uuid","other","calendar","calendar.json")
        self.invoke()

    def test_calendar_plan(self):
        self.reject("items.0.budget.max_minutes",240,"calendar","plans/calendar.json")
        self.reject("items.1.think_now",True,"calendar","plans/calendar.json")
        self.reject("calendar","other","calendar","plans/calendar.json")
        self.invoke()

    def test_clock_alignment(self):
        self.reject("samples.3.wall","2026-12-22T01:30:00Z","tracks.sleep","probe/sleep.json")
        self.reject("samples.3.sleep_wake.sleep_ms",3600000,"tracks.sleep","probe/sleep.json")
        self.reject("samples.1.volumes",{"/external":"data-vol"},"results.t09.i3.intervals","probe/link.json")
        self.reject("samples.2.workspace.volume_uuid","not-work","tracks.same","probe/same.json")
        self.reject("samples.4.mono_ms",100,"mono_ms","probe/sleep.json")
        self.invoke()

    def test_types_and_causality(self):
        for bad in (True,1.0):
            self.reject("version",bad,"version","plans/t09.json")
            self.reject("results.t09.i1.calls",bad,"results.t09.i1.calls")
        self.reject("window.start","2026-12-21T99:00:00Z","UTC","plans/t09.json")
        self.reject("window.start","2026-12-21T22:00:00+00:00","UTC","plans/t09.json")
        self.invoke()

    def test_reports_and_notifications(self):
        self.cases(("results.t09.i1.prepared",[]),
                   ("results.t09.i3.intervals",[]),
                   ("results.thirty.search.attempt_hits.0",True),
                   ("notifications.t09.i1.kind","progress"),
                   ("notifications.failed.a.kind","important"),
                   ("notifications.failed.b.kind","progress"),
                   ("notifications.conflict.state","delivered"),
                   ("notifications.conflict.kind","important"))
        self.reject("conflict.ack.version",2,"notifications.conflict","notifications.json")
        self.reject("conflict.ack.at","2026-12-21T21:00:00Z","ack","notifications.json")
        self.reject("conflict.reason","missing","decision","notifications.json")
        self.reject("actions.a.found","", "notifications.failed.a","drivers/failed.json")
        self.invoke()

    def test_replay_and_calendar_recovery(self):
        self.cases(("replay.fork.inputs",{}),("replay.late.at","2026-12-22T02:30:00Z"),
                   ("replay.unread",[]),("replay.decision_reason","後來才知"),
                   ("replay.trees.4.B.update","earlier"),("tracks.same.old_writer",True))
        self.reject("actions.0.from_seq",0,"replay","replay.json")
        self.reject("sources.4.payload.text","其他版本","replay.trees","replay.json")
        self.reject("actions.1.pos.viewport.zoom",4,"replay.position","replay.json")
        self.reject("file.birthtime","2026-12-21T19:00:00Z","calendar","calendar.json")
        self.invoke()

    def test_response_coverage(self):
        self.reject("actions.clear.without_response",["call-v284-clear-0"],"results.v284.clear","drivers/v284.json")
        self.reject("actions.clear.returns.0.at","2026-12-21T21:00:00Z","response","drivers/v284.json")
        self.reject("items.1.checks.0.field.field","absent","results.v284.clear","plans/v284.json")
        self.reject("items.1.precision.field.field","absent","results.v284.clear","plans/v284.json")
        self.invoke()

    def test_projection(self):
        # Hand-written examples only. No real core is invoked here.
        expected = self.root/"mini.json"
        save(expected, {"order":["D","A"],"checks":1})
        for obj, error in [
            ({"order":["D","A"],"checks":1},None),
            ({"order":["D","A"],"checks":1,"estimate":0},"estimate"),
            ({"order":["D"],"checks":1},"order"),
            ({"order":["A","D"],"checks":1},"order"),
            ({"order":["D","A"]},"checks"),
            ({"order":["D","A"],"checks":True},"checks")]:
            path = self.root/"output.json"
            save(path, {"projection":obj})
            self.invoke("compare.py","--input",path,"--expected",expected,error=error)
        self.invoke("compare.py","--core","stub",error="P08-C")

    def test_acceptance(self):
        check = "acceptance/check.py"
        ledger = "acceptance/p08.json"
        self.invoke(check)
        for path,value in [("T06",...),("T06.scope","deferred"),("T06.synthetic","fail"),
                           ("Q7273.synthetic","pending")]:
            self.reject("items."+path,value,path.split(".")[0],ledger,check)
        self.reject("final",True,"final",ledger,check)
        f = self.root/ledger
        initial = f.read_bytes()
        obj = load(f)
        obj["final"] = True
        for k,v in obj["items"].items():
            if v["scope"]!="deferred":
                self.assertEqual(v["synthetic"],"pending")
                v.update(synthetic="pass",evidence=["test_acceptance"])
        try:
            save(f,obj)
            self.invoke(check)
            for evidence in ([],["test_nonexistent_p08"]):
                self.reject("items.T06.evidence",evidence,"T06",ledger,check)
            for key in ("real-night","real-sleep-network-disk"):
                for field,value in [("synthetic","pending"),("real","pass"),("real","fail")]:
                    self.reject("items."+key+"."+field,value,key,ledger,check)
                proof = self.root/"test_night.py"
                altered = dict(obj["items"][key],real="pass",
                               real_evidence=[dict(path=proof.name,sha256=hashlib.sha256(proof.read_bytes()).hexdigest())])
                self.reject("items."+key,altered,key,ledger,check)
            self.invoke(check)
        finally:
            f.write_bytes(initial)


if __name__ == "__main__":
    unittest.main()
