"""Synthetic collaboration controls with independently rebound rejection records."""
from contextlib import contextmanager
import subprocess
import sys

from test_census import canonical, digest, encode, linked, load, patch, rebind, run
from test_r15 import outcome


def discussion_edits(test, root):
    for name, field, edit in [
        ("empty", "changes", lambda c,b: c.update(changes=b["changes"]*2)),
        ("empty", "changes", lambda c,b: c.update(changes=b["changes"])),
        ("forged", "to", lambda c,b: c["changes"][0].update(to="not_credible")),
        ("forged", "reason", lambda c,b: c["changes"][0].update(reason="")),
        ("wrong-to", "new_evidence", lambda c,b:
         c["changes"][0]["new_evidence"][0].update(content_sha256="0"*64)),
        ("c", "new_evidence", lambda c,b: c["changes"][0].update(new_evidence=b["changes"][0]["new_evidence"]))]:
        book = load(root/"answers.json")
        current = book["discussion"]
        edit(current[name], current["b"])
        with test.subTest(case=name,field=field), patch(root,linked(root,"answers.json",book)):
            outcome(test, name+"."+field, run(root), "answers.json", name, field)
    case = load(root/"reasoning.json")
    data = case["evidence"][-1]
    data["work"]["id"] = "file:"+data["file"]["sha256"]
    with test.subTest(case="data.work.id"), patch(root,linked(root,"reasoning.json",case)):
        outcome(test,"data.work.id",run(root),"reasoning.json","data.work.id")
    outcome(test,"discussion recovery",run(root))


# Count calls at the writer, including same-byte writes. Delegate every call.
WATCH = """
import runpy, sys
generate = runpy.run_path(sys.argv[1])['generate']
save = generate.__globals__['save']
writes = []
def record(path,obj):
    writes.append(path)
    save(path,obj)
generate.__globals__['save'] = record
try:
    generate()
except (ValueError,KeyError,TypeError) as err:
    sys.exit('FAIL '+str(err))
finally:
    print('writes',len(writes))
"""


def observe(test,root,field=None):
    def snapshot():
        return {p:digest(p.read_bytes()) for p in root.rglob("*") if p.is_file()}
    before = snapshot()
    p = subprocess.run([sys.executable,"-I","-B","-c",WATCH,root/"generate.py"],text=True,capture_output=True)
    print("generate",field,p.returncode,p.stdout.strip(),p.stderr.strip(),flush=True)
    test.assertEqual(p.returncode,int(field is not None),p.stderr)
    if field:
        test.assertIn(field,p.stderr)
        test.assertEqual(p.stdout.strip(),"writes 0")
    else:
        test.assertGreater(int(p.stdout.split()[-1]),0)
    test.assertEqual(snapshot(),before)


@contextmanager
def replacement(path,raw):
    old = path.read_bytes()
    try:
        path.write_bytes(raw)
        yield
    finally:
        path.write_bytes(old)


@contextmanager
def rebound(root,hid,raw):
    """Preserve the precise decimal spelling when rebuilding all outer references."""
    case = load(root/"reasoning.json")
    row = next(r for r in case["decisions"] if r.get("target",{}).get("id")==hid)
    row["target"]["sha256"] = digest(raw)
    row["inputs"] = [row["target"]]
    row["claim_sha256"] = canonical(row["target"])
    key = "reason_binding" if hid=="h1" else "withdrawn_reason_binding"
    case[key]["scope"].update(target=row["target"],claim_sha256=row["claim_sha256"])
    rebind(case)
    with patch(root,linked(root,"reasoning.json",case)), replacement(root/"hypotheses"/hid/"v1.json",raw):
        yield


def generator_control(test,root,field):
    # Even the defective generator can run safely without contaminating the next test.
    files = ["hypotheses/h1/v1.json","hypotheses/h2/v1.json","bindings.json","reasoning.json"]
    originals = {key:(root/key).read_bytes() for key in files}
    try:
        observe(test,root,field)
    finally:
        for key,raw in originals.items():
            if (root/key).read_bytes()!=raw:
                (root/key).write_bytes(raw)


def hypothesis_edits(test,root,app):
    path = app/"hypotheses.json"
    actual = load(app/"expected.json")["specs"]["by_term"]["x"]["s003"]["attempts"][-1]
    test.assertEqual(actual["n"],83)
    for name, field, value in [
            ("positive","sample.sha256","0"*64),("wide","equivalence",dict(low=-100,high=100)),
            ("positive","登記未早於否決","2026-11-04T00:00:00Z"),
            ("changed","sample.sha256","0"*64),("changed","sample.sha256",actual["sample_sha256"])]:
        cases = load(path)
        case = next(c for c in cases if c["id"]==name)
        if field=="sample.sha256":
            case["prediction"]["sample"]["sha256"] = value
        elif field=="equivalence":
            case["prediction"]["equivalence"] = value
        else:
            case.update(registered_at=value,timing="post_hoc")
        version = dict(synthetic=True,**{k:v for k,v in case.items() if k not in ("id","spec")})
        with replacement(path,encode(cases)):
            with test.subTest(source=name,value=value,stage="generate"):
                generator_control(test,root,field)
            with test.subTest(source=name,value=value,stage="check"):
                if name=="changed":
                    outcome(test,name+" "+str(value),run(root),"hypotheses.json",field)
                else:
                    with rebound(root,"h1" if name=="positive" else "h2",encode(version)):
                        outcome(test,name+" "+str(value),run(root),field)
    version = root/"hypotheses/h2/v1.json"
    for value in ["0.0100000005","0.010000000005","0.0100000000000000001"]:
        for where in ("app","h2"):
            p = path if where=="app" else version
            raw = p.read_bytes().replace(b'"high": 0.01',b'"high": '+value.encode())
            test.assertNotEqual(raw,p.read_bytes())
            with test.subTest(where=where,value=value):
                if where=="app":
                    with replacement(p,raw):
                        generator_control(test,root,"equivalence.high")
                else:
                    with rebound(root,"h2",raw):
                        outcome(test,"h2 "+value,run(root),"hypotheses/h2/v1.json","equivalence.high")
    for i in (0,1):
        for at in ("2025-10-01T00:00:00Z","2025-09-30T23:59:59Z"):
            case = load(root/"reasoning.json")
            row = case["decisions"][i]
            row["at"] = at
            for item in case["evidence"]:
                if item["id"] in case["considered"]:
                    item["at"] = "2025-09-29T00:00:00Z"
            with patch(root,linked(root,"reasoning.json",case)):
                with test.subTest(rid=row["id"],at=at,stage="generate"):
                    generator_control(test,root,"登記未早於否決")
                with test.subTest(rid=row["id"],at=at,stage="check"):
                    outcome(test,row["id"]+" "+at,run(root),"登記未早於否決",row["id"])
    observe(test,root)
    outcome(test,"targets recovery",run(root))
