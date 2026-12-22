"""Synthetic P14. Exercise the public checker on isolated, single-fault copies."""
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


from harness import Isolated


class Fixture(Isolated,unittest.TestCase):
    def test_step_order(self):
        self.mutate("retro", ["then"], lambda d,k: d[k].reverse(), "then")

    def test_ineligible(self):
        self.mutate("explore", ["people", "researcher"], "observer", "people")

    def test_inconsistent_share(self):
        self.mutate("explore", ["quotas", 0], 9, "quotas")

    def test_unlisted_ref(self):
        self.mutate("share", ["grants", 0, "items", 0, "select", "ref", "id"], "unknown", "grants")

    def test_no_falsifier(self):
        self.mutate("explore", ["challenge","falsifier"], "", "falsifier")

    def test_ji_binding(self):
        self.mutate("share", ["adoptions","己"], lambda d,k:d[k].update(run="乙"), "己")

    def test_live(self):
        import live
        live.verify(ROOT)

    def test_twins(self):
        import twins
        twins.verify(ROOT)

    def test_generated_target_without_receipt(self):
        import generate
        docs=generate.sources_for_examples()
        expected=["changed"]*4
        self.assertEqual(generate.answers(docs)["share"]["target_results"],expected)
        docs["share"]["targets"][0]["events"].pop()
        expected[0]="not_run"
        self.assertEqual(generate.answers(docs)["share"]["target_results"],expected)

    def test_zero_write_and_regenerate(self):
        import check
        folder = self.path/"generation"
        shutil.copytree(ROOT, folder, ignore=shutil.ignore_patterns("._*", "__pycache__"))
        def snapshot():
            return {p.relative_to(folder): p.read_bytes() for p in folder.rglob("*") if p.is_file()}
        old = snapshot()
        cmd = [sys.executable, "-I", folder/"generate.py"]
        subprocess.run(cmd, check=True)
        self.assertEqual(old, snapshot())
        file = folder/"estimate.py"
        file.write_text(file.read_text()+"\nraise RuntimeError('invalid source')\n")
        before = snapshot()
        result = subprocess.run(cmd, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(before, snapshot())
        file.write_bytes(old[Path("estimate.py")])
        subprocess.run(cmd, check=True)
        self.assertEqual(old, snapshot())

    def test_pcg(self):
        import check
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder)/"pcg.go"
            path.write_text('''package main
import("fmt";"math/rand/v2")
func main(){ for _,seed:=range []uint64{14,18}{for j:=uint64(0);j<4;j++ {for k:=uint64(1);k<=15;k++{for _,n:=range []uint64{k,k<<30}{fmt.Println(seed,j,n,rand.New(rand.NewPCG(seed,j)).Uint64N(n))}}}}}''')
            for line in subprocess.check_output(["go","run",path], text=True).splitlines():
                seed, j, n, want = map(int, line.split())
                self.assertEqual(check.pcg(seed,j,n), want)

    def test_other_inputs(self):
        import check
        self.assertEqual(check.allocate(8,[1,1,1]), [3,3,2])
        self.assertEqual(check.draw({"z":None, "a":None},3,True)[0]["weights"], [1,1])
        self.assertEqual(check.align(["d","e"],["a","d","e"]), ["d","e"])
        self.assertEqual(check.target([],[],["temperature"]), "insufficient_data")
        self.assertEqual(check.target([],["cancelled","failed"],[]), "failed")
        self.assertEqual(check.mix(["untried","untried","running"]), "mixed")
        for bad in (True,1.0,"1_0"," nan","inf"," 1"):
            with self.assertRaises(ValueError):
                check.integer(bad)
        for bad in ("2020-01-01","2026-01-01T00:00:00+01:00","2026-02-29T23:00:00Z"):
            with self.assertRaises(ValueError):
                check.utc(bad)
        with self.assertRaisesRegex(ValueError,"duplicate"):
            check.parse('{"x": 1,"x": 2}')


if __name__ == "__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
