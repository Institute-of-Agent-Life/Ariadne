"""Synthetic P14 ledger. A test identity includes its runner and location."""
import argparse
from collections import defaultdict
from hashlib import sha256
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[2]
PIN = "372aab63e7622af357e35f9ae787db896b7cae5a21224dc6e3f8e76abcfcf538"
MANDATORY = "232040c5ee6447fa80cc81d0e64ef7f83e565da0b6188c9ddf88f9456de7749d"
REQUIRED = set("""R04.14 R06.15 R07.15 R08.14 R15.01 R15.02 R15.03 R15.04 R15.05 R15.06 R15.07 R15.08 R15.09
R15.10 R15.11 R15.12 R15.13 R15.14 R17.01 R17.02 R17.03 R17.04 V93/01 V93/02 V93/03 V93/04
V93/05 V93/06 V93/07 V95/01 V95/02 V95/03 V95/04 V95/05 V97/01 V97/02 V97/03 V97/04 V97/05
V97/06 V98/01 V98/02 V98/03 V99 V100/01 V100/02 V100/03 V100/04 V100/05 V100/06 V100/07 V101/01
V101/02 V101/03 V102/01 V102/02 V102/03 V102/04 V103/01 V103/02 V103/03 V103/04 V104/01 V104/02
V104/03 V104/04 V104/05 V105/01 V105/02 V105/03 V105/04 V105/05 V105/06 V106/01 V106/02 V106/03
V106/04 V106/05 V107/01 V107/02 V107/03 V107/04 V107/05 V108/01 V108/02 V108/03 V108/04 V108/05
V108/06 V110/01 V110/02 V110/03 V110/04 V110/05 V111/01 V111/02 V111/03 V111/04 V111/05 V111/06
V111/07 V112 V219/01 V219/02 V219/03 V219/04 V219/05 V219/06 V292 V294 C01 C02 C03 C04 C05 C06
C07 C08 C09 C10 C11 C12 C13 C14 C15 C16 D/same-request-id-dispatch-void-recover
D/refusal-and-sweep-interrupted-owner D/only-similar D/ding-extra-event
D/share-revoked-after-approval D/rule-on-two-datasets-and-two-forks D/six-borrow-kinds
D/supported-plus-insufficient D/late-arrived-at D/one-slot-two-grants
D/restore-record-without-selection D/original-decision-not-deletion D/missed-judgment-in-scope
D/no-opening-judgment D/other-arm-summary-received D/two-destinations-in-sequence
D/pair-after-deadline-change R15.08/real_helper R17.03/real_reviewers R15.11/real_collection""".split())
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


def go_events(path, registered=()):
    terminals = []
    packages, finished, started, running, ended = set(), set(), set(), set(), set()
    with path.open() as f:
        for n, line in enumerate(f, 1):
            event = json.loads(line, object_pairs_hook=unique)
            action = event["Action"]
            package = event.get("Package") or event.get("ImportPath")
            name = event.get("Test", "")
            key = ("go", package or "?", "", name)
            location = " ".join(key)+f" line {n} {action}"
            if action == "build-fail":
                terminals.append(location)
                continue
            if action == "build-output":
                continue
            need(package and package not in finished, location+" after terminal or missing package")
            packages.add(package)
            if action == "run":
                need(name and key not in started and key not in ended, location+" duplicate run")
                started.add(key)
                running.add(key)
            elif action in ("pass", "skip", "fail"):
                if not name:
                    if action=="fail" or package in registered and action!="pass":
                        terminals.append(location+" package terminal")
                    finished.add(package)
                    continue
                need(key not in ended, location+" duplicate result")
                need(key in running,location+" missing run")
                ended.add(key)
                running.discard(key)
                yield key, "passed" if action=="pass" else action
    need(not terminals,"\n".join(terminals))
    need(not running, "go unfinished tests "+str(sorted(running)))
    need(packages==finished, "go unfinished packages "+str(sorted(packages-finished)))


def stream(folder, kind, registered=()):
    path = folder/(kind+".json")
    if kind=="go":
        yield from go_events(path,registered)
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


REASON = "需要真實助手、真實評審或真實補採，本輪沒有這些前提；合成樣例的通過不能填寫本項"
SIX = "D/six-borrow-kinds"
CORE_ONLY = {"C02","C03","C05","D/same-request-id-dispatch-void-recover",
             "D/refusal-and-sweep-interrupted-owner"}


def mandatory():
    path = ROOT/"mandatory.json"
    need(sha256(path.read_bytes()).hexdigest()==MANDATORY,"mandatory.json sha256")
    rows = load(path)
    need(rows and len(set(identity(dict(t,kind="python")) for t in rows))==len(rows),"mandatory duplicates")
    return rows


def fixtures(rows):
    results = defaultdict(list)
    for t in rows:
        results[identity(dict(t,kind="python"))].append(t["status"])
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    owners = {}
    for label,row in scope.items():
        if row["scope"]=="in_round":
            for case,part in groups(label,row):
                for t in part["tests"]:
                    if t["type"]=="fixture":
                        owners[identity(t)]=case
    pins = mandatory()
    for t in pins:
        key=identity(dict(t,kind="python"))
        need(results[key]==["passed"],owners.get(key,"")+" mandatory "+" ".join(key)+" "+str(results[key] or "missing"))
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest()==PIN,"scope.json sha256")
    expected={identity(dict(t,kind="python")) for t in pins}
    for key in results.keys()-expected:
        need(not key[1].startswith("examples/p14-atlas/test_"),"unexpected "+" ".join(key))


def groups(key,row):
    if key!=SIX:
        yield key,row
        return
    ids = [c.get("id") for c in row["cases"]]
    for i in range(1,19):
        case = SIX+"#"+str(i)
        need(ids.count(case)==1,case+" case missing or duplicate")
        yield case,row["cases"][ids.index(case)]
    need(len(ids)==18,SIX+" extra case")


def validate_scope(scope):
    need(scope.keys()==REQUIRED,"scope "+str(scope.keys()^REQUIRED))
    taken = set()
    pins = {identity(dict(t,kind="python")) for t in mandatory()}
    for key,row in scope.items():
        if row["scope"]=="deferred":
            need(row["reason"]==REASON,key+" deferred reason")
            continue
        expected = ["core"]+([] if key in CORE_ONLY else ["e2e"])
        need(row["required_kinds"]==expected,key+" required_kinds")
        for case,part in groups(key,row):
            tests=part["tests"]
            for kind in ["fixture"]+expected:
                count=sum(t["type"]==kind for t in tests)
                need(count>0 if kind=="fixture" else count==1,case+" missing or duplicate "+kind)
            for t in tests:
                typ = t["type"]
                need(t["kind"]=={"core":"go","fixture":"python","e2e":"playwright"}.get(typ),case+" runner")
                ident = identity(t)
                need(ident!=identity(PROBES[t["kind"]]),case+" probe")
                need(t.get("assertion","").strip(),case+" assertion")
                need("test_acceptance" not in str(ident),case+" test_acceptance")
                if typ=="fixture":
                    need(ident in pins,case+" mandatory "+str(ident))
                if typ=="core":
                    need(t["name"].startswith("TestP14_") and t["package"].startswith(MODULE+"internal/"),
                         case+" core name")
                if typ=="e2e":
                    need(t["file"].startswith("desktop/e2e/"),case+" e2e name")
                    if key==SIX:
                        need(t.get("annotation")==case,case+" annotation")
                unique_id = (ident,t.get("annotation"))
                need(unique_id not in taken,case+" duplicate identity "+str(ident))
                taken.add(unique_id)


def annotations(suites):
    for suite in suites:
        yield from annotations(suite.get("suites",[]))
        for spec in suite.get("specs",[]):
            for test in spec["tests"]:
                key = ("playwright","desktop/e2e/"+spec["file"],"",spec["title"])
                for tag in test.get("annotations",[]):
                    if tag["type"]=="case":
                        yield key,tag["description"]


def verify_results(folder,wanted):
    rows = defaultdict(list)
    tags = defaultdict(list)
    registered={t["package"] for case,t in wanted if t["kind"]=="go"}
    errors=[]
    for kind in PROBES:
        try:
            for key,state in stream(folder,kind,registered):
                rows[key].append(state)
        except (KeyError,ValueError,TypeError,OSError) as exc:
            affected = [case+" "+t["name"] for case,t in wanted if t["name"] in str(exc)
                        or t.get("package","?") in str(exc)]
            errors.append(kind+".json "+" ".join(affected)+" "+str(exc))
    for key,tag in annotations(load(folder/"playwright.json")["suites"]):
        tags[tag].append(key)
    for case,t in wanted:
        key = identity(t)
        if rows[key]!=["passed"]:
            errors.append(case+" "+" ".join(key)+" "+str(rows[key] or "missing"))
        if "annotation" in t:
            if tags[case]!=[key]:
                errors.append(case+" annotation "+str(key)+" count "+str(len(tags[case])))
    report=load(folder/"playwright.json")
    if report.get("errors"):
        errors.append("playwright errors "+str(report["errors"]))
    if report.get("stats",{}).get("unexpected")!=0:
        errors.append("playwright stats.unexpected")
    need(not errors,"\n".join(errors))
    fixtures(load(folder/"python.json"))


def check(results=None,final=False):
    scope = load(ROOT/"scope.json")
    validate_scope(scope)
    need(sha256((ROOT/"scope.json").read_bytes()).hexdigest()==PIN,"scope.json sha256")
    doc = load(ROOT/"p14.json")
    need(set(doc)=={"final","items"} and type(doc["final"]) is bool,"final")
    need(not final or doc["final"],"final required")
    items = doc["items"]
    need(items.keys()==REQUIRED,"p14.json coverage "+str(items.keys()^REQUIRED))
    required = [("probe",t) for t in PROBES.values()]
    pending = []
    for key,plan in scope.items():
        row=items[key]
        need(row.get("scope")==plan["scope"],key+" scope")
        need(type(row.get("evidence")) is list,key+" evidence list")
        status=row.get("synthetic")
        if plan["scope"]=="deferred":
            need(status=="n/a" and row.get("reason")==REASON and row.get("evidence")==[],key+" deferred")
            continue
        need(status in ("pass","pending"),key+" status")
        tests = [(case,t) for case,group in groups(key,plan) for t in group["tests"]]
        if status=="pending":
            need(not doc["final"] and row.get("evidence")==[],key+" pending")
            pending.extend((c,t) for c,t in tests if t["type"]=="fixture")
            continue
        need(sorted(row["evidence"])==sorted(t["id"] for c,t in tests),key+" evidence")
        required.extend(tests)
        if doc["final"]:
            for case,t in tests:
                paths = ((REPO/t["package"].split(MODULE)[1]).glob("[!.]*_test.go")
                         if t["kind"]=="go" else [REPO/t["file"]])
                need(any(p.is_file() for p in paths),case+" missing file "+str(identity(t)))
    if doc["final"]:
        for phase in ("p10","p11","p12","p13"):
            prior = list((REPO/"examples").glob(phase+"-*/acceptance/"+phase+".json"))
            need(len(prior)==1 and load(prior[0])["final"] is True,phase+" final required")
    if results:
        verify_results(results,required+pending)
    print("PASS synthetic P14",len(items),"final",doc["final"],
          "four reports verified" if results else "未驗證執行結果")


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--results",type=Path)
    parser.add_argument("--fixtures",type=Path)
    parser.add_argument("--final",action="store_true")
    args=parser.parse_args()
    try:
        if args.fixtures:
            fixtures(load(args.fixtures))
            print("PASS synthetic P14 mandatory",len(mandatory()))
        else:
            check(args.results,args.final)
    except (ValueError,TypeError,KeyError,OSError,AttributeError,IndexError) as error:
        sys.exit(f"FAIL {error}")
