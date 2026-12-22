"""Real CLI checks, synthetic data and isolated workspaces only."""
from contextlib import contextmanager
import hashlib
import http.client
import json
import os
import re
from pathlib import Path
import shutil
import subprocess
from urllib.parse import urlsplit

from study import ROOT, Data, artifacts, flags_of, read, require

CLI = None
AUTHOR = "synthetic-p08"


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

def baseline(path, runs):
    m = read(path)
    require(m["synthetic"] is True and not m.get("derivation"),"synthetic baseline only")
    require(cli("baseline","digest","-manifest",path).strip()==m["confirmation"]["digest"],"confirmation")
    p = subprocess.run([CLI,"baseline","run","-manifest",path,"-runs",runs],stdin=subprocess.DEVNULL,
                       capture_output=True,text=True,timeout=150)
    require(p.returncode==0, f"{path} exit {p.returncode} {p.stdout} {p.stderr}")
    _,rid,_,checksum = p.stdout.strip().splitlines()[-1].split()
    run = runs/rid
    log = read(run/"run.json")
    require(log["status"]=="succeeded" and digest(run/"run.json")==checksum and
            log["manifest_sha256"]==digest(run/"manifest.json")==digest(path), "archive "+str(path))
    text = cli("baseline","compare",run)
    result = read(run/"comparison.json")
    require(result["run_json_sha256"]==checksum, "comparison binding")
    require(result["reproduced"] is True and "reproduced true" in text.splitlines(),"reproduced "+str(path))
    for field in ("runs","numeric","provenance","membership"):
        require(result[field]=="pass" and field+" pass" in text.splitlines(),field+" "+str(path))
    print(path.name, "run=0",rid,log["status"],"compare=0 reproduced",result["reproduced"])
    return run


def exercise(tmp):
    global CLI
    CLI = tmp/"ariadne"
    telemetry = tmp/"telemetry"
    telemetry.mkdir()
    env = dict(os.environ,TMPDIR=str(tmp),GOTOOLCHAIN="local",GOPROXY="off",
               GIT_OPTIONAL_LOCKS="0",TEST_TELEMETRY_DIR=str(telemetry))
    subprocess.run(["go","build","-o",CLI,"./cmd/ariadne"],env=env,check=True,timeout=120)
    require(shutil.which("Rscript"), "Rscript required")

    data = Data(ROOT)
    bindings = {}
    import check
    from compare import compare
    replay = read(ROOT.parent/"replay.json")
    for key,spec in (("base","s001"),("other","s017")):
        source = ROOT/(spec+".manifest.json")
        run = baseline(source,tmp/"runs")
        artifacts(run,data,flags_of(read(source)),"x")
        # Rebuild using only the version extracted from the verified environment probe.
        probes = {r["name"]:r for r in read(run/"run.json")["env_probes"]}
        versions = {}
        for engine,desc in data.model["engines"].items():
            stdout = (run/probes[desc["probe"]]["stdout"]).read_text().strip()
            versions[engine] = re.fullmatch(desc["version"],stdout)[1]
        compare(read(run/"outputs/out/model.json"),check.reports(versions)["$"+key],spec+".model")
        bindings["$"+key] = run.name
        bindings["$"+key+"_sha"] = digest(run/"run.json")
        bindings["$"+key+"_output"] = digest(run/"outputs/out/model.json")
    run = tmp/"runs"/bindings["$base"]
    work = tmp/"workspace"
    work.mkdir()
    with serve(run.parent,work) as request:
        for name,node in replay["nodes"].items():
            alias = node["run"]
            require(node["study"]["synthetic"] is True,"replay synthetic")
            ctx = dict(study=node["study"]["id"],branch=node["branch"],run=bindings[alias],
                       map=node["map"],object=node["object"],anchor=None,sample=[],time=None)
            located = request("locate",dict(context=ctx,to="flow"),200)
            require(located["back"]==ctx,"locate "+name)
            request("locate",dict(context=dict(ctx,branch="review" if ctx["branch"]=="base" else "base"),to="flow"),400)
            request("locate",dict(context=dict(ctx,object=dict(kind="coefficient",id="y")),to="flow"),404)
            print("locate",name,ctx["branch"],ctx["object"]["id"],"200/400/404")
        for i,record in enumerate(("n010100","n010101"),1):
            ctx = dict(study="p07-app",branch="base",run=run.name,map="tree",anchor=None,sample=[],time=None,
                       object=dict(kind="record",id=record))
            sel = request("selections",dict(context=ctx,items=[dict(run=run.name,record=record,start=0,end=8)],
                                            request_id=f"{i:032x}",note="合成試驗"))
            require(sel["status"]=="ok","selection "+str(i))
            path = work/"selections"/sel["id"]/"selection.json"
            bindings[f"$s{i}"] = sel["id"]
            bindings[f"$s{i}_sha"] = digest(path)
    require(bindings["$s1"]!=bindings["$s2"] and bindings["$base"]!=bindings["$other"],"distinct identities")
    change = dict(lever="dedupe",old="text",new="all")
    path = tmp/"proposal.json"
    path.write_text(json.dumps(dict(request_id="p08-propose",base=dict(run=run.name),scope="batch",
                                    changes=[change],created_by=AUTHOR,label="合成全計",purpose="核對清洗",reason="合成轉載")))
    prop = json.loads(cli("branch","propose","-runs",run.parent,"-workspace",work,"-in",path))
    bindings["$proposal"] = prop["id"]
    # Materialize only dynamic P01–P03 identities, never invent P04 jobs.
    def resolve(obj):
        if isinstance(obj,dict):
            return {k:resolve(v) for k,v in obj.items()}
        if isinstance(obj,list):
            return [resolve(x) for x in obj]
        if isinstance(obj,str) and obj.startswith("$"):
            return obj if obj in ("$local","$remote") else bindings[obj]
        return obj
    inputs = tmp/"bound"
    for pattern in ("plans/*.json","model/*/*.json","drivers/*.json","grants.json","conflict.json","replay.json"):
        for src in ROOT.parent.glob(pattern):
            if src.name.startswith("."):
                continue
            target = inputs/src.relative_to(ROOT.parent)
            target.parent.mkdir(exist_ok=True,parents=True)
            target.write_text(json.dumps(resolve(read(src)),ensure_ascii=False))
    return bindings
