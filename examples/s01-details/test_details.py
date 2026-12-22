"""Synthetic S01. All mutations and publications stay in private directories."""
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


def files(root):
    return {str(p.relative_to(root)):hashlib.sha256(p.read_bytes()).hexdigest()
            for p in root.rglob("*") if not p.is_symlink() and p.is_file() and not p.name.startswith("._")}


class Details(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(temp.cleanup)
        cls.tmp = Path(temp.name)
        cls.copy = shutil.copytree(ROOT, cls.tmp/"case", symlinks=True,
                                   ignore=shutil.ignore_patterns("._*", "__pycache__"))

    def invoke(self, name, *args, error=None):
        proc = subprocess.run([sys.executable, "-I", self.copy/name, *args],
                              text=True,capture_output=True,timeout=90)
        msg = proc.stdout + proc.stderr
        self.assertEqual(proc.returncode, int(error is not None), msg)
        if error:
            self.assertIn(error, msg)
            self.assertNotIn("Traceback", msg)
        return msg

    def test_regeneration(self):
        before = files(self.copy)
        self.invoke("generate.py")
        self.assertEqual(files(self.copy),before)
        self.invoke("check.py")

    def test_zero_writes(self):
        p = self.copy/"story.json"
        old = p.read_bytes()
        try:
            p.write_bytes(old.replace(b'"synthetic": true',b'"synthetic": false',1))
            before = {x:x.stat().st_mtime_ns for x in self.copy.rglob("*")}
            self.invoke("generate.py",error="story.json")
            self.assertEqual(before,{x:x.stat().st_mtime_ns for x in self.copy.rglob("*")})
        finally:
            p.write_bytes(old)

    def test_live(self):
        import live
        live.verify(ROOT,self.tmp)

    def test_counterexamples(self):
        from test_census import encode,refresh
        def inject(name,path,bad,message):
            doc = json.loads(clean[name])
            target = doc
            for k in path[:-1]:
                target = target[k]
            self.assertNotEqual(target[path[-1]],bad)
            target[path[-1]]=bad
            changes = refresh(clean,name,encode(doc))
            with self.subTest(source=name,field=path):
                try:
                    for file,body in changes.items():
                        (self.copy/file).write_bytes(body)
                    self.invoke("check.py",error=message)
                finally:
                    for file in changes:
                        (self.copy/file).write_bytes(clean[file])
        self.invoke("check.py")
        clean = {str(p.relative_to(self.copy)):p.read_bytes() for p in self.copy.rglob("*")
                 if p.is_file() and not p.is_symlink()}
        for field,bad in [
            (["nodes",11,"parent"],"n10"),(["nodes",0,"question"],"其他"),
            (["nodes",2,"parent"],"n1"),(["merge","parents"],["n1","n1"]),(["merge","common_base"],"n1"),
            (["alternate","parent"],"n7"),(["rejections","n2"],""),(["archive"],[]),
            (["progress",1,"datasets/d2/events.jsonl"],2),(["signals",1],"receipt"),
            (["rounds",1,"expanded"],False),(["rounds",0,"protected"],False),
            (["seat","role"],"assistant"),(["seat","participated"],False),(["seat","exposed"],True),
            (["away","returned"],"2025-05-01T00:00:00Z"),(["away","completions","n4","at"],"2025-05-01T04:00:00Z")]:
            inject("story.json",field,bad,"story.json."+field[0])
        for group,row in json.loads(clean["story.json"])["support"].items():
            inject("story.json",["support",group,0,next(iter(row[0]))],1,"support."+group)
        for case,c in json.loads(clean["coverage.json"])["cases"].items():
            inject("coverage.json",["cases",case,"observations",0,"estimate"],8,"cases."+case)
        inject("coverage.json",["cases","conflict","observations",2,"estimate"],1,"cases.conflict")
        inject("coverage.json",["cases","period","observations",1,"period",0],"2025-01","cases.period")
        for col in json.loads(clean["tables.json"])["columns"]:
            inject("tables.json",["columns",col,"confirmed"],False,"columns."+col)
        for name in json.loads(clean["operations.json"]):
            inject("models/"+name+"/model.json",["design","terms",0,"factors",0,"power"],2,"design.terms")
        for field,bad in [
            (["clock",2],"2025-07-01T14:00:00Z"),(["log",3,"settles"],1),
            (["log",2,"keep_derived"],False),(["captures",1,"text"],"另一版本"),
            (["interrupt"],1),(["erase",0],"raw"),(["replacements","visible"],"合成visible"),
            (["later_missing"],[]),(["authorization","limit"],0),(["running"],[]),
            (["files",0,"via"],["may"]),(["files",1,"mixed"],False)]:
            inject("access.json",field,bad,"access.json."+field[0])
        inject("dispatch.json",["request","preview_attempts"],[2,1],"preview_attempts")
        inject("dispatch.json",["notices",0,"same_step"],False,"notices")
        inject("dispatch.json",["request","needs"],["tool_grant"],"needs")
        for name in ("a/old.csv","b/old.csv","new.R","b/analyse.R","table.tex","scan.pbm"):
            key = "project/"+name
            try:
                (self.copy/key).write_bytes(clean[key]+b"extra")
                self.invoke("check.py",error="project" if not name.endswith("tex") else "table.tex")
            finally:
                (self.copy/key).write_bytes(clean[key])

    def test_false_conclusions(self):
        # Realistic mistakes, with an otherwise valid answer and inputs.
        path = self.copy/"expected.json"
        old = path.read_bytes()
        self.invoke("check.py")
        changes = {
            "models.inflated.state":"verified","models.inflated_legacy.state":"target_only",
            "models.absorbed.estimate":0,"models.weighted.state":"verified",
            "support.hole.common_support":True,"support.near.common_support":True,
            "support.reference.gap_positions":[10],"coverage.period.checked":4,
            "coverage.conflict.states.control":"same","coverage.ends.worst_overall":1,
            "inventory.same_name":[],"flow.excluded":[],"access.overlap":0,
            "access.rollback":False,"access.shared":["version"],"access.june":True,
            "access.proposal_after_erase":[],"access.expired_only":[],"access.before.status":"ready",
            "access.erasable":["raw"],"access.missing":[],"access.changed":[],"access.retained":[],
            "access.recovered":[],"access.descendants":[],"access.same_content":[],"access.mixed":[],
            "tree.cycles":[],"tree.pending":json.loads(old)["tree"]["pending"]+["tool_grant"],
            "old.other_column":"reproduced","old.image":"reproduced","old.wrong_n":"reproduced",
            "models.swapped.state":"verified","models.broken_map.state":"verified",
        }
        for field,bad in changes.items():
            with self.subTest(field=field):
                data = json.loads(old)
                parts = field.split(".")
                target = data
                for part in parts[:-1]:
                    target = target[part]
                self.assertNotEqual(target[parts[-1]],bad)
                target[parts[-1]]=bad
                try:
                    path.write_text(json.dumps(data))
                    self.invoke("check.py",error=field)
                finally:
                    path.write_bytes(old)

    def test_secrets(self):
        path = self.copy/"expected.json"
        old = path.read_bytes()
        marker = (self.copy/"project/secrets/marker.txt").read_bytes()
        for leaked in (marker.decode(),hashlib.sha256(marker).hexdigest()):
            doc = json.loads(old)
            doc["inventory"]["skipped"].append(leaked)
            try:
                path.write_text(json.dumps(doc))
                self.invoke("check.py",error="secrets")
            finally:
                path.write_bytes(old)

    def test_malformed(self):
        from contracts import Invalid,parse,csv_rows,number,utc,equal
        for payload in (b'{"x":{"a":1,"a":2}}',b'{"x":NaN}',b'[1e999]'):
            with self.assertRaisesRegex(Invalid,"json"):
                parse(payload,"json")
        for payload in (b"a,a\n1,2\n",b"a,b\n1",b"a\n1,2",b"a,b\n"):
            with self.assertRaisesRegex(Invalid,"csv"):
                csv_rows(payload,"csv")
        for text in (" 1","1_0","1 ","inf","NaN","-1.2%","1e"):
            with self.assertRaisesRegex(Invalid,"decimal"):
                number(text,"number")
        for time in ("2025-02-29T00:00:00Z","2025-01-01T12:00:00+00:00"):
            with self.assertRaisesRegex(Invalid,"UTC"):
                utc(time,"time")
        for value in (1.0,True):
            with self.assertRaisesRegex(Invalid,"integer"):
                equal(value,1,"integer")

    def test_square_support(self):
        from collections import Counter
        import csv
        from scenarios import distribution
        with (self.copy/"models/square/panel.csv").open() as f:
            rows = list(csv.DictReader(f))
        with (self.copy/"models/square/keys.csv").open() as f:
            sample = {r["unit"] for r in csv.DictReader(f)}
        groups = [Counter(r["x"] for r in rows if r["unit"] in sample and r["w"]==w) for w in ("0","1")]
        supported = distribution(groups)
        self.assertIn(4,supported["references"])
        self.assertIn(5,supported["gap_positions"])

    def test_other_inputs(self):
        import numeric
        import scenarios
        from contracts import Invalid
        from model_check import maps
        self.assertEqual(numeric.within([2,4,6,8],[["a","a","b","b"]]),[-1,1,-1,1])
        self.assertEqual(numeric.within([1,2,2,3],[[1,1,2,2],[1,2,1,2]]),[0]*4)
        data = [dict(app=str(i),x=j,y=7*j+3*i) for i in range(3) for j in range(3)]
        fit = numeric.ols(data,{"x":[dict(column="x",power=1)]},["app"],"app")
        self.assertAlmostEqual(fit["terms"][0]["estimate"],7.)
        self.assertEqual(scenarios.ancestors({"a":["b","c"],"b":[],"c":[]},"a")[0],
                         [["c","a"],["b","a"]])
        self.assertTrue(scenarios.distribution([{"42":8},{"42":5}])["common_support"])
        self.assertFalse(scenarios.distribution([{"42":8},{"42":4}])["common_support"])
        rows = [dict(unit="z-2026-01",app="z",month="2026-01")]
        records = [dict(record="one",unit=rows[0]["unit"])]
        pairs = [dict(unit=rows[0]["unit"],sample=rows[0]["unit"])]
        self.assertEqual(maps(records,rows,records,pairs),[])
        with self.assertRaisesRegex(Invalid,"expansion_unsupported"):
            maps(records,rows,records,pairs+[dict(pairs[0],sample="x")])
        a = dict(kind="license",at="2025-01-01T00:00:00Z",by="researcher",seq=1,
                 expires_at="2025-01-01T01:00:00Z",subject="s")
        self.assertEqual(scenarios.fold([a],[a["at"],a["expires_at"]]),[[],[a]])
        with self.assertRaisesRegex(Invalid,"settles"):
            scenarios.fold([a,dict(kind="restore",seq=2,by="researcher",at=a["expires_at"],settles=1)],
                           [a["expires_at"]])
        self.assertEqual(scenarios.rounds([dict(protected=False,closed=True,expanded=False)]),[])
        self.assertEqual(scenarios.rounds([dict(protected=True,closed=True,expanded=False)]),["researcher_input"])


if __name__=="__main__":
    unittest.main()
