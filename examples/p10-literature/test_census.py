"""Mutate each serialized leaf and each list, including every manifest copy."""
from contextlib import redirect_stderr, redirect_stdout
import io
import json
from pathlib import Path
import runpy
import shutil
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import check


def changes(value, path=()):
    if isinstance(value, dict) and value:
        for k,v in value.items():
            yield from changes(v,path+(k,))
        return
    if isinstance(value, list):
        for i,v in enumerate(value):
            yield from changes(v,path+(i,))
        altered = value[:-1] if value else ["added"]
    elif isinstance(value, dict):
        altered = {"added":1}
    elif type(value) is bool:
        altered = not value
    elif value is None:
        altered = "observed"
    elif isinstance(value, str):
        altered = value+"x"
    else:
        altered = value+1
    yield path,altered


class Census(unittest.TestCase):
    def test_census(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = shutil.copytree(ROOT,Path(tmp.name)/"examples/p10-literature",
                               ignore=shutil.ignore_patterns("._*", "__pycache__"))
        gate = runpy.run_path(str(root/"acceptance/check.py"))["check"]
        missed, counts = [], {}
        for p in sorted(root.rglob("[a-z]*.json")):
            raw = p.read_bytes()
            obj = json.loads(raw)
            counts[str(p.relative_to(root))] = 0
            for path, new in changes(obj):
                parent = obj
                for k in path[:-1]:
                    parent = parent[k]
                old = parent[path[-1]]
                self.assertNotEqual(old,new)
                parent[path[-1]] = new
                try:
                    p.write_text(json.dumps(obj,ensure_ascii=False,indent=2)+"\n")
                    self.assertNotEqual(raw,p.read_bytes())
                    counts[str(p.relative_to(root))] += 1
                    with redirect_stdout(io.StringIO()), redirect_stderr(io.StringIO()):
                        if p.parent!=root/"acceptance":
                            code = check.main(root)
                        else:
                            try:
                                gate()
                            except (KeyError,ValueError,TypeError,AttributeError):
                                code = 1
                            else:
                                code = 0
                    if code==0:
                        missed.append(p.name+"."+".".join(map(str,path)))
                finally:
                    parent[path[-1]] = old
            p.write_bytes(raw)
        self.assertTrue(all(counts.values()))
        self.assertEqual(set(counts),{str(p.relative_to(ROOT)) for p in ROOT.rglob("*.json") if not p.name.startswith(".")})
        print("census",sum(counts.values()),counts)
        self.assertFalse(missed,"\n".join(missed))


if __name__=="__main__":
    unittest.main()
