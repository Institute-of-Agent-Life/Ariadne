"""Synthetic P12. Every negative control runs against a private copy."""
import csv
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))


class Cases(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import check
        cls.raw = check.inputs()
        cls.tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tmp.cleanup)
        cls.clean = shutil.copytree(ROOT,Path(cls.tmp.name)/"clean",ignore=shutil.ignore_patterns("._*","__pycache__"))

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = shutil.copytree(self.clean, Path(tmp.name)/"experiment",
                                    ignore=shutil.ignore_patterns("._*", "__pycache__"))

    def run_check(self, error=None, script="check.py"):
        p = subprocess.run([sys.executable, "-I", self.root/script], capture_output=True, text=True)
        self.assertEqual(p.returncode, int(error is not None), p.stderr+p.stdout)
        if error:
            self.assertIn(error, p.stderr)
            self.assertNotIn("Traceback", p.stderr)

    def negative(self, file, path, replacement):
        f = self.root/file
        data = json.loads(f.read_bytes())
        row = data
        for key in path.split(".")[:-1]:
            row = row[int(key)] if isinstance(row, list) else row[key]
        key = path.split(".")[-1]
        if isinstance(row, list):
            key = int(key)
        if key in row or isinstance(row,list):
            self.assertNotEqual(json.dumps(row[key]),json.dumps(replacement))
        row[key] = replacement
        if file=="expected.json":
            f.write_text(json.dumps(data))
            self.run_check(path)
            shutil.copyfile(self.clean/file,f)
        else:
            from test_census import rebind,encoded
            import check
            raw = self.raw
            update = rebind(raw,file,encoded(data))
            for name in raw:
                if raw[name]!=update[name]:
                    (self.root/name).write_bytes(update[name])
            self.run_check(file)
            for name in raw:
                if raw[name]!=update[name]:
                    (self.root/name).write_bytes(raw[name])

    def answers(self, cases):
        for path, wrong in cases.items():
            with self.subTest(rule=path):
                self.negative("expected.json", path, wrong)
        self.run_check()

    def test_design(self):
        self.answers({"design.measured.groups":4, "design.cross.groups":2,
                      "design.deleted.complete":True, "design.deleted.cost":500,
                      "design.copy.distinguishable":True, "design.cross.planned_n":240,
                      "design.correlation.distinguishable":True, "design.tone.unintended":False,
                      "design.speed.unintended":True, "design.recall":False, "design.prompt":False,
                      "design.shared.distinguishable":True, "design.unknown.kind":"shared",
                      "design.unique.results.0":"distinguishes"})

    def test_power(self):
        self.answers({"power.variance":.02, "power.ratio.reverse.q":1, "power.loss.forward.recruit":[],
                      "power.small.choices":[], "power.free.limited":True,
                      "power.tight.reverse.feasible":True})

    def test_simulation(self):
        seeds = json.loads((self.root/"expected.json").read_bytes())["simulation"]["seeds"]
        self.answers({"simulation.cells.1.threshold":"below","simulation.cells.2.threshold":"above",
                      "simulation.cells.4.threshold":"above","simulation.seeds.0":seeds[1], "simulation.short":"pass",
                      "simulation.low400.verdict":"pass","simulation.low600.verdict":"fail",
                      "simulation.mixed":"pass","simulation.all_fails":"pass",
                      "simulation.uncovered":"pass", "simulation.negative":False,
                      "simulation.equivalence":"+", "simulation.resumed":False,
                      "simulation.overestimate.verdict":"pass", "simulation.vector.right":0,
                      "simulation.no_valid.verdict":"pass"})

    def test_population(self):
        self.answers({"population.authorized_overlap":"new","population.unaligned":"new",
                      "population.primary_received":True, "population.swapped":True,
                      "population.ignored":[], "population.imputed":[], "population.itt":[],
                      "population.complete":[], "population.per_protocol":[],
                      "population.contradiction":True,"population.pilot":"hypothesis_failed",
                      "protocol.unconfirmed.allowed":True, "population.exploration":"new"})

    def test_decisions(self):
        self.answers({"population.automatic":["pay"],"population.assistant":["recruit"],
                      "population.single":["recruit","pay"],"population.both":[]})
        self.negative("recruit.json","by","assistant")

    def test_twins(self):
        self.answers({"visibility.Q"+str(i)+".neutral_equal":False for i in range(9072,9082)})
        self.answers({"visibility.success_failure":False, "visibility.duration":False,
                      "visibility.public":[], "visibility.status":"retry",
                      "visibility.sealed":"full"})

    def test_protocol(self):
        self.answers({"protocol.lock_allowed":False,"protocol.preserved":False,
                      "protocol.sealed_reveal":True,"protocol.active_held":False,"protocol.forged_simulation":True,
                      "protocol.manual_order":"before","protocol.clock_revision":"criteria_met",
                      "protocol.cost_retry":True,"protocol.analysis_swap":True,"protocol.override":True,
                      "protocol.lock_edit":True,"protocol.data":True,"protocol.code":True,
                      "protocol.caps":True,"protocol.wrong_version":"new",
                      "protocol.same_size.started":True,"protocol.copy_revoke.started":True,
                      "protocol.double":2,"protocol.hand_confirm":True,
                      "protocol.abandon.phase":"locked","protocol.retry.attempts":1,
                      "protocol.stagger.phase":"locked","protocol.unrelated":True,
                      "protocol.mechanical.alt":True,"protocol.completed.rerun":True,
                      "protocol.completed.reveal":True,"protocol.completed.acknowledged":False})

    def test_exposure(self):
        self.answers({"protocol.B":"authorized","protocol.C":"overlap",
                      "protocol.manual":"new","protocol.delayed":"before",
                      "protocol.unknown":"before","protocol.new_analysis":"before",
                      "protocol.changed":"criteria_met","protocol.original":"criteria_added",
                      "protocol.both":"criteria_added",
                      **{"protocol."+k:"new" for k in ["peek","rename","window","reset"]}})

    def test_recovery(self):
        self.answers({"protocol.recovery."+k+".state":"reserved" for k in
                      ("reserve","consume","copy","dead","receipt","live","unreadable")})

    def test_premises(self):
        for f, path, wrong in [
            ("design.json","planned_n",240), ("material.json","versions.1.text","Rejected"),
            ("power.json","ratio.r.0",True), ("power.json","ratio.min_units",10.0),
            ("simulation.json","scenarios.0.gate",False), ("simulation.json","seed",True),
            ("story.json","actors.1.identity","other"), ("story.json","events.0.at","yesterday"),
            ("story.json","events.0.op","dispatch"), ("launch.json","review.state","pending")]:
            with self.subTest(file=f, field=path):
                self.negative(f,path,wrong)
        self.run_check()

    def test_input_controls(self):
        # Break the target premise, then rebind the entire dependent graph.
        for file,controls in {
            "simulation_result":{"verdict":"fail","scenarios.0.valid":0},
            "snapshot":{"files.0.size":0},
            "design":{"factors.1.kind":"manipulated",
                      "order.2":"outcome","predictions.0.expected.warm":"-","discriminant":"fail"},
            "variants":{"delete.speed":"missing","duplicate.item":"new"},
            "material":{"tone.quote":"快","versions.2.text":"您好。回覆需 1 天。"},
            "power":{"ratio.r.1":3,"loss.team_loss":0,"free.team":1,"small.delta":.4},
            "analysis":{"primary.contrast.term":"slow","manifest.steps.0.pipeline.0.2":"inflated.py"},
            "simulation":{"scenarios.1.truth":0,"scenarios.0.expected.mode":"fails",
                           "scenarios.2.params.missing":0,"scenarios.3.params.quality":1,
                           "scenarios.4.params.ratio.1":1,"precision.min_valid":0},
            "trials":{"controls.0":["x",12],"deepen.1":400,"equivalence.nulls.0":0,
                      "negative.estimate":1.8,"interrupted.completed":[1,3,3],"vector.terms.1":"unique"},
            "experiment":{"swap.0":"T07","submitted_exclusion":"T01"},
            "launch":{"review.by":"assistant"},
            "pay":{"action":"recruit"},
            "recruit":{"automatic":True},
            "alignment":{"findings.1.outcome_kind":"behaviour"},
            "pilot":{"keys.0":"T99-1","issue":"hypothesis_failed"},
            "story":{"events.0.arm":"alt","retry.3.op":"dispatch","abandon.2.op":"authorize",
                        "correction.used":"main","views.B":"simulation.csv","views.C":"formal.csv","changes.code":"analyze.py",
                        "changes.data":"formal.csv","changes.caps":100,"changes.threshold":"1",
                        "rounds.submitted.0.0":"blind","reveal_log":[],"requests.2.request_id":"first",
                        "recovery.dead.events.3.op":"receipt","recovery.consume.events.1.op":"start",
                        "revision.result.alt":2,"revision.amended":"2026-01-02T11:00:00Z",
                        "exposure.seq":0,"actors.3.identity":"replacement","candidate.field":"simulated"},
            "twins":{"elapsed.1":599,"statuses.1":"succeeded","ordinary_at":601,
                     **{"pairs.Q"+str(n)+".inputs.1.direction":-1 for n in range(9072,9082)}}
        }.items():
            for path,value in controls.items():
                with self.subTest(file=file,field=path):
                    self.negative(file+".json",path,value)
        self.run_check()

    def test_assignment_inputs(self):
        from test_census import rebind
        import check
        raw = self.raw
        for name,before,after in [
            ("assignment.csv",b"T03,fast",b"T03,slow"),("units.csv",b"T01-1,T01",b"T01-1,T02"),
            ("received.csv",b"T03,slow",b"T03,fast"),("attrition.csv",b"after_treatment",b"none"),
            ("formal.csv",b"T02-2,\n",b"T02-2,2\n"),("failed.csv",b"T01-1,\n",b"T01-1,0\n")]:
            with self.subTest(file=name):
                self.assertIn(before,raw[name])
                updated = rebind(raw,name,raw[name].replace(before,after))
                for k,v in updated.items():
                    if v!=raw[k]:
                        (self.root/k).write_bytes(v)
                self.run_check(name)
                for k,v in updated.items():
                    if v!=raw[k]:
                        (self.root/k).write_bytes(raw[k])
        self.run_check()

    def test_parsers(self):
        for file, replacement in (("power.json", b'{"a":1,"a":2}'), ("units.csv", b"a,a\nx,y\n"),
                                  ("units.csv", b"a,b\nx,y,z\n"), ("formal.csv", b"a,b\nx\n")):
            f = self.root/file
            f.write_bytes(replacement)
            self.run_check(file)
            shutil.copyfile(self.clean/file,f)
        import check
        for invalid in ["nan","inf"," 1","1_0","1%","-1.5x"]:
            with self.assertRaises(ValueError):
                check.number(invalid)
        self.run_check()

    def test_generate(self):
        def tree():
            return {p.name:(p.stat().st_mtime_ns,hashlib.sha256(p.read_bytes()).digest())
                    for p in self.root.iterdir() if p.is_file()}
        before = tree()
        self.run_check(script="generate.py")
        self.assertEqual({k:v[1] for k,v in before.items()}, {k:v[1] for k,v in tree().items()})
        f = self.root/"simulation.json"
        from test_census import rebind
        changes = rebind(self.raw,f.name,f.read_bytes().replace(b'"gate": true',b'"gate": false',1))
        for name,value in changes.items():
            if value!=self.raw[name]:
                (self.root/name).write_bytes(value)
        self.assertNotEqual(before[f.name][1],tree()[f.name][1])
        bad = tree()
        self.run_check(f.name,"generate.py")
        self.assertEqual(tree(),bad)
        for name,value in changes.items():
            if value!=self.raw[name]:
                (self.root/name).write_bytes(self.raw[name])
        self.run_check()


if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
