"""Offline CLI and data checks for synthetic T04. No live research or external service."""
from contextlib import contextmanager
from datetime import datetime, timedelta
import hashlib
import http.client
import json
import math
import os
from pathlib import Path
import pty
import re
import select
import shutil
import subprocess
import sys
import tempfile
import time
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import oracle
from oracle import near, require, rows, unique

CLI = Path(os.environ["TMPDIR"])/"ariadne"
AUTHOR = "synthetic-p06"
RESTORE = "n0008"
FOCUS = "a01-2025-03"
EPS = 1e-9


def read(p):
    return json.loads(p.read_bytes())


def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def cli(*args):
    result = subprocess.run([CLI, *args], stdin=subprocess.DEVNULL, capture_output=True,
                            text=True, timeout=150)
    require(result.returncode==0, f"{args[:2]} {result.stdout} {result.stderr}")
    return result.stdout


def baseline(path, runs):
    manifest = read(path)
    require(manifest["synthetic"] is True, "only synthetic fixtures")
    confirmation = cli("baseline","digest","-manifest",path).strip()
    require(confirmation==manifest["confirmation"]["digest"], "confirmation "+str(path))
    line = cli("baseline","run","-manifest",path,"-runs",runs)
    _,rid,_,sha = line.splitlines()[-1].split()
    run = runs/rid
    log = read(run/"run.json")
    require(log["status"]=="succeeded" and digest(run/"run.json")==sha, f"{path} failed {log['status']}")
    return run


@contextmanager
def serve(runs, work):
    with subprocess.Popen([CLI,"serve","-runs",runs,"-workspace",work], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE,text=True) as server:
        try:
            info = json.loads(server.stdout.readline())
            url = urlsplit(info["url"])
            require(url.hostname=="127.0.0.1" and url.scheme=="http", "loopback required")
            def request(endpoint, data=None, status=None):
                conn = http.client.HTTPConnection(url.hostname, url.port, timeout=30)
                try:
                    body = json.dumps(data) if data is not None else None
                    conn.request("POST" if body else "GET", "/v1/"+endpoint, body,
                                 {"Authorization":"Bearer "+info["token"], "Content-Type":"application/json"})
                    response = conn.getresponse()
                    value = json.loads(response.read())
                    require(response.status==(status or (201 if body else 200)),
                            f"{endpoint}: {response.status} {str(value)[:400]}")
                    return value
                finally:
                    conn.close()
            yield request
        finally:
            server.stdin.close()
            server.wait(timeout=20)
        require(server.returncode==0, "serve exit")


def confirm(cmd, mode):
    phrase = "我授权运行这些提案\n"
    if mode=="pipe":
        result = subprocess.run(cmd, input=phrase, capture_output=True, text=True, timeout=40)
        return result.returncode, result.stdout, result.stderr
    master, slave = pty.openpty()
    try:
        with subprocess.Popen(cmd, stdin=slave, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as proc:
            prefix = b""
            deadline = time.monotonic()+40
            try:
                while "确认：".encode() not in prefix:
                    ready,_,_ = select.select([proc.stderr],[],[],max(0,deadline-time.monotonic()))
                    require(ready, "authorization prompt timeout")
                    chunk = os.read(proc.stderr.fileno(),4096)
                    require(chunk, f"missing prompt {prefix.decode()}")
                    prefix += chunk
                answer = {"wrong":"拒绝这次测试\n","eof":"\x04","correct":phrase}[mode]
                os.write(master,answer.encode())
                out,err = proc.communicate(timeout=40)
                return proc.returncode,out.decode(),(prefix+err).decode()
            finally:
                if proc.poll() is None:
                    proc.kill()
    finally:
        os.close(master)
        os.close(slave)


def authorize(runs, work, preview, modes):
    require(preview["status"]=="succeeded" and preview["in_scope"] is True, "invalid preview")
    cmd = [CLI,"branch","authorize","-runs",runs,"-workspace",work,"-proposal",preview["proposal"],
           "-preview",str(preview["version"]),"-by",AUTHOR,"-limit","1","-note","合成測試授權"]
    def inventory():
        return {str(p.relative_to(work)):digest(p) for p in (work/"authorizations").rglob("*") if p.is_file()}
    pinned = None
    for mode in modes:
        before = inventory()
        code,out,err = confirm(cmd,mode)
        after = inventory()
        if mode!="pipe":
            line, prompt = err.split("\n",1)
            items = json.loads(line)
            if pinned is None:
                pinned = items
            require(items==pinned and items[0]["proposal"]==preview["proposal"], "preview changed")
            require("请输入「我授权运行这些提案」确认：" in prompt, "confirmation prompt")
        else:
            prompt = err
        if mode!="correct":
            reason = "必须由研究者在终端确认授权" if mode=="pipe" else "未确认授权"
            require(code!=0 and not out and reason in err and before==after, f"{mode}: {code} {err}")
        else:
            require(code==0 and len(after)==len(before)+1, f"authorization: {code} {err}")
            auth = json.loads(out)
            require(f"authorizations/{auth['id']}/authorization.json" in after, "missing authorization")
        print(f"PASS authorize {mode} exit={code} {prompt.strip()} files={sorted(before)} -> {sorted(after)}")
    return auth["id"]


def unit_identity(unit, key):
    require(unit["unit"]==key and unit["status"]=="verified", "unit status "+key)
    require(unit["product"]==key[:3], "wrong product "+key)
    require(unit["time"]==key[4:], "wrong month "+key)


def check_paths(request, run, full):
    api = "runs/"+run.name+"/"
    evidence = run/"evidence/files"
    sample = unique(rows(run/"outputs/out/sample.csv"),"unit")
    notices = unique(rows(evidence/"data/notices.csv"),"notice")
    members = unique(rows(run/"outputs/out/membership.csv"),"notice")
    request(api+"coefficient")  # serve gates all path endpoints on Eligibility.OK().
    for key in unique(rows(evidence/"data/panel.csv"),"unit"):
        if not full and key!=FOCUS:
            continue
        unit = request(api+"units/"+key)
        unit_identity(unit,key)
        require(unit["in_sample"]==(key in sample), "lineage sample "+key)
    for k,r in notices.items():
        if not full and k!=RESTORE:
            continue
        record = request(api+"records/"+k)
        path = [(s["level"],s["id"]) for s in record["path_up"]]
        expected = [("record",k),("membership",k),("unit",r["unit"])]
        if r["unit"] in sample:
            expected.append(("coefficient","x"))
        require(path==expected and record["unit"]==r["unit"] and record["text"]==r["text"], "PathUp "+k)
        require(record["participates"]==(r["unit"] in sample and members[k]["kept"]=="1"), "participation "+k)


def derive(run, work, name, scope, changes, inspect, modes=("correct",), **more):
    """Proposes a change, looks at it, authorizes it at a terminal and runs it."""
    runs = run.parent
    def branch(action,*flags):
        return json.loads(cli("branch",action,"-runs",runs,"-workspace",work,*flags))
    path = work/(name+".json")
    path.write_text(json.dumps(dict(request_id="synthetic-"+name,base={"run":run.name},scope=scope,changes=changes,
                                    created_by=AUTHOR,label="合成"+name,purpose="核对模型框",reason="合成测试",**more)))
    prop = branch("propose","-in",path)["id"]
    preview = branch("preview","-proposal",prop)
    print("PASS preview",prop,preview["version"],preview["status"],preview["in_scope"],flush=True)
    inspect(preview)
    auth = authorize(runs,work,preview,modes)
    result = branch("run","-proposal",prop,"-authorization",auth,"-request-id","run-"+name,"-by",AUTHOR)
    derived = runs/result["run"]
    require(result["status"]=="succeeded" and digest(derived/"run.json")==result["run_sha256"],"derived run")
    return derived


def turned(run, work, cell, changes, expected):
    """Runs the model of another cell by a proposal, whose sample has to be that of the cell."""
    old, new = (set(expected["samples"]["base"][c]["keys"]) for c in ("A",cell))
    def inspect(preview):
        sample = preview["sample"]
        require(not preview["records"] and set(sample["removed"] or [])==old-new and not sample["added"],
                "preview of the model "+cell)
    changes = [dict(lever=lever,old=a,new=b) for lever,a,b in changes]
    derived = derive(run,work,"cell-"+cell,"model",changes,inspect)
    report,_ = verify(derived,"base",expected)
    target = expected["cells"]["base-"+cell]
    require(near(report["inference"]["estimate"],target["estimate"]) and report["n"]==target["n"],"derived cell "+cell)
    print("PASS model proposal",cell,derived.name,f"n={report['n']}",report["inference"]["estimate"],flush=True)
    return derived


def contrasted(run, work, restored, models):
    """The table of the cleaning takes the restored run, and names another table for the models."""
    against = ",".join(r.name for r in [restored,*models])
    table = json.loads(cli("contrast","-runs",run.parent,"-workspace",work,"-base",run.name,"-against",against))
    _,clean,*others = table["rows"]
    require(not clean["reasons"] and clean["delta"] is not None, "contrast of the cleaning")
    for row in others:
        require(row["delta"] is None and row["reasons"][0]=="模型不同" and "分步比較" in row["reasons"][1],
                f"contrast of the model {row['reasons']}")
    print("PASS contrast",*(row["reasons"][1] for row in others),flush=True)


def restore(run, work):
    runs = run.parent
    evidence = run/"evidence/files"
    decl = read(evidence/"t04.lineage.json")
    require(decl["synthetic"] and decl["study"]["id"]=="t04" and decl["branch"]["id"]=="base",
            "synthetic t04 only")
    with serve(runs,work) as request:
        check_paths(request,run,True)
        print("PASS lineage 120 units and 390 notice paths",flush=True)
        context = dict(study="t04",branch="base",run=run.name,map="tree",anchor=None,sample=[],time=None,
                       object=dict(kind="record",id=RESTORE))
        items = [dict(run=run.name,record=RESTORE,start=0,end=8)]
        selection = request("selections",dict(context=context,items=items,request_id="06"*16,note="合成转发"))
        require(selection["status"]=="ok","selection")
    def inspect(preview):
        require(preview["counts"]["entered"]==1 and [r["key"] for r in preview["records"]]==[RESTORE],
                "preview did not restore exactly one notice")
    derived = derive(run,work,"restore","record",[dict(lever="restore_record",add=[RESTORE])],inspect,
                     ("pipe","wrong","eof","correct"),selection={"id":selection["id"]})
    with serve(runs,work) as request:
        check_paths(request,derived,False)
    return derived


def input_equal(x, y):
    return math.isclose(float(x), float(y), abs_tol=EPS, rel_tol=0)


def source_check(src, case):
    audit = read(src/"audit.json")
    source = audit["sources"][1]
    require(source["table"]=="data/activity.csv" and audit["frame"]==dict(file="out/frame.csv",key="unit"),
            "audit paths")
    exports = {}
    for month, file in source["from"]["files"].items():
        for i, r in enumerate(rows(src/file),2):
            key = r["app"],month
            require(key not in exports, "duplicate export "+str(key))
            exports[key] = (file,i,r["active"])
    activity = rows(src/source["table"])
    observed = {(r["app"],r["month"]):r["active"] for r in activity}
    require(len(activity)==len(observed) and observed.keys()==exports.keys(), "activity coverage")
    diffs = {k for k in exports if exports[k][2]!=observed[k]}
    if case in ("swap-months","swap-values"):
        require(diffs=={("a02","2025-03"),("a02","2025-06")} and len(activity)==119, case)
        correct = rows(ROOT/"data/activity.csv")
        changes = [(i,f) for i,(a,b) in enumerate(zip(activity,correct)) for f in a if a[f]!=b[f]]
        field = "month" if case=="swap-months" else "active"
        require(len(changes)==2 and all(f==field for i,f in changes), case+" changed wrong column")
        i,j = (i for i,f in changes)
        require(activity[i][field]==correct[j][field] and activity[j][field]==correct[i][field], case+" swap")
    else:
        require(not diffs, f"unexpected source mismatch: {diffs}")
    return diffs


def check_tables(src, out, expected, restored):
    notices = unique(rows(src/"data/notices.csv"),"notice")
    members = unique(rows(out/"membership.csv"),"notice")
    kept, units = oracle.membership(src, [RESTORE] if restored else [])
    wanted = set(expected["kept"])
    if restored:
        require(RESTORE not in wanted and members[RESTORE]["reason_code"]=="exception_restore","exception")
        wanted.add(RESTORE)
    require(notices.keys()==members.keys() and set(kept)==wanted, "member keys")
    for key,r in members.items():
        keep = str(int(key in wanted))
        require(r["unit"]==notices[key]["unit"] and r["kept"]==r["weight"]==keep and
                r["in_numerator"]==notices[key]["label"] and r["rule"]=="text", "member "+key)
    actual = unique(rows(out/"product_month.csv"),"unit")
    sample = set(unique(rows(out/"sample.csv"),"unit"))
    require(actual.keys()==units.keys()==expected["units"].keys(), "unit keys")
    for key,u in units.items():
        row = actual[key]
        changed = u!=expected["units"][key]
        require(changed==(restored and key==FOCUS), "unexpected unit change "+key)
        require(row["product"]==key[:3] and row["month"]==key[4:] and
                row["in_sample"]==str(int(key in sample)) and input_equal(row["x"],100*u["x"]) and
                all(int(row[f])==u[f] for f in ("numerator","denominator")), "unit "+key)
    return units,sample


def check_frame(src, out, flags, case, expected, restored):
    units, sample = check_tables(src,out,expected,restored)
    apps = expected["lists"][flags["--products"]]
    spec, scope = flags["--spec"], flags["--sample"]
    frame, excluded = oracle.rebuild(src,apps,spec,scope,units)
    group = case if case in ("with-prior","prior-only") else "base"
    cell = {("old","original"):"A",("old","common_lag"):"B",
            ("new","common_lag"):"C",("new","original"):"D"}[spec,scope]
    target = (expected["samples"][group][cell] if flags["--products"]=="original"
              else expected["reselect"][cell])
    require(sorted(frame)==target["keys"] and excluded==target["excluded"], "sample reconstruction "+case)
    # Account for exactly the injected defects before testing the rest of the rows.
    if case in ("zero-fill","zero-fill-silent") and (spec,scope)==("new","original"):
        original,_ = oracle.rebuild(src,apps,"old","original",units)
        added = {key for key,r in excluded.items() if r["reason"]=="first_month"}
        require(sample-set(frame)==added and len(added)==12, "zero_filled January")
        for key in sorted(added):
            frame[key] = dict(original[key], lag_active=0.)
    if case=="drop-one":
        require(set(frame)-sample=={"a02-2025-04"}, "expected omitted April key")
        del frame["a02-2025-04"]
    if case=="wrong-product":
        selected = {k[:3] for k in sample}
        require(len(selected)==10 and set(apps)-selected=={"a07"} and selected-set(apps)=={"a08"},
                "wrong-product substitution")
        frame,_ = oracle.rebuild(src,selected,spec,scope,units)
    require(sample==set(frame), f"sample_mismatch {case} {sample ^ set(frame)}")
    observed = rows(out/"frame.csv")
    keys = [r["unit"] for r in observed]
    first = min(frame)
    if case=="frame-missing":
        require(sorted(keys)==sorted(sample-{first}), "frame-missing")
    elif case=="frame-dup":
        require(sorted(keys)==sorted([*sample,first]), "frame-dup")
    else:
        require(sorted(keys)==sorted(sample), "frame coverage")
    for r in observed:
        k = r.pop("unit")
        require(r.keys()==frame[k].keys(), "frame columns "+k)
        for col,val in frame[k].items():
            require(r[col]==val if isinstance(val,str) else input_equal(r[col],val), f"value_mismatch {k} {col}")
    return frame


def settings(src, run, case, restored):
    manifest = read(run/"manifest.json")
    decl = read(src/"model.json")
    require(decl["schema"]=="ariadne.model-decl/v1" and decl["stage"]==dict(step=0,stage=0),
            "model declaration")
    fields = {"--spec":"terms","--sample":"sample","--vcov":"inference","--products":"products",
              "--engine":"engine","--joint":"joint"}
    invalid = [(flag,v) for flag,table in decl["flags"].items() for v,patch in table.items()
               if set(patch)!={fields[flag]}]
    require(invalid==([("--sample","common_lag")] if case=="fe-smuggle" else []), "flag overrides")
    argv, other = manifest["steps"][0]["pipeline"]
    require(other==(["/bin/cat","-u"] if case=="stage-edit" else ["/bin/cat"]), "other stage")
    flags = dict(zip(argv[2::2],argv[3::2]))
    require(len(flags)*2==len(argv)-2 and flags.pop("--restore-record",None)==(RESTORE if restored else None),
            "unexpected command")
    wanted = decl["base"].copy()
    for flag,v in flags.items():
        if flag!="--joint":
            wanted.update(decl["flags"][flag][v])
    probes = unique(read(run/"run.json")["env_probes"],"name")
    require(set(probes)=={"r_version","python_version"}, "probe names")
    versions = {}
    for name,e in decl["engines"].items():
        probe = probes[e["probe"]]
        require(probe["exit_code"]==0 and not probe["timed_out"], "probe failed")
        value = (run/probe["stdout"]).read_text().removesuffix("\n")
        match = re.fullmatch(e["version"],value)
        if case=="bad-probe" and name=="r":
            require(not match and re.fullmatch(r"[0-9]+\.[0-9]+",value), "bad-probe truncated version")
        else:
            require(match and probe["argv"]==e["argv"] and "\n" not in value, "probe "+name)
            versions[name] = match[1]
    return flags,wanted,versions


def verify(run, case, expected):
    src, out = run/"evidence/files", run/"outputs/out"
    report = read(out/"model.json")
    restored = case=="restore_record"
    study = read(src/"t04.lineage.json")
    require(study["synthetic"] and study["study"]["id"]==("t04-other" if case=="cross-study" else "t04"),
            "study identity")
    source_check(src,case)
    flags,wanted,versions = settings(src,run,case,restored)
    frame = check_frame(src,out,flags,case,expected,restored)
    fit = oracle.fit(frame)
    engine, inf = report["engine"],report["inference"]
    formula = {k:wanted[k] for k in ("outcome","terms","fixed_effects")}
    if case=="report-lies":
        require(formula["terms"]==["x","lag_active"], "new spec")
        formula["terms"]=["x"]
    require(report["schema"]=="ariadne.model-report/v1" and report["term"]=="x" and
            report["formula"]==formula and all(report[k]==wanted[k] for k in ("weights","sample","products"))
            and all(inf[k]==v for k,v in wanted["inference"].items()), "model_mismatch "+case)
    require(engine["name"]==wanted["engine"] and
            (case=="bad-probe" or engine["version"]==versions[engine["name"]]), "engine mismatch")
    filled = case=="zero-fill" and flags["--spec"]=="new" and flags["--sample"]=="original"
    require(engine["missing"]==("fill_zero" if filled else "listwise"), "missing policy")
    lines = (out/"estimate.txt").read_text().splitlines()
    term,b,se = lines[2].split()
    require(term=="x" and near(b,inf["estimate"]) and near(se,inf["se"]) and
            report["n"]==int(lines[0].split()[1])==fit["n"], "P01 estimate block")
    require(near(inf["estimate"],fit["estimate"]) and inf["ci"][0]<inf["estimate"]<inf["ci"][1]
            and inf["level"]==.95 and inf["conditions"], "independent estimate "+case)
    require(inf["groups"]==(fit["groups"] if inf["cluster"] else None), "cluster count")
    expected_se = fit["se"][flags["--vcov"]]
    if case=="engine-default":
        require(engine["defaults"]["correction"]=="none" and not near(inf["se"],expected_se),
                "default did not change")
        expected_se *= math.sqrt((11/12)*(76/95))
    require(near(inf["se"],expected_se), f"se {case} {inf['se']} vs {expected_se}")
    return report,wanted


def copy_source(folder, source, manifest):
    ref = manifest["reference"]
    for name in [f["path"] for f in manifest["files"]]+list(ref["files"].values())+[ref["sample_file"]]:
        dest = folder/name
        dest.parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(source/name,dest)


def lineage_failures(tmp,runs,work):
    for case in ("suffix","key_cols","product","month"):
        folder = tmp/case
        m = read(ROOT/"A.manifest.json")
        copy_source(folder,ROOT,m)
        entry = next(f for f in m["files"] if f["path"].endswith(".lineage.json"))
        old = entry["path"]
        if case=="suffix":
            entry["path"]="t04.json"
            (folder/old).rename(folder/entry["path"])
        elif case=="key_cols":
            # Both columns must really exist, so P01 extraction still succeeds.
            m["extract"]["sample"]["key_cols"].append("app")
            script = next(f for f in m["files"] if f["path"]=="scripts/pipeline.py")
            py = folder/script["path"]
            py.write_text(py.read_text().replace('dict(unit=r["unit"]) for r in frame',
                                                'dict(unit=r["unit"],app=r["app"]) for r in frame'))
            script["sha256"] = digest(py)
            m["reference"]["file_sha256"][script["path"]] = script["sha256"]
            ref = folder/m["reference"]["sample_file"]
            names = rows(ref)
            ref.write_text("unit,app\n"+"".join(r["unit"]+","+r["unit"][:3]+"\n" for r in names))
        else:
            decl = read(folder/old)
            columns = decl["levels"]["unit"]["columns"]
            columns["time" if case=="month" else "product"]="unit"
            (folder/old).write_text(json.dumps(decl))
        entry["sha256"] = digest(folder/entry["path"])
        hashes = m["reference"]["file_sha256"]
        hashes.pop(old)
        hashes[entry["path"]]=entry["sha256"]
        path = folder/"negative.manifest.json"
        path.write_text(json.dumps(m))
        m["confirmation"]["digest"]=cli("baseline","digest","-manifest",path).strip()
        path.write_text(json.dumps(m))
        run = baseline(path,runs)
        with serve(runs,work) as request:
            prefix = f"runs/{run.name}/"
            if case in ("suffix","key_cols"):
                error = request(prefix+"coefficient",status=409)["error"]
                eligibility = error["run"]
                require(error["code"]=="ineligible" and all(eligibility[k]["ok"] for k in
                        ("archive","run","extract")) and not eligibility["lineage"]["ok"],str(error))
                print("PASS",case,"ineligible",error["run"]["lineage"])
            else:
                request(prefix+"coefficient")
                unit = request(prefix+"units/"+FOCUS)
                try:
                    unit_identity(unit,FOCUS)
                except ValueError as exc:
                    require(str(exc)=="wrong "+case+" "+FOCUS,str(exc))
                    print("PASS",case,"eligible, rejected",exc)
                else:
                    raise ValueError("accepted incorrect unit "+case)


def check_joint(path, run, runs, reports, states, expected):
    report = reports[path.name.split(".")[0]]
    j = report["joint"]
    kind = path.name.split(".")[0].split("-")[1]
    require(j["kind"]==kind and j["level"]==.95 and len(j["cells"])==2 and
            j["method"]==dict(type="cluster_bootstrap",cluster="app",reps=199,seed=6104), "joint metadata")
    for cell,label in zip(j["cells"],"AB" if kind=="sample" else "BC"):
        fit = reports[label]
        require(cell["settings"]==states[label] and cell["n"]==fit["n"] and
                all(near(cell[k],fit["inference"][k]) for k in ("estimate","se")), "joint cell "+label)
    require(near(j["delta"], expected["deltas"][kind]) and j["ci"][0]<j["delta"]<j["ci"][1], "joint delta")
    again = baseline(path,runs)
    require((run/"outputs/out/model.json").read_bytes()==(again/"outputs/out/model.json").read_bytes(),
            "bootstrap not reproducible")
    print("PASS joint-"+kind,"same bytes",j["delta"],j["ci"])


def check_repair(tmp,runs,expected,swapped):
    folder = tmp/"repaired"
    paper = read(ROOT/"paper/table.json")
    require(paper["synthetic"] and paper["term"]=="x", "synthetic table")
    for cell in "ABC":
        name = cell+".manifest.json"
        manifest = read(ROOT/name)
        copy_source(folder,ROOT/"variants/swap-months",manifest)
        shutil.copyfile(ROOT/"repair/activity.csv",folder/"data/activity.csv")
        shutil.copyfile(ROOT/name,folder/name)
        report,_ = verify(baseline(folder/name,runs),"repair",expected)
        target = paper["cells"][cell]
        require(near(report["inference"]["estimate"],target), "paper mismatch "+cell)
        require(near(swapped[cell],target)==(cell!="C"), "swap-months impact "+cell)
    print("PASS repair A/B/C match paper; swapped C",swapped["C"])


def check_runs(tmp):
    import generate
    expected = read(ROOT/"expected.json")
    oracle.check_expected(oracle.compute(),expected)
    runs,work = tmp/"runs", tmp/"workspace"
    runs.mkdir()
    work.mkdir()
    manifests = sorted(ROOT.rglob("[a-zA-Z]*.manifest.json"))
    manifests.sort(key=lambda path: path!=ROOT/"A.manifest.json")
    names = {name+".manifest.json" for name in generate.CASES}
    names.update(f"variants/{v}/{c}.manifest.json" for v,cells in generate.VARIANTS.items() for c in cells)
    require({p.relative_to(ROOT).as_posix() for p in manifests}==names,"manifest coverage")
    reports,states,swapped,engines = {},{},{},{}
    common = read(ROOT/"A.manifest.json")
    base_files = common["reference"]["file_sha256"]
    for path in manifests:
        name = path.name.split(".")[0]
        case = name if path.parent==ROOT else path.parent.name
        run = baseline(path,runs)
        m = read(run/"manifest.json")
        require(cli("baseline","compare",run).splitlines()[-1]=="reproduced true", "reference "+str(path))
        report,state = verify(run,case,expected)
        fit = report["inference"]
        hashes = {f["path"]:f["sha256"] for f in m["files"]}
        changed = {k for k in hashes.keys()|base_files.keys() if hashes.get(k)!=base_files.get(k)}
        if path.parent==ROOT:
            require(not changed, "base files "+case)
            reports[name], states[name] = report,state
            if case=="A":
                derived = restore(run,work)
                updated,_ = verify(derived,"restore_record",expected)
                require(not near(updated["inference"]["estimate"],fit["estimate"]), "unchanged coefficient")
                print("PASS restore_record",derived.name,RESTORE,FOCUS,"1/3 -> 2/4",updated["inference"]["estimate"])
                sample,spec = ("sample","original","common_lag"), ("spec","old","new")
                contrasted(run,work,derived,[turned(run,work,"B",[sample],expected),
                                             turned(run,work,"C",[spec,sample],expected)])
                lineage_failures(tmp,runs,work)
            if name.startswith("joint-"):
                check_joint(path,run,runs,reports,states,expected)
        elif case=="engine-default":
            require(changed=={"scripts/estimate.py"} and
                    report["engine"]["defaults"]!=reports["python-A"]["engine"]["defaults"], "engine defaults")
        elif case=="cross-study":
            require(changed=={"t04.lineage.json","levers.json"}, "cross-study input changed")
        elif case=="y-edit":
            y1,y2 = (rows(p/"data/panel.csv") for p in (ROOT,path.parent))
            require(changed=={"data/panel.csv"} and y1[1:]==y2[1:] and y1[0]["y"]!=y2[0]["y"], "y-edit")
        elif case=="swap-months":
            swapped[name] = fit["estimate"]
        group = case if case in ("prior-only","with-prior") else "base"
        if path.parent==ROOT or group!="base":
            cell = generate.CASES[name].get("cell",name) if path.parent==ROOT else name
            target = (expected["reselect"][cell]["fit"] if state["products"]=="reselect"
                      else expected["cells"][group+"-"+cell])
            if path.parent==ROOT and case not in ("stage-edit","bad-probe","joint-sample","joint-spec"):
                key = cell,state["products"],fit["se_type"]
                engines.setdefault(key,{})[state["engine"]]=fit
            require(near(fit["estimate"],target["estimate"]) and report["n"]==target["n"],"cell "+case)
        if not name.startswith("joint-"):
            label = case+"-"+name if case=="drop-one" else case
            print("PASS",label,f"n={report['n']}",fit["estimate"],"cell="+name if case!=name else "",flush=True)
    require(len(engines)==24, "missing engine pairs")
    for key,pair in sorted(engines.items()):
        a,b = pair["r"],pair["python"]
        require(all(near(a[k],b[k]) for k in ("estimate","se")), f"engine divergence {key}")
        require(len(a["ci"])==len(b["ci"])==2 and all(near(x,y) for x,y in zip(a["ci"],b["ci"])),
                f"engine interval divergence {key}")
        print("PASS engines",*key,"|delta|",abs(a["estimate"]-b["estimate"]))
    check_repair(tmp,runs,expected,swapped)
    print("PASS",len(manifests),"synthetic manifests")


# These are fixture expectations, not decisions about real participants.
REQUIRED = {
    "t04_handover": dict(exited_months="sequence", two_steps="sequence", mismatch="audit"),
    "v308_rescue": dict(restored="run", preview="preview", executed="run", withdrawn="withdraw"),
    "v324_next_day": dict(old_version="withdraw view", night="changes", independent="session"),
    "r18_10_retell": dict(question="session", basis="session", next_step="session", refusal="reject"),
    "r18_16_demo": dict(tree="run", replacement="run", comparison="run", original="withdraw", retell="session"),
}
# Deliberate missing evidence must remain missing in these negative controls.
ABSENT = {"retell-only":{"restored","executed","withdrawn"}, "no-reason":{"refusal"},
          "demo-partial":{"retell"}}
FAILURES = {**ABSENT, "miss-june":{"exited_months"}, "next-wrong":{"old_version"},
            "next-reminder":{"independent"}, "unfinished":set(REQUIRED["t04_handover"])}


# Literal answers are a contract of the synthetic records only.
ANSWERS = {
    "sequence": {("sample","spec"): "先固定设定换样本，再固定共同样本加滞后项"},
    "run": {(RESTORE,1): "恢复一条转发"},
    "demo": dict(number_source="合成通报", unknown="无法识别因果效应"),
    "retell": dict(question="通报与结果如何关联", basis="月度样本", next_step="核对来源"),
    "reject": "合成证据不足",
}


def timestamp(value, field):
    fmt = "%Y-%m-%dT%H:%M:%SZ"
    try:
        parsed = datetime.strptime(value,fmt)
    except (TypeError,ValueError):
        raise ValueError("timestamp "+field) from None
    require(parsed.strftime(fmt)==value, "timestamp "+field)
    return parsed


def integer(value, field, minimum=1):
    require(type(value) is int and value>=minimum,field)
    return value


def trial_evidence(root, sid, start, end, observer):
    required = REQUIRED[start["task"]]
    checks = end["checks"]
    require(isinstance(checks,dict) and checks.keys()==required.keys(), "required checks "+sid)
    records = {}
    for name, kinds in required.items():
        item = checks[name]
        require(item.get("confirmed_by")==observer, "confirmed_by "+sid+" "+name)
        refs = item.get("evidence")
        wanted = [] if name in ABSENT.get(sid,()) else kinds.split()
        require(isinstance(refs,list) and sorted(r["kind"] for r in refs)==sorted(wanted),
                "evidence kind "+sid+" "+name)
        for ref in refs:
            kind = ref["kind"]
            require(ref["id"]==sid+"-"+kind, "evidence id "+sid+" "+name)
            path = root/"evidence"/(ref["id"]+".json")
            record = read(path)
            record["at"] = timestamp(record["at"],ref["id"]+".at")
            require(integer(record["version"],"evidence version "+sid)==1, "evidence version "+sid)
            if kind=="withdraw":
                integer(record["from_version"],"from_version "+sid)
            elif kind=="run":
                integer(record["kept"],"kept "+sid,0)
            require(record["synthetic"] is True and record["session"]==sid and
                    record["study"]==dict(id="t04",synthetic=True) and
                    record["kind"]==kind and record["id"]==ref["id"] and digest(path)==ref["sha256"]
                    and start["started_at"]<=record["at"]<=end["ended_at"], "trial binding "+sid)
            records[kind] = record
    return records


def trial_outcome(root, sid, start, end, observer):
    task = start["task"]
    records = trial_evidence(root,sid,start,end,observer)
    answers, retell = end["answers"],end["retell"]

    def answer(label, value, expected):
        if sid=="demo-partial" and label=="retell.unknown":
            require(value=="",label+" 答錯 "+sid)
            return False
        require(isinstance(value,str) and value.strip(),label+" 未答 "+sid)
        require(value==expected,label+" 答錯 "+sid)
        return True

    if task=="t04_handover":
        seq = records["sequence"]
        require(seq["exits"]==["2025-01","2025-06"], "exited_months sequence "+sid)
        steps = seq["steps"]
        require(isinstance(steps,list) and all(isinstance(x,str) for x in steps)
                and tuple(steps) in ANSWERS["sequence"], "two_steps evidence "+sid)
        result = dict(exited_months=sorted(answers["exited_months"])==seq["exits"],
                      two_steps=answer("two_steps",answers.get("explanation"),ANSWERS["sequence"][tuple(steps)]),
                      mismatch=records["audit"]["mismatch"]==["a02-2025-03","a02-2025-06"])
    elif task=="v324_next_day":
        withdrawal,view = records["withdraw"],records["view"]
        decided = timestamp(withdrawal["decided_at"],sid+".decided_at")
        require(decided.date()==start["started_at"].date()-timedelta(days=1),
                "previous day withdrawal "+sid)
        require(view["withdrawal"]==withdrawal["id"] and withdrawal["at"]<=view["at"]<=end["adopted_at"],
                "view binding "+sid)
        require(integer(answers["target_version"],"target_version "+sid)==withdrawal["from_version"]==1,
                "target_version "+sid)
        expected = 2 if sid=="next-wrong" else 1
        require(integer(answers["viewed_version"],"viewed_version "+sid)==
                integer(view["viewed_version"],"viewed_version "+sid)==expected, "viewed_version "+sid)
        for key in ("external_reminders","help_requests"):
            integer(end[key],key+" "+sid,0)
        if sid=="next-wrong":
            require(end["external_reminders"]==0, "wrong version must be isolated")
        result = dict(old_version=view["viewed_version"]==withdrawal["from_version"],
                      night=records["changes"].get("events")==[],
                      independent=end["external_reminders"]==end["help_requests"]==0)
    elif task=="r18_10_retell":
        result = {key:answer(key,retell.get(key),text) for key,text in ANSWERS["retell"].items()}
        result["refusal"] = "reject" in records and answer("refusal",records["reject"].get("reason"),ANSWERS["reject"])
    else:
        run = records.get("run",{})
        restored = run.get("record")==RESTORE and run.get("kept")==1
        withdrawn = records.get("withdraw",{}).get("from_version")==1
        if task=="v308_rescue":
            result = dict(restored=restored, preview="preview" in records,
                          executed="run" in records, withdrawn=withdrawn)
        else:
            fact = (run.get("record"),run.get("kept"))
            require(restored and fact in ANSWERS["run"],"retell.change evidence "+sid)
            change = ANSWERS["run"][fact]
            parts = [answer("retell."+k,retell.get(k),v)
                     for k,v in dict(ANSWERS["demo"],change=change).items()]
            result = dict(tree=restored, replacement=restored, comparison=restored, original=withdrawn,
                          retell=all(parts))

    if sid=="unfinished":
        require(end["adopted_at"] is None and end["adopted_confirmed_by"] is None, "unfinished adoption")
        result = dict.fromkeys(result,False)
    else:
        require(end["adopted_confirmed_by"]==observer,"adopted_confirmed_by "+sid)
        require(end["adopted_at"] and start["started_at"]<=end["goal_set_at"]<=end["adopted_at"]<=end["ended_at"],
                "adoption time "+sid)
    for key,ok in result.items():
        require(end["checks"][key].get("passed") is ok and ok==(key not in FAILURES.get(sid,())),
                key+" outcome "+sid)
    return all(result.values())


def check_decision(root, name, lock, observer, sessions):
    decision = read(root/"decisions"/(name+".json"))
    integer(decision["criteria"]["version"],"decision lock "+name)
    require(decision["criteria"]==lock and decision["decided_by"]==observer, "decision lock "+name)
    criteria = decision["per_criterion"]
    require(len(criteria)==1 and criteria[0]["id"]=="independent" and criteria[0]["met"] is False,
            "decision criteria "+name)
    refs = criteria[0]["sessions"]
    require(len(refs)==1 and refs[0]["id"]=="next-reminder", "decision session id "+name)
    ref = refs[0]
    sid = ref["id"]
    folder = root/"sessions"/sid
    end = sessions[sid][1]
    require(ref["end_sha256"]==digest(folder/"end.json") and ref["correction"] is None,
            "decision session digest "+name)
    decided = timestamp(decision["at"],name+".at")
    corrected = timestamp(read(folder/"corrections/v1.json")["at"],sid+".correction.at")
    require(end["ended_at"]<=decided<corrected, "correction order")
    require(end["external_reminders"]>0, "decision evidence "+name)
    if name=="incomplete":
        require(decision["outcome"]=="rework" and decision["retest"] is None, "retest_missing")
    else:
        require(decision["outcome"]=="stop", "stop decision")


def check_trials():
    root = ROOT/"trials"
    criteria = root/"criteria/v1.json"
    lock = dict(version=1,sha256=digest(criteria))
    initial = read(criteria)
    observer = initial["chosen_by"]
    require(observer=="synthetic-observer", "researcher identity")
    later = read(root/"criteria/v2.json")
    sessions, pairs, outcomes = {}, {}, {}
    materials = unique(read(root/"materials.json")["materials"],"id")
    for p in (root/"sessions").glob("*/start.json"):
        sid = p.parent.name
        start,end = read(p),read(p.parent/"end.json")
        start["started_at"] = timestamp(start["started_at"],sid+".started_at")
        for key in ("goal_set_at","ended_at","adopted_at"):
            if key=="adopted_at" and sid=="unfinished":
                continue
            end[key] = timestamp(end[key],sid+"."+key)
        integer(start["criteria_lock"]["version"],"criteria lock "+sid)
        sessions[sid] = start,end
        require(start["synthetic"] and end["synthetic"] and start["criteria_lock"]==lock,"criteria lock")
        mat = materials[start["material"]]
        require(all(mat[k]==start[k] for k in ("difficulty","equiv")), "material "+sid)
        pairs.setdefault(start["pair"],[]).append(start)
        ok = trial_outcome(root,sid,start,end,observer)
        outcomes.setdefault(start["task"],set()).add(ok)
    require(outcomes=={k:{True,False} for k in ("v308_rescue","v324_next_day","r18_10_retell",
                                               "r18_16_demo","t04_handover")}, "trial task coverage")
    require(sorted(s["seq"] for s,e in sessions.values())==list(range(1,len(sessions)+1)) and
            sessions["old40"][0]["seq"]==1 and later["after_start"] and
            timestamp(initial["at"],"v1.at")<sessions["old40"][0]["started_at"]<timestamp(later["at"],"v2.at"), "late criteria")
    for pair in ("time","reverse"):
        a,b = sorted(pairs[pair],key=lambda s:s["order_index"])
        require(a["participant"]==b["participant"] and a["task"]==b["task"] and
                a["difficulty"]==b["difficulty"] and a["equiv"]!=b["equiv"] and
                a["error_position"]!=b["error_position"] and
                [a["tool"],b["tool"]]==(["old","new"] if pair=="time" else ["new","old"]), "pair "+pair)
    def segments(sid):
        return {x["kind"]:x["minutes"] for x in sessions[sid][1]["segments"]}
    require(segments("old40")=={"hands_on":40} and
            segments("new40")==dict(hands_on=20,checking=30,waiting=7), "V317")
    require(len({s["participant"]["code"] for s in pairs["cross-person"]})==2 and
            len({s["task"] for s in pairs["cross-task"]})==2 and
            [s["tool"] for s in pairs["duplicate"]]==["new","new"] and len(pairs["unpaired"])==1,
            "unpaired controls")
    require(FAILURES.keys()<=sessions.keys(), "missing negative trial")
    adoption = read(root/"adoption/interest.json")
    stages = ("demo_feedback","real_question","independent_reuse","procurement_proposal","budget","payment")
    for key, expected in zip(stages,(True,True,False,None,None,None)):
        require(adoption[key]["observed"] is expected, "V321 "+key)
        if expected is None:
            require(adoption[key]["at"] is None,"timestamp "+key)
        else:
            timestamp(adoption[key]["at"],key+".at")
    for name in ("incomplete","stop"):
        check_decision(root,name,lock,observer,sessions)
    print("PASS trials",len(sessions),"synthetic sessions, 5 tasks, 40 vs 50 plus 7 waiting",flush=True)


if __name__=="__main__":
    try:
        require(shutil.which("Rscript"), "Rscript required")
        check_trials()
        with tempfile.TemporaryDirectory() as tmp:
            check_runs(Path(tmp))
    except (ValueError, OSError, KeyError, subprocess.SubprocessError) as exc:
        sys.exit(f"FAIL {exc}")
