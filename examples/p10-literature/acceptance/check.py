"""Synthetic P10 ledger. A test identity includes its runner and location."""
import argparse
from collections import Counter, defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "6fc986eacbe0e2c5e3a9a043ae189e24570ac71ccab7b5a732e7e7b52e1ed1e3"
REQUIRED = set("""R01.02 R03.04 R03.06 R04.01 R04.02 R04.04 R04.06/page-image R04.07
R04.08/fixture R04.09 R04.10 R04.11 R04.12 R04.13/model R04.15
R05.01 R05.02 R05.03 R05.04 R05.05 R05.06 R05.07 R05.08 R05.09 R05.10
R05.11 R05.12 R05.13 R05.14 R05.15 T05 V190 V267 R18.02 Q222 Q992
Q5772 Q5777 Q5778 Q5780 Q5781 R04.06/ocr R04.13/manuscript Q5773 Q5774 Q5775
Q5776 Q5779 R04.08/real""".split())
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
    for key, row in scope.items():
        kinds = {t["type"] for t in row["tests"]}
        need(set(row["required_kinds"]) <= kinds, key+" required kinds")
        for t in row["tests"]:
            need(t["kind"] in PROBES,key+" runner")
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
            key = ("playwright", "desktop/e2e/"+spec["file"], "", spec["title"])
            location = " ".join(key)
            need(spec.get("ok") is True,location+" spec.ok")
            need(spec["tests"], location+" not registered")
            for test in spec["tests"]:
                need(test.get("status")=="expected",location+" test.status "+str(test.get("status")))
                need(test["expectedStatus"]=="passed" and test["results"],location+" not run as passed")
                for attempt in test["results"]:
                    need(attempt["status"]=="passed",location+" attempt "+str(attempt["status"]))
                need(len(test["results"])==1,location+" duplicate attempt")
                yield key, "passed"


def registered(scope):
    return {identity(t) for row in scope.values() for t in row["tests"]}


def go_events(path):
    packages, finished = defaultdict(dict), set()
    transitions = {
        "run": (None,"running"), "pause": ("running","paused"), "cont": ("paused","running"),
        "pass": ("running","ended"), "skip": ("running","ended"),
    }
    with path.open() as f:
        for n, line in enumerate(f, 1):
            event = json.loads(line, object_pairs_hook=unique)
            action = event["Action"]
            package = event.get("Package") or event.get("ImportPath")
            name = event.get("Test", "")
            key = ("go", package or "?", "", name)
            location = " ".join(key)+f" line {n} {action}"
            need(action not in ("fail", "build-fail"), location)
            if action=="build-output" and "Test" not in event:
                continue
            need(package and package not in finished, location+" after terminal or missing package")
            tests = packages[package]
            if "Test" in event:
                need(name,location+" empty Test")
                state = tests.get(name)
                if action in ("output","bench"):
                    need(state in ("running","paused"),location+" outside run")
                    continue
                need(action in transitions,location+" unknown test action")
                before,after = transitions[action]
                need(state==before,location+" requires "+str(before)+", got "+str(state))
                tests[name] = after
                if after=="ended":
                    yield key, "passed" if action=="pass" else "skip"
            elif action in ("pass","skip"):
                if action=="skip":
                    need(not tests,location+" package skip with tests "+str(sorted(tests)))
                unfinished = [t for t,state in tests.items() if state!="ended"]
                need(not unfinished,location+" unfinished tests "+str(unfinished))
                finished.add(package)
            else:
                need(action in ("start","output","bench"),location+" missing Test or unknown action")
    for package in packages.keys()-finished:
        unfinished = [t for t,state in packages[package].items() if state!="ended"]
        raise ValueError("go unfinished package "+package+" tests "+str(unfinished))


def counts(report, expected, source):
    for field,total in expected.items():
        need(type(report.get(field)) is int and report[field]==total,
             source+field+" expected "+str(total)+", got "+str(report.get(field)))


def stream(folder, kind):
    path = folder/(kind+".json")
    if kind=="go":
        yield from go_events(path)
        return
    report = load(path)
    if kind=="vitest":
        statuses = Counter()
        for test in report["testResults"]:
            file = test["name"]
            need(test.get("status")=="passed", "vitest "+file+" status "+str(test.get("status")))
            for case in test["assertionResults"]:
                key = ("vitest", file, "", case["fullName"])
                status = case.get("status")
                need(status in ("passed","skipped","todo"), " ".join(key)+" "+str(status))
                statuses[status] += 1
                yield key, status
        counts(report,dict(numTotalTests=sum(statuses.values()),numPassedTests=statuses["passed"],
                           numPendingTests=statuses["skipped"],numTodoTests=statuses["todo"]),"vitest ")
        need(report.get("success") is True, "vitest success")
        for counter in ("numFailedTests","numFailedTestSuites"):
            need(report.get(counter,0)==0, "vitest "+counter)
    elif kind=="playwright":
        need(not report.get("errors"), "playwright errors "+str(report.get("errors")))
        total = 0
        for result in playwright(report["suites"]):
            total += 1
            yield result
        counts(report.get("stats",{}),dict(expected=total,unexpected=0,flaky=0,skipped=0),"playwright stats.")
    else:
        for t in report:
            key = ("python", t["file"], t["class"], t["name"])
            status = t.get("status")
            need(status in ("passed","skipped"), " ".join(key)+" "+str(status))
            yield key, status


def verify_results(folder, tests, index):
    results = defaultdict(list)
    for kind in PROBES:
        try:
            for key, status in stream(folder,kind):
                results[key].append(status)
        except (ValueError, KeyError, TypeError, OSError, AttributeError) as exc:
            raise ValueError(kind+".json "+str(exc)) from exc
    required = {identity(t) for t in tests}
    for key in sorted(required | results.keys()):
        statuses = results[key]
        location = key[0]+".json "+" ".join(key)
        if key in required or key in index or key[0]=="playwright":
            need(statuses==["passed"], location+": "+str(statuses or "missing"))
        elif key[0]=="python":
            need(len(statuses)==1, location+" duplicate")


def check(results=None, final=False):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest() == PIN, "scope sha256")
    doc = load(ROOT/"p10.json")
    need(set(doc) == {"items", "final"} and type(doc["final"]) is bool, "final")
    need(not final or doc["final"], "final required")
    items = doc["items"]
    need(items.keys() == REQUIRED, "coverage "+str(REQUIRED ^ items.keys()))
    tests = list(PROBES.values())
    for key, plan in scope.items():
        row = items[key]
        s = plan["scope"]
        need(s == row["scope"], key+" scope")
        status = row["synthetic"]
        if s == "deferred":
            prefix = {"R04.06/ocr":"依賴後續文字辨識階段","R04.13/manuscript":"依賴後續稿件階段"}
            reason = prefix.get(key,"追問的措辭建議")+"（"+plan["tests"][0]["assertion"]+"）"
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
    if results is not None:
        verify_results(results, tests, registered(scope))
    print("PASS synthetic P10", len(items), "final", doc["final"],
          "four probes and evidence verified" if results else "未驗證執行結果")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--results", type=Path)
    parser.add_argument("--final", action="store_true")
    args = parser.parse_args()
    try:
        check(args.results, args.final)
    except (ValueError, TypeError, KeyError, OSError, AttributeError, IndexError) as error:
        sys.exit(f"FAIL {error}")
