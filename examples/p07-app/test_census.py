"""Mutation controls for synthetic P07. All on-disk edits are confined to test copies."""
import csv
from copy import deepcopy
from contextlib import contextmanager
from concurrent.futures import ThreadPoolExecutor
from hashlib import sha256
import io
import json
from pathlib import Path
import subprocess
import sys


def encode(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def digest(raw):
    return sha256(raw).hexdigest()


def canonical(obj):
    return digest(json.dumps(obj,sort_keys=True,ensure_ascii=False,separators=(",",":")).encode())


def load(path):
    return json.loads(path.read_bytes())


def rebind(case):
    for row in case["decisions"]:
        if row["kind"]!="reject":
            continue
        rid = row["id"]
        binding = case["reason_binding" if rid=="r1" else "withdrawn_reason_binding"]
        binding["decision_sha256"] = canonical(row)
        dossier = dict(binding,reasons=case["reasons"],considered=case["considered"])
        for req in case["requests"]:
            if req["decision"]==rid:
                req["rejection"].update(decision_sha256=canonical(row),reasons_sha256=canonical(dossier))


def linked(root,rel,obj):
    """Recompute enclosing identities, never repair the field under test."""
    obj = deepcopy(obj)
    changes = {rel:obj}
    if (root/"specgrid.json").exists():
        if rel.endswith(".manifest.json"):
            if obj["confirmation"]["digest"]==load(root/rel)["confirmation"]["digest"]:
                obj["confirmation"]["digest"] = canonical({k:obj[k] for k in ("target","spec","extract","tolerance")})
        elif rel.endswith(".csv"):
            changes = {}
            directory,local = rel.split("data/",1)
            for m in (root/directory).glob("*.manifest.json"):
                doc = load(m)
                for row in doc["files"]:
                    if row["path"]=="data/"+local:
                        row["sha256"] = digest((root/rel).read_bytes())
                        doc["reference"]["file_sha256"][row["path"]] = row["sha256"]
                        changes[m.relative_to(root).as_posix()] = doc
        elif rel.split("/")[-1] in ("levers.json","timing.json","model.json","audit.json") or rel.endswith(".lineage.json"):
            path = root/rel
            for m in path.parent.glob("*.manifest.json"):
                doc = load(m)
                for row in doc["files"]:
                    if row["path"]==path.name:
                        row["sha256"] = digest(encode(obj))
                        doc["reference"]["file_sha256"][path.name] = row["sha256"]
                        changes[m.relative_to(root).as_posix()] = doc
        if any(k.endswith(".manifest.json") for k in changes):
            grid = load(root/"specgrid.json")
            for spec in grid:
                prev = None
                for v in spec["versions"]:
                    if v["manifest"] in changes:
                        v["manifest_sha256"] = digest(encode(changes[v["manifest"]]))
                    v["supersedes"] = prev
                    prev = v["manifest_sha256"]
            changes["specgrid.json"] = grid
    elif rel.startswith("hypotheses/"):
        case = load(root/"reasoning.json")
        for r in case["decisions"]:
            if r.get("target",{}).get("id")==rel.split("/")[1]:
                r["target"]["sha256"] = digest(encode(obj))
                r["inputs"] = [r["target"]]
                r["claim_sha256"] = canonical(r["target"])
                key = "reason_binding" if r["id"]=="r1" else "withdrawn_reason_binding"
                case[key]["scope"].update(target=r["target"],claim_sha256=r["claim_sha256"])
        rebind(case)
        changes["reasoning.json"] = case
    elif rel=="reasoning.json":
        original = load(root/rel)
        if any(original[k]!=obj[k] for k in ("decisions","reasons","considered")):
            rebind(obj)
    if rel!="bindings.json" and (root/"bindings.json").exists():
        bindings = load(root/"bindings.json")
        for key in bindings["files"].keys() & changes.keys():
            bindings["files"][key] = canonical(changes[key])
        changes["bindings.json"] = bindings
    return changes


def write_files(files):
    """Only distinct temporary paths. Join all writes before running a checker."""
    if len(files)<4:
        for path,raw in files.items():
            path.write_bytes(raw)
    else:
        with ThreadPoolExecutor(max_workers=12) as pool:
            list(pool.map(Path.write_bytes,files,files.values()))


@contextmanager
def patch(root,changes):
    updates = {root/key:encode(val) for key,val in changes.items()}
    saved = {p:p.read_bytes() for p in updates}
    try:
        write_files(updates)
        yield
    finally:
        write_files(saved)


def run(root,*args):
    return subprocess.run([sys.executable,"-I",root/"check.py",*args],capture_output=True,text=True,timeout=30)


def reject(test,root,rel,obj,field):
    with test.subTest(rel=rel,field=field):
        changes = linked(root,rel,obj)
        with patch(root,changes):
            proc = run(root)
            print(rel,field,proc.returncode,(proc.stderr or proc.stdout).splitlines()[0],flush=True)
            test.assertEqual(proc.returncode,1)
            test.assertIn(rel,proc.stderr)
            test.assertIn(field,proc.stderr)
            test.assertNotIn("Traceback",proc.stderr)


def invalid_hypotheses():
    return [
        (0,"equivalence",lambda h:h["prediction"].update(equivalence="bad")),
        (0,"equivalence",lambda h:h["prediction"].pop("equivalence")),
        (4,"equivalence",lambda h:h["prediction"]["equivalence"].update(high=True)),
        (0,"statement",lambda h:h.pop("statement")),
        (0,"would_change_mind",lambda h:h.pop("would_change_mind")),
        (0,"sample.kind",lambda h:h["prediction"]["sample"].pop("kind")),
        (4,"equivalence",lambda h:h["prediction"]["equivalence"].update(low=1)),
        (0,"statement",lambda h:h.update(statement=None)),
        (0,"would_change_mind",lambda h:h.update(would_change_mind=[{}])),
        (0,"would_change_mind",lambda h:h["would_change_mind"].append(h["would_change_mind"][0])),
        (0,"sample.kind",lambda h:h["prediction"]["sample"].update(kind="invalid")),
        (0,"description",lambda h:h["would_change_mind"][0].update(description=" ")),
        (0,"evidence_kind",lambda h:h["would_change_mind"][0].update(evidence_kind="unknown"))]


def declaration_references(test,root):
    for rel,field,edit in [
            ("audit.json","sources.activity.key",lambda v:v["sources"][1]["key"].pop()),
            ("model.json","lag_active.lag.source",lambda v:v["variables"]["lag_active"]["lag"].update(source="other")),
            ("timing.json","events.path",lambda v:v["events"].update(path="data/notices.csvx"))]:
        obj = load(root/rel)
        edit(obj)
        reject(test,root,rel,obj,field)


def app_controls(test,root):
    declaration_references(test,root)
    for folder in ("retry/crash","broken","batch2/python"):
        for fn,field,edit in [
                ("timing","window.pre",lambda v:v["window"].update(pre=True)),
                ("audit","frame.key",lambda v:v["frame"].update(key="missing")),
                ("levers","stage",lambda v:v.update(stage=True))]:
            rel = folder+"/"+fn+".json"
            obj = load(root/rel)
            edit(obj)
            reject(test,root,rel,obj,field)
    for sid,flag,value in [("s002","vcov","iidx"),("s037","vcov","cluster_appx"),
                           ("s037","vcov","iid"),("s037","engine","r"),
                           ("s037","spec","active"),("s037","sample","common_lag")]:
        rel = sid+".manifest.json"
        m = load(root/rel)
        for command in (m["steps"][0],m["reference"]["commands"]["estimate"]):
            argv = command["pipeline"][0]
            argv[argv.index("--"+flag)+1] = value
        reject(test,root,rel,m,flag)
    m = load(root/rel)
    m["schema"] += "x"
    reject(test,root,rel,m,"schema")
    for i,field,edit in invalid_hypotheses():
        cases = load(root/"hypotheses.json")
        edit(cases[i])
        reject(test,root,"hypotheses.json",cases,field)
    test.assertEqual(run(root).returncode,0)


def collaboration_controls(test,root,app):
    for channel in ("fake-d","fake-offline","fake-slow","fake-text"):
        data = load(root/"leaks.json")
        data["cases"][-1].update(channel=channel,retry_channel=channel)
        reject(test,root,"leaks.json",data,channel)
    for i in range(3):
        data = load(root/"reasoning.json")
        data["decisions"][i]["decided_by"] = "fake-b"
        reject(test,root,"reasoning.json",data,"decided_by")
    q = load(root/"question.json")
    q["checks"][0]["answer"]["type"] = "enumx"
    reject(test,root,"question.json",q,"c1")
    for i,field,edit in invalid_hypotheses():
        rel = "hypotheses/h2/v1.json" if i else "hypotheses/h1/v1.json"
        version = load(root/rel)
        edit(version)
        reject(test,root,rel,version,field)
        with test.subTest(generator=field):
            cases = load(app/"hypotheses.json")
            edit(cases[i])
            with patch(app,{"hypotheses.json":cases}):
                def snapshot():
                    return {p:(p.stat().st_mtime_ns,digest(p.read_bytes())) for p in root.rglob("*") if p.is_file()}
                before = snapshot()
                p = subprocess.run([sys.executable,"-I",root/"generate.py"],text=True,capture_output=True)
                print("generator",field,p.returncode,p.stderr.strip())
                test.assertNotEqual(p.returncode,0)
                test.assertIn(field,p.stderr)
                test.assertEqual(before,snapshot())
    test.assertEqual(run(root).returncode,0)


def archive_controls(test,run_path):
    for filename,key,field,value in [
            ("membership","n010100","representative","n010101"),
            ("membership","n010108","reason_code","kept"),
            ("membership","n010100","rule_version","v99"),
            ("membership","n010100","label_version","v2"),
            ("product_month","a01-2025-01","status","not_computable")]:
        path = run_path/"outputs/out"/(filename+".csv")
        for mode in ("value","extra","missing","duplicate"):
            with test.subTest(field=field,mode=mode):
                raw = path.read_bytes()
                rows = list(csv.reader(io.StringIO(raw.decode())))
                if mode=="extra":
                    for row in rows:
                        row.append("extra")
                elif mode=="missing":
                    index = rows[0].index(field)
                    for row in rows:
                        row.pop(index)
                elif mode=="duplicate":
                    rows.append(next(r for r in rows if r[0]==key))
                else:
                    row = next(r for r in rows if r[0]==key)
                    row[rows[0].index(field)] = value
                try:
                    with path.open("w",newline="") as f:
                        csv.writer(f,lineterminator="\n").writerows(rows)
                    test.assertNotEqual(raw,path.read_bytes())
                    p = run(Path(__file__).parent,"--artifacts",run_path)
                    print(filename,field,mode,p.returncode,(p.stderr or p.stdout).strip())
                    test.assertEqual(p.returncode,1)
                    test.assertIn(filename+".csv",p.stderr)
                    if mode=="value":
                        test.assertIn(key,p.stderr)
                        test.assertIn(field,p.stderr)
                finally:
                    path.write_bytes(raw)
    test.assertEqual(run(Path(__file__).parent,"--artifacts",run_path).returncode,0)


def allowances(app):
    """Exact paths, never wildcards. Only the specified single edits are exempt."""
    allow = {}
    def add(file,paths,reason):
        for path in paths:
            allow[file+"."+path] = reason
    if app:
        for i in range(6):
            for field,reason in (("statement","敘述加字未改變結構化預測"),
                                 ("would_change_mind[0].description","補充描述不改證據種類"),
                                 ("would_change_mind[0].id","局部唯一條件名，沒有外部引用")):
                allow[f"hypotheses.json[{i}].{field}"] = reason
        return allow
    for stage,names in (("answers",("me","a","b","c")),
                        ("discussion",("c","pattern","late"))):
        for name in names:
            prefix = stage+"."+name+"."
            add("answers.json",[prefix+k for k in ("title","reasons")],"末尾補字不改現有八碼命中或結論")
            if name!="late" and not (stage=="answers" and name=="c"):
                add("answers.json",[prefix+f"checks.c{i}.note" for i in range(1,5)],
                    "註解尾字未形成新命中，不影響引用鍵")
    add("answers.json",["answers.me.checks.c2.answer"],"文字補字不改月份語義、人工標記或洩漏")
    add("answers.json",[f"discussion.{k}.changes[0].reason" for k in ("c",)],
        "理由仍非空，差異與證據集合不變")
    add("answers.json",["discussion.pattern.risk_notes[0]."+k for k in
                       ("text","cases[0].similar_because","external_factors[0]")],"敘述補字不增加案例或改變降級")
    add("assist/scenarios.json",["scenarios.fake-"+k+".delay" for k in ("a","b","c","d","e","text","offline","slow")],
        "加一秒仍準時、仍逾期或異常退出")
    add("assist/scenarios.json",["scenarios.fake-offline.exit"],"非零退出仍缺席")
    add("leaks.json",[f"cases[{i}].path" for i in (0,1,2,4)]+["cases[4].renamed"],
        "虛擬檔名尾字不改命中位置和身份")
    add("leaks.json",[f"cases[{i}].text" for i in (0,1,4)],"尾字不改掃描片段或命中位置")
    add("question.json",["goal","stop[0]"]+[f"checks[{i}].prompt" for i in range(4)],
        "中性補字未帶入方向或改變掃描基線命中")
    add("question.json",[f"{k}[{i}].label" for k in ("evidence","conclusions") for i in range(3)],
        "顯示文字補字未改代碼、證據或名稱掃描結果")
    add("question.json",["prohibited[0]","prohibited[1]"],"限制文字補字未改交付與可引用範圍")
    add("reasoning.json",[f"decisions[{i}].reason" for i in range(3)]+
        [f"decisions[{i}].reopen_condition" for i in range(2)]+
        [f"reasons[{i}].{k}" for i in range(2) for k in ("text","resolve_condition")],
        "重新綁定後理由補字不改目標、證據或研究者確認權")
    add("reasoning.json",[f"evidence[{i}].title" for i in range(6)],"去重依材料與研究身份，標題不參與")
    add("reasoning.json",[f"requests[{i}].addresses[0].argument" for i in range(4)]+
        ["requests[0].addresses[1].argument"],"論述仍非空，回應的理由和材料不變")
    return allow


class AppSurvey:
    """Incrementally rerun the oracle on changed inputs. Cache only unchanged dependencies."""
    def __init__(self,o):
        self.o = o
        self.root = o.ROOT
        self.docs = {d:o.declarations(d) for d in o.FOLDERS}
        self.context = {d:o.manifest_context(d,v) for d,v in self.docs.items()}
        self.grid = load(self.root/"specgrid.json")
        self.plan = load(self.root/"attempts.json")
        self.terms = o.spec_index(self.grid,self.plan)
        self.terms.update(dict.fromkeys(o.AUXILIARY,"x"))
        self.raw = {rel:(self.root/rel).read_bytes() for rel in self.terms}
        self.versions = {v["manifest"]:(spec,i) for spec in self.grid for i,v in enumerate(spec["versions"])}
        self.digests = {}
        self.rows = {}
        for rel,raw in self.raw.items():
            m = json.loads(raw)
            self.digests[rel] = m["confirmation"]["digest"]
            for row in m["files"]:
                if row["role"]=="support":
                    path = str(Path(rel).parent/row["path"])
                    self.rows.setdefault(path,[]).append((rel,raw,row["sha256"].encode()))
        self.base = o.Data(self.root)
        self.second = o.Data(self.root/"batch2")

    def version(self,rel,raw):
        if rel in self.versions:
            spec,i = self.versions[rel]
            vs = spec["versions"]
            vs[i]["manifest_sha256"] = digest(raw)
            if i+1<len(vs):
                vs[i+1]["supersedes"] = vs[i]["manifest_sha256"]

    def evaluate(self,rel,obj,baseline):
        o = self.o
        folder,_,name = rel.rpartition("/")
        if rel in self.raw:
            # Rebind even a changed spec/extractor, but never repair a damaged confirmation.
            m = dict(obj,confirmation=dict(obj["confirmation"]))
            if m["confirmation"]["digest"]==self.digests[rel]:
                m["confirmation"]["digest"] = canonical({k:m[k] for k in ("target","spec","extract","tolerance")})
            self.version(rel,json.dumps(m,ensure_ascii=False).encode())
            try:
                o.validate_manifest(rel,m,self.docs[folder],self.context[folder],self.terms[rel])
            finally:
                self.version(rel,self.raw[rel])
        elif folder in self.docs and name in self.docs[folder]:
            local = dict(self.docs[folder],**{name:json.loads(encode(obj),parse_float=o.Decimal)})
            new = digest(encode(obj)).encode()
            refs = self.rows.get(rel,[])
            try:
                for key,raw,old in refs:
                    assert raw.count(old)==2,key
                    self.version(key,raw.replace(old,new))
                o.validate_declarations(folder,local,self.docs[""])
                if not folder:
                    o.validate_declarations("broken",self.docs["broken"],local)
            finally:
                for key,raw,_ in refs:
                    self.version(key,raw)
        elif rel in ("specgrid.json","attempts.json"):
            o.spec_index(obj if rel=="specgrid.json" else self.grid,obj if rel=="attempts.json" else self.plan)
        else:
            with patch(self.root,{rel:obj}):
                if rel=="hypotheses.json":
                    return dict(baseline,hypotheses=o.hypotheses(baseline["specs"]))
                if rel=="group.json":
                    return dict(baseline,track=o.track(self.base,self.second,baseline["main"],baseline["batch2"]))
                return o.compute()
        # A legal change must go through the complete computation before counting it.
        with patch(self.root,linked(self.root,rel,obj)):
            return o.compute()


def conclusions(obj):
    if isinstance(obj,dict):
        return {k:conclusions(v) for k,v in obj.items() if not k.endswith("sha256") and
                k not in ("settings","manifest","basis","keys")}
    if isinstance(obj,list):
        return [conclusions(v) for v in obj]
    return obj


def census(test,root,oracle,edits):
    import time
    from collections import Counter
    started = time.monotonic()
    app = hasattr(oracle,"validate_manifest")
    fast = AppSurvey(oracle) if app else None
    allowed = allowances(app)
    actual = oracle.compute()
    base = conclusions(actual)
    counts = Counter()
    found = set()
    probes = []
    files = sorted(root.rglob("*.json"))
    if app:
        test.assertEqual({p.relative_to(root).as_posix() for p in files
                          if p.name.endswith(".manifest.json") and not p.name.startswith("._")},fast.terms.keys())
    for path in files:
        rel = path.relative_to(root).as_posix()
        if rel.startswith("acceptance/") or path.name.startswith("._"):
            continue
        original = load(path)
        local = Counter()
        if rel in ("expected.json","timing-expected.json"):
            reference = actual if rel=="expected.json" else actual["timing"]
            compare = oracle.equal if app else oracle.compare_material
            compare(original,reference,rel)
            n = 0
            for field,obj in edits(original):
                test.assertNotEqual(obj,original,field)
                with test.assertRaises(ValueError,msg=field):
                    compare(obj,reference,rel)
                n += 1
            print("answers",rel,n,"rejected")
            continue
        for index,(field,obj) in enumerate(edits(original)):
            test.assertNotEqual(obj,original,rel+field)
            try:
                if app:
                    result = fast.evaluate(rel,obj,actual)
                else:
                    with patch(root,linked(root,rel,obj)):
                        result = oracle.compute()
            except ValueError as err:
                reason = str(err)
                test.assertTrue(reason and not any(token in reason for token in
                    ("unpack","expected.json","bindings.json integrity"," files binding ","support sha256 in ")),
                    (rel,field,reason))
                outcome = "reject"
            else:
                if conclusions(result)!=base:
                    outcome = "changed"
                else:
                    found.add(rel+field)
                    outcome = "allow" if rel+field in allowed else "survive"
                    if outcome=="survive":
                        print("SURVIVED",rel,field,flush=True)
            local[outcome] += 1
            if (app and index in (2,37,86,134)) or (not app and index in (0,1,4,9,16,24)):
                probes.append((rel,obj,outcome))
        counts.update(local)
        print("survey",rel,sum(local.values()),local["reject"],local["changed"],local["allow"],local["survive"],flush=True)
    print("total reject changed allow survive",sum(counts.values()),counts["reject"],counts["changed"],
          counts["allow"],counts["survive"],flush=True)
    test.assertEqual(found,set(allowed))
    test.assertGreaterEqual(len(probes),30)
    for i in range(30):
        rel,obj,status = probes[i*len(probes)//30]
        with patch(root,linked(root,rel,obj)):
            proc = run(root)
            test.assertEqual(proc.returncode,0 if status=="allow" else 1,(rel,proc.stderr))
            test.assertNotIn("Traceback",proc.stderr)
            if status=="reject":
                test.assertNotIn("expected.json",proc.stderr)
    print("independent processes 30/30",time.monotonic()-started)
    test.assertEqual(run(root).returncode,0)
