"""Synthetic P07 collaboration, evidence and acceptance controls."""
import json
import hashlib
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import time

ROOT = Path(__file__).resolve().parent


class Deliberation(unittest.TestCase):
    def setUp(self):
        started = time.monotonic()
        self.addCleanup(lambda: print(f"{self.id()} {time.monotonic()-started:.3f}s"))
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.root = shutil.copytree(ROOT, Path(t.name)/"study", ignore=shutil.ignore_patterns("._*","__pycache__"))

    def check(self, error=None, script="check.py"):
        p = subprocess.run([sys.executable,"-I",self.root/script],capture_output=True,text=True,cwd=ROOT.parents[1])
        self.assertEqual(p.returncode, int(error is not None), p.stdout+p.stderr)
        if error:
            self.assertIn(error,p.stderr)
            self.assertNotIn("Traceback",p.stderr)

    def cases(self, cases, script="check.py"):
        for file,edit,error in cases:
            with self.subTest(file=file,error=error):
                path = self.root/file
                original = path.read_bytes()
                try:
                    obj = json.loads(original)
                    edit(obj)
                    path.write_text(json.dumps(obj))
                    self.check(error,script)
                finally:
                    path.write_bytes(original)
        self.check(script=script)

    def test_answers(self):
        self.cases([
            ("answers.json",lambda x:x["answers"]["b"].update(conclusion="not_credible"),"conclusion"),
            ("answers.json",lambda x:x["answers"]["a"]["checks"]["c3"].update(answer="both"),"c3"),
            ("answers.json",lambda x:x["marks"].update({"a-b":"same"}),"marks"),
            ("answers.json",lambda x:x["marks"].pop("b-c"),"marks"),
            ("answers.json",lambda x:x["answers"]["me"]["checks"]["c2"].update(answer="本月"),"expected.json initial"),
            ("answers.json",lambda x:x["answers"]["me"]["checks"]["c1"].update(answer="no"),"c1"),
            ("answers.json",lambda x:x["answers"]["c"]["checks"]["c4"].update(answer="yes"),"c4"),
            ("expected.json",lambda x:x["initial"]["coverage"]["dev2"].update(target=24.0),"expected.json initial"),
            ("question.json",lambda x:x.update(goal="變號成立"),"neutral"),
        ])

    def test_coverage_and_agents(self):
        file = "assist/scenarios.json"
        self.cases([
            ("question.json",lambda d:d["budget"].update(max_cost=False),"budget"),
            ("question.json",lambda d:d.update(deadline="2026-12-22T09:00:00+00:00"),"UTC"),
            ("question.json",lambda d:d["seats"].pop(),"seats"),
            ("question.json",lambda d:d["evidence"][1].update(kind="frame"),"evidence"),
            ("answers.json",lambda d:d["answers"]["b"]["checks"]["c2"]["evidence"][0].update(keys=["a04-2025-01"]),"invisible key"),
            ("answers.json",lambda d:d["answers"]["a"]["checks"]["c2"]["evidence"][0].update(path="m1"),"sample evidence"),
            (file,lambda d:d["scenarios"]["fake-d"]["executor"]["model"].update(name="new"),"same_model"),
            (file,lambda d:d["scenarios"]["fake-e"]["executor"]["model"].update(name="model-b"),"fresh reviewer"),
            (file,lambda d:d["scenarios"]["fake-text"].update(delivery="file"),"text only"),
            (file,lambda d:d["scenarios"]["fake-offline"].update(exit=0),"file"),
            (file,lambda d:d["scenarios"]["fake-slow"].update(delay=1),"offline/slow"),
            (file,lambda d:d["scenarios"]["fake-slow"].update(delay=2.0),"integer"),
            (file,lambda d:d["rounds"]["missing"].pop(),"absent"),
        ])

    def test_discussion(self):
        self.cases([("answers.json",lambda d,edit=edit:edit(d["discussion"]),error) for edit,error in [
            (lambda x:x["b"]["changes"][0].update(new_evidence=[]),"b new_evidence"),
            (lambda x:x["c"]["changes"][0].update(after_seeing=[]),"c history"),
            (lambda x:x.update(empty=x["b"]),"revision results"),
            (lambda x:x.update(forged=x["b"]),"revision results"),
            (lambda x:x["wrong-to"]["changes"][0].update(to="undetermined"),"revision results"),
            (lambda x:x["pattern"]["risk_notes"][0]["cases"].append(dict(ref="decision:two")),"pattern"),
            (lambda x:x["late"].update(revises="$c_sha"),"late_join"),
        ]])

    def test_leaks(self):
        self.cases([("leaks.json",lambda d,i=i,change=change:d["cases"][i].update(**change),error) for i,change,error in [
            (0,dict(text="應先隔離產品組"),"leak summary"),
            (1,dict(order=["send-b","seal-a","seal-b"]),"order retro"),
            (1,dict(text="中性摘要"),"leak retro"),
            (2,dict(text="甲選 incredible"),"leak code"),
            (3,dict(kind="summary"),"history recheck"),
            (4,dict(path="neutral.csv"),"rename exposure"),
            (4,dict(retry_channel="fake-c"),"rename exposure"),
        ]])

    def test_reopen(self):
        self.cases([("reasoning.json",edit,error) for edit,error in [
            (lambda x:x["decisions"].pop(),"withdrawn rejection"),
            (lambda x:x["reasons"].pop(),"two reasons"),
            (lambda x:x["decisions"][0].update(reason="換理由"),"reason version"),
            (lambda x:x["evidence"][2]["work"].update(version="preprint"),"publication versions"),
            (lambda x:x["evidence"][2]["work"].update(id="another"),"work identity"),
            (lambda x:x["evidence"][-1]["work"].update(id="study-A"),"work identity"),
            (lambda x:x["evidence"][3].update(file=x["evidence"][0]["file"]),"renamed material"),
            (lambda x:x["requests"][0]["addresses"].pop(),"reopen materials"),
            (lambda x:x["requests"][2]["addresses"][0].update(evidence=["copy"]),"reopen materials"),
        ]])

    def test_acceptance(self):
        file = "acceptance/p07.json"
        self.cases([
            (file,lambda d:d["items"].pop("T07"),"coverage"),
            (file,lambda d:d["items"]["T07"].update(scope="deferred"),"scope"),
            (file,lambda d:d["items"]["T07"].update(synthetic="fail"),"fail"),
            (file,lambda d:d["items"]["Q6573"].update(synthetic="pending"),"deferred"),
            (file,lambda d:d["items"]["T07"].update(synthetic="pass"),"evidence"),
            (file,lambda d:d["items"]["T07"].update(synthetic="pass",evidence=["test_missing_p07"]), "test_missing_p07"),
            (file,lambda d:d.update(final=True),"final"),
            ("acceptance/scope.json",lambda d:d.update(T07="deferred"),"scope changed"),
        ],"acceptance/check.py")


        path = self.root/file
        ledger = json.loads(path.read_bytes())
        for item in ledger["items"].values():
            if item["scope"]=="in_round":
                item.update(synthetic="pass",evidence=["test_acceptance"])
        ledger.update(final=True)
        path.write_text(json.dumps(ledger))
        self.check(script="acceptance/check.py")

    def test_live_materials_and_fake(self):
        sys.dont_write_bytecode = True
        sys.path.insert(0,str(ROOT.parent/"p07-app"))
        import verify
        work = self.root.parent/"work"
        runs = self.root.parent/"runs"
        bound = {}
        q = json.loads((ROOT/"question.json").read_bytes())
        for i,(name,sid,content) in enumerate([("base","s001","report"),("biased","s054","sample")]):
            path = verify.ROOT/(sid+".manifest.json")
            run = verify.baseline(path,runs)
            flags = verify.flags_of(verify.read(path))
            data = verify.Data(verify.ROOT)
            verify.artifacts(run,data,flags,"x")
            file = run/q["evidence"][i]["path"]
            bound["$"+name] = run.name
            bound["$"+name+"_sha"] = verify.digest(run/"run.json")
            bound["$"+content+"_sha"] = verify.digest(file)
            if i:
                self.assertEqual(file.read_bytes(),(ROOT/"support/biased.csv").read_bytes())
                excluded = set(data.panel)-data.frame(flags).keys()
                self.assertEqual(excluded,{k for k in data.panel if data.products[k[:3]]["developer"]=="dev2"})
        def bind(text):
            for key in sorted(bound,key=len,reverse=True):
                text = text.replace(key,bound[key])
            return text
        question = self.root/"question.json"
        question.write_text(bind(question.read_text()))
        bound["$question_sha"] = verify.digest(question)
        path = self.root/"answers.json"
        for k,answer in json.loads(bind(path.read_text()))["answers"].items():
            bound["$"+k+"_sha"] = hashlib.sha256(json.dumps(answer,ensure_ascii=False).encode()).hexdigest()
        path.write_text(bind(path.read_text()))
        self.assertNotIn("$",path.read_text()+question.read_text())
        for item in json.loads(question.read_bytes())["evidence"]:
            if "run" in item:
                self.assertEqual(item["run_sha256"],verify.digest(runs/item["run"]/"run.json"))
                self.assertEqual(item["sha256"],verify.digest(runs/item["run"]/item["path"]))
        answers = json.loads(path.read_bytes())
        scenarios = json.loads((self.root/"assist/scenarios.json").read_bytes())
        def invoke(name,variant=None):
            dest = work/(name+"-"+str(variant))
            (dest/"out").mkdir(parents=True)
            cmd = [sys.executable,"-I",self.root/"assist/fake_assist.py",name,dest]
            if variant:
                cmd.append(variant)
            started = time.monotonic()
            proc = subprocess.run(cmd,capture_output=True,text=True,timeout=10)
            if name=="fake-slow":
                self.assertGreater(time.monotonic()-started,1)
            spec = scenarios["scenarios"][name]
            self.assertEqual(proc.returncode,spec["exit"],proc.stderr)
            files = [str(p.relative_to(dest)) for p in dest.rglob("*") if p.is_file()]
            self.assertEqual(files,[r["path"] for r in spec["changes"]])
            if proc.returncode:
                return
            if variant=="code":
                self.assertEqual(proc.stdout.strip(),scenarios["code"])
                return
            body = (dest/files[0]).read_text() if files else proc.stdout
            expected = answers["discussion"][variant] if variant else answers["answers"][spec["answer"]]
            self.assertEqual(json.loads(body),expected)
        for name in scenarios["scenarios"]:
            invoke(name)
        invoke("fake-text","code")
        for name in answers["discussion"]:
            invoke("fake-"+{"pattern":"a","late":"c","c":"c"}.get(name,"b"),name)


if __name__=="__main__":
    unittest.main()
