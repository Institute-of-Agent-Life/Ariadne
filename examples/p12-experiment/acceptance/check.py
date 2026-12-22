"""Synthetic P12 ledger. A test identity includes its runner and location."""
import argparse
import ast
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "08f060289616587dce702b2bf9060983601466089fb672550d9f12f57ed696f4"
FIXTURE_PIN = "80731a242019515b57f75fd4784f20956b88b160fbec56345e24cd2ae70ef29e"
REQUIRED = set("""R11.02 R11.03 R11.04 R11.05 R11.06 R11.07 R11.08 R11.09 R11.10 R11.11 R11.12 R11.13
R12.01 R12.02 R12.03 R12.04 R12.05 R12.06 R12.07 R12.08 R12.09 R12.10 R12.11/materials
R12.12 R12.13 R12.14 T05/speed-urgency-measured T05/urgency-manipulated T05/missing-cell
T05/duplicated-item T05/planned-n-blank V202 V300 Q342 Q1322 Q9072 Q9073 Q9074 Q9075
Q9076 Q9077 Q9078 Q9079 Q9080 Q9081 R12.11/recruit-pay real-experiment""".split())
PREVIOUS = {"p10","p11"}
MODULE = "github.com/Institute-of-Agent-Life/Ariadne/"
PROBES = {
    "go": dict(kind="go", package=MODULE+"internal/bounds", name="TestLimitAndConstraints"),
    "vitest": dict(kind="vitest", file="desktop/test/core.test.ts",
                   name="启动参数可覆盖环境，缺项会指出变量名"),
    "playwright": dict(kind="playwright", file="desktop/e2e/startup.spec.ts",
                       name="核心不可用时显示启动原因，不显示模拟运行"),
    "python": {"kind":"python", "file":"examples/p07-app/test_app.py",
               "class":"App", "name":"test_design"},
}


def need(value, why):
    if not value:
        raise ValueError(why)


def unique(pairs):
    need(len(pairs) == len(dict(pairs)), "duplicate key")
    return dict(pairs)


def load(path):
    return json.loads(path.read_bytes(), object_pairs_hook=unique)


def identity(t):
    k = t["kind"]
    return k, t["package" if k == "go" else "file"], t.get("class", ""), t["name"]


def validate_scope(scope):
    need(scope.keys() == REQUIRED, "scope "+str(scope.keys() ^ REQUIRED))
    ids, assertions = set(), set()
    for key, row in scope.items():
        scope_name = {"real-experiment":"real_pending","R12.11/recruit-pay":"deferred"}.get(key,"in_round")
        need(row["scope"]==scope_name,key+" scope")
        kinds_needed = (["core"] if key in ("Q342","Q1322") else ["core","e2e"]) if scope_name=="in_round" else []
        need(row["required_kinds"]==kinds_needed,key+" required kinds")

        need(type(row["tests"]) is list and all(isinstance(t,dict) for t in row["tests"]),key+" tests structure")
        need(bool(row["tests"])==(scope_name=="in_round"),key+" tests presence")
        kinds = {t["type"] for t in row["tests"]}
        need(set(row["required_kinds"]) <= kinds, key+" required kinds")
        if scope_name=="in_round":
            need("fixture" in kinds,key+" missing fixture")
        for t in row["tests"]:
            need(t["type"] in ("fixture","core","e2e") and t["kind"] in PROBES,key+" runner")
            need(t["id"] not in ids,key+" duplicate identity")
            ids.add(t["id"])
            assertion = t.get("assertion","").strip()
            need(assertion and (identity(t),assertion) not in assertions,key+" distinct assertion")
            assertions.add((identity(t),assertion))
            if t["kind"] == "go":
                name = t["name"]
                need(isinstance(name,str) and name.startswith("Test") and
                     not name[4:5].islower() and all(c=="_" or c.isalpha() or
                     unicodedata.category(c)=="Nd" for c in name), f"{key} invalid Go test {name}")
            need(identity(t) != identity(PROBES[t["kind"]]), key+" probe")
            need(t.get("assertion", "").strip(), key+" assertion")
            if t["type"] != "fixture":
                need(t["kind"] in (["go", "vitest"] if t["type"] == "core" else ["playwright"]),
                     key+" wrong runner")
                need("test_acceptance" not in t.get("file", "") and
                     not t.get("file", "").startswith("examples/"), key+" fixture")


def playwright(suites):
    for suite in suites:
        yield from playwright(suite.get("suites", []))
        for spec in suite.get("specs", []):
            need(spec["tests"], "playwright "+spec["file"]+" "+spec["title"]+" not registered")
            for test in spec["tests"]:
                if not test["results"]:
                    yield ("playwright", "desktop/e2e/"+spec["file"], "", spec["title"]), "not run"
                for attempt in test["results"]:
                    status = attempt["status"] if test["expectedStatus"] == "passed" else "unexpected"
                    yield ("playwright", "desktop/e2e/"+spec["file"], "", spec["title"]), status


def registered(scope):
    return {identity(t) for row in scope.values() for t in row["tests"]}


def go_events(path,index):
    packages, finished, started, running, ended = set(), set(), set(), set(), set()
    with path.open() as f:
        for n, line in enumerate(f, 1):
            event = json.loads(line, object_pairs_hook=unique)
            action = event["Action"]
            package = event.get("Package") or event.get("ImportPath")
            name = event.get("Test", "")
            key = ("go", package or "?", "", name)
            location = " ".join(key)+f" line {n} {action}"
            need(action not in ("fail", "build-fail"), location)
            if action == "build-output":
                continue
            need(package and package not in finished, location+" after terminal or missing package")
            packages.add(package)
            if action == "run":
                need(name and key not in started and key not in ended, location+" duplicate run")
                started.add(key)
                running.add(key)
            elif action in ("pass", "skip"):
                if not name:
                    need(action=="pass" or not any(k[:2]==("go",package) for k in index),
                         location+" registered package not passed")
                    finished.add(package)
                    continue
                need(key in started,location+" missing run")
                need(key not in ended, location+" duplicate result")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else "skip"
    need(not running, "go unfinished tests "+str(sorted(running)))
    need(packages==finished, "go unfinished packages "+str(sorted(packages-finished)))


def stream(folder, kind,index):
    path = folder/(kind+".json")
    if kind=="go":
        yield from go_events(path,index)
        return
    report = load(path)
    if kind=="vitest":
        for test in report["testResults"]:
            file = test["name"]
            need(test.get("status")=="passed", "vitest "+file+" status "+str(test.get("status")))
            for case in test["assertionResults"]:
                key = ("vitest", file, "", case["fullName"])
                status = case.get("status")
                need(status in ("passed","skipped","todo"), " ".join(key)+" "+str(status))
                yield key, status
        need(report.get("success") is True, "vitest success")
        for counter in ("numFailedTests","numFailedTestSuites"):
            need(report.get(counter,0)==0, "vitest "+counter)
    elif kind=="playwright":
        yield from playwright(report["suites"])
        diagnostics = []
        if report.get("errors"):
            diagnostics.append("playwright errors "+str(report["errors"]))
        actual = defaultdict(int)
        for _,status in playwright(report["suites"]):
            actual[{"passed":"expected","skipped":"skipped"}.get(status,"unexpected")] += 1
        stats = report.get("stats")
        if (not isinstance(stats,dict) or any(type(stats.get(k)) is not int or stats[k]!=actual[k]
                for k in ("unexpected","expected","skipped","flaky")) or actual["unexpected"]):
            diagnostics.append("playwright stats.unexpected or counts mismatch")
        need(not diagnostics," / ".join(diagnostics))
    else:
        for t in report:
            key = ("python", t["file"], t["class"], t["name"])
            status = t.get("status")
            need(status in ("passed","skipped"), " ".join(key)+" "+str(status))
            yield key, status


def verify_results(folder, tests, index):
    results = defaultdict(list)
    errors = []
    for kind in PROBES:
        try:
            for key, status in stream(folder,kind,index):
                results[key].append(status)
        except (ValueError, KeyError, TypeError, OSError, AttributeError) as exc:
            names = [t["id"]+" "+t["name"] for t in tests if "id" in t and
                     (t["name"] in str(exc) or (kind=="go" and t["kind"]=="go" and t["package"] in str(exc)))]
            errors.append(" ".join(names)+" "+kind+".json "+str(exc))
    required = {identity(t) for t in tests}
    for key in sorted(required | results.keys()):
        statuses = results[key]
        names = [t["id"] for t in tests if "id" in t and identity(t)==key]
        location = " ".join(names)+" "+key[0]+".json "+" ".join(key)
        if key in required or key in index or key[0]=="playwright":
            if statuses!=["passed"]:
                errors.insert(0,location+": "+str(statuses or "missing"))
        elif key[0]=="python":
            if len(statuses)!=1:
                errors.append(location+" duplicate")
    need(not errors," / ".join(errors))


def required_fixture():
    table = ROOT/"fixture.json"
    need(sha256(table.read_bytes()).hexdigest()==FIXTURE_PIN,"fixture.json sha256")
    expected = load(table)
    need(expected,"fixture.json empty")
    return expected


def fixture_map(scope,table):
    pinned = {identity(dict(t,kind="python")) for t in table}
    result = defaultdict(list)
    for key,row in scope.items():
        fixtures = [t for t in row["tests"] if t["type"]=="fixture"]
        need(row["scope"]!="in_round" or fixtures,key+" fixture missing")
        for test in fixtures:
            k = identity(test)
            need(k in pinned,key+" unregistered fixture "+" ".join(k))
            need(key not in result[k[1:]],key+" duplicate fixture "+" ".join(k))
            result[k[1:]].append(key)
    return result


def discovery():
    # A missing module can break collection in other files. Diagnose its own
    # identity first. Only the subsequent actual runner report can prove a pass.
    methods = {}
    mapping = fixture_map(load(ROOT/"scope.json"),required_fixture())
    for t in required_fixture():
        f = REPO/t["file"]
        k = t["file"],t["class"],t["name"]
        label = " ".join(mapping[k]+list(k))
        need(f.is_file(),label+" missing file")
        if t["class"]=="Checker":
            continue
        if f not in methods:
            methods[f] = [(c.name,m.name) for c in ast.parse(f.read_bytes(),filename=str(f)).body
                          if isinstance(c,ast.ClassDef) for m in c.body if isinstance(m,ast.FunctionDef)]
        need(methods[f].count((t["class"],t["name"]))==1,label+" missing or repeated definition")


def fixture(file):
    expected = required_fixture()
    rows = load(file) if file.is_file() else []
    def key(r):
        return r["file"],r["class"],r["name"]
    need(len(set(map(key,expected)))==len(expected),"fixture.json duplicate")
    mapping = fixture_map(load(ROOT/"scope.json"),expected)
    for required in expected:
        outcomes = [r["status"] for r in rows if key(r)==key(required)]
        need(outcomes==["passed"]," ".join(mapping[key(required)]+list(key(required)))+" "+str(outcomes or "missing"))
    print("PASS synthetic P12 mandatory Python",len(expected))


def check(results=None, final=False, phases=()):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    fixture_map(scope,required_fixture())
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest() == PIN, "scope sha256")
    doc = load(ROOT/"p12.json")
    need(set(doc) == {"items", "final"} and type(doc["final"]) is bool, "final")
    need(not final or doc["final"], "final required")
    items = doc["items"]
    need(items.keys() == REQUIRED, "coverage "+str(REQUIRED ^ items.keys()))
    tests = list(PROBES.values())
    for key, plan in scope.items():
        row = items[key]
        s = plan["scope"]
        need(s == row["scope"], key+" scope")
        need(type(row["evidence"]) is list,key+" evidence list")
        status = row["synthetic"]
        if s == "deferred":
            reason = "本輪沒有任何聯絡被試或付款的接口，只產生材料與檢查清單"
            need(status == "n/a" and row.get("reason")==reason and not row["evidence"], key+" deferred")
            continue
        need(status in ("pending", "pass"), key+" status")
        if s == "in_round" and doc["final"]:
            need(status == "pass", key+" final")
        if status == "pending":
            need(row["evidence"] == [], key+" pending")
            continue
        if s == "real_pending":
            proof = row.get("real", {})
            path = (ROOT/proof.get("file", "")).resolve()
            need(path.is_relative_to(ROOT/"real") and path.is_file() and path.stat().st_size
                 and proof.get("sha256") == sha256(path.read_bytes()).hexdigest(), key+" real evidence")
        need(sorted(row["evidence"]) == sorted(t["id"] for t in plan["tests"]), key+" evidence")
        tests.extend(plan["tests"])
        if doc["final"]:
            for t in plan["tests"]:
                paths = ((REPO/t["package"].split(MODULE)[1]).glob("[!.]*_test.go")
                         if t["kind"] == "go" else [REPO/t["file"]])
                need(any(p.is_file() for p in paths), key+" missing file "+str(identity(t)))
    if doc["final"]:
        need(PREVIOUS<=set(phases),"previous FINAL_PHASES "+str(PREVIOUS-set(phases)))
    if results is not None:
        verify_results(results, tests, registered(scope))
    print("PASS synthetic P12", len(items), "final", doc["final"],
          "four probes and evidence verified" if results else "未驗證執行結果")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--results", type=Path)
    parser.add_argument("--final", action="store_true")
    parser.add_argument("--phase",action="append",default=[])
    parser.add_argument("--fixture",type=Path)
    parser.add_argument("--suite",action="store_true")
    args = parser.parse_args()
    try:
        if args.fixture:
            fixture(args.fixture)
        else:
            check(args.results,args.final,args.phase)
            if args.suite:
                discovery()
    except (ValueError, TypeError, KeyError, OSError, AttributeError, IndexError) as error:
        sys.exit(f"FAIL {error}")
