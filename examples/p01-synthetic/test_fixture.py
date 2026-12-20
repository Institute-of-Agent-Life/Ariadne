"""Synthetic P01 fixtures. Run with /usr/bin/python3 test_fixture.py."""

import csv
from decimal import Decimal
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parent


def manifest(case):
    return json.loads((ROOT / case / "manifest.json").read_text(encoding="utf-8"))


def keys(path):
    with path.open(newline="") as source:
        return [(row["product"], row["month"]) for row in csv.DictReader(source)]


class SyntheticPanel(unittest.TestCase):
    def run_case(self, case):
        config = manifest(case)
        step, = config["steps"]
        self.assertEqual(step["role"], "original")
        self.assertEqual(config["reference"]["commands"], {
            step["name"]: {k: step[k] for k in ("workdir", "pipeline")}
        })
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp)
            for entry in config["files"]:
                path = entry["path"]
                (work / path).parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(ROOT / case / path, work / path)
            cwd = work / step["workdir"]
            first, second = step["pipeline"]
            data = subprocess.check_output(first, cwd=cwd)
            (work / step["stdout"]).parent.mkdir(parents=True, exist_ok=True)
            result = subprocess.check_output(second, cwd=cwd, input=data)
            sample = work / config["extract"]["sample"]["file"]
            rows = keys(sample)
            if case == "correct":
                ref = config["reference"]
                expected = ROOT / case / ref["files"][step["stdout"]]
                self.assertEqual(result, expected.read_bytes())
                self.assertEqual(sample.read_bytes(), (ROOT / case / ref["sample_file"]).read_bytes())
            lines = result.decode().splitlines()
            self.assertRegex(lines[0], r"^N= [0-9]+ R2= [0-9.]+$")
            self.assertEqual(lines[-1], "END MODEL")
            term = config["target"]["term"]
            row, = [s.split() for s in lines[1:-1] if s.split()[0] == term]
            self.assertEqual(len(rows), int(lines[0].split()[1]))
            self.assertEqual(len(rows), len(set(rows)))
            return Decimal(row[1]), set(rows)

    def test_one_excluded_product(self):
        estimate, full = self.run_case("correct")
        other, reduced = self.run_case("wrong-script")
        self.assertEqual(len(full), 240)
        self.assertTrue(reduced < full)
        self.assertEqual(full - reduced, {("P40", str(m)) for m in range(1, 7)})
        self.assertLess(abs(estimate - other), Decimal("0.05"))

    def test_confirmations(self):
        for case in ("correct", "wrong-script"):
            with self.subTest(case=case):
                config = manifest(case)
                self.assertIs(config["synthetic"], True)
                self.assertEqual(config["spec"], config["reference"]["spec"])
                obj = {k: config[k] for k in ("target", "spec", "tolerance", "extract")}
                data = json.dumps(obj, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
                self.assertEqual(config["confirmation"], {
                    "by": "synthetic-fixture",
                    "digest": hashlib.sha256(data.encode("utf-8")).hexdigest(),
                })

    def test_frozen_reference(self):
        ref = manifest("correct")["reference"]
        self.assertEqual(manifest("wrong-script")["reference"], ref)
        for path in [*ref["files"].values(), ref["sample_file"]]:
            with self.subTest(path=path):
                self.assertEqual((ROOT / "correct" / path).read_bytes(),
                                 (ROOT / "wrong-script" / path).read_bytes())
        for case, changed in [("correct", set()), ("wrong-script", {"estimate.R"})]:
            config = manifest(case)
            current = {}
            for entry in config["files"]:
                path = entry["path"]
                current[path] = hashlib.sha256((ROOT / case / path).read_bytes()).hexdigest()
                self.assertEqual(entry["sha256"], current[path])
            self.assertEqual(current.keys(), ref["file_sha256"].keys())
            self.assertEqual({p for p in current if current[p] != ref["file_sha256"][p]}, changed)

    def test_transcription_only(self):
        config = manifest("transcribed")
        self.assertIs(config["synthetic"], True)
        for field in ("files", "env_probes", "steps"):
            self.assertEqual(config[field], [])
        for field in ("confirmation", "extract", "tolerance"):
            self.assertIsNone(config[field])
        ref = config["reference"]
        self.assertEqual(ref["kind"], "transcribed")
        self.assertEqual(set(ref["values"]), {"estimate", "se", "n"})
        self.assertTrue((ROOT / "transcribed" / ref["image"]).is_file())


if __name__ == "__main__":
    unittest.main()
