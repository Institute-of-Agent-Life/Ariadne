"""Synthetic P11 ledger. A test identity includes its runner and location."""
import argparse
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "6d52eb89a888075c61de1b38e5a757650545ad0103303d8c73bd731ad390866e"
PREVIOUS = {"p10"}
REQUIRED = set("""R04.03 R06.01 R06.02 R06.03/utf R06.04 R06.05
R06.06 R06.09 R06.10 R06.11 R06.12 R06.13
R06.14 R06.16 R06.17 R07.01 R07.02 R07.04/lexical
R07.04/assistant-fixture R07.05 R07.06 R07.07 R07.08 R07.09
R07.11 R07.12 R07.13 R07.14 R07.16 R07.17
R07.18 R08.01 R08.02 R08.05 R08.06 R08.07
R08.08 R08.09 R08.11 R08.12 R08.13 R08.15
R08.16 T02 T03 V179 V193 Q112
Q252 R06.03/other-encodings R07.04/assistant-real real-assistant-coding""".split())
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
    assertions=defaultdict(set)
    for key, row in scope.items():
        required = (["core"] if key in ("Q112", "Q252") else ["core", "e2e"]) if row["scope"]=="in_round" else []
        need(row["required_kinds"]==required,key+" required kinds")
        kinds = {t["type"] for t in row["tests"]}
        need(len({identity(t) for t in row["tests"]})==len(row["tests"]),key+" duplicate identity")
        need(set(row["required_kinds"]) <= kinds, key+" required kinds")
        if row["scope"]=="in_round":
            need(any(t["type"]=="fixture" and t["kind"]=="python" for t in row["tests"]),key+" fixture")
        for t in row["tests"]:
            need(t["kind"] in PROBES,key+" runner")
            if t["kind"] == "go":
                name = t["name"]
                need(isinstance(name,str) and name.startswith("Test") and
                     not name[4:5].islower() and all(c=="_" or c.isalpha() or
                     unicodedata.category(c)=="Nd" for c in name), f"{key} invalid Go test {name}")
            need(identity(t) != identity(PROBES[t["kind"]]), key+" probe")
            need(t.get("assertion", "").strip(), key+" assertion")
            need(t["assertion"] not in assertions[identity(t)],key+" shared assertion")
            assertions[identity(t)].add(t["assertion"])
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


def go_events(path):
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
                    # go test also emits skip for unrelated packages with no tests.
                    need(action=="pass" or not any(k[1]==package for k in started), location)
                    finished.add(package)
                    continue
                need(key not in ended, location+" duplicate result")
                need(action!="pass" or key in running,location+" pass without run")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else "skip"
    need(not running, "go unfinished tests "+str(sorted(running)))
    need(packages==finished, "go unfinished packages "+str(sorted(packages-finished)))


def stream(folder, kind):
    path = folder/(kind+".json")
    if kind=="go":
        yield from go_events(path)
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
    problems=[]
    required = {identity(t) for t in tests}
    for key in sorted(required | results.keys()):
        statuses = results[key]
        location = key[0]+".json "+" ".join(key)
        if key in required or key in index or key[0]=="playwright":
            if statuses!=["passed"]:
                problems.append(location+": "+str(statuses or "missing"))
        elif key[0]=="python":
            need(len(statuses)==1, location+" duplicate")
    report=load(folder/"playwright.json")
    if report.get("errors"):
        problems.append("playwright errors "+str(report["errors"]))
    count=report.get("stats",{}).get("unexpected")
    if type(count) is not int or count!=0:
        problems.append("playwright stats.unexpected="+str(count))
    need(not problems," | ".join(problems))


def check(results=None, final=False, phases=()):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest() == PIN, "scope sha256")
    doc = load(ROOT/"p11.json")
    need(set(doc) == {"items", "final"} and type(doc["final"]) is bool, "final")
    need(not final or doc["final"], "final required")
    if doc["final"]:
        need(PREVIOUS <= set(phases),"final requires "+str(sorted(PREVIOUS)))
    items = doc["items"]
    need(items.keys() == REQUIRED, "coverage "+str(REQUIRED ^ items.keys()))
    tests = list(PROBES.values())
    for key, plan in scope.items():
        row = items[key]
        s = plan["scope"]
        need(s == row["scope"], key+" scope")
        need(isinstance(row.get("evidence"), list), key+" evidence list")
        status = row["synthetic"]
        if s == "deferred":
            reason = "標準庫沒有解碼器，報告「不支援的編碼」並保留原檔"
            need(status == "n/a" and row.get("reason")==reason and not row["evidence"], key+" deferred")
            continue
        need(status in ("pending", "pass"), key+" status")
        if s == "in_round" and doc["final"]:
            need(status == "pass", key+" final")
        if status == "pending":
            need("real" not in row,key+" pending real evidence")
            need(row["evidence"] == [], key+" pending")
            continue
        if s == "real_pending":
            proof = row.get("real", {})
            path = (ROOT/proof.get("file", "")).resolve()
            need(not (ROOT/"real").is_symlink() and path.is_relative_to(ROOT/"real") and path.is_file() and path.stat().st_size
                 and proof.get("sha256") == sha256(path.read_bytes()).hexdigest(), key+" real evidence")
        need(sorted(row["evidence"]) == sorted(t["id"] for t in plan["tests"]), key+" evidence")
        tests.extend(plan["tests"])
        if doc["final"]:
            for t in plan["tests"]:
                paths = ((REPO/t["package"].split(MODULE)[1]).glob("[!.]*_test.go")
                         if t["kind"] == "go" else [REPO/t["file"]])
                need(any(p.is_file() for p in paths), key+" missing file "+str(identity(t)))
    if results is not None:
        try:
            verify_results(results, tests, registered(scope))
        except ValueError as exc:
            affected = [key for key, plan in scope.items()
                        if any(t["name"] in str(exc) for t in plan["tests"])]
            raise ValueError(" ".join(affected)+" "+str(exc)) from exc
    print("PASS synthetic P11", len(items), "final", doc["final"],
          "four probes and evidence verified" if results else "未驗證執行結果")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--results", type=Path)
    parser.add_argument("--final", action="store_true")
    parser.add_argument("--phase",action="append",default=[])
    args = parser.parse_args()
    try:
        check(args.results, args.final, args.phase)
    except (ValueError, TypeError, KeyError, OSError, AttributeError, IndexError) as error:
        sys.exit(f"FAIL {error}")
