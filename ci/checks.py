"""Repository checks run in an isolated snapshot by macos.py."""
from concurrent.futures import ThreadPoolExecutor
import importlib.util
import inspect
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from urllib.parse import unquote, urlsplit


def check_paths(files):
    for path in files:
        if path.parts[:2] == (".github", "workflows"):
            sys.exit(f"Hosted workflows are disabled for this project: {path}")
        if path.parts[0] in {"private", "runs"} or path.parts[:2] == ("data", "raw"):
            sys.exit(f"Local research material in public tree: {path}")
        if path.name.startswith("._") or path.name in {".DS_Store", ".env"}:
            sys.exit(f"Local metadata in public tree: {path}")
        if path.name.startswith(".env.") and path.name != ".env.example":
            sys.exit(f"Local configuration in public tree: {path}")


def check_docs():
    docs = [Path("README.md"), Path("docs/TASKBOOK.md")]
    for doc in docs:
        text = doc.read_text(encoding="utf8")
        if not text.startswith("# Ariadne"):
            sys.exit(f"Missing project heading in {doc}")
        for href in re.findall(r"\]\(([^)\n]+)\)", text):
            url = urlsplit(href)
            if url.scheme == "https":
                continue
            dest = doc.parent / unquote(url.path) if url.path else doc
            if url.scheme or url.netloc or not dest.resolve().is_relative_to(Path.cwd()):
                sys.exit(f"Nonportable link in {doc}: {href}")
            if not dest.is_file():
                sys.exit(f"Missing file linked from {doc}: {href}")
            if url.fragment and f'id="{url.fragment}"' not in dest.read_text(encoding="utf8"):
                sys.exit(f"Missing anchor in {doc}: {href}")
    ids = re.findall(r"^\| (P\d+)\s", docs[1].read_text(encoding="utf8"), re.MULTILINE)
    if len(ids) != len(set(ids)) or not {f"P{i:02}" for i in range(1, 16)} <= set(ids):
        sys.exit("Check task IDs in the task book for missing or duplicate entries.")
    print(f"Checked README, task book, local links and {len(ids)} task IDs.", flush=True)


FINAL_PHASES = []
P10 = Path("examples/p10-literature")


def collect_python(script, results, env=None, cwd=None):
    # Isolate modules with colliding names, as in the original script invocations.
    subprocess.run([sys.executable, "-I", Path(__file__).resolve(), "--unittest", script,
                    results/"python.json"], cwd=cwd, env=env, check=True)


def unittest_main(script, output):
    sys.dont_write_bytecode = True
    spec = importlib.util.spec_from_file_location(script.stem, script)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    rows = json.loads(output.read_bytes()) if output.exists() else []

    class Result(unittest.TextTestResult):
        def stopTest(self, test):
            def has(entries):
                return any(t is test or getattr(t, "test_case", None) is test for t, _ in entries)
            status = ("error" if has(self.errors) else
                      "failed" if has(self.failures) or test in self.unexpectedSuccesses else
                      "skipped" if has(self.skipped) else
                      "expected_failure" if has(self.expectedFailures) else "passed")
            rows.append({"file": script.as_posix(), "class": type(test).__qualname__,
                         "name": test._testMethodName, "status": status})
            super().stopTest(test)

    run = unittest.TextTestRunner(resultclass=Result, verbosity=2)
    def local_tests(suite):
        for case in suite:
            if isinstance(case, unittest.TestSuite):
                yield from local_tests(case)
            else:
                method = inspect.unwrap(getattr(type(case), case._testMethodName))
                if (type(case).__module__ == module.__name__ and
                        Path(inspect.getsourcefile(method)).resolve() == script.resolve()):
                    yield case

    suite = unittest.defaultTestLoader.loadTestsFromModule(module)
    result = run.run(unittest.TestSuite(local_tests(suite)))
    output.write_text(json.dumps(rows, ensure_ascii=False, indent=2))
    if not result.wasSuccessful():
        sys.exit(1)


def go_tests(folder, log):
    command = ["go", "test", "-count=1", "-json", "-timeout=30m", "./..."]
    pending = {}
    with subprocess.Popen(command, cwd=folder, stdout=subprocess.PIPE) as proc:
        for line in proc.stdout:
            log.write(line)
            event = json.loads(line)
            action = event["Action"]
            pkg = event.get("Package") or event.get("ImportPath")
            test = event.get("Test")
            if action.startswith("build-"):
                print(pkg, event.get("Output", action).rstrip(), flush=True)
            elif action == "output":
                pending.setdefault((pkg, test), []).append(event["Output"])
            elif action in ("pass", "fail", "skip"):
                output = pending.pop((pkg, test), [])
                if action == "fail":
                    print("FAIL", pkg, test or "", flush=True)
                    # A panic can terminate a package without a terminal test event.
                    if not test:
                        for key in list(pending):
                            if key[0] == pkg:
                                print("unfinished", *key)
                                output.extend(pending.pop(key))
                    print("".join(output), end="", flush=True)
                elif not test:
                    print(action.upper(), pkg, flush=True)
        status = proc.wait()
        if status:
            raise subprocess.CalledProcessError(status, command)


def normalize_vitest(path, desktop):
    report = json.loads(path.read_bytes())
    root = desktop.resolve()
    for suite in report["testResults"]:
        file = Path(suite["name"])
        try:
            relative = (root/file).resolve().relative_to(root)
        except ValueError:
            sys.exit(f"vitest file outside desktop: {file}")
        suite["name"] = (Path("desktop")/relative).as_posix()
    path.write_text(json.dumps(report, ensure_ascii=False))


def check_go(files, results):
    modules = [p.parent for p in files if p.name == "go.mod" and "vendor" not in p.parts]
    if not modules:
        print("Go checks not applicable: no go.mod in this snapshot.")
        return
    if not shutil.which("go"):
        sys.exit("Go module found. Install Go on this Mac before pushing.")
    for folder in modules:
        for command in ("build", "test", "vet"):
            print(f"{folder} | go {command} ./...", flush=True)
            if command == "test":
                with (results/"go.json").open("ab") as log:
                    go_tests(folder, log)
            else:
                subprocess.run(["go", command, "./..."], cwd=folder, check=True)


def check_p07(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p07-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        subprocess.run(["go", "build", "-o", str(Path(tmp) / "ariadne"), "./cmd/ariadne"], env=env, check=True)
        for script in ("p07-app/check.py", "p07-deliberation/check.py", "p07-deliberation/acceptance/check.py",
                       "p07-app/test_app.py", "p07-deliberation/test_deliberation.py"):
            print(f"examples/{script}", flush=True)
            if Path(script).name.startswith("test_"):
                collect_python(Path("examples")/script, results, env)
            else:
                subprocess.run([sys.executable, "-I", f"examples/{script}"], env=env, check=True)


def check_p08():
    for script in ("check.py", "acceptance/check.py", "test_night.py"):
        print(f"examples/p08-night/{script}", flush=True)
        subprocess.run([sys.executable, "-I", f"examples/p08-night/{script}"], check=True)
    subprocess.run(["go", "test", "-count=1", "./internal/night/..."], check=True)


def check_p10(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p10-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        # The comparison, generation and live-run tests each build their own binary under tmp.
        subprocess.run([sys.executable, "-I", P10/"check.py"], env=env, check=True)
        subprocess.run([sys.executable, "-I", P10/"compare.py"], env=env, check=True)
        for path in sorted(P10.glob("test_*.py")):
            collect_python(path, results, env)


P11 = Path("examples/p11-coding")


def verify_p11(rows, scope):
    from hashlib import sha256
    path = P11/"acceptance/mandatory.json"
    payload = path.read_bytes()
    def identity(row):
        return row["file"], row["class"], row["name"]
    mandatory = [identity(t) for t in json.loads(payload)]
    if not mandatory or len(set(mandatory)) != len(mandatory):
        raise ValueError("P11 empty or duplicate mandatory identity")
    owners = {}
    for key, plan in scope.items():
        if plan["scope"] != "in_round":
            continue
        fixtures = [identity(t) for t in plan["tests"] if t["type"] == "fixture"]
        if not fixtures:
            raise ValueError(f"{key} missing fixture identity")
        for item in fixtures:
            if item not in mandatory or fixtures.count(item) != 1:
                raise ValueError(f"{key} unregistered or duplicate fixture {item}")
            owners.setdefault(item, []).append(key)
    collected = {}
    for row in rows:
        if row["file"].startswith(str(P11)+"/test_"):
            collected.setdefault(identity(row), []).append(row["status"])
    for item in mandatory + sorted(collected.keys() - set(mandatory)):
        states = collected.get(item, [])
        if item not in mandatory or states != ["passed"]:
            keys = " ".join(owners.get(item, ["P11"]))
            raise ValueError(f"{keys} fixture {item} {states or 'missing'}")
    if sha256(payload).hexdigest() != "0b5074e4d2d64b552311ecf9a3575d53ebb09ea4332e34e289ae16d12a4b9de8":
        raise ValueError("P11 mandatory.json sha256")


def check_p11(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p11-") as tmp:
        cli = Path(tmp)/"ariadne"
        env = dict(os.environ, TMPDIR=tmp, ARIADNE_BIN=str(cli))
        subprocess.run(["go", "build", "-o", cli, "./cmd/ariadne"], env=env, check=True)
        output = results/"python.json"
        rows = []
        failures = []
        for script in [P11/"check.py", *sorted(P11.glob("test_*.py"))]:
            report = results/("p11-" + script.stem + ".json")
            report.unlink(missing_ok=True)
            process = subprocess.run([sys.executable, "-I", script, "--json", report], env=env)
            if process.returncode:
                failures.append(str(script))
            if not report.exists():
                failures.append(f"missing report for {script}")
                continue
            data = json.loads(report.read_bytes())
            if data["kind"] != "python" or data["file"] != script.as_posix() or not data["tests"]:
                failures.append(f"Invalid P11 report for {script}")
            names = set()
            for result in data["tests"]:
                name = result["name"]
                if not name or name in names or result["outcome"] != "passed":
                    failures.append(f"Invalid P11 result for {script} {name}")
                names.add(name)
                cls, _, method = name.rpartition(".")
                rows.append({"file": data["file"], "class": cls, "name": method, "status": result["outcome"]})
        try:
            verify_p11(rows, json.loads((P11/"acceptance/scope.json").read_bytes()))
        except ValueError as exc:
            sys.exit(str(exc))
        if failures:
            sys.exit(" | ".join(failures))
        previous = json.loads(output.read_bytes()) if output.exists() else []
        others = [row for row in previous if not row["file"].startswith(P11.as_posix()+"/")]
        output.write_text(json.dumps(others + rows, ensure_ascii=False, indent=2))


def acceptance_p11(results=None):
    cmd = [sys.executable, "-I", P11/"acceptance/check.py"]
    if results is not None:
        cmd.extend(["--results", results])
    if "p11" in FINAL_PHASES:
        cmd.append("--final")
    for phase in FINAL_PHASES:
        cmd.extend(["--phase", phase])
    subprocess.run(cmd, check=True)


P12 = Path("examples/p12-experiment")


def p12_ledger(results=None):
    cmd = [sys.executable, "-I", P12/"acceptance/check.py"]
    if results is not None:
        cmd.extend(["--results", results])
    for phase in FINAL_PHASES:
        cmd.extend(["--phase", phase])
    if "p12" in FINAL_PHASES:
        cmd.append("--final")
    return cmd


def check_p12(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p12-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        # Collect only this invocation before appending to the shared report.
        local = Path(tmp)/"python.json"
        rows = []
        for cmd in ([sys.executable, "-I", P12/"check.py"], p12_ledger()+["--suite"]):
            subprocess.run(cmd, check=True, env=env)
            rows.append({"file": cmd[2].as_posix(), "class": "Checker",
                         "name": "main", "status": "passed"})
        local.write_text(json.dumps(rows))
        for script in sorted(P12.glob("test_*.py")):
            collect_python(script, Path(tmp), env)
        subprocess.run([sys.executable, "-I", P12/"acceptance/check.py", "--fixture", local],
                       env=env, check=True)
        shared = results/"python.json"
        previous = json.loads(shared.read_bytes()) if shared.exists() else []
        shared.write_text(json.dumps(previous + json.loads(local.read_bytes()), ensure_ascii=False, indent=2))


P13 = Path("examples/p13-paper")


def check_p13(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p13-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        subprocess.run([sys.executable, "-I", P13/"check.py"], env=env, check=True)
        for path in sorted(P13.glob("test_*.py")):
            collect_python(path, results, env)
        cmd = [sys.executable, "-I", P13/"acceptance/check.py", "--fixtures", results/"python.json"]
        if "p13" in FINAL_PHASES:
            cmd.append("--final")
        subprocess.run(cmd, env=env, check=True)


P14 = Path("examples/p14-atlas")


def check_p14(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p14-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        report = results/"p14-check.json"
        subprocess.run([sys.executable, "-I", P14/"check.py", "--json", report], env=env, check=True)
        data = json.loads(report.read_bytes())
        if data != {"kind": "python", "file": (P14/"check.py").as_posix(),
                    "tests": [{"name": "check", "outcome": "passed"}]}:
            sys.exit("P14 check.py missing or unsuccessful result")
        python = results/"python.json"
        # Only this invocation may satisfy the pinned P14 identities.
        current = Path(tmp)/"python.json"
        current.write_text(json.dumps([{"file": data["file"], "class": "Checker",
                                       "name": "check", "status": "passed"}]))
        failures = []
        for path in sorted(P14.glob("test_*.py")):
            try:
                collect_python(path, current.parent, env)
            except subprocess.CalledProcessError as error:
                failures.append(error)
        subprocess.run([sys.executable, "-I", P14/"acceptance/check.py", "--fixtures", current],
                       env=env, check=True)
        if failures:
            raise failures[0]
        prior = json.loads(python.read_bytes()) if python.exists() else []
        rows = [row for row in prior if not row["file"].startswith(P14.as_posix()+"/")]
        rows.extend(json.loads(current.read_bytes()))
        python.write_text(json.dumps(rows, ensure_ascii=False, indent=2))


def acceptance_p14(results=None):
    cmd = [sys.executable, "-I", P14/"acceptance/check.py"]
    if results is not None:
        cmd.extend(["--results", results])
    if "p14" in FINAL_PHASES:
        cmd.append("--final")
    subprocess.run(cmd, check=True)


P15 = Path("examples/p15-judgment")


def acceptance_p15(results=None, python=None):
    cmd = [sys.executable, "-I", P15/"acceptance/check.py"]
    if results is not None:
        cmd.extend(["--results", results])
    if python is not None:
        cmd.extend(["--python", python])
    for phase in FINAL_PHASES:
        cmd.extend(["--phase", phase])
    if "p15" in FINAL_PHASES:
        cmd.append("--final")
    subprocess.run(cmd, check=True)


def check_p15(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-p15-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        report = Path(tmp)/"check.json"
        subprocess.run([sys.executable, "-I", P15/"check.py", "--json", report], env=env, check=True)
        data = json.loads(report.read_bytes())
        path = results/"python.json"
        rows = json.loads(path.read_bytes()) if path.exists() else []
        rows.extend({"file": data["file"], "class": "Check", "name": t["name"], "status": t["outcome"]}
                    for t in data["tests"])
        path.write_text(json.dumps(rows, ensure_ascii=False, indent=2))
        for script in sorted(P15.glob("test_*.py")):
            collect_python(script, results, env)
        acceptance_p15(python=path)


S01 = Path("examples/s01-details")


def check_s01(results):
    with tempfile.TemporaryDirectory(prefix="ariadne-s01-") as tmp:
        env = dict(os.environ, TMPDIR=tmp)
        subprocess.run([sys.executable, "-I", S01/"check.py"], env=env, check=True)
        for path in sorted(S01.glob("test_*.py")):
            collect_python(path, results, env)
        subprocess.run([sys.executable, "-I", S01/"acceptance/check.py", "--python",
                        results/"python.json"], env=env, check=True)


def acceptance_s01(results=None):
    cmd = [sys.executable, "-I", S01/"acceptance/check.py"]
    if results is not None:
        cmd.extend(["--results", results])
    if "s01" in FINAL_PHASES:
        cmd.append("--final")
    subprocess.run(cmd, check=True)


def acceptance(results):
    cmd = [sys.executable, "-I", P10/"acceptance/check.py", "--results", results]
    if "p10" in FINAL_PHASES:
        cmd.append("--final")
    subprocess.run(cmd, check=True)


def check_desktop(results):
    for tool in ("node", "npm"):
        if not shutil.which(tool):
            sys.exit(f"Desktop package found. Install {tool} on this Mac before pushing.")
    with tempfile.TemporaryDirectory(prefix="ariadne-desktop-") as tmp:
        root = Path(tmp)
        binary = root / "ariadne"
        runs, workspace = root / "runs", root / "workspace"
        runs.mkdir()
        workspace.mkdir()
        print(f". | go build -o {binary} ./cmd/ariadne", flush=True)
        subprocess.run(["go", "build", "-o", str(binary), "./cmd/ariadne"], check=True)
        env = dict(os.environ, ARIADNE_BIN=str(binary), ARIADNE_RUNS=str(runs),
                   ARIADNE_WORKSPACE=str(workspace))
        for args in (
            ["ci", "--prefer-offline", "--no-audit", "--no-fund"],
            ["run", "typecheck"], ["test"], ["run", "build"], ["run", "test:e2e"],
        ):
            if args == ["test"]:
                args.extend(["--", "--reporter=default", "--reporter=json",
                             f"--outputFile.json={results/'vitest.json'}"])
            if args == ["run", "test:e2e"]:
                env["PLAYWRIGHT_JSON_OUTPUT_FILE"] = str(results/"playwright.json")
                args.extend(["--", "--reporter=list,json"])
            print(f"desktop | npm {' '.join(args)}", flush=True)
            subprocess.run(["npm", *args], cwd="desktop", env=env, check=True)
            if args[0] == "test":
                normalize_vitest(results/"vitest.json", Path("desktop"))


# Every suite builds its own binary and temporary files, so they do not depend on
# each other. The order here is only the order of the report.
SUITES = ["p07", "p08", "p09_layout", "p10", "p11", "p12", "p13", "p14", "p15", "s01"]


def run_suite(name, folder):
    check = globals()["check_" + name]
    if name in ("p08", "p09_layout"):
        check()
    else:
        check(folder)


def check_suites(results, root):
    """Run the suites side by side. Each writes its own reports, merged afterwards."""
    def child(name):
        folder = root/name
        folder.mkdir()
        run = subprocess.run([sys.executable, "-I", Path(__file__).resolve(), "--suite", name, folder],
                             stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        return name, folder, run

    failed, rows = [], []
    with ThreadPoolExecutor(4) as pool:
        for name, folder, run in pool.map(child, SUITES):
            print(f"== {name} exit {run.returncode}", flush=True)
            sys.stdout.buffer.write(run.stdout)
            sys.stdout.flush()
            if run.returncode:
                failed.append(name)
            for path in sorted(folder.iterdir()):
                if path.name == "python.json":
                    rows.extend(json.loads(path.read_bytes()))
                elif (results/path.name).exists():
                    sys.exit(f"Two suites wrote {path.name}")
                else:
                    shutil.copyfile(path, results/path.name)
    if failed:
        sys.exit("Failed suites: " + " ".join(failed))
    (results/"python.json").write_text(json.dumps(rows, ensure_ascii=False, indent=2))


def check_p09_layout():
    subprocess.run(["python3", "-I", "examples/p09-layout/check.py", "--self-test"], check=True)
    subprocess.run(["python3", "-I", "examples/p09-layout/test_layout.py", "-v"], check=True)
    subprocess.run(["python3", "-I", "examples/p09-layout/acceptance/check.py"], check=True)


if __name__ == "__main__":
    if sys.argv[1:2] == ["--unittest"]:
        unittest_main(Path(sys.argv[2]), Path(sys.argv[3]))
        sys.exit(0)
    if sys.argv[1:2] == ["--suite"]:
        run_suite(sys.argv[2], Path(sys.argv[3]))
        sys.exit(0)
    if sys.platform != "darwin":
        sys.exit("Run the checks on macOS.")
    files = sorted(p for p in Path(".").rglob("*") if p.is_file() or p.is_symlink())
    check_paths(files)
    hook = Path(".githooks/pre-push")
    if not hook.is_file() or not os.access(hook, os.X_OK):
        sys.exit("The tracked pre-push hook must be executable.")
    subprocess.run(["/bin/sh", "-n", str(hook)], check=True)
    check_docs()
    desktop = Path("desktop/package.json") in files
    if desktop:
        for name in ("ARIADNE_BIN", "ARIADNE_RUNS", "ARIADNE_WORKSPACE"):
            os.environ.pop(name, None)
    with tempfile.TemporaryDirectory(prefix="ariadne-results-") as tmp:
        results = Path(os.environ.get("ARIADNE_CI_RESULTS") or tmp).resolve()
        results.mkdir(parents=True, exist_ok=True)
        if any(results.iterdir()):
            sys.exit(f"CI results directory must be empty: {results}")
        check_go(files, results)
        with tempfile.TemporaryDirectory(prefix="ariadne-suites-") as suites:
            check_suites(results, Path(suites))
        if desktop:
            check_desktop(results)
        acceptance(results)
        acceptance_p11(results)
        subprocess.run(p12_ledger(results), check=True)
        subprocess.run([sys.executable, "-I", P13/"acceptance/check.py", "--results", results,
                        *(["--final"] if "p13" in FINAL_PHASES else [])], check=True)
        acceptance_p14(results)
        acceptance_p15(results)
        acceptance_s01(results)
