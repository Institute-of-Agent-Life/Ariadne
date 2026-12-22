"""Run the direct synthetic scenarios against one constant-return definition at a time."""
import ast
import importlib
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True


# These generator tests launch an isolated generation process. They
# cannot call any derived function. Run them once, before any substitution.
GENERATOR = {"test_gate","test_duplicate","test_ref","test_cause","test_generation_actor",
             "test_generation_missing_step","test_generation_direction"}


def scenarios(original=False):
    suite = unittest.TestSuite()
    for name in ("test_differential", "test_revision"):
        tests = importlib.import_module(name)
        for group in unittest.defaultTestLoader.loadTestsFromModule(tests):
            for case in group:
                if original or name!="test_revision" or not (case._testMethodName in GENERATOR or
                        case._testMethodName.startswith("test_generation_")):
                    suite.addTest(case)
    result = unittest.TestResult()
    suite.run(result)
    return result


def audit():
    sys.path.insert(0,str(ROOT))
    import test_differential
    controls = {}

    def capture(self,fn,answer):
        controls[(fn.__module__,fn.__name__)] = self._testMethodName,answer

    test_differential.Influence.capture = capture
    original = scenarios(original=True)
    if not original.wasSuccessful():
        raise RuntimeError(str(original.errors + original.failures)[:500])
    missing = []
    for (module,name),(test,answer) in controls.items():
        path = ROOT/(module+".py")
        src = path.read_text()
        node = next(n for n in ast.parse(src).body if isinstance(n,ast.FunctionDef) and n.name==name)
        lines = src.splitlines(True)
        constant = repr(answer)
        if name=="random64":
            constant = "itertools.cycle("+constant+")"
        lines[node.body[0].lineno-1:node.end_lineno] = [
            "    import datetime, itertools\n    from decimal import Decimal\n    return "+constant+"\n"]
        try:
            path.write_text("".join(lines))
            for key in ("check","contracts","verify","design","simulate","test_differential","test_revision","test_census"):
                sys.modules.pop(key,None)
            importlib.invalidate_caches()
            result = scenarios()
            qualified = [why for case,why in result.failures
                         if case.id()=="test_differential.Influence."+test and
                         ("unchanged conclusion:" in why or "missing semantic rejection" in why)]
            if not qualified:
                missing.append(name)
            why = qualified[0].strip().splitlines()[-1] if qualified else "uncovered"
            print("PASS" if qualified else "FAIL",module+"."+name,test,"original=PASS",why,flush=True)
            if name=="compute":
                from test_cases import Cases
                only = unittest.TestResult()
                unittest.TestSuite([Cases("test_design")]).run(only)
                if not only.wasSuccessful():
                    raise RuntimeError(str(only.failures+only.errors)[:500])
                print("answer-only Cases.test_design PASS, uncovered (no paired input failure)",flush=True)
        finally:
            path.write_text(src)
    print("definitions",len(controls),"uncovered",missing)
    return int(bool(missing))


if __name__=="__main__":
    with tempfile.TemporaryDirectory() as tmp:
        temp = shutil.copytree(ROOT,Path(tmp)/"private-audit",ignore=shutil.ignore_patterns("._*","__pycache__"))
        command = 'import runpy,sys; sys.exit(runpy.run_path(sys.argv[1])["audit"]())'
        sys.exit(subprocess.call([sys.executable,"-I","-c",command,temp/"freeze.py"]))
