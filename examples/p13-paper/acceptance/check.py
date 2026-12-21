"""Synthetic P13 ledger. A test identity includes its runner and location."""
import argparse
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "10e23bc32a68c6a09e8aa06c8a37632d9a3d925eb044dc2a9a671068798ffd85"
FIXTURE_PIN = "56fcf382824cc7b775ebb3aa718454eea2d864656f3761b49d3e6ba2afa8b55a"
REQUIRED = set("""R16.01 R16.02 R16.03 R16.04 R16.05 R16.06 R16.07 R16.08 R16.09 R16.10 R16.11 R16.12 R16.13
R03.13 R18.07 T08/rule-in-two-studies T08/stop-and-fork T08/accept-one-result-sentence
T08/single-pane-and-back T08/states-kept V285 V287 V288 Q1172 Q1192 Q1202 Q7572 Q7573 Q7574
Q7575 Q7577 Q7578 Q7579 Q7580 Q7581 Q7772 Q7773 Q7774 Q7775 Q7776 Q7777 Q7778 Q7779 Q7780
Q7781 Q7872 Q7873 Q7874 Q7875 Q7876 Q7877 Q7878 Q7879 Q7880 Q7881 C15/preview-ok-member-added
C15/csv-only-sidecar-kept C15/levers-as-support-role C15/rerun-without-declared-source
C15/one-proposal-two-trusted-runs C15/one-element-two-parts C15/two-runs-same-bytes
C15/figure-title-only C15/figure-unit-only C15/figure-font-only C15/incoming-move-and-edit
C15/split-across-chapters C15/only-counterevidence-deleted C15/two-items-overlap
C15/withdrawn-twice-one-settled C15/revoke-between-check-and-rename
C15/revoke-after-committed-recover C15/secondhand-plus-partial-firsthand
C15/all-unchecked-unrelated C15/post-hoc-under-old-id C15/choose-before-shared-check-done
C15/free-text-claims-done C15/withdrawal-found-without-registration
C17/preview-ok-estimate-changes C17/one-of-two-upstream-outputs C17/reselect-a2-redo-downstream
C17/ruleset-withdrawal-reaches-figure C17/plot-script-drops-group C17/two-incoming-same-base
C17/split-85-15-moved-apart C17/one-of-two-assertions-accepted C17/overlap-same-text
C17/reverse-lookup-under-lock C17/revoke-committed-vs-export C17/cite-not-estimable-cell
C17/unbound-direction-word C17/new-meaning-combination C17/same-check-proposal-and-step
C17/numbers-in-free-text C17/none-level-source-study C17/abandon-then-render Q7576
Q7774/wording Q7873/wording real-paper""".split())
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
                    names=sorted(k[-1] for k in started if k[1]==package)
                    need(action=="pass" or not names, location+" skipped package "+str(names))
                    finished.add(package)
                    continue
                need(key not in ended, location+" duplicate result")
                need(key in running, location+" missing run")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else "skip"
    need(not running, "go unfinished tests "+str(sorted(running)))
    unfinished=packages-finished
    need(not unfinished, "go unfinished packages "+str(sorted(unfinished))+
         " tests "+str(sorted(k for k in started if k[1] in unfinished)))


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
        outcomes=list(playwright(report["suites"]))
        failures=[" ".join(k)+" "+str(status) for k,status in outcomes if status!="passed"]
        if report.get("errors"):
            failures.append("playwright errors "+str(report["errors"]))
        if report.get("stats",{}).get("unexpected",0)!=0:
            failures.append("playwright stats.unexpected")
        need(not failures," | ".join(failures))
        yield from outcomes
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


def verify_fixture(rows):
    path = ROOT/"fixtures.json"
    need(sha256(path.read_bytes()).hexdigest()==FIXTURE_PIN,"fixtures.json sha256")
    required = load(path)
    need(required, "empty fixture registration")
    seen = defaultdict(list)
    for row in rows:
        seen[identity(dict(row,kind="python"))].append(row["status"])
    pinned = [identity(dict(t,kind="python")) for t in required]
    need(len(set(pinned))==len(pinned),"fixtures.json duplicate identity")
    for owner,plan in load(ROOT/"scope.json").items():
        if plan["scope"]!="in_round":
            continue
        fixtures=[identity(t) for t in plan["tests"] if t["type"]=="fixture"]
        need(fixtures, owner+" missing fixture")
        for key in fixtures:
            need(key in pinned,owner+" missing fixture registration "+" ".join(key))
            need(seen[key]==["passed"],owner+" python.json "+" ".join(key)+" "+str(seen[key] or "missing"))
    for key in pinned:
        need(seen[key]==["passed"],"python.json "+" ".join(key)+" "+str(seen[key] or "missing"))
    print("fixture registrations",len(pinned),"verified")


def check(results=None, final=False):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest() == PIN, "scope sha256")
    doc = load(ROOT/"p13.json")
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
            reason = "由助手候選承擔，沒有可核對的預期"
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
        import runpy
        phases = runpy.run_path(str(REPO/"ci/checks.py"))["FINAL_PHASES"]
        need({"p10","p11","p12"} <= set(phases), "previous phases must be final")
    if results is not None:
        try:
            verify_results(results, tests, registered(scope))
        except ValueError as exc:
            owners = [key for key,plan in scope.items()
                      if any(t["name"] in str(exc) for t in plan["tests"])]
            raise ValueError(" ".join(owners)+" "+str(exc)) from exc
    print("PASS synthetic P13", len(items), "final", doc["final"],
          "four probes and evidence verified" if results else "未驗證執行結果")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--results", type=Path)
    parser.add_argument("--final", action="store_true")
    parser.add_argument("--fixtures",type=Path)
    args = parser.parse_args()
    try:
        if args.fixtures:
            verify_fixture(load(args.fixtures) if args.fixtures.exists() else [])
            print("PASS synthetic P13 Python identities")
        check(args.results, args.final)
    except (ValueError, TypeError, KeyError, OSError, AttributeError, IndexError) as error:
        sys.exit(f"FAIL {error}")
