"""Synthetic P11 failure, recovery and real CLI controls."""
import copy
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


class Fixture(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = shutil.copytree(ROOT, Path(folder.name)/"case",
                                    ignore=shutil.ignore_patterns("._*", "__pycache__"))

    def command(self, reason=None, script="check.py"):
        p = subprocess.run([sys.executable, "-I", self.root/script], text=True, capture_output=True)
        self.assertEqual(p.returncode, int(reason is not None), p.stdout+p.stderr)
        if reason:
            self.assertIn(reason, p.stderr)
            self.assertNotIn("Traceback", p.stderr)

    def change(self, file, key, value, reason=None):
        path = self.root/(file+".json")
        before = path.read_bytes()
        obj = json.loads(before)
        parts = key.split(".")
        cursor = obj
        for part in parts[:-1]:
            cursor = cursor[int(part) if isinstance(cursor, list) else part]
        leaf = int(parts[-1]) if isinstance(cursor, list) else parts[-1]
        self.assertNotEqual(cursor[leaf], value, key)
        cursor[leaf] = value
        try:
            path.write_text(json.dumps(obj, ensure_ascii=False))
            self.command(reason or key)
        finally:
            path.write_bytes(before)

    def reject(self, cases):
        self.command()
        for key, bad in cases.items():
            with self.subTest(key=key):
                self.change("expected", key, bad)
        self.command()

    def test_t02(self):
        self.reject({"t02.merge1.share":"3/7", "t02.keep1.share":"2/8",
                     "t02.merge2.share":"2/7", "t02.keep2.share":"1/8",
                     "t02.exclude1.share":"0/6","t02.exclude2.share":"1/6",
                     "t02.variant.unknown":[], "t02.keep2.gap":[],
                     "t02.offsetting":False, "t02.timeline.1":"persisting"})
        for label in ("undetermined", "negative"):
            self.change("labels","versions.1.r2",label,"r2")

    def test_t03(self):
        self.reject({"t03.paired.0":15, "t03.free.1":218, "t03.fixA.2":8, "t03.fixB.3":8})
        for basis in ("same_account","same_record","same_issue"):
            self.change("bounds","cases.3.constraints.0.basis",basis,"basis")

    def test_raw(self):
        self.reject({"raw.identifiers":["1"],"raw.ambiguous":[], "raw.partial.deleted":["001"],
                     "raw.coverage.cut":"complete","raw.coverage.fail":"complete",
                     "raw.segments":1,"raw.counts":[3,3,1],"raw.same_content":False,
                     "raw.temporary_count":1,"raw.replay_equal":False,"raw.missing":[],
                     "raw.old_share":"1/4","raw.new_missing.001":"unknown",
                     "raw.month_added":[], "raw.alignment":["equal"]})
        self.change("raw","batches.1.received_pages",[1,2],"received_pages")

    def test_window(self):
        self.reject({"windows.swapped":[],"windows.expansion":0,"windows.rolling.days":7,
                     "windows.calendar.start":"2025-05-02","windows.full.start":"2025-05-01",
                     "windows.dropped":[],"windows.post.y":10})
        self.change("windows","threshold.op",">","threshold")

    def test_v179_and_rules(self):
        self.reject({"rules.next_batch":["new"],"rules.locked_reason":"lost",
                     "rules.destinations.conflict":[],"rules.order.same":True,
                     "rules.order.first":2,"rules.script.same":True,"rules.script.changed":[],
                     "rules.after_withdraw":["yi"],"rules.corrected":[],"rules.branch.parent":2})
        self.change("rules","order",[1,0,2],"order")
        self.change("rules","actions.3","commit","actions")
        self.change("rules","accept.mode","rule","accept.mode")
        self.change("rules","corrections.jia","accept_correction","corrections")
        self.change("rules","version",2,"version")

    def test_audit(self):
        self.reject({"audit.large.2.n":20,"audit.large.3.drift":"0",
                     "audit.large.4.action":"lower","audit.small.2.action":"lower",
                     "audit.pending.state":"hold","audit.empty.state":"hold"})
        self.change("audit","large.1.judgments.0.outcome","error","outcome")
        self.change("audit","policy.max_error","0.15","max_error")

    def test_sample(self):
        self.reject({"sample.main.pi.a":"1/2","sample.main.estimate":"0",
                     "sample.zero.estimable":True,"sample.purpose.estimable":True,
                     "sample.main.both":[],"sample.excluded":[],"sample.zero.with_random":"0"})
        self.change("sample","public.0",{"items":["a"]},"public")
        self.change("sample","prior.0","a","prior")
        self.change("sample","accounts.a","i","accounts")

    def test_journal_and_v193(self):
        self.reject({"journal.conflict":[],"journal.used.correct":0,
                     "journal.conflicts":0,"journal.torn":0,"journal.persisted":0,
                     "journal.seen":[],"journal.remaining":0})
        self.change("journal","attempts.1.prev",1,"prev")
        self.change("journal","attempts.3.prev",2,"prev")
        self.change("journal","attempts.6.delivery","lost_ack","delivery")
        self.change("journal","attempts.8.request_id","new","request_id")
        self.change("journal","attempts.0.caller","bot","caller")
        self.change("journal","attempts.0.quote","錯","quote")

    def test_leak(self):
        self.reject({"leak.hits.rank.backfilled":[],"leak.hits.cycle.backfilled":[],
                     "leak.hits.words.target_in_text":[], "leak.removed":[],
                     "leak.hits.stable.backfilled":["rank"]})
        self.change("leak","history.cycle.1.value","A","cycle")

    def test_strict(self):
        import check
        for bad in ("nan","inf","1_1"," 2","1 ",".5","-2%"):
            with self.assertRaises(ValueError):
                check.number(bad, "test")
        for bad in (True,1.0):
            with self.assertRaises(ValueError):
                check.integer(bad,"test")
        for stamp in ("2025-02-29T00:00:00Z","2025-01-01T00:00:00+01:00"):
            with self.assertRaises(ValueError):
                check.utc(stamp,"test")
        for bad in (b"a,a\n1,2\n", b"a,b\n1\n", b"a,b\n1,2,3\n"):
            with self.assertRaises(ValueError):
                check.csv_rows(bad,"test")
        with self.assertRaises(ValueError):
            check.decode('{"a":1,"a":2}',"test")

    def test_other_inputs(self):
        import check
        from fractions import Fraction
        self.assertEqual(check.probability(4,10,2,20),Fraction(46,100))
        self.assertEqual(check.probability(0,8,0,30),0)
        self.assertEqual(check.probability(3,3,0,30),1)
        with self.assertRaises(ValueError):
            check.probability(True,3,0,30)
        self.assertEqual(check.coverage(4,[1,2,3,4],False,[]),"complete")
        self.assertEqual(check.coverage(4,[1,2,3],False,[]),"partial")
        self.assertEqual(check.norm("  Ａ３   Ｂ "), "a3 b")
        self.assertLess(check.upper(0,500),0.01)
        self.assertGreater(check.upper(1,3),0.5)
        self.assertFalse(check.complete_token("-10.5%","10"))
        self.assertTrue(check.complete_token("x=-10.5%","-10.5%"))

    def test_causality(self):
        import check
        data=check.documents(self.root)
        attempts=data["journal.json"]["attempts"]
        doc=data["journal.json"]
        events,results=check.simulate(attempts[:7],doc)
        self.assertEqual(results[-1]["outcome"],"torn")
        self.assertEqual(len(events),4)
        self.assertNotIn("v",check.fold(events,doc)[0]["1"])
        other=dict(attempts[1],definition=2,caller="B")
        events,_=check.simulate([attempts[0],other],doc)
        self.assertEqual(set(check.fold(events,doc)[0]),{"1","2"})
        bad=copy.deepcopy(attempts[7])
        bad["items"][1]["prev"]=1
        events,results=check.simulate([bad],doc)
        self.assertFalse(events)
        self.assertEqual(results[0]["outcome"],"conflict")
        self.assertEqual(check.deletions({"x","y"},{"x"},"full_snapshot","complete","complete"),{"y"})
        self.assertFalse(check.deletions({"x","y"},{"x"},"full_snapshot","complete","partial"))
        a=data["leak.json"]
        result=check.leak(a)[0]
        self.assertIn("backfilled",result["reasons"]["cycle"])
        self.assertNotIn("backfilled",result["reasons"]["stable"])
        a["history"]["cycle"][-1]["available_at"]="2025-05-03T00:00:00Z"
        self.assertIn("backfilled",check.leak(a)[0]["reasons"]["cycle"])
        a["history"]["cycle"][-1]["arrived_at"]="2025-05-03T00:00:00Z"
        self.assertNotIn("backfilled",check.leak(a)[0]["reasons"]["cycle"])

    def test_context_controls(self):
        import check
        data=check.documents(self.root)
        rules=data["rules.json"]
        self.assertEqual(check.effect(rules["actions"]),[])
        self.assertEqual(check.revise(rules,rules["accept"])["next_batch"],[])
        self.assertEqual(check.trial(rules,2),["ok"])
        self.assertEqual(check.trial(rules,3),[])
        self.assertEqual(check.corrections(rules)["branch"],{"parent":1,"version":2,"items":[dict(item="old",dataset=rules["misuse"]["dataset"])]})
        wrong=copy.deepcopy(rules)
        wrong["actions"].pop(3)
        with self.assertRaisesRegex(ValueError,"withdraw"):
            check.corrections(wrong)
        changed=copy.deepcopy(rules)
        changed["misuse"]["actual"]="negative"
        with self.assertRaisesRegex(ValueError,"misuse"):
            check.corrections(changed)
        a=data["audit.json"]
        corrupt=copy.deepcopy(a["large"])
        for j in corrupt[0]["judgments"][:3]:
            j["outcome"]="error"
        result=check.audit_series(a["policy"],a["baseline"],corrupt)
        self.assertEqual(result[0]["action"],"raise")
        self.assertEqual(result[2]["action"],"hold")
        for j in corrupt[0]["judgments"]:
            j["outcome"]="unknown"
        self.assertEqual(check.audit_series(a["policy"],a["baseline"],corrupt)[0]["state"],"no_evidence")
        doc=data["journal.json"]
        changed=copy.deepcopy(doc["attempts"])
        changed[2],changed[3]=changed[3],changed[2]
        with self.assertRaisesRegex(ValueError,"order"):
            check.simulate(changed,doc)
        changed=copy.deepcopy(doc["attempts"])
        changed[8]["items"][0]["label"]="negative"
        self.assertEqual(check.simulate(changed,doc)[1][8]["outcome"],"content_differs")

    def test_wire_and_scripts(self):
        import check
        data=check.documents(self.root)
        before=check.derive(data)
        for name in ("raw","rules","audit","windows","t02","t03","sample","journal","leak"):
            self.assertIn(name,before)
        log=data["journal.json"]
        event=check.event_line(log["attempts"][0],1,log)
        self.assertEqual(event["type"],"judged")
        self.assertEqual(event["seq"],1)
        ref=event["body"]["definition"]
        self.assertEqual(ref["sha256"],hashlib.sha256(check.canonical(log["definitions"][0])).hexdigest())
        self.assertEqual(event["body"]["labels"][0]["spans"][0],dict(span=[0,1],quote="補"))
        self.assertEqual(event["by"],"researcher")
        self.assertIsNone(event["set"])
        study=data["rules.json"]
        p=subprocess.run([sys.executable,"-I",self.root/"rule_trial.py"],
                         input=json.dumps(study),text=True,capture_output=True,check=True)
        self.assertEqual(json.loads(p.stdout),before["rules"]["script"]["authoritative"])
        self.assertGreater(len(json.loads(p.stdout)),0)
        # The sealed projection must not reveal any identifying fields.
        for k in ("seed","excluded","items","order_seed","salt","predictions"):
            fake=dict(data["sample.json"]["public"][1],**{k:["a"]})
            with self.assertRaisesRegex(ValueError,"public"):
                check.public_projection(fake)

    def test_generation(self):
        def inventory():
            return {p.relative_to(self.root):hashlib.sha256(p.read_bytes()).hexdigest()
                    for p in self.root.rglob("*") if p.is_file()}
        before = inventory()
        self.command(script="generate.py")
        self.assertEqual(before,inventory())
        script = self.root/"metrics.py"
        script.write_text("raise ValueError('invalid')\n")
        before = inventory()
        self.command("metrics.py","generate.py")
        self.assertEqual(before,inventory())

    def test_live(self):
        import live
        live.run(self.root, self.root.parent)


if __name__ == "__main__":
    from report import tests
    tests(__file__)
