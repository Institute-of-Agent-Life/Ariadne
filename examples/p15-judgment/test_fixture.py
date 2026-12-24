"""Synthetic input, control, recovery and independence tests."""
import copy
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


class Fixture(unittest.TestCase):
    def setUp(self):
        import check
        self.check = check
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for f in ROOT.glob("[a-z]*.json"):
            shutil.copyfile(f, self.root/f.name)

    def invoke(self, error=None, script="check.py"):
        p = subprocess.run([sys.executable, "-I", ROOT/script, "--root", self.root],
                           text=True, capture_output=True)
        self.assertEqual(p.returncode, int(error is not None), p.stderr)
        if error:
            self.assertIn(error, p.stderr)
            self.assertNotIn("Traceback", p.stderr)

    def test_regenerate(self):
        files = lambda: {p.name:p.read_bytes() for p in self.root.glob("*.json")}
        before = files()
        self.assertTrue(before)
        self.invoke(script="generate.py")
        self.assertEqual(files(), before)
        self.invoke()
        p = self.root/"panel.json"
        p.write_text('{"synthetic":true,"synthetic":false}')
        before = files()
        for script in ("generate.py", "check.py"):
            self.invoke("duplicate", script)
            self.assertEqual(files(), before)
        shutil.copyfile(ROOT/p.name, p)
        self.invoke()

    def test_generate_identity_table(self):
        (self.root/"acceptance").mkdir()
        shutil.copy(ROOT/"acceptance/scope.json",self.root/"acceptance/scope.json")
        self.invoke(script="generate.py")
        self.assertEqual((self.root/"identities.tsv").read_bytes(),(ROOT/"identities.tsv").read_bytes())

    def test_numeric_examples(self):
        a = self.check.compute(self.root)
        self.assertEqual(a["panel"]["ranking"]["primary"], list("乙甲丙"))
        self.assertEqual(a["panel"]["hundred"]["inclusive"], list("甲乙丙"))
        self.assertEqual(a["panel"]["memory"]["pp"], 30)
        self.assertEqual(a["cross"]["full"]["pp"], [10,15,20,25,5])

    def test_isolated_cli(self):
        env = dict(os.environ, TMPDIR=str(self.root), GOTOOLCHAIN="local", GOPROXY="off",
                   GIT_OPTIONAL_LOCKS="0", TEST_TELEMETRY_DIR=tempfile.mkdtemp(dir=self.root))
        exe = self.root/"ariadne"
        subprocess.run(["go","build","-o",exe,"./cmd/ariadne"],env=env,cwd=ROOT.parents[1],check=True)
        result = subprocess.run([exe],cwd=self.root,capture_output=True,text=True,env=env)
        self.assertEqual(result.returncode,2)
        self.assertIn("usage: ariadne {baseline|",result.stderr)


if __name__=="__main__":
    unittest.main()
