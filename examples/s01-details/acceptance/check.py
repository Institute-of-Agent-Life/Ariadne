"""Synthetic S01 ledger. A test identity includes its runner and location."""
import argparse
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "18edd9f9992b0890cee12620a55c5053fd2e1df85535fae8b781576c63070a11"
PYTHON_PIN = "1866d1247b3732f175103f73cc586503f771d13eebc44770d0e021478a57afc7"
FIXTURES = set("R01.09 R01.10 R01.11 R01.19 R04.05 R09.01/csv-tex R18.06 R09.03 R09.04 R09.05 R09.07 R09.13 R10.08 R18.08/local".split())
EXCEPTIONS = {"R01.12":"檢索沒有合成推導，僅核心與端到端驗證"}
REQUIRED = set("R01.09 R01.10 R01.11 R01.12 R01.19 R04.05 R09.01/csv-tex R09.03 R09.04 R09.05 R09.07 R09.13 R10.08 R18.06 R18.08/local R09.01/dta R18.08/exported".split())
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


def mandatory():
    path = ROOT/"python.json"
    need(sha256(path.read_bytes()).hexdigest()==PYTHON_PIN,"python.json sha256")
    table = load(path)
    names = set()
    for t in table:
        key = identity(dict(t,kind="python"))
        need(all(isinstance(v,str) and v for v in key) and key not in names,"python.json identity "+str(key))
        names.add(key)
    need(names,"empty python.json")
    return names


def python_rows(report):
    need(type(report) is list,"python.json result list")
    for i,t in enumerate(report):
        where=f"python.json.{i}"
        need(type(t) is dict,where+" object")
        for k in ("file","class","name","status"):
            need(type(t.get(k)) is str,where+"."+k+" required string")
            # Another suite may run plain functions, which have no class.
            need(t[k] or k=="class" and not t["file"].startswith("examples/s01-details/"),where+"."+k+" required string")
        need(set(t)=={"file","class","name","status"},where+" result fields")
        yield identity(dict(t,kind="python")),t["status"]


def check_python(path):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest()==PIN,"scope sha256")
    names = mandatory()
    owners = defaultdict(list)
    for item,plan in scope.items():
        for t in plan["tests"]:
            if t["type"]=="fixture":
                owners[identity(t)].append(item)
    results = defaultdict(list)
    report = load(path) if path.exists() else []
    for key,status in python_rows(report):
        if key[1].startswith("examples/s01-details/"):
            results[key].append(status)
    errors = []
    for key in sorted(names | results.keys()):
        if key not in names or results[key]!=["passed"]:
            errors.append(" ".join(owners[key]+list(key))+": "+str(results[key] or "missing"))
    need(not errors,"python.json "+str(errors))
    print("PASS synthetic S01 Python",len(names),"fixtures",len(FIXTURES))


def validate_scope(scope):
    need(type(scope) is dict,"scope.json object")
    for key,row in scope.items():
        need(type(row) is dict and type(row.get("scope")) is str,key+" scope.json object and scope")
        need(type(row.get("required_kinds")) is list,key+" required_kinds list")
        if row["scope"]=="deferred":
            need(type(row.get("reason")) is str,key+" reason string")
    need(scope.keys() == REQUIRED, "scope "+str(scope.keys() ^ REQUIRED))
    need({k for k,v in scope.items() if v["scope"]=="in_round"}==FIXTURES|EXCEPTIONS.keys(),"scope fixture coverage")
    names = mandatory()
    shared = defaultdict(dict)
    for key, row in scope.items():
        need(isinstance(row.get("tests"),list),key+" tests list")
        need(row["scope"] in ("deferred","real_pending","in_round"),key+" scope")
        if row["scope"] == "deferred":
            need(row["tests"] == [] and row["required_kinds"] == [],key+" deferred")
            continue
        need(row["required_kinds"] == ["core","e2e"],key+" minimum")
        for t in row["tests"]:
            need(isinstance(t,dict) and isinstance(t.get("kind"),str) and t["kind"] in PROBES,key+" runner")
            for field in ("name","type","id","assertion","package" if t["kind"]=="go" else "file"):
                need(isinstance(t.get(field),str) and t[field].strip(),key+" "+field+" string")
            need(isinstance(t.get("class",""),str),key+" class string")
            need(t.get("package" if t["kind"]=="go" else "file"),key+" location")
            need(t.get("assertion","").strip(),key+" assertion")
            seen = shared[identity(t)]
            need(t["assertion"] not in seen.values(),key+" "+str(list(seen))+" shared assertion")
            seen[key] = t["assertion"]
        fixtures = [t for t in row["tests"] if t["type"]=="fixture"]
        need(bool(fixtures)==(key in FIXTURES),key+" fixture required")
        for test in fixtures:
            need(identity(test) in names,key+" fixture "+str(identity(test)))
        for field in (identity, lambda t:t["id"]):
            need(len({field(t) for t in row["tests"]})==len(row["tests"]), key+" duplicate")
        kinds = {t["type"] for t in row["tests"]}
        need(set(row["required_kinds"]) <= kinds, key+" required kinds")
        for t in row["tests"]:
            if t["kind"] == "go":
                name = t["name"]
                need(isinstance(name,str) and name.startswith("Test") and
                     not name[4:5].islower() and all(c=="_" or c.isalpha() or
                     unicodedata.category(c)=="Nd" for c in name), f"{key} invalid Go test {name}")
            need(identity(t) != identity(PROBES[t["kind"]]), key+" probe")
            need(t["type"] in ("core","e2e","fixture"),key+" type")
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
    index=defaultdict(list)
    for key,row in scope.items():
        for t in row["tests"]:
            index[identity(t)].append(key)
    return index


def go_events(path,index):
    packages, finished, started, running, ended = set(), set(), set(), set(), set()
    with path.open() as f:
        for n, line in enumerate(f, 1):
            event = json.loads(line, object_pairs_hook=unique)
            action = event["Action"]
            package = event.get("Package") or event.get("ImportPath")
            name = event.get("Test", "")
            key = ("go", package or "?", "", name)
            location = " ".join(index.get(key,[])+list(key))+f" line {n} {action}"
            if not name and action in ("skip","fail"):
                for test,owners in index.items():
                    if test[:2]==("go",package):
                        raise ValueError(" ".join(owners+list(test))+" package "+action)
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
                    finished.add(package)
                    continue
                need(key not in ended, location+" duplicate result")
                need(key in running or action=="skip",location+" missing run")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else "skip"
    need(not running, "go unfinished tests "+str(sorted(running)))
    need(packages==finished, "go unfinished packages "+str(sorted(packages-finished)))


def stream(folder, kind, index):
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
    else:
        yield from python_rows(report)


def verify_results(folder, tests, index):
    results = defaultdict(list)
    index=dict(index)
    for probe in PROBES.values():
        index[identity(probe)]=["probe"]
    for kind in PROBES:
        try:
            for key, status in stream(folder,kind,index):
                results[key].append(status)
        except (ValueError, KeyError, TypeError, OSError, AttributeError) as exc:
            raise ValueError(kind+".json "+str(exc)) from exc
    required = {identity(t) for t in tests}
    errors = []
    for key in sorted(required | results.keys()):
        statuses = results[key]
        location = key[0]+".json "+" ".join(index.get(key,[])+list(key))
        if key in required or key in index:
            if statuses!=["passed"]:
                errors.append(location+": "+str(statuses or "missing"))
        elif key[0]=="python":
            if statuses not in (["passed"],["skipped"]):
                errors.append(location+" duplicate or failed "+str(statuses))
    report = load(folder/"playwright.json")
    if report.get("errors"):
        errors.append("playwright errors "+str(report["errors"]))
    count = report.get("stats",{}).get("unexpected")
    failures = sum(status in ("failed","timedOut","interrupted","unexpected")
                   for key,rows in results.items() if key[0]=="playwright" for status in rows)
    if count!=0:
        errors.append("playwright stats.unexpected "+str(count))
    if type(count) is not int or count!=failures:
        errors.append(f"playwright stats.unexpected inconsistent {count} vs {failures}")
    need(not errors," | ".join(errors))


def validate_ledger(scope,doc,final=False):
    need(type(doc) is dict and type(doc.get("items")) is dict,"s01.json.items object")
    need(set(doc) == {"items", "final"} and type(doc["final"]) is bool, "final")
    need(not final or doc["final"], "final required")
    if doc["final"]:
        need((REPO/"ci/checks.py").is_file(),"final prior phases")
        import ast
        tree = ast.parse((REPO/"ci/checks.py").read_bytes())
        phases = [ast.literal_eval(node.value) for node in tree.body if isinstance(node,ast.Assign)
                  and any(getattr(t,"id","")=="FINAL_PHASES" for t in node.targets)]
        need(len(phases)==1 and {"p07","p08","p09","p10","p11"} <= set(phases[0]),"final prior phases")
    items = doc["items"]
    need(items.keys() == REQUIRED, "coverage "+str(REQUIRED ^ items.keys()))
    tests = list(PROBES.values())
    for key, plan in scope.items():
        row = items[key]
        need(type(row) is dict,key+" object")
        evidence = row.get("evidence")
        need(type(evidence) is list and all(type(v) is str and v for v in evidence)
             and len(evidence)==len(set(evidence)),key+" evidence unique string list")
        s = plan["scope"]
        need(s == row["scope"], key+" scope")
        status = row["synthetic"]
        if s == "deferred":
            reason = plan["reason"]
            need(status == "n/a" and row.get("reason")==reason and row["evidence"]==[], key+" deferred")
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
    return tests


def check(results=None, final=False):
    scope=load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest() == PIN, "scope sha256")
    doc=load(ROOT/"s01.json")
    tests=validate_ledger(scope,doc,final)
    items=doc["items"]
    if results is not None:
        verify_results(results, tests, registered(scope))
    print("PASS synthetic S01", len(items), "final", doc["final"],
          "four probes and evidence verified" if results else "未驗證執行結果")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--python", type=Path)
    parser.add_argument("--results", type=Path)
    parser.add_argument("--final", action="store_true")
    args = parser.parse_args()
    try:
        if args.python:
            check_python(args.python)
        else:
            check(args.results, args.final)
    except (ValueError, TypeError, KeyError, OSError, AttributeError, IndexError) as error:
        sys.exit(f"FAIL {error}")
