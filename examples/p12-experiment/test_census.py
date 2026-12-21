"""Per-file synthetic P12 semantic mutation survey, with all parent references rebound."""
from collections import Counter
from contextlib import redirect_stdout
import copy
import csv
from hashlib import sha256
import io
import json
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check

def classification():
    rules,allowed = {},{}
    for line in (ROOT/"CENSUS.md").read_text().splitlines():
        if not line.startswith("|") or line.startswith(("|檔","|---")):
            continue
        _,file,category,paths,reason,_ = line.split("|")
        for path in paths.split():
            key = file+"."+path
            check.require(key not in rules and category in ("A","B","C"),key+" classification")
            rules[key] = category
            if reason:
                check.require(category=="A",key+" only variable fields may be neutral")
                allowed[key] = reason
    return rules,allowed
COLUMNS = ("total","rejected","changed","allowed","survived","unhandled")


def variants(x, path=()):
    if isinstance(x,dict) and x:
        for k,v in x.items():
            yield from variants(v,path+(k,))
    else:
        if isinstance(x,list):
            new = x[:-1] if x else ["extra"]
        elif isinstance(x,dict):
            new = {"extra":1}
        elif isinstance(x,bool):
            new = not x
        elif x is None:
            new = {"planned_n":240,"started":True,"weights":"w","equivalence":[-1,1],
                   "confirmation":{"by":"synthetic-fixture","digest":"1"*64},
                   "min_share":.9,"sign":"positive"}.get(path[-1],"1"*64)
        elif isinstance(x,str):
            new = x+"x"
        else:
            new = x+1
        yield path,new
        if isinstance(x,list):
            for i,v in enumerate(x):
                yield from variants(v,path+(i,))


def changed(obj,path,new):
    if not path:
        return new
    item = copy.deepcopy(obj)
    parent = item
    for k in path[:-1]:
        parent = parent[k]
    parent[path[-1]] = new
    return item


def encoded(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def rebind(raw,file,new):
    """Follow the reference graph in child-before-parent order, never repair the mutation."""
    out = dict(raw)
    out[file] = new
    updates = {sha256(raw[file]).hexdigest().encode():sha256(new).hexdigest().encode()}
    order = ("domain","domain_confirmed","overlap","design","analysis","alternative","launch","received",
             "experiment","simulation","alt_plan","trials","simulation_result","alt_result","snapshot","protocol",
             "authorization","story")
    for name in ("source","pilot")+order:
        key = name+".json"
        if key==file:
            continue
        before = after = raw[key]
        if key=="snapshot.json" and file=="formal.csv":
            keys = sorted(r[0] for r in list(csv.reader(io.StringIO(new.decode())))[1:])
            doc = json.loads(before)
            doc["keys_sha256"] = sha256(json.dumps(keys,separators=(",",":")).encode()).hexdigest()
            doc["files"][0]["size"] = len(new)
            after = encoded(doc)
        for old,now in updates.items():
            after = after.replace(old,now)
        if before!=after:
            updates[sha256(before).hexdigest().encode()] = sha256(after).hexdigest().encode()
            out[key] = after
    return out


def alternative(file,label,old,default):
    """Change a setting far enough to exercise a different decision when possible."""
    field = label.split(".")[-1]
    # Use domain-valid alternatives for free values and comparisons. Reference
    # targets and contract literals get a separate invalid-identity mutation.
    if file=="alignment.json" and field=="outcome_kind":
        return "intention" if old=="behaviour" else "behaviour"
    if file=="pilot.json" and field=="issue":
        return "scale"
    if file=="design.json":
        if ".expected." in label:
            return "-" if old=="+" else "+"
        if field=="discriminant":
            return "fail"
    if file=="story.json":
        if label=="changes.threshold":
            return "1"
        if label in ("changes.data","changes.code"):
            return "formal.csv" if field=="data" else "analyze.py"
        if label=="views.B":
            return "independent.csv"
        if label=="views.C":
            return "formal.csv"
        if label=="external.outcome":
            return "z"
        if label=="peek.via":
            return "C"
    if file=="protocol.json" and label.endswith(".test.value"):
        return "3" if ".0." in label else "-3"
    if field=="operation" or label in ("stop_rule","origin.branch","id","batch","revision.root"):
        return ""
    if label=="revision.amended":
        return "2026-01-02T12:13:00Z"
    if label=="exposure.imported_at":
        return "2026-01-02T11:00:00Z"
    if file=="design.json" and label.endswith("levels.0.id"):
        return "fast" if old=="slow" else "high"
    if field in ("minutes","timeout_seconds","next_version") or label=="exposure.seq":
        return 0
    if field=="cost_micros" and file in ("alt_plan.json","simulation.json"):
        return -1
    if field=="alpha":
        return .001
    if field in ("mc_se_power","discriminate_min"):
        return .001 if field=="mc_se_power" else .99
    if field=="max_invalid_share":
        return 2
    if label in ("equivalence.estimate","equivalence.se","vector.se"):
        return 1
    if field in ("label","study","change","token") and type(old) is str:
        return ""
    if file=="alignment.json" and field in ("measure","estimand"):
        return ("survey" if field=="measure" else "effect") if ".0." in label else ("click" if field=="measure" else "association")
    if label.endswith(".max_units"):
        return 29
    if field=="budget":
        return 650
    if label.startswith("revision.result."):
        return -old
    if label.endswith(".equivalence") and file=="design.json":
        return [-2,2]
    if ".reports." in label and type(old) is int and abs(old)==1:
        return -old
    if field=="amount_micros":
        return 241
    if field=="missing" and isinstance(old,(int,float)):
        return .5
    if type(old) is float and old>0 and old<1:
        return old/2
    if field in ("rho","alpha","power","person_loss","team_loss","max_invalid_share"):
        return .1
    if isinstance(old,str) and old.endswith("Z") and "T" in old:
        return "2026-01-03T12:00:01Z" if field!="seen_at" else "2026-01-02T12:00:01Z"
    if label.endswith("request_id") and ".2." in label:
        return "first"
    if label=="changes.caps":
        return 100
    if label.endswith(".reason") or field in ("reason","handling","notice","statement","supports","would_change","evidence"):
        return ""
    return default


def edits(file,raw):
    if file.endswith(".json"):
        obj = json.loads(raw)
        for path,value in variants(obj):
            label = ".".join(map(str,path))
            old = obj
            for key in path:
                old = old[key]
            value = alternative(file,label,old,value)
            yield label,encoded(changed(obj,path,value))
    elif file.endswith(".csv"):
        rows = list(csv.reader(io.StringIO(raw.decode())))
        for i,row in enumerate(rows):
            for j,field in enumerate(row):
                buf = io.StringIO()
                replacement = str(int(field)+1) if field.isdecimal() else field+"x"
                if i and file=="assignment.csv" and j:
                    replacement = "fast" if field=="slow" else "slow"
                if i and file=="received.csv" and j==1:
                    replacement = "fast" if field=="slow" else "slow"
                if i and file=="received.csv" and j==2:
                    replacement = "2026-01-01T12:00:01Z"
                if i and file=="attrition.csv" and j==1:
                    replacement = "after_treatment" if field=="none" else "none"
                if file=="independent.csv" and i and not j:
                    replacement = field[2:]
                if i and rows[0][j]=="reason" and field:
                    replacement = ""
                if i and field=="" and rows[0][j]=="y":
                    replacement = "1"
                csv.writer(buf,lineterminator="\n").writerows(changed(rows,(i,j),replacement))
                yield ("header" if not i else row[0])+"."+rows[0][j],buf.getvalue().encode()


class Survey:
    """Cache only unchanged sections. Every reference and interface is checked every time."""
    def __init__(self,raw):
        import contracts,design,simulate,verify
        self.base = check.parse(raw)
        # Exact whole-plan inputs only. Avoid regenerating the same reports on
        # each independent mutation of a result, trial or visibility channel.
        original = simulate.run_scenarios
        def cached(plan,primary):
            # Preserve Decimal and int types in the cache key.
            key = repr((plan,primary))
            if key not in memo:
                if len(memo)>=4:
                    memo.pop(next(iter(memo)))
                memo[key] = original(plan,primary)
            return memo[key]
        memo = {}
        self.reports = cached
        self.raw = raw
        self.cache = {}
        self.sections = {
            "power":(["power"],lambda d:design.power_cases(d["power"])),
            "visibility":(["twins"],lambda d:verify.twins(d["twins"])),
            "design":("design variants material warm skill".split(),design.evaluate),
            "population":("experiment alignment pilot pay recruit domain analysis launch".split()+
                          [x for x in raw if x.endswith(".csv")],design.population),
            "simulation":("simulation alt_plan analysis alternative trials design simulation_result alt_result".split(),
                          simulate.evaluate)}
        self.baseline = self.compute(raw)

    def compute(self,raw):
        from contracts import validate_inputs
        import verify
        delta = {k:v for k,v in raw.items() if v!=self.raw[k]}
        parsed = check.parse(delta)
        d = dict(self.base,**parsed)
        validate_inputs(d,raw)
        out = dict(synthetic=True)
        for key,(deps,fn) in self.sections.items():
            # Reference hashes have already passed Registry.walk.
            if not self.cache or any(k in parsed for k in deps):
                if key=="simulation":
                    with patch("simulate.run_scenarios",self.reports):
                        out[key] = fn(d)
                else:
                    out[key] = fn(d)
            else:
                out[key] = self.cache[key]
        out["protocol"] = verify.workflow(d,raw,out["simulation"])
        if not self.cache:
            self.cache = out
        return out


class Census(unittest.TestCase):
    def test_census(self):
        start = time.monotonic()
        raw = check.inputs()
        rules,allow = classification()
        surveyed = set()
        survey = Survey(raw)
        expected = survey.baseline
        total = Counter()
        used,problems = set(),[]
        print("P12 census",*COLUMNS)
        for name in sorted(raw):
            if name.endswith(".py"):
                continue
            stats = Counter()
            for label,content in edits(name,raw[name]):
                self.assertNotEqual(raw[name],content)
                updated = rebind(raw,name,content)
                key = name+"."+label
                surveyed.add(key)
                stats["total"] += 1
                self.assertIn(key,rules,key+" unclassified")
                try:
                    answer = survey.compute(updated)
                except ValueError as exc:
                    if ".json" in str(exc) or ".csv" in str(exc):
                        stats["rejected"] += 1
                    else:
                        stats["unhandled"] += 1
                        problems.append((key,str(exc)))
                except Exception as exc:
                    stats["unhandled"] += 1
                    problems.append((key,repr(exc)))
                else:
                    if rules[key] in ("B","C"):
                        stats["survived"] += 1
                        problems.append((key,"contract mutation accepted"))
                    elif answer!=expected:
                        stats["changed"] += 1
                    elif key in allow:
                        stats["allowed"] += 1
                        used.add(key)
                    else:
                        stats["survived"] += 1
                        problems.append((key,"survived"))
            print(name,*(stats[k] for k in COLUMNS))
            total.update(stats)
        print("TOTAL",*(total[k] for k in COLUMNS),"seconds",round(time.monotonic()-start,3))
        for key,why in problems:
            print("OPEN",key,why)
        self.assertFalse(problems,problems[:20])
        print("unclassified",len(surveyed^rules.keys()),"unexplained",total["survived"],"exceptions",total["unhandled"])
        self.assertEqual(surveyed,rules.keys())
        self.assertEqual(used,set(allow))
        self.assertLess(time.monotonic()-start,60)

    def test_subprocess(self):
        raw = check.inputs()
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT,Path(tmp)/"experiment",ignore=shutil.ignore_patterns("._*"))
            cases = [k for k in sorted(raw) if not k.endswith(".py")]
            # Run the exact same unrestricted path in an isolated interpreter.
            command = """
import sys
sys.path.insert(0,sys.argv[1])
import check
try:
    check.same(check.compute(check.inputs(),False),check.decode((check.ROOT/"expected.json").read_bytes()),"expected.json")
except ValueError as e:
    sys.exit("FAIL "+str(e))
"""
            for i in range(30):
                name = cases[i%len(cases)]
                samples = list(edits(name,raw[name]))
                label,mutation = samples[(i*17)%len(samples)]
                updated = rebind(raw,name,mutation)
                for key in raw:
                    if updated[key]!=raw[key]:
                        (root/key).write_bytes(updated[key])
                try:
                    check.same(check.compute(updated,False),check.decode((root/"expected.json").read_bytes()),"expected.json")
                except ValueError as exc:
                    reason = "FAIL "+str(exc)
                else:
                    reason = ""
                p = subprocess.run([sys.executable,"-I","-c",command,root],capture_output=True,text=True)
                self.assertEqual(p.returncode,int(bool(reason)),(name,label,p.stderr))
                self.assertEqual(p.stderr.strip(),reason)
                for key in raw:
                    if updated[key]!=raw[key]:
                        (root/key).write_bytes(raw[key])

    def test_answers(self):
        source = json.loads((ROOT/"expected.json").read_bytes())
        derived = check.compute(check.inputs())
        check.same(derived,source,"expected.json")
        count = 0
        for path,new in variants(source):
            with self.assertRaises(ValueError,msg=path):
                check.same(derived,changed(source,path,new),"expected.json")
            count += 1
        print("expected.json rejected",count)

    def test_pins(self):
        with tempfile.TemporaryDirectory() as tmp, redirect_stdout(io.StringIO()):
            acc = shutil.copytree(ROOT/"acceptance",Path(tmp)/"acceptance")
            gate = runpy.run_path(str(acc/"check.py"))
            from test_acceptance import pending
            (acc/"p12.json").write_bytes(encoded(pending(gate["load"](acc/"scope.json"))))
            for name in ("scope","p12","fixture"):
                file = (acc/(name+".json")).resolve()
                old = file.read_bytes()
                doc = json.loads(old)
                for path,new in variants(doc):
                    bad = encoded(changed(doc,path,new))
                    read = Path.read_bytes
                    def mutated(p):
                        return bad if p==file else read(p)
                    with patch.object(Path,"read_bytes",mutated), self.assertRaises(ValueError,msg=path):
                        if name=="fixture":
                            gate["fixture"](acc/"fixture.json")
                        else:
                            gate["check"]()
            gate["check"]()


if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
