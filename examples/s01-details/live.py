"""Run only synthetic material in disposable runtimes, using real Go publications."""
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from urllib.parse import urlsplit

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0,str(HERE))


def need(condition, reason):
    if not condition:
        raise ValueError(reason)


def read(path):
    return json.loads(path.read_bytes())


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def select(cli,runs,work,base):
    # The selection writer is available only through the local API.
    with subprocess.Popen([cli,"serve","-runs",runs,"-workspace",work],stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE) as proc:
        try:
            hello = json.loads(proc.stdout.readline())
            addr = urlsplit(hello["url"])
            need(addr.hostname=="127.0.0.1","selection loopback")
            c = http.client.HTTPConnection("127.0.0.1",addr.port,timeout=10)
            ctx = dict(study="s01",branch="base",run=base,map="tree",object=dict(kind="run",id=base),
                       anchor=None,sample=[],time=None)
            data = dict(request_id=hashlib.sha256(base.encode()).hexdigest()[:32],context=ctx,
                        items=[dict(run=base,record="r1",start=0,end=2)],note="synthetic")
            c.request("POST","/v1/selections",json.dumps(data),
                      {"Authorization":"Bearer "+hello["token"],"Content-Type":"application/json"})
            reply = json.load(c.getresponse())
            c.close()
            need(reply.get("synthetic") and reply["items"][0]["text"]=="合成","selection "+str(reply))
        finally:
            proc.stdin.close()
            proc.wait(timeout=10)


def branch_flow(cli,tmp,base):
    runs,work = tmp/"runs",tmp/"work"
    work.mkdir()
    select(cli,runs,work,base.name)
    def execute(op,*args):
        p = subprocess.run([cli,"branch",op,"-runs",runs,"-workspace",work,*args],capture_output=True,timeout=60)
        need(p.returncode==0,op+" "+str(p.stderr+p.stdout))
        return json.loads(p.stdout)
    def helper(stem,proposal):
        binary = tmp/stem/"ariadne"
        subprocess.run(["go","build","-o",binary,HERE/(stem+".go")],check=True)
        return json.loads(subprocess.check_output([binary,proposal],env=dict(os.environ,TMPDIR=str(tmp))))
    def propose(scope,changes,parents=None):
        source = tmp/(scope+".json")
        source.write_text(json.dumps(dict(request_id=scope,scope=scope,base=dict(run=base.name),changes=changes,
                                        parents=parents,reason="synthetic",purpose="synthetic",label=scope,
                                        created_by="synthetic-fixture")))
        proposal = execute("propose","-in",source)
        need(proposal["base"]["run_sha256"]==sha(base/"run.json"),scope+" base")
        return proposal["id"]
    def preview(pid):
        info = execute("preview","-proposal",pid)
        path = work/"proposals"/pid/"previews"/str(info["version"])/"preview.json"
        need(info==read(path) and info["status"]=="succeeded" and info["in_scope"],"preview "+pid)
        return path
    left = propose("batch",[dict(lever="dedupe",old="exclude",new="text")])
    right = propose("definition",[dict(lever="definition",old="standard",new="review")])
    first,latest = preview(left),preview(left)
    need(sha(first)!=sha(latest),"preview binding")
    preview(right)
    cell = propose("cell",[],[left,right])
    proposal = read(work/"proposals"/cell/"proposal.json")
    need(proposal["parents"]==[left,right] and proposal["base"]["run"]==base.name,"merge parents")
    path = preview(cell)
    auth = helper("synthetic",cell)
    binding, = auth["items"]
    need(binding["preview_sha256"]==sha(path) and binding["proposal"]==cell,"authorization")
    result = execute("run","-proposal",cell,"-authorization",auth["id"],"-request-id","s01-run","-by","synthetic-fixture")
    run = runs/result["run"]
    receipt = read(run/"run.json")
    d = receipt["derivation"]
    need(receipt["manifest_sha256"]==sha(run/"manifest.json") and receipt["status"]==result["status"]=="succeeded" and result["run_sha256"]==sha(run/"run.json")
         and d==read(run/"manifest.json")["derivation"] and d["base_run"]==base.name
         and d["base_run_sha256"]==sha(base/"run.json") and d["proposal"]==cell and d["changes"]==proposal["changes"]
         and d["authorization"]==auth["id"] and d["content_sha256"]==proposal["content_sha256"]
         and d["preview"]==dict(version=binding["version"],sha256=sha(path)) and d["request_id"]=="s01-run",
         "branch run "+str(result))
    retry = execute("run","-proposal",cell,"-authorization",auth["id"],"-request-id","s01-run","-by","synthetic-fixture")
    need(retry==result,"branch request replay")
    jobs = [read(p) for p in work.glob("jobs/*/job.json")]
    need(not any(j.get("proposal") in (left,right) and j["kind"]=="run" for j in jobs),"unrun parents")
    need(not any(p["proposal"] in (left,right) for p in auth["items"]),"ungranted parents")
    actual, = [j for j in jobs if j["kind"]=="run"]
    need(actual["exec"]=="exited" and actual["outcome"]=="succeeded" and
         actual["receipt"]["run_sha256"]==result["run_sha256"],"run job")
    print("branch run exit 0 succeeded",json.dumps(d),flush=True)
    refused = tmp/"refused"
    refused.mkdir()
    p = subprocess.run([cli,"baseline","run","-manifest",run/"manifest.json","-runs",refused],capture_output=True)
    need(p.returncode==2 and not list(refused.rglob("run.json")),"baseline derivation refusal "+str(p))
    print("baseline derived exit 2 no run.json")
    ids = helper("pending",left)
    return run,work,ids,left,right,first,latest


def baseline(cli,source,runs):
    doc = read(source/"manifest.json")
    need(doc["synthetic"] is True and not doc.get("derivation"),"synthetic baseline")
    mode = doc["steps"][0]["pipeline"][0][3]
    p = subprocess.run([cli,"baseline","run","-manifest",source/"manifest.json","-runs",runs],
                       capture_output=True,text=True,timeout=90)
    failed = mode=="script_failed"
    need(p.returncode==int(failed),mode+" exit "+str(p))
    _,rid,_,digest = p.stdout.splitlines()[-1].split()
    run = runs/rid
    receipt = read(run/"run.json")
    need(receipt["status"]==("failed" if failed else "succeeded") and not receipt.get("derivation")
         and digest==sha(run/"run.json") and receipt["manifest_sha256"]==sha(source/"manifest.json")
         ==sha(run/"manifest.json"), mode+" run.json")
    stage, = receipt["steps"][0]["stages"]
    need(stage["exit_code"]==int(failed) and stage["argv"]==doc["steps"][0]["pipeline"][0],mode+" stage")
    state = "-"
    if failed:
        state = (run/stage["stderr"]).read_text().strip()
        need(state=="synthetic failure after fit",mode+" reason")
    elif mode!="absorbed":
        subprocess.run([cli,"baseline","compare",run],check=True,capture_output=True)
        comp = read(run/"comparison.json")
        need(comp["run_json_sha256"]==digest and comp["reproduced"] is True,mode+" compare")
        state = "reproduced=true"
    print("baseline run",mode,"exit",p.returncode,receipt["status"],state,flush=True)
    return run


def artifacts(run,operation,base_dir):
    from contracts import csv_rows,parse
    from model_check import derive
    m = read(run/"manifest.json")
    receipt = read(run/"run.json")
    src = run/"evidence/files"
    out = run/"outputs/out"
    probe, = receipt["env_probes"]
    engine = read(src/"model.json")["engines"]["python"]
    version = re.fullmatch(engine["version"],(run/probe["stdout"]).read_text().removesuffix("\n"))
    need(version and probe["exit_code"]==0 and not probe["timed_out"] and probe["name"]==engine["probe"]
         and probe["argv"]==engine["argv"] and probe["program"]==engine["argv"][0],"engine probe")
    raw = {f["path"]:(src/f["path"]).read_bytes() for f in m["files"]}
    raw.update({n:(base_dir/n).read_bytes() for n in ("old.csv","keys.csv")})
    docs = {k:parse(v,k) if k.endswith(".json") else csv_rows(v,k) for k,v in raw.items()
            if k.endswith((".json",".csv"))}
    docs["manifest.json"] = m
    outputs = {p.name:p.read_bytes() for p in out.iterdir()}
    need(len(outputs)==len(receipt["outputs"]) and {"out/"+k for k in outputs}=={o["path"] for o in receipt["outputs"]},"receipt output paths")
    for o in receipt["outputs"]:
        need(o["sha256"]==sha(run/"outputs"/o["path"]),"receipt "+o["path"])
    from check import no_secrets
    no_secrets((base_dir.parents[1]/"project/secrets/marker.txt").read_bytes(),outputs)
    result = derive(docs,raw,version[1],operation,outputs=outputs)
    if not m.get("derivation") and base_dir.name=="base":
        # Faults below affect only the decoded artifact set. The sealed bytes remain intact.
        from contracts import Invalid
        for file,field in (("fit.json","vcov"),("fit.json","terms"),("flow.json","steps"),
                           ("membership.csv","kept"),("sample_map.csv","sample")):
            mutant = outputs.copy()
            if file.endswith(".json"):
                obj = parse(outputs[file],file)
                if field=="vcov":
                    obj[field][0][1] += .01
                elif field=="terms":
                    obj[field][0]["factors"][0]["power"] += 1
                else:
                    obj[field].reverse()
                mutant[file] = json.dumps(obj).encode()
            else:
                lines = outputs[file].splitlines(keepends=True)
                if field=="kept":
                    pos = lines[0].split(b",").index(b"kept")
                    lines.pop(next(i for i,r in enumerate(lines) if r.split(b",")[pos]==b"0"))
                else:
                    one,two = (r.split(b",") for r in lines[1:3])
                    lines[1],lines[2] = one[0]+b","+two[1],two[0]+b","+one[1]
                mutant[file] = b"".join(lines)
            try:
                derive(docs,raw,version[1],operation,outputs=mutant)
            except Invalid as failure:
                need(file in str(failure),"wrong artifact "+str(failure))
            else:
                raise ValueError(file+" undetected "+field)
    return result



def obligations(work,ids,left,right,first,latest,recipe,expected):
    from scenarios import obligation,pending
    from contracts import canonical
    tool,budget,beat = [read(work/"jobs"/i/"job.json") for i in ids]
    source = work/"pending"/(ids[0]+".json")
    item = read(source)
    need(item["tool_call"]==tool["job_id"] and item["origin_step"]==tool["origin_step"]
         and tool["proposal"]==left and tool["outcome"]=="blocked" and "tool_grant" in item["required"],"P04 pending")
    request = recipe["request"]
    need(request["needs"]==item["required"] and not request["granted"],"dispatch requirements")
    need(request["preview_attempts"]==[read(p)["version"] for p in (first,latest)],"preview chronology")
    need(budget["waiting"]=="budget_confirm" and request["amount"]>request["available"],"P04 budget")
    events = [json.loads(row) for row in (work/"events.jsonl").read_bytes().splitlines()]
    history = [e["type"] for e in events if e["job_id"]==beat["job_id"]]
    need("heartbeat" in history and not set(history).intersection({"receipt","exited","published"}),"heartbeat")
    study = dict(id="s01",synthetic=True)
    def ref(kind,id,path):
        return dict(study=study,kind=kind,id=id,version=0,sha256=sha(path))
    proposal = ref("proposal",left,work/"proposals"/left/"proposal.json")
    obj = ref("job",ids[1],work/"jobs"/ids[1]/"job.json")
    step = item["origin_step"]
    grant = obligation("tool_grant",proposal,step,source.read_bytes())
    auth = obligation("run_authorization",proposal,step,latest.read_bytes())
    cost = obligation("budget_confirm",obj,budget["origin_step"],(work/"jobs"/ids[1]/"job.json").read_bytes())
    others = [dict(auth,origin_step=beat["origin_step"]),dict(auth,binding_sha256=sha(first))]
    need(len(pending([auth,*others],[]))==3,"preview and origin identities")
    notices = []
    for n,note in enumerate(recipe["notices"]):
        what = None
        if note:
            what = dict({"tool_grant":grant,"run_authorization":auth}[note["requirement"]])
            if not note["same_step"]:
                what["origin_step"] = beat["origin_step"]
            if note["attempt"] is not None:
                what["binding_sha256"] = sha({read(p)["version"]:p for p in (first,latest)}[note["attempt"]])
        key = dict(study=study,batch="synthetic",item=str(n),reason="pending")
        notice = dict(key,id=canonical(key),kind="decision",version=1,status="pending")
        if what:
            notice["refers_to"] = what
        folder = work/"night/s01@synthetic/notifications"/notice["id"]
        folder.mkdir(parents=True)
        (folder/"v1.json").write_text(json.dumps(notice))
        notices.append(read(folder/"v1.json"))
    result = pending([grant,auth,cost],notices)
    need(len(result)==3+expected["unknown"] and result[canonical(grant)]["also_from"]==[notices[0]["id"]]
         and sum(bool(r.get("unknown")) for r in result.values())==expected["unknown"],"P04 P08 obligation count")
    need(sorted(r["identity"]["obligation"] for r in result.values() if "identity" in r)==
         sorted(k for k in expected["pending"] if k in ("tool_grant","run_authorization","budget_confirm")),
         "tree.pending from P03 P04")
    for key in grant:
        bad = dict(grant)
        bad[key] = {"object":obj,"obligation":"researcher_input","origin_step":beat["origin_step"],
                    "binding_sha256":sha(first)}[key]
        need(len(pending([grant],[dict(notices[0],refers_to=bad)]))==2,"refers_to."+key)


def verify(root,tmp):
    from contracts import equal
    cli = tmp/"ariadne"
    subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
    runs = tmp/"runs"
    runs.mkdir()
    expected,ops = read(root/"expected.json"),read(root/"operations.json")
    sources = {p.parent.name:p.parent for p in (root/"models").glob("*/manifest.json")}
    need(ops and ops.keys()==sources.keys()==expected["models"].keys(),"model coverage")
    for name,operation in ops.items():
        run = baseline(cli,sources[name],runs)
        actual,flow = artifacts(run,operation,sources[name])
        equal(expected["models"][name],actual,"models."+name)
        if name=="base":
            base = run
            equal(expected["flow"],flow,"flow")
    run,work,ids,left,right,first,latest = branch_flow(cli,tmp,base)
    derived,_ = artifacts(run,ops["base"],sources["base"])
    equal(derived,expected["models"]["base"],"derived")
    obligations(work,ids,left,right,first,latest,read(root/"dispatch.json"),expected["tree"])
    need(sha(base/"evidence/reference/old.csv")==sha(root/"project/a/old.csv"),"confirmed reference file")
    comparison = read(base/"comparison.json")
    extract = read(base/"manifest.json")["extract"]
    for k,index,line in (("estimate",3,2),("se",5,2),("n",3,3)):
        cell = comparison["numeric_details"][k]
        ref = cell["reference"]
        field = extract["n"]["field"] if k=="n" else extract["estimate"][k+"_field"]
        need(cell["status"]=="pass" and ref["file"]=="evidence/reference/old.csv"
             and ref["line"]==line and field==index and ref["text"].split()[field-1]==ref["raw"],
             "P01 reference column A "+k)
    need(expected["old"]["confirmed"]=="reproduced" and expected["old"]["other_column"]=="numeric_match",
         "P01 distinct columns")
    # Damage one byte in the disposable runtime, then restore that byte and verify again.
    path = base/"outputs/out/frame.csv"
    raw = path.read_bytes()
    path.write_bytes(raw[:-1]+bytes([raw[-1]^1]))
    p = subprocess.run([cli,"baseline","compare",base],capture_output=True,text=True)
    print("tamper",p.returncode,p.stderr.strip())
    need(p.returncode==2 and "frame.csv" in p.stderr,"P01 tamper "+str(p))
    path.write_bytes(raw)
    subprocess.run([cli,"baseline","compare",base],check=True,capture_output=True)
    need(read(base/"comparison.json")["reproduced"] is True,"P01 recovery")
    print("PASS synthetic artifacts, P03, P04, P01 recovery")


if __name__=="__main__":
    with tempfile.TemporaryDirectory() as folder:
        verify(HERE,Path(folder))
