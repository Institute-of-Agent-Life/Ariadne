"""Synthetic P15 ledger. A test identity includes its runner and location."""
import argparse
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys
import unicodedata

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN="15d8f14d222b285f8dc6051184bda6b420562cbe5fe88f0eead1337e979875df"
MANDATORY="2e4926b81b8ef25559cf7ce8f81cef712294375d0059124919404b45851c73aa"
PRIOR={"p07","p08","p10","p11","s01","p12","p13","p14"}
DEFERRED={"R17.05/real_reviewers","R17.10/real_history","R17.12/real_old_model"}
REASON="需要真實評審、真實歷史或真實舊模型，本輪沒有這些前提；合成樣例的通過不能填寫本項"
ONLY={"NB/04":"NA/06","NA/07":"N0/07","NB/07":"N0/07"}
COUNTS={"V144/01":14,"V159/01":4,"N0/order-down":3}
for prefix,counts in [("N0",[5,5,5,8,5,9,7,7,6,8,9,8,6,4]),
                      ("NA",[3,5,5,7,4,5,5,7,6,5,5,5,7,6,4,96]),
                      ("NB",[3,5,5,4,6,4,3,4,4,4,5,10,6])]:
    COUNTS.update({f"{prefix}/{i:02}":n for i,n in enumerate(counts,1)})
REQUIRED=set(COUNTS)|DEFERRED|{"Q11582","Q11583","V129/loser","V159/unchanged"}
REQUIRED.update(f"R01.{n}" for n in range(81,96))
REQUIRED.update(f"R17.{n:02}" for n in range(5,16))
SCENES=dict(enumerate([4,4,4,5,4,4,4,4,4,4,4,3,3,4,3,4,4,3,4,4,4,4,5,3,4,4,3,4,3,3,3,3,4,5,3,3,3,4,3],121))
SCENES.update({336:8,335:6})
REQUIRED.update(f"V{v}/{i:02}" for v,n in SCENES.items() for i in range(1,n+1))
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


def go_events(path,required=(),errors=None):
    def record(condition,why):
        if not condition:
            if errors is None:
                raise ValueError(why)
            errors.append(why)
    packages, finished, started, running, ended = set(), set(), set(), set(), set()
    with path.open() as f:
        for n, line in enumerate(f, 1):
            event = json.loads(line, object_pairs_hook=unique)
            action = event["Action"]
            package = event.get("Package") or event.get("ImportPath")
            name = event.get("Test", "")
            key = ("go", package or "?", "", name)
            location = " ".join(key)+f" line {n} {action}"
            record(action not in ("fail", "build-fail"), location)
            if action == "build-output":
                continue
            record(package and package not in finished, location+" after terminal or missing package")
            packages.add(package)
            if action == "run":
                record(name and key not in started and key not in ended, location+" duplicate run")
                started.add(key)
                running.add(key)
            elif action in ("pass", "skip", "fail"):
                if not name:
                    record(package not in required or action=="pass",location+" package must pass")
                    finished.add(package)
                    continue
                record(key in started and key not in ended, location+" duplicate or missing run")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else action
    record(not running, "go unfinished tests "+str(sorted(running)))
    record(packages==finished, "go unfinished packages "+str(sorted(packages-finished)))


def stream(folder, kind, required=(), errors=None):
    def record(condition,why):
        if not condition:
            if errors is None:
                raise ValueError(why)
            errors.append(why)
    path = folder/(kind+".json")
    if kind=="go":
        yield from go_events(path,required,errors)
        return
    report = load(path)
    if kind=="vitest":
        for test in report["testResults"]:
            file = test["name"]
            record(test.get("status")=="passed", "vitest "+file+" status "+str(test.get("status")))
            for case in test["assertionResults"]:
                key = ("vitest", file, "", case["fullName"])
                status = case.get("status")
                record(status in ("passed","skipped","todo"), " ".join(key)+" "+str(status))
                yield key, status
        record(report.get("success") is True, "vitest success")
        for counter in ("numFailedTests","numFailedTestSuites"):
            record(report.get(counter,0)==0, "vitest "+counter)
    elif kind=="playwright":
        record(not report.get("errors"), "playwright errors "+str(report.get("errors")))
        yield from playwright(report["suites"])
    else:
        for t in report:
            key = ("python", t["file"], t["class"], t["name"])
            status = t.get("status")
            record(status in ("passed","skipped"), " ".join(key)+" "+str(status))
            yield key, status



def required_rows():
    path=ROOT/"mandatory.json"
    rows=load(path)
    need(rows and sha256(path.read_bytes()).hexdigest()==MANDATORY,"mandatory.json sha256")
    keys=[identity(dict(t,kind="python")) for t in rows]
    need(len(set(keys))==len(keys),"mandatory duplicate")
    return set(keys)


def mandatory(rows):
    seen=defaultdict(list)
    for r in rows:
        seen[identity(dict(r,kind="python"))].append(r["status"])
    required=required_rows()
    for key,plan in load(ROOT/"scope.json").items():
        if plan["scope"]=="in_round":
            for t in plan["tests"]:
                if t["type"]=="fixture":
                    ident=identity(t)
                    need(ident in required and seen[ident]==["passed"],
                         t["id"]+" "+" ".join(ident)+" "+str(seen[ident] or "missing"))
    for ident in sorted(required):
        need(seen[ident]==["passed"]," ".join(ident)+" "+str(seen[ident] or "missing"))
    for ident in seen:
        if ident[1].startswith("examples/p15-judgment/"):
            need(ident in required,"unexpected "+" ".join(ident))


def validate_scope(scope):
    need(scope.keys()==REQUIRED,"scope "+str(scope.keys()^REQUIRED))
    used=set()
    registered=required_rows()
    for key,plan in scope.items():
        if key in DEFERRED:
            need(plan["scope"]=="deferred" and plan["reason"]==REASON,key+" deferred")
            continue
        required=["core"] if key in ONLY else ["core","e2e"]
        need(plan["scope"]=="in_round" and plan["required_kinds"]==required,key+" required kinds")
        if key in ONLY:
            need(plan["e2e"]["not_applicable"] and plan["e2e"]["covered_by"]==ONLY[key],key+" e2e")
        cases=plan.get("cases",[plan])
        ids=[key+"#"+str(i+1) for i in range(COUNTS.get(key,0))] or [key]
        found=[c["id"] for c in cases]
        for cid in ids:
            need(found.count(cid)==1,cid+" missing or duplicate case")
        need(set(ids)==set(found),key+" cases")
        tests=[]
        for c in cases:
            cid=c["id"]
            need(c["entry"] and c["owner"] and c["input"] and c["fault"] and "expect" in c,cid+" case")
            need(any(t["type"]=="fixture" for t in c["tests"]) and
                 sorted(t["type"] for t in c["tests"] if t["type"]!="fixture")==sorted(required),cid+" fixture or required test kinds")
            ids=[t["id"] for t in c["tests"]]
            need(len(ids)==len(set(ids)),cid+" duplicate fixture id")
            for t in c["tests"]:
                typ=t["type"]
                need(t["kind"]=={"fixture":"python","core":"go","e2e":"playwright"}[typ],cid+" runner")
                ident=identity(t)
                need(ident!=identity(PROBES[t["kind"]]),cid+" probe")
                need((t["id"]==cid+":"+typ or typ=="fixture" and t["id"].startswith(cid+":fixture:")) and t.get("assertion","").strip(),cid+" assertion")
                if typ=="fixture":
                    need(ident in registered and ident[1].endswith("/test_cases.py"),cid+" fixture "+str(ident))
                if typ=="core":
                    need(ident[1].startswith(MODULE+"internal/") and ident[-1].startswith("TestP15_"),cid+" core")
                if typ=="e2e":
                    need(ident[1].startswith("desktop/e2e/") and key in t["name"],cid+" e2e")
                    if cid!=key:
                        need(t.get("annotation")==cid,cid+" annotation")
                full=ident+(t.get("annotation"),)
                need(full not in used,cid+" duplicate identity "+str(full))
                used.add(full)
                tests.append(t)
        for t in tests:
            need(t in plan["tests"],t["id"]+" missing registration")
        need(len(tests)==len(plan["tests"]),key+" test list")


def annotations(suites):
    for suite in suites:
        yield from annotations(suite.get("suites",[]))
        for spec in suite.get("specs",[]):
            for test in spec["tests"]:
                for result in test["results"]:
                    for a in result.get("annotations",test.get("annotations",[])):
                        if a.get("type")=="case":
                            yield ("playwright","desktop/e2e/"+spec["file"],"",spec["title"]),a["description"]


def verify(folder,tests):
    errors=[]
    try:
        mandatory(load(folder/"python.json"))
    except (OSError,ValueError,KeyError,TypeError) as exc:
        errors.append("python "+str(exc))
    index=defaultdict(list)
    for t in tests:
        index[identity(t)].append(t.get("id","probe"))
    statuses=defaultdict(list)
    notes=[]
    report={}
    for kind in PROBES:
        failures=[]
        try:
            for key,status in stream(folder,kind,{t["package"] for t in tests if t["kind"]=="go"},failures):
                statuses[key].append(status)
        except (ValueError,OSError,KeyError,TypeError) as exc:
            failures.append(kind+" "+str(exc))
        for failure in failures:
            names=[item for ident,items in index.items() if ident[3] in failure for item in items]
            errors.append(" ".join(names)+" "+failure)
    try:
        report=load(folder/"playwright.json")
        notes=list(annotations(report["suites"]))
    except (ValueError,OSError,KeyError,TypeError) as exc:
        errors.append("playwright "+str(exc))
    for test in tests:
        ident=identity(test)
        label=test.get("id","probe")+" "+" ".join(ident)
        if statuses[ident]!=["passed"]:
            errors.append(label+" "+str(statuses[ident] or "missing"))
        if "annotation" in test:
            tag=test["annotation"]
            if [k for k,v in notes if v==tag]!=[ident]:
                errors.append(label+" annotation "+tag)
    for ident,results in statuses.items():
        if ident[0]=="playwright" and results!=["passed"]:
            errors.append(" ".join(ident)+" unexpected")
    if report.get("stats",{}).get("unexpected",0)!=0:
        errors.append("playwright stats.unexpected "+str(report["stats"]["unexpected"]))
    need(not errors,"\n".join(errors))


def check(args):
    scope=load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest()==PIN,"scope sha256")
    doc=load(ROOT/"p15.json")
    need(set(doc)=={"final","items"} and type(doc["final"]) is bool,"final")
    need(not args.final or doc["final"],"final required")
    if doc["final"]:
        need(PRIOR<=set(args.phase),"FINAL_PHASES "+str(PRIOR-set(args.phase)))
    items=doc["items"]
    need(items.keys()==REQUIRED,"p15.json coverage "+str(items.keys()^REQUIRED))
    tests=list(PROBES.values())
    for key,plan in scope.items():
        row=items[key]
        need(row["scope"]==plan["scope"],key+" scope")
        if key in DEFERRED:
            need(row==dict(scope="deferred",reason=REASON,synthetic="pending",evidence=[]),key+" deferred")
            continue
        status=row["synthetic"]
        need(status in ("pending","pass"),key+" status")
        if status=="pending":
            need(not doc["final"] and row["evidence"]==[],key+" pending")
            continue
        if row["scope"]=="real_pending":
            proof=row.get("real",{})
            path=(ROOT/proof.get("file","")).resolve()
            need(path.is_relative_to(ROOT/"real") and path.is_file() and path.stat().st_size and
                 sha256(path.read_bytes()).hexdigest()==proof.get("sha256"),key+" real evidence")
        evidence=row.get("evidence")
        need(type(evidence) is list and all(type(e) is str and e for e in evidence)
             and len(evidence)==len(set(evidence)),key+" evidence unique string list")
        expected=[t["id"] for t in plan["tests"]]
        need(sorted(row["evidence"])==sorted(expected),key+" evidence "+str(set(expected)^set(row["evidence"])))
        tests.extend(plan["tests"])
        if doc["final"]:
            for t in plan["tests"]:
                files=((REPO/t["package"][len(MODULE):]).glob("[!.]*_test.go") if t["kind"]=="go" else [REPO/t["file"]])
                need(any(p.is_file() for p in files),t["id"]+" missing test file")
    if args.results:
        verify(args.results,tests)
    if args.python:
        mandatory(load(args.python))
    print("PASS synthetic P15",len(items),"items",sum(COUNTS.values()),"cases final",doc["final"],
          "four streams verified" if args.results else "未驗證執行結果")


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--results",type=Path)
    parser.add_argument("--python",type=Path)
    parser.add_argument("--final",action="store_true")
    parser.add_argument("--phase",action="append",default=[])
    try:
        check(parser.parse_args())
    except (ValueError,TypeError,KeyError,OSError,AttributeError,IndexError) as exc:
        sys.exit(f"FAIL {exc}")
