"""Synthetic P07 regressions. All negative controls live in temporary copies."""
import csv
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
import time

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def run_check(folder):
    return subprocess.run([sys.executable, "-I", folder/"check.py"], text=True,
                          capture_output=True, timeout=60)


def edits(value, key=""):
    """Mutate one scalar or container per case, without changing any sibling."""
    if isinstance(value,dict):
        if not value:
            yield "", {"extra":1}
        for field,child in value.items():
            for suffix,changed in edits(child,field):
                yield "."+field+suffix, {**value,field:changed}
    elif isinstance(value,list):
        yield "[]", value[:-1] if value else ["extra"]
        for i,child in enumerate(value):
            for suffix,changed in edits(child,key):
                yield f"[{i}]"+suffix, value[:i]+[changed]+value[i+1:]
    elif value is None:
        h = hashlib.sha256(key.encode()).hexdigest()
        yield "", {"equivalence":{"low":-.01,"high":.01},"image":"reference/table.png",
                   "values":{"estimate":"1"},"sample_file":"reference/sample.csv",
                   "groups":12,"parent":"other","cluster":"app","weights":"x","selection":{"id":"s1","sha256":h},
                   "proposal":{"base":{"run":"$base"},"scope":"batch","changes":[{"lever":"dedupe","old":"text","new":"all"}]},
                   "revises":"$a_sha"}.get(key,h)
    elif type(value) is bool:
        yield "", not value
    elif type(value) is str:
        yield "", value+"x"
    else:
        yield "", value+1


def module_at(path):
    import importlib.util
    spec = importlib.util.spec_from_file_location("synthetic_oracle",path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def sample_cases():
    for key,value in (("top",12),("top",9.0),("rank_by","in_original")):
        yield "model.json",lambda d,k=key,v=value:d["products"]["lists"]["reselect"].update({k:v}),"reselect."+key
    for var in ("lag_active","lag_x"):
        yield "model.json",lambda d,k=var:d["variables"][k]["lag"].update(step=True),var+".lag.step"
    yield "data/panel.csv",lambda d:d.pop(),"audit.json candidates"


def controls(test, root, folder, cases):
    for rel,edit,reason in cases:
        with test.subTest(file=rel,reason=reason):
            path = folder/rel
            original = path.read_bytes()
            try:
                if rel.endswith(".csv"):
                    with path.open() as f:
                        rows = list(csv.DictReader(f))
                    prior = json.dumps(rows)
                    edit(rows)
                    test.assertNotEqual(prior,json.dumps(rows))
                    with path.open("w",newline="") as f:
                        writer = csv.DictWriter(f,fieldnames=list(rows[0]))
                        writer.writeheader()
                        writer.writerows(rows)
                else:
                    obj = json.loads(original)
                    edit(obj)
                    test.assertNotEqual(json.dumps(obj),json.dumps(json.loads(original)))
                    path.write_text(json.dumps(obj,ensure_ascii=False,indent=2)+"\n")
                result = run_check(root)
                print(rel,reason,result.returncode,(result.stderr or result.stdout).strip().splitlines()[0],flush=True)
                test.assertEqual(result.returncode,1,result.stdout+result.stderr)
                test.assertIn(rel,result.stderr)
                test.assertIn(reason,result.stderr)
                test.assertNotIn("Traceback",result.stderr)
            finally:
                path.write_bytes(original)
    recovered = run_check(root)
    print("recovered",recovered.returncode,recovered.stdout.strip(),flush=True)
    test.assertEqual(recovered.returncode,0,recovered.stderr)


class App(unittest.TestCase):
    def fixture(self, scripts=False):
        from test_census import write_files
        root = self.tmp/"study"
        files = {}
        for path in ROOT.rglob("*"):
            rel = path.relative_to(ROOT)
            if path.name.startswith("._") or "__pycache__" in rel.parts or not scripts and "scripts" in rel.parts:
                continue
            if path.is_file():
                files[root/rel] = path.read_bytes()
        for directory in {p.parent for p in files}:
            directory.mkdir(parents=True,exist_ok=True)
        write_files(files)
        return root

    def test_rebound(self):
        from test_census import app_controls
        app_controls(self,self.fixture())

    def test_archived_tables(self):
        import verify
        from test_census import archive_controls
        run = verify.baseline(ROOT/"python/main-python.manifest.json",self.tmp/"runs")
        archive_controls(self,shutil.copytree(run,self.tmp/"copy"))

    def test_sample_declarations(self):
        root = self.fixture()
        controls(self,root,root,sample_cases())

    def test_joint_model_edits(self):
        root = self.fixture()
        files = {p:p.read_bytes() for p in root.rglob("model.json")}
        self.assertEqual(len(files),8)
        for rel,edit,field in sample_cases():
            if rel!="model.json":
                continue
            with self.subTest(field=field):
                try:
                    for path,raw in files.items():
                        obj = json.loads(raw)
                        edit(obj)
                        path.write_text(json.dumps(obj,ensure_ascii=False,indent=2)+"\n")
                    result = run_check(root)
                    print("eight copies",field,result.returncode,result.stderr.strip())
                    self.assertEqual(result.returncode,1)
                    self.assertIn(field,result.stderr)
                finally:
                    for path,raw in files.items():
                        path.write_bytes(raw)
        self.assertEqual(run_check(root).returncode,0)

    def test_exceptions(self):
        root = self.fixture()
        f = root/"group.json"
        source = json.loads(f.read_bytes())
        exp = root/"expected.json"
        raw = exp.read_bytes()
        for app,actions in [("a03",["exclude"]),("a01",["include"]),("a01",["exclude","include"]),
                            ("a01",["include","exclude"]),("a09",["include"])]:
            with self.subTest(app=app,actions=actions):
                rules = [dict(product=app,action=k,reason="合成指定") for k in actions]
                f.write_text(json.dumps(dict(source,exceptions=rules)))
                result = run_check(root)
                print(app,actions,result.returncode,(result.stderr or result.stdout).splitlines()[0])
                if app=="a09":
                    self.assertEqual(result.returncode,0,result.stderr)
                    continue
                expected = json.loads(raw)
                branch = expected["track"]["dynamic"]
                if app=="a03":
                    branch["new"].remove(app)
                elif "exclude" in actions:
                    branch["exited"][app] = dict(reason="exception")
                else:
                    del branch["exited"][app]
                    branch["persistent"].insert(0,app)
                exp.write_text(json.dumps(expected))
                changed = run_check(root)
                exp.write_bytes(raw)
                print("corresponding expected",changed.returncode,(changed.stderr or changed.stdout).splitlines()[0])
                self.assertEqual(result.returncode,1)
                self.assertIn("group.json dynamic",result.stderr)
                self.assertEqual(changed.returncode,0,changed.stderr)
        f.write_text(json.dumps(source))
        ex = dict(product="a03",action="exclude",reason="合成指定")
        controls(self,root,root,[("group.json",lambda v:v.update(exceptions=[dict(ex,reason=" ")]),"reason"),
                                 ("group.json",lambda v:v.update(exceptions=[ex,ex]),"duplicate")])

    def test_event_inputs(self):
        root = self.fixture()
        def move(rows,a,month,day):
            for r in rows:
                if r["app"]==a and r["notice_date"].startswith(month):
                    r["notice_date"] = day
        controls(self,root,root,[
            ("data/notices.csv",lambda v:move(v,"a01","2025-01","2024-01-31"),"notice_date"),
            ("timing.json",lambda v:v["events"].update(date="absent"),"events.date"),
            ("data/notices.csv",lambda v:v[0].update(notice_date="2025-1-31"),"notice_date"),
            ("timing.json",lambda v:v["window"].update(pre=1),"window.pre"),
            ("timing.json",lambda v:v.update(month_end_days=0),"month_end_days"),
            ("data/notices.csv",lambda v:move(v,"a02","2025-03","2025-03-31"),"controls"),
            ("data/notices.csv",lambda v:move(v,"a07","2025-03","2025-03-31"),"overlap")])

    def test_attempt_order(self):
        root = self.fixture()
        def reorder(v,order):
            paths = v["manifests"]
            paths[-3:] = [paths[-3+i] for i in order]
        def reverse_spec(v):
            paths = v["manifests"]
            paths[4],paths[5] = paths[5],paths[4]
        controls(self,root,root,[("attempts.json",lambda v,i=order:reorder(v,i),"retry")
                                for order in ((1,0,2),(0,2,1),(2,1,0),(0,1))]+[
                                ("attempts.json",reverse_spec,"supersedes")])

    def test_census(self):
        from test_census import census
        root = self.fixture()
        census(self,root,module_at(root/"check.py"),edits)

    def test_shared_declarations(self):
        from test_r15 import shared_edits
        shared_edits(self,self.fixture())

    def test_numeric_contract(self):
        oracle = module_at(ROOT/"check.py")
        for text in ("+.25E2","25.","250e-1"):
            self.assertEqual(oracle.table_number(text,"value"),25)
        self.assertEqual(oracle.table_number("25.000000001","value")-25,oracle.ABSOLUTE)
        rows = {key:dict(unit="other",text="other",notice_id=key,seq=seq)
                for key,seq in (("new","5"),("old","0002"),("later","5"))}
        self.assertEqual(oracle.representatives(rows,"text")[("other","other")],"old")
        rows["new"]["seq"]="2"
        self.assertEqual(oracle.representatives(rows,"all")[("other","other")],"new")
        with self.assertRaisesRegex(ValueError,"seq"):
            oracle.representatives(rows,"text")

    def test_decimal_tables(self):
        import verify
        from test_r15 import table_edits
        run = verify.baseline(ROOT/"main-r.manifest.json",self.tmp/"runs")
        table_edits(self,self.fixture(),shutil.copytree(run,self.tmp/"archive"))

    def test_exact_hypotheses(self):
        from test_r15 import exact_sources
        exact_sources(self,self.fixture())

    def test_script_digests(self):
        from test_r15 import script_edits
        root = self.fixture(scripts=True)
        script_edits(self,root,self.check_script_bytes)

    def check_script_bytes(self,path):
        import verify
        doc = verify.read(path)
        for item in doc["files"]:
            if item["role"]=="script":
                name = item["path"]
                actual = verify.digest(path.parent/name)
                for source,stored in (("files",item["sha256"]),("reference.file_sha256",doc["reference"]["file_sha256"][name])):
                    self.assertEqual(actual,stored,f"{path} {source} {name} actual script sha256")

    def test_manifest_digest(self):
        import verify
        paths = [p for p in ROOT.rglob("*.manifest.json") if not p.name.startswith("._")]
        self.assertEqual(len(paths),107)
        for path in paths:
            with self.subTest(path=path):
                self.check_script_bytes(path)
                self.assertEqual(verify.cli("baseline","digest","-manifest",path).strip(),
                                 verify.read(path)["confirmation"]["digest"])
        # An unattempted manifest has no run or P02 verification to fall back on.
        untried = verify.read(ROOT/"s037.manifest.json")
        invalid = self.tmp/"s037.manifest.json"
        invalid.write_text(json.dumps(dict(untried,schema="ariadne.baseline/v1x")))
        bad = subprocess.run([verify.CLI,"baseline","digest","-manifest",invalid],capture_output=True,text=True)
        self.assertEqual(bad.returncode,2)
        self.assertIn("schema",bad.stderr)
        untried["spec"]["parameters"] += "x"
        invalid.write_text(json.dumps(untried))
        self.assertNotEqual(verify.cli("baseline","digest","-manifest",invalid).strip(),
                            untried["confirmation"]["digest"])
        print("PASS baseline and actual script digests 107, s037 invalid schema exit 2 and changed confirmation")

    def test_month_and_exclusions(self):
        oracle = module_at(ROOT/"check.py")
        jan = oracle.month_index("2025-01")
        self.assertEqual(oracle.month_name(jan-1),"2024-12")
        self.assertEqual(oracle.month_name(oracle.month_index("2025-12")+1),"2026-01")
        data = oracle.Data(ROOT)
        _,excluded = oracle.biased_sample(data)
        self.assertEqual(data.missing,["a12-2025-08"])
        self.assertEqual(set(excluded),{f"a{a:02}-2025-{m:02}" for a in (4,5,6) for m in range(1,9)})
        for spec,field in (("active","lag_active"),("lag","lag_x")):
            _,dropped = data.rebuild(dict(oracle.BASE,spec=spec))
            self.assertEqual(dropped,{app+"-2025-01":dict(reason="first_month",missing=[field])
                                      for app in data.products})

    def test_design(self):
        result = run_check(ROOT)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("PASS", result.stdout)

    def setUp(self):
        started = time.monotonic()
        self.addCleanup(lambda: print(f"{self.id()} {time.monotonic()-started:.3f}s"))
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = Path(tmp.name)

    def test_negative_design(self):
        root = self.fixture()
        def change(file, edit, reason):
            with self.subTest(file=file, reason=reason):
                path = root/file
                original = path.read_bytes()
                try:
                    if path.suffix==".csv":
                        with path.open() as f:
                            reader = csv.DictReader(f)
                            data = list(reader)
                        edit(data)
                        with path.open("w") as f:
                            w = csv.DictWriter(f, reader.fieldnames)
                            w.writeheader()
                            w.writerows(data)
                    else:
                        data = json.loads(original)
                        edit(data)
                        path.write_text(json.dumps(data))
                    from test_census import linked,patch
                    with patch(root,linked(root,file,None) if path.suffix==".csv" else {}):
                        result = run_check(root)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn(reason, result.stderr)
                    self.assertNotIn("Traceback", result.stderr)
                finally:
                    path.write_bytes(original)
        change("data/products.csv", lambda d:d.pop(), "12 apps")
        change("data/products.csv", lambda d:d[0].update(developer="dev3"), "developers")
        change("data/panel.csv", lambda d:d.pop(), "missing unit")
        change("data/panel.csv", lambda d:next(r for r in d if r["app"]=="a06").update(y="1.23"), "a06")
        change("data/panel.csv", lambda d:[r.update(y=str(-float(r["y"]))) for r in d], "negative")
        change("model.json", lambda d:d["groupchecks"]["main"]["loo"].append("a12"), "a12")
        change("model.json", lambda d:d["groupchecks"]["main"].update(joint_limit=5), "joint_limit")
        change("model.json", lambda d:d["groupchecks"]["main"]["clean"].update(value="text"), "dedupe")
        change("data/notices.csv", lambda d:d.clear(), "events")
        change("batch2/data/products.csv",lambda d:d[8].update(in_original="1"), "members_absent")
        change("specgrid.json", lambda d:d.pop(), "100 specs")
        change("derived.json", lambda d:d.update(status="succeeded"), "P06-L")
        change("data/panel.csv",lambda d:next(r for r in d if r["unit"]=="a07-2025-01").update(y="11.8"),"single flip")
        def remove_flip(d):
            history = {(r["app"],r["month"]):float(r["x"]) for r in csv.DictReader(
                (root/"data/history.csv").read_text().splitlines())}
            for i,r in enumerate(d):
                r["y"] = str(-2*history[r["app"],r["month"]]+i%7/100)
        change("data/panel.csv",remove_flip,"dev3 joint_only")
        change("data/panel.csv",lambda d:d[0].update(x_dev3="1"),"interaction")
        change("data/activity.csv",lambda d:d.pop(),"activity")
        change("data/history.csv",lambda d:d.pop(),"lag_x")
        change("data/products.csv",lambda d:d[3].update(score="100"),"biased dev2")
        change("data/bulletins.csv",lambda d:[r.update(text=r["notice_id"]) for r in d],"dedupe sensitivity")
        change("model.json",lambda d:d["groupchecks"]["main"]["joint"].pop(),"joint definitions")
        change("model.json",lambda d:d["groupchecks"]["main"]["joint"][-1]["basis"]["researcher"].update(reason=""),"review basis")
        change("model.json",lambda d:d["groupchecks"]["main"].update(joint_limit=4.0),"joint_limit")
        change("data/notices.csv",lambda d:[r.update(notice_date="2025-01-27") for r in d[:2]],"month end")
        change("timing.json",lambda d:d.update(month_end_days=True),"month_end_days")
        change("timing.json",lambda d:d["window"].update(pre=3),"window")
        for key,field in [("a01-2025-01","count"),("a05-2025-08","status"),("a04-2025-04","controls")]:
            change("timing-expected.json",lambda d:d["current"]["events"][key].update({field:None}),key)
        for key in ["a07-2025-02","a12-2025-08","a06-2025-04","a01-2025-02"]:
            change("timing-expected.json",lambda d:d["next"]["cells"][key].append("bad"),key)
        change("batch2/data/panel.csv",lambda d:d.pop(),"missing unit")
        change("batch2/data/products.csv",lambda d:d[2].update(score="1"),"dynamic new")
        change("batch2/data/products.csv",lambda d:d[0].update(score="90"),"persistent")
        change("group.json",lambda d:d["dynamic"]["all"].pop(),"undetermined")
        change("specgrid.json",lambda d:d[4]["versions"][1].update(supersedes=None),"supersedes")
        change("specgrid.json",lambda d:d[1]["estimand"].update(term="lag_x"),"target")
        change("attempts.json",lambda d:d["manifests"].remove("s001.manifest.json"),"spec counts")
        change("attempts.json",lambda d:d["manifests"].remove("broken/s099.manifest.json"),"spec counts")
        change("attempts.json",lambda d:d["manifests"].remove("broken/s005.manifest.json"),"retry")
        change("hypotheses.json",lambda d:d[0].update(registered_at="2025-10-01T12:00:00+08:00"),"UTC")
        change("hypotheses.json",lambda d:d[3].update(timing="ex_ante"),"hypothesis")
        change("hypotheses.json",lambda d:d[2]["prediction"].update(level=.90),"hypotheses.level")
        change("hypotheses.json",lambda d:d[4]["prediction"].update(equivalence=None),"equivalence")
        change("hypotheses.json",lambda d:d[5]["prediction"].update(equivalence=dict(low=-1,high=1)),"hypotheses.invalid")
        change("batch2/data/products.csv",lambda d:d[11].update(score="32"),"undetermined")
        change("broken/data/panel.csv",lambda d:d[1].update(y="1"),"broken input")
        change("levers.json",lambda d:d["levers"][0].update(kind="set"),"dedupe lever")
        change("hypotheses.json",lambda d:d[0]["prediction"].update(direction="negative"),"prediction direction")
        change("retry/crash/table.manifest.json",lambda d:d["steps"].pop(),"two-step")
        change("python/model.json",lambda d:d["base"].update(engine="r"),"group settings")
        self.assertEqual(run_check(root).returncode, 0)

    def test_model_derivation_pending(self):
        record = json.loads((ROOT/"derived.json").read_bytes())
        self.assertEqual((record["requires"],record["status"]),("P06-L","not_attempted"))
        self.assertEqual(json.loads((ROOT/"specgrid.json").read_bytes())[-1]["versions"],[])

    def test_real_runs(self):
        import verify
        self.assertTrue(shutil.which("Rscript"), "Rscript required")
        verify.exercise(self.tmp)

    def test_artifact_corruption(self):
        import verify
        verify.corruptions(self.tmp)


if __name__=="__main__":
    unittest.main()
