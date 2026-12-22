"""Run genuine P01 archives on private synthetic inputs, never on sealed data."""
from hashlib import sha256
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


class Live(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tmp.cleanup)
        cls.base = Path(cls.tmp.name)
        cls.cli = cls.base/"ariadne"
        cls.env = dict(os.environ, TMPDIR=str(cls.base), GOTOOLCHAIN="local", GOPROXY="off",
                       GIT_OPTIONAL_LOCKS="0", TEST_TELEMETRY_DIR=str(cls.base))
        subprocess.run(["go","build","-o",cls.cli,"./cmd/ariadne"],env=cls.env,
                       cwd=ROOT.parents[1],check=True)

    def baseline(self, case):
        import check
        home = self.base/case
        home.mkdir()
        manifest = json.loads((ROOT/"analysis.json").read_bytes())["manifest"]
        source = "simulation" if case=="inflated" else case
        data = ROOT/(source+".csv")
        if case=="inflated":
            manifest["files"].append(dict(path="inflated.py",role="script"))
            manifest["steps"][0]["pipeline"][0][-1] = "inflated.py"
            manifest["reference"]["commands"]["estimate"]["pipeline"][0][-1] = "inflated.py"
        for entry in manifest["files"]:
            name = entry["path"]
            path = home/name
            src = data if name=="input.csv" else ROOT/name
            shutil.copyfile(src,path)
            entry["sha256"] = digest(path)
        # A reference is a comparison target. It grants no execution rights.
        ref = manifest["reference"]
        ref["file_sha256"] = {e["path"]:e["sha256"] for e in manifest["files"]}
        truth = check.estimate(check.csv_read(data), check.csv_read(ROOT/"assignment.csv"),
                               check.csv_read(ROOT/"units.csv"))
        if case=="failed":
            truth = check.estimate(check.csv_read(ROOT/"simulation.csv"),check.csv_read(ROOT/"assignment.csv"),
                                   check.csv_read(ROOT/"units.csv"))
        ref["env"]["python_version"] = subprocess.check_output(manifest["env_probes"][0]["argv"],text=True).strip()
        (home/ref["files"]["out/estimate.txt"]).write_text(check.block(truth))
        (home/ref["sample_file"]).write_text("observe_unit\n"+"".join(x+"\n" for x in truth["keys"]))
        path = home/"manifest.json"
        path.write_text(json.dumps(manifest))
        def command(*args):
            return subprocess.run([self.cli,"baseline",*args],env=self.env,text=True,capture_output=True,timeout=60)
        response = command("digest","-manifest",path)
        self.assertEqual(response.returncode,0,response.stderr)
        manifest["confirmation"] = dict(by="synthetic-fixture",digest=response.stdout.strip())
        path.write_text(json.dumps(manifest))
        self.assertFalse({"derivation","confirm","simulated"} & manifest.keys())
        p = command("run","-manifest",path,"-runs",self.base/"runs")
        self.assertEqual(p.returncode,int(case=="failed"),p.stderr+p.stdout)
        _, rid, _, checksum = p.stdout.strip().splitlines()[-1].split()
        run = self.base/"runs"/rid
        log = json.loads((run/"run.json").read_bytes())
        self.assertEqual(digest(run/"run.json"),checksum)
        self.assertEqual(digest(path),log["manifest_sha256"])
        self.assertEqual(digest(run/"manifest.json"),digest(path))
        self.assertFalse(log.get("derivation"))
        self.assertEqual(log["status"],"failed" if case=="failed" else "succeeded")
        step, = log["steps"]
        stage, = step["stages"]
        self.assertEqual(step["name"],"estimate")
        self.assertEqual(stage["argv"],["/usr/bin/python3","-I","inflated.py" if case=="inflated" else "analyze.py"])
        self.assertEqual(stage["exit_code"],7 if case=="failed" else 0)
        for entry in manifest["files"]:
            self.assertEqual(entry["sha256"],digest(run/"evidence/files"/entry["path"]))
        out = run/"outputs/out"
        print(case, "baseline run",p.returncode,log["status"],"derivation absent",step["name"],stage["exit_code"])
        if case=="failed":
            self.assertIn("low_quality: no valid responses",(run/stage["stderr"]).read_text())
            self.assertFalse((out/"model.json").exists())
            self.assertFalse((out/"estimate.txt").exists() and (out/"estimate.txt").stat().st_size)
            self.assertFalse(log.get("estimate"))
            return
        if case=="inflated":
            with self.assertRaisesRegex(ValueError,"estimate"):
                check.artifacts(out,truth)
            check.artifacts(out,truth,offset=2)
            print("independent check rejected estimate +2")
        else:
            check.artifacts(out,truth)
            if case=="formal":
                actual = check.decode((out/"model.json").read_bytes())
                stats = actual["inference"]
                registered = check.decode((ROOT/"main_report.json").read_bytes())
                protocol = check.decode((ROOT/"protocol.json").read_bytes())
                check.same(dict(basis="real_run",arm="main",analysis=protocol["arms"][0]["analysis"],
                                snapshot=protocol["data"]["snapshot"],estimate=stats["estimate"],se=stats["se"],
                                ci_low=stats["ci"][0],ci_high=stats["ci"][1],n=actual["n"]),
                           registered,"main_report.json")
                print("main_report.json matched",stats["estimate"],stats["se"],stats["ci"],actual["n"])
            comp = command("compare",run)
            self.assertEqual(comp.returncode,0,comp.stderr)
            result = json.loads((run/"comparison.json").read_bytes())
            self.assertIs(result["reproduced"],True,comp.stdout)
            self.assertEqual(result["run_json_sha256"],checksum)
            print(case,"baseline compare",comp.returncode,"reproduced true")
            f = out/"population.csv"
            original = f.read_bytes()
            f.write_bytes(original.replace(b",slow,",b",fast,",1))
            with self.assertRaisesRegex(ValueError,"population"):
                check.artifacts(out,truth)
            f.write_bytes(original)
            check.artifacts(out,truth)

    def test_bad_decimal(self):
        import check
        home = self.base/"tokens"
        home.mkdir()
        for f in ["analyze.py","assignment.csv","units.csv"]:
            shutil.copyfile(ROOT/f,home/f)
        good = (ROOT/"formal.csv").read_text()
        for token in ("1_2.5"," 2","nan","inf"):
            with self.subTest(token=token):
                (home/"input.csv").write_text(good.replace("T01-1,2","T01-1,"+token))
                p = subprocess.run([sys.executable,"-I","analyze.py"],cwd=home,capture_output=True,text=True)
                self.assertNotEqual(p.returncode,0)
                self.assertIn("T01-1 y",p.stderr)
        (home/"input.csv").write_text(good.replace("T01-1,2","T01-1,2.00e0"))
        p = subprocess.run(["/usr/bin/python3","-I","analyze.py"],cwd=home,capture_output=True,text=True)
        self.assertEqual(p.returncode,0,p.stderr)
        (home/"out/estimate.txt").write_text(p.stdout)
        check.artifacts(home/"out",check.estimate(check.csv_read(home/"input.csv"),
                        check.csv_read(home/"assignment.csv"),check.csv_read(home/"units.csv")))

    def test_simulation(self):
        self.baseline("simulation")

    def test_formal(self):
        self.baseline("formal")

    def test_bad_script(self):
        self.baseline("inflated")

    def test_script_failure(self):
        self.baseline("failed")


if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
