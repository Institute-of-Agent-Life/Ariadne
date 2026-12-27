"""Real CLI checks, synthetic data and isolated workspaces only."""
from contextlib import contextmanager
from datetime import datetime
import hashlib
import re
import http.client
import json
import os
from pathlib import Path
import pty
import sys
import select
import shutil
import subprocess
import time
from urllib.parse import urlsplit

from check import ROOT, RETRY, Data, artifacts, equal, flags_of, read, require, rows

CLI = Path(os.environ["TMPDIR"])/"ariadne"
AUTHOR = "synthetic-p07"


def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def cli(*args):
    result = subprocess.run([CLI, *args], stdin=subprocess.DEVNULL, capture_output=True,
                            text=True, timeout=150)
    require(result.returncode==0, f"{args[:2]} {result.stdout} {result.stderr}")
    return result.stdout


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


def confirm(cmd):
    phrase = "我授权运行这些提案\n"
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
                os.write(master,phrase.encode())
                out,err = proc.communicate(timeout=40)
                return proc.returncode,out.decode(),(prefix+err).decode()
            finally:
                if proc.poll() is None:
                    proc.kill()
    finally:
        os.close(master)
        os.close(slave)


def baseline(path, runs, failure=None):
    m = read(path)
    require(m["synthetic"] is True and not m.get("derivation"),"synthetic baseline only")
    require(cli("baseline","digest","-manifest",path).strip()==m["confirmation"]["digest"],"confirmation")
    p = subprocess.run([CLI,"baseline","run","-manifest",path,"-runs",runs],stdin=subprocess.DEVNULL,
                       capture_output=True,text=True,timeout=150)
    require(p.returncode==int(bool(failure)), f"{path} exit {p.returncode} {p.stdout} {p.stderr}")
    _,rid,_,checksum = p.stdout.strip().splitlines()[-1].split()
    run = runs/rid
    log = read(run/"run.json")
    require(log["status"]==("failed" if failure else "succeeded") and digest(run/"run.json")==checksum and
            log["manifest_sha256"]==digest(run/"manifest.json")==digest(path), "archive "+str(path))
    text = cli("baseline","compare",run)
    result = read(run/"comparison.json")
    require(result["run_json_sha256"]==checksum, "comparison binding")
    if failure:
        step = log["steps"][-1]
        require(step["name"]==failure and step["stages"][-1]["exit_code"]!=0 and
                result["reproduced"] is False and "reproduced false" in text,"failure "+str(path))
        if failure=="estimate":
            require(not (run/"outputs/out/model.json").exists(),"unexpected report")
    else:
        require(result["reproduced"] is True and "reproduced true" in text.splitlines(),"reproduced "+str(path))
        for field in ("runs","numeric","provenance","membership"):
            require(result[field]=="pass" and field+" pass" in text.splitlines(),field+" "+str(path))
    return run


def lineage(run,work):
    with serve(run.parent,work) as request:
        route = "runs/"+run.name+"/"
        # Coefficient() already calls Unit for each sample key in a single verified snapshot.
        coefficient = request(route+"coefficient")
        summaries = {u["unit"]:u for u in coefficient["units"]}
        require(len(summaries)==len(coefficient["units"])==coefficient["n"],"P02 sample count")
        if not read(run/"manifest.json").get("derivation"):
            ctx = dict(study="p07-app",branch="base",run=run.name,map="tree",sample=[],anchor=dict(term="x"),time=None,
                       object=dict(kind="coefficient",id="x"))
            request("locate",dict(context=ctx,to="flow"),200)
            request("locate",dict(context=dict(ctx,object=dict(kind="coefficient",id="missing")),to="flow"),404)
        for r in rows(run/"outputs/out/product_month.csv"):
            k = r["unit"]
            u = summaries.pop(k) if k in summaries else request(route+"units/"+k)
            if k=="a01-2025-01":
                detail = request(route+"units/"+k)
                equal({f:detail[f] for f in ("unit","status","product","time","in_sample")},
                      {f:u[f] for f in ("unit","status","product","time","in_sample")},"P02 unit detail")
            require(u["status"]=="verified" and u["unit"]==k and u["product"]==k[:3] and u["time"]==k[4:]
                    and u["in_sample"] is (r["in_sample"]=="1"),"P02 "+k)
        require(not summaries,"P02 unexpected sample keys")


def derive(run,work):
    root = Path(os.environ["TMPDIR"]).resolve()
    require(root in work.resolve().parents and root in run.resolve().parents,"temporary workspace only")
    decl = read(run/"evidence/files/app.lineage.json")
    require(decl["synthetic"] is True and decl["study"]["id"]=="p07-app" and decl["branch"]["id"]=="base",
            "synthetic app only")
    def branch(action,*args):
        return json.loads(cli("branch",action,"-runs",run.parent,"-workspace",work,*args))
    path = work/"dedupe.json"
    change = dict(lever="dedupe",old="text",new="all")
    path.write_text(json.dumps(dict(request_id="p07-propose",base=dict(run=run.name),scope="batch",
                                    changes=[change],created_by=AUTHOR,label="合成全計",purpose="核對清洗",reason="合成轉載")))
    prop = branch("propose","-in",path)
    pid = prop["id"]
    prev = branch("preview","-proposal",pid)
    require(prev["status"]=="succeeded" and prev["in_scope"] is True and prev["counts"]["entered"]>0,"preview")
    rc,out,err = confirm([CLI,"branch","authorize","-runs",run.parent,"-workspace",work,"-proposal",pid,
                          "-preview",str(prev["version"]),"-by",AUTHOR,"-limit","1","-note","合成測試授權"])
    require(rc==0 and "确认：" in err,err)
    auth = json.loads(out)["id"]
    receipt = branch("run","-proposal",pid,"-authorization",auth,"-request-id","synthetic-run","-by",AUTHOR)
    child = run.parent/receipt["run"]
    log,m = read(child/"run.json"),read(child/"manifest.json")
    d = log["derivation"]
    require(receipt["status"]==log["status"]=="succeeded" and digest(child/"run.json")==receipt["run_sha256"]
            and digest(child/"manifest.json")==log["manifest_sha256"],"derived receipt")
    require(m["reference"]["kind"]=="none" and d==m["derivation"] and d["base_run"]==run.name
            and d["base_run_sha256"]==digest(run/"run.json") and d["proposal"]==pid
            and d["content_sha256"]==prop["content_sha256"] and d["authorization"]==auth
            and d["preview"]["version"]==prev["version"] and d["request_id"]=="synthetic-run"
            and len(d["changes"])==1 and all(d["changes"][0][k]==v for k,v in change.items())
            and m["steps"][0]["pipeline"][0][2]=="all", "derived binding")
    return child


def utc_stamp(text):
    match = re.fullmatch(r"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z",text)
    require(match,"run timestamp "+text)
    return datetime.strptime(match[1],"%Y-%m-%dT%H:%M:%S"),int((match[2] or "").ljust(9,"0"))


def snapshot(run):
    return {str(p.relative_to(run)):digest(p) for p in run.rglob("*") if p.is_file()}


def verify_lineages(runs,work,examples):
    """Use P02's own declaration and layer loader once per referenced declaration."""
    all_paths = {p.relative_to(ROOT) for p in ROOT.rglob("*.lineage.json") if not p.name.startswith("._")}
    unused = Path("broken/app.lineage.json")
    require(len(all_paths)==12 and all_paths-examples.keys()=={unused},"lineage coverage")
    for rel in all_paths:
        if rel.parts[0]=="broken":
            require((ROOT/rel).read_bytes()==(ROOT/rel.name).read_bytes(),str(rel)+" root copy")
    print("offline only",unused,"identical to root")
    with serve(runs,work) as request:
        for rel,run in examples.items():
            failed = rel.parts[0]=="broken" or rel.parent==Path("retry/crash")
            route = "runs/"+run.name+"/maps"
            reply = request(route,status=409 if failed else 200)
            if not failed:
                nodes = reply["flow"]["nodes"]
                loaded = {n["level"] for n in nodes if n.get("level") and n["available"] is True and n["stop"] is None}
                require(loaded=={"sample","unit","membership","record"},f"{rel} maps {nodes}")
                print("PASS P02",rel,run.name,"200 four layers")
                continue
            error = reply["error"]
            q = error["run"]
            require(error["code"]=="ineligible" and q["archive"]["ok"] and
                    q["run"]["status"]=="failed" and not q["run"]["ok"],str(rel)+" eligibility")
            if rel.parts[0]=="broken":
                require(not (run/"outputs/out/sample.csv").exists() and not q["lineage"]["ok"] and
                        q["lineage"]["reason"]=="invalid: $.levels.sample.file: 未登记 outputs/out/sample.csv",
                        f"{rel} missing sample {q}")
            else:
                require(q["lineage"]["ok"] and q["extract"]["ok"],f"{rel} publish {q}")
            print("PASS P02",rel,run.name,"409 no layers",q["lineage"])


def exercise(tmp):
    work,runs = tmp/"workspace",tmp/"runs"
    grid = work/"specs/p07-app@synthetic/grid/v1.json"
    grid.parent.mkdir(parents=True)
    shutil.copyfile(ROOT/"specgrid.json",grid)
    data = Data(ROOT)
    versions = {v["manifest_sha256"]:s["spec_id"] for s in read(grid) for v in s["versions"]}
    history,estimates,replay = {},{},[]
    examples = {}
    for path in read(ROOT/"attempts.json")["manifests"]:
        source = ROOT/path
        failure = "estimate" if path.startswith("broken/") else "publish" if "/crash/" in path else None
        run = baseline(source,runs,failure)
        manifest = read(run/"manifest.json")
        log = read(run/"run.json")
        require(log["run_id"]==run.name,"run id "+path)
        declaration, = [r["path"] for r in manifest["files"] if r["path"].endswith(".lineage.json")]
        examples.setdefault(Path(path).parent/declaration,run)
        sid = versions.get(digest(run/"manifest.json"))
        if sid:
            history.setdefault(sid,[]).append((path,log["status"]))
        if failure=="estimate":
            continue
        flags,term = flags_of(manifest),manifest["target"]["term"]
        study = Data(ROOT/"batch2") if path.startswith("batch2/") else data
        point = artifacts(run,study,flags,term)
        if path.startswith("retry/"):
            out = run/"outputs/out"
            if failure=="publish":
                equal(read(run/"run.json")["steps"][1]["stages"][0]["exit_code"],7,"helper exit")
            require(digest(out/"table.csv")==digest(out/"frame.csv"),"late failure table")
            require(path==RETRY[len(replay)],"attempts.json retry "+path)
            start,end = utc_stamp(log["started_at"]),utc_stamp(log["ended_at"])
            require(start<=end and (not replay or replay[-1]["end"]<start),"retry time "+path)
            replay.append(dict(path=path,run=run.name,manifest=digest(source),archive=digest(run/"run.json"),
                               status=log["status"],frame=digest(out/"frame.csv"),end=end))
            if failure:
                failed_archive = snapshot(run)
        else:
            key = (study.root.name,term,tuple((k,v) for k,v in flags.items() if k!="engine"))
            estimates.setdefault(key,{})[flags["engine"]] = point
        if sid in ("s001","s002"):
            branch_work = work if sid=="s001" else tmp/"python-workspace"
            branch_work.mkdir(exist_ok=True)
            lineage(run,branch_work)
            child = derive(run,branch_work)
            lineage(child,branch_work)
            require(abs(artifacts(child,data,flags,term,"all")-point)>1e-6,"dedupe effect")
            print("PASS",sid,flags["engine"],"P02 locate 200/404, text and P03 all",run.name,child.name)
        elif sid in ("s005","s009","s054") or "groupcheck" in flags:
            with serve(runs,work) as request:
                request("runs/"+run.name+"/coefficient")
    verify_lineages(runs,work,examples)
    expected = read(ROOT/"expected.json")["specs"]["by_term"]
    equal(history,{s:[(r["manifest"],r["status"]) for r in item["attempts"]] for group in expected.values()
                   for s,item in group.items() if item["attempts"]},"archive history")
    require([r["path"] for r in replay]==RETRY and len({r["run"] for r in replay})==3 and
            len({r["frame"] for r in replay})==1,"retry identity")
    for r,status in zip(replay,("succeeded","failed","succeeded")):
        run = runs/r["run"]
        require(digest(run/"run.json")==r["archive"] and digest(run/"manifest.json")==r["manifest"]
                and status==r["status"] and digest(run/"outputs/out/frame.csv")==r["frame"],"retry "+r["path"])
        print("retry",r["path"],r["run"],status,r["manifest"],r["archive"],r["frame"])
    require(snapshot(runs/replay[1]["run"])==failed_archive,"crash archive changed")
    print("PASS publish exit 7, failed archive unchanged")
    largest = max(abs(pair["r"]-pair["python"]) for pair in estimates.values())
    require(len(estimates)==22 and largest<=1e-9,"engine pairs")
    print(f"PASS 50 baselines (46 reproduced, 4 expected failures), P02, P03 synthetic dedupe; 22 engine pairs max {largest}")


def corruptions(tmp):
    source = ROOT/"main-r.manifest.json"
    run = baseline(source,tmp/"runs")
    crossed = baseline(ROOT/"s017.manifest.json",tmp/"runs")
    def validate(run=run):
        return subprocess.run([sys.executable,"-I",ROOT/"check.py","--artifacts",run],
                              capture_output=True,text=True,timeout=30)
    def damage(name,edit,reason,run=run):
        path = run/"outputs/out"/name
        saved = path.read_bytes()
        try:
            if path.suffix==".json":
                obj = read(path)
                edit(obj)
                path.write_text(json.dumps(obj))
            else:
                path.write_bytes(edit(saved))
            check = validate(run)
            require(check.returncode==1 and check.stderr.startswith("FAIL ") and reason in check.stderr,
                    f"missed {reason}: {check.stderr}")
            print("control",check.returncode,check.stderr.strip())
        finally:
            path.write_bytes(saved)
    damage("groupcheck.json",lambda g:g["joint"][2].update(estimate=g["base"]["estimate"]),"joint.dev3.estimate")
    damage("groupcheck.json",lambda g:g["leave_one_out"].update(a12=dict(status="estimated",diff=0.0)),"leave_one_out.a12")
    damage("groupcheck/clean-a01.keys",lambda b:b.split(b"\n",1)[1],"clean-a01.keys")
    damage("groupcheck.json",lambda g:g["leave_one_out"]["a06"].update(diff=.01),"leave_one_out.a06.diff")
    damage("groupcheck.json",lambda g:g["effective_variation"]["products"]["a01"].update(n=8.0),"products.a01.n")
    damage("groupcheck.json",lambda g:g["joint"][2].update(sample_sha256="0"*64),"joint.dev3.sample_sha256")
    damage("groupcheck.json",lambda g:g["clean_swap"]["products"]["a01"].update(units_changed=False),"a01.units_changed")
    damage("frame.csv",lambda b:b.replace(b",1,0.75",b",1,0.0",1),"frame interaction a07-2025-01",crossed)
    damage("frame.csv",lambda b:b.replace(b"x_dev3",b"other",1),"frame interaction column a01-2025-01",crossed)
    damage("frame.csv",lambda b:b"".join(r+b",x_dev3\n" if not i else r+b",0.0\n" for i,r in enumerate(b.splitlines())),
           "frame interaction column a01-2025-01")
    damage("frame.csv",lambda b:b.replace(b"a01-2025-01",b"a01-2025-00"),"frame keys")
    damage("model.json",lambda m:m["inference"].update(se=0),"model.inference.se")
    require(validate().returncode==validate(crossed).returncode==0,"restored outputs")
