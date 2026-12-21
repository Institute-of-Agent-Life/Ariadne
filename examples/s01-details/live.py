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
        subprocess.run(["go","build","-o",binary,HERE.relative_to(Path.cwd())/(stem+".go")],check=True)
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
    denied = subprocess.run([cli,"branch","run","-runs",runs,"-workspace",work,
        "-proposal",cell,"-authorization",auth["id"],"-request-id","s01-second","-by","synthetic-fixture"],
        capture_output=True,text=True)
    need(denied.returncode==2 and "额度已用尽" in denied.stderr,"authorization reuse "+str(denied))
    print("branch run replay 0 equal, new request",denied.returncode,denied.stderr.strip())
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
    steps = {j["origin_step"]:j["step_key"] for j in (tool,budget,beat)}
    need(len(steps)==3 and len(set(steps.values()))==3,"pending.json origin_step")
    names = aliases(work,work.parent/"runs"/read(work/"proposals"/left/"proposal.json")["base"]["run"],
                    read(HERE/"story.json"))
    keys = {canonical(proposal):names[left],canonical(obj):budget["step_key"]}
    hashes = {sha(source):names[left]+"/pending",sha(first):names[left]+"/preview/"+str(read(first)["version"]),
              sha(latest):names[left]+"/preview/"+str(read(latest)["version"]),
              cost["binding_sha256"]:budget["step_key"]+"/job"}
    need(len(hashes)==4,"pending.json bindings")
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
    labels = read(HERE/"story.json")["notifications"]
    notice_names = {note["id"]:labels[i] for i,note in enumerate(notices)}
    for identity in (auth,grant,cost):
        fixed = dict(identity,object=keys[canonical(identity["object"])],
                     origin_step=steps[identity["origin_step"]],binding_sha256=hashes[identity["binding_sha256"]])
        detail, = [row for row in expected["details"] if row["identity"]==fixed]
        need(detail["identity"]==fixed and detail["also_from"]==[notice_names[i] for i in
             result[canonical(identity)]["also_from"]],"tree.details "+str(fixed))
    for key in grant:
        bad = dict(grant)
        bad[key] = {"object":obj,"obligation":"researcher_input","origin_step":beat["origin_step"],
                    "binding_sha256":sha(first)}[key]
        need(len(pending([grant],[dict(notices[0],refers_to=bad)]))==2,"refers_to."+key)




def aliases(work,base,story):
    from contracts import canonical
    proposals = [read(p) for p in work.glob("proposals/*/proposal.json")]
    requests = {canonical(n["request"]):n["id"] for n in story["nodes"] if n["kind"]=="proposal"}
    result = {}
    for proposal in proposals:
        need(proposal["base"]["run"]==base.name and proposal["base"]["run_sha256"]==sha(base/"run.json"),
             "story.json.nodes.request.base")
        key = canonical(dict(base=read(base/"manifest.json")["steps"][0]["pipeline"][0][3],
                             changes=proposal["changes"]))
        need(key in requests and requests[key] not in result.values(),"story.json.nodes.request alias")
        result[proposal["id"]]=requests[key]
    need(len(proposals)==len(result)==len(requests),"story.json.nodes.request not bijective")
    return result


def usage(work,run,base,names):
    """Verify exact bytes first. Replace volatile IDs and hashes only after all joins."""
    from contracts import canonical
    d = read(run/"run.json")["derivation"]
    authdir = work/"authorizations"/d["authorization"]
    auth = read(authdir/"authorization.json")
    bound = auth["items"][d["item"]]
    usefile, = authdir.glob("uses/*/*.json")
    use = read(usefile)
    req = read(work/"requests"/(d["request_id"]+".json"))
    receiptfile = work/"jobs"/req["origin_step"]/"receipt.json"
    receipt = read(receiptfile)
    need(usefile.parent.name==str(d["item"]) and usefile.stem==d["request_id"] and
         req["kind"]=="run" and req["origin_step"]==receipt["job_id"],"authorization-use.json request_id")
    need(auth["id"]==d["authorization"] and bound["proposal"]==d["proposal"] and
         bound["content_sha256"]==d["content_sha256"] and bound["base_run_sha256"]==sha(base/"run.json")
         and bound["preview_sha256"]==d["preview"]["sha256"] and bound["version"]==d["preview"]["version"],
         "authorization-use.json authorization")
    need(d["base_run"]==base.name and d["base_run_sha256"]==sha(base/"run.json") and
         read(base/"run.json")["status"]=="succeeded","authorization-use.json base")
    need(receipt["run"]==run.name and receipt["run_sha256"]==sha(run/"run.json") and
         use["result"]==dict(run=run.name,run_sha256=sha(run/"run.json"),status=receipt["outcome"]) and
         receipt["outcome"]==read(run/"run.json")["status"]=="succeeded","authorization-use.json receipt")
    key = names[d["proposal"]]
    substitutions = {auth["id"]:"authorization/"+key,d["proposal"]:key,d["content_sha256"]:key+"/content",
                     base.name:"base",sha(base/"run.json"):"base/run.json",run.name:"child",
                     sha(run/"run.json"):"child/run.json",d["preview"]["sha256"]:key+"/preview/"+str(bound["version"])}
    def project(row):
        out = {}
        for k in ("request_id","authorization","item","proposal","content_sha256","base_run","base_run_sha256","preview"):
            need(row[k]==d[k],"authorization-use.json "+k)
            if k=="preview":
                out[k]=dict(version=row[k]["version"],sha256=substitutions[row[k]["sha256"]])
            else:
                out[k]=substitutions.get(row[k],row[k])
        return out
    def result(r):
        return dict(run=substitutions[r["run"]],run_sha256=substitutions[r["run_sha256"]],status=r.get("status",r.get("outcome")))
    normalized = dict(result(receipt),request_id=req["request_id"])
    # P03 stores the base digest in the item. Resolve the base ID via the bound proposal.
    proposal=read(work/"proposals"/bound["proposal"]/"proposal.json")
    need(len(auth["items"])==1 and proposal["content_sha256"]==bound["content_sha256"] and
         proposal["base"]["run_sha256"]==bound["base_run_sha256"],"authorization.json item")
    item=dict(proposal=names[bound["proposal"]],content_sha256=substitutions[bound["content_sha256"]],
              base_run=substitutions[proposal["base"]["run"]],base_run_sha256=substitutions[bound["base_run_sha256"]],
              preview=dict(version=bound["version"],sha256=substitutions[bound["preview_sha256"]]))
    grant=dict(id=substitutions[auth["id"]],limit=auth["limit"],items=[item])
    return grant,dict(synthetic=True,limit=auth["limit"],request=project(req),
                use=dict(project(use),result=result(use["result"])),
                receipt=normalized,receipt_sha256=canonical(normalized),
                base=dict(run=substitutions[base.name],run_sha256=substitutions[sha(base/"run.json")],
                          status=read(base/"run.json")["status"]))


def pending_record(work,names):
    pendingfile, = (work/"pending").glob("*.json")
    entry = read(pendingfile)
    task = read(work/"jobs"/entry["tool_call"]/"job.json")
    proposal = task["proposal"]
    need(entry["origin_step"]==task["origin_step"] and task["job_id"]==entry["tool_call"]
         and task["args"]["proposal"]==proposal and task["content_sha256"]==
         read(work/"proposals"/proposal/"proposal.json")["content_sha256"],"pending.json proposal")
    previews = [read(p) for p in (work/"proposals"/proposal/"previews").glob("*/preview.json")]
    reqs = {}
    for pid,alias in names.items():
        actual = read(work/"proposals"/pid/"proposal.json")
        source = work.parent/"runs"/actual["base"]["run"]
        case = read(source/"manifest.json")["steps"][0]["pipeline"][0][3]
        reqs[alias]=dict(base=case,changes=actual["changes"])
    rules = read(source/"evidence/files/levers.json")["levers"]
    argv = read(source/"manifest.json")["steps"][0]["pipeline"][0]
    bases = {case:{r["id"]:dict(old=argv[r["position"]] if "position" in r else r["default"],
                                values=sorted(r["values"])) for r in rules}}
    return dict(synthetic=True,requests=reqs,bases=bases,proposal=names[proposal],origin_step=task["step_key"],
                required=entry["required"],previews=sorted(p["version"] for p in previews))


def historical(cli,root,runs):
    from inventory import verify_scripts
    source = root/"legacy"
    p = subprocess.run([cli,"baseline","run","-manifest",source/"manifest.json","-runs",runs],
                       capture_output=True,text=True,check=True)
    _,rid,_,digest = p.stdout.splitlines()[-1].split()
    run = runs/rid
    receipt = read(run/"run.json")
    need(sha(run/"run.json")==digest and receipt["status"]=="succeeded" and
         receipt["manifest_sha256"]==sha(source/"manifest.json")==sha(run/"manifest.json"),"legacy run")
    ledger = read(run/"manifest.json")
    scripts = {}
    for f in ledger["files"]:
        path = run/"evidence/files"/f["path"]
        need(sha(path)==f["sha256"],"legacy "+str(path))
        if f["role"]=="script" and path.suffix==".R":
            scripts[f["path"]]=path.read_bytes()
    verify_scripts(read(root/"tables.json")["scripts"],scripts)
    import csv
    rows = list(csv.DictReader((run/"evidence/files/input.csv").read_text().splitlines()))
    n = len(rows)
    mean = sum(int(r["x"]) for r in rows)/n
    expected = {"out/sample.csv":"unit\n"+"".join(r["unit"]+"\n" for r in rows),
                "out/estimate.txt":f"term estimate se\nx {mean} 1\nN {n}\nEND\n"}
    need({o["path"] for o in receipt["outputs"]}==expected.keys(),"legacy outputs")
    for o in receipt["outputs"]:
        path = run/"outputs"/o["path"]
        need(sha(path)==o["sha256"] and path.read_text()==expected[o["path"]],"legacy "+o["path"])
    subprocess.run([cli,"baseline","compare",run],check=True,capture_output=True)
    proof = read(run/"comparison.json")
    need(proof["reproduced"] is True and proof["run_json_sha256"]==digest,"legacy comparison")
    print("baseline run legacy/ exit 0 succeeded reproduced=true archive",len(scripts),flush=True)


def negative_comparisons(cli,root,tmp,runs):
    from inventory import locate
    import shutil
    for key in ("separator","target","block","b_separator","end_space"):
        copy = shutil.copytree(root/"models/base",tmp/key,ignore=shutil.ignore_patterns("._*"))
        path = copy/"manifest.json"
        manifest = read(path)
        old = copy/"old.csv"
        if key in ("b_separator","end_space"):
            lines=old.read_bytes().splitlines(keepends=True)
            idx=1 if key=="b_separator" else 3
            lines[idx]=b",".join(lines[idx].rsplit(b" , ",1))
            old.write_bytes(b"".join(lines))
        elif key=="separator":
            lines = old.read_bytes().splitlines(keepends=True)
            lines[1]=lines[1].replace(b" , ",b",")
            old.write_bytes(b"".join(lines))
        else:
            if key=="target":
                manifest["extract"]["estimate"]["occurrence"]=2
            else:
                manifest["extract"]["block"]["start_occurrence"]=2
            manifest["confirmation"]=None
            path.write_text(json.dumps(manifest))
            token = subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
            manifest["confirmation"]=dict(by="synthetic-fixture",digest=token)
            path.write_text(json.dumps(manifest))
        p = subprocess.run([cli,"baseline","run","-manifest",path,"-runs",runs],capture_output=True,text=True)
        need(p.returncode==0,key+" "+str(p))
        _,rid,_,digest = p.stdout.splitlines()[-1].split()
        run = runs/rid
        need(read(run/"run.json")["status"]=="succeeded" and sha(run/"run.json")==digest,key+" run")
        p = subprocess.run([cli,"baseline","compare",run],capture_output=True,text=True)
        comp = read(run/"comparison.json")
        reason = comp["numeric_details"]["estimate"]["reference"].get("reason","")
        local = locate(old.read_bytes(),manifest)[1]
        if key in ("b_separator","end_space"):
            from inventory import block_difference
            block=comp["numeric_details"]["block"]
            diff=block_difference((run/"outputs/out/estimate.txt").read_bytes(),old.read_bytes(),manifest)
            same=key=="end_space"
            need(p.returncode==0 and comp["run_json_sha256"]==digest and comp["reproduced"] is same
                 and block["status"]==("pass" if same else "fail") and not local,key+" P01 block")
            if not same:
                first=block["first_difference"]
                need(diff==f"line {first['run_line']} column {first['column']}"=="line 2 column 7",key+" first difference")
            else:
                need(diff is None,key+" END excluded")
            print("baseline",key,"0 succeeded compare",p.returncode,block["status"],"reproduced",same,diff)
            continue
        need(comp["reproduced"] is False and comp["run_json_sha256"]==digest and reason
             and local==("block" if key=="block" else "target"),key+" "+str(comp))
        print("baseline run",key,"exit 0 succeeded compare",p.returncode,"reproduced=false",local,reason,flush=True)


def verify(root,tmp):
    from contracts import canonical,equal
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
            base_fit = actual
            equal(expected["flow"],flow,"flow")
    run,work,ids,left,right,first,latest = branch_flow(cli,tmp,base)
    names = aliases(work,base,read(root/"story.json"))
    grant,evidence = usage(work,run,base,names)
    equal(grant,read(root/"sources/authorization.json"),"sources/authorization.json")
    equal(evidence,read(root/"sources/authorization-use.json"),"sources/authorization-use.json")
    from scenarios import consumption
    need(consumption([evidence,evidence])==expected["access"]["used"]==1,"authorization replay count")
    pending_alias = pending_record(work,names)
    equal(pending_alias,read(root/"sources/pending.json"),"sources/pending.json")
    need(pending_alias["proposal"]==read(root/"dispatch.json")["request"]["proposal"],"dispatch.json.request.proposal")
    print("aliases",names,"uses",expected["access"]["used"],"item",evidence["use"]["item"],"replay identical")
    derived,_ = artifacts(run,ops["base"],sources["base"])
    equal(derived,expected["models"]["base"],"derived")
    obligations(work,ids,left,right,first,latest,read(root/"dispatch.json"),expected["tree"])
    need(sha(base/"evidence/reference/old.csv")==sha(root/"project/a/old.csv"),"confirmed reference file")
    comparison = read(base/"comparison.json")
    from inventory import block_difference,output_table
    manifest=read(base/"manifest.json")
    extract = manifest["extract"]
    frame=read(base/"outputs/out/model.json")
    reconstructed=output_table(manifest["target"]["term"],dict(base_fit,n=frame["n"]))
    need(comparison["numeric_details"]["block"]["status"]=="pass" and
         block_difference(reconstructed,(base/"outputs/out/estimate.txt").read_bytes(),manifest) is None,
         "P01 full estimate block")
    for k,index,line in (("estimate",3,2),("se",5,2),("n",3,3)):
        cell = comparison["numeric_details"][k]
        ref = cell["reference"]
        field = extract["n"]["field"] if k=="n" else extract["estimate"][k+"_field"]
        need(cell["status"]=="pass" and ref["file"]=="evidence/reference/old.csv"
             and ref["line"]==line and field==index and ref["text"].split()[field-1]==ref["raw"],
             "P01 reference column A "+k)
    need(expected["old"]["confirmed"]=="reproduced" and expected["old"]["other_column"]=="numeric_match",
         "P01 distinct columns")
    from inventory import locate
    readings,error = locate((base/"evidence/reference/old.csv").read_bytes(),read(base/"manifest.json"))
    need(not error,"P01 locate")
    proof = dict(manifest=canonical(read(base/"manifest.json")),reproduced=comparison["reproduced"],reference_sha256=sha(base/"evidence/reference/old.csv"),
                 readings=readings)
    equal(proof,read(root/"tables.json")["comparison"],"tables.json.comparison")
    for k,cell in readings.items():
        ref = comparison["numeric_details"][k]["reference"]
        need(cell["line"]==ref["line"] and cell["raw"]==ref["raw"],"P01 locate "+k)
    historical(cli,root,runs)
    negative_comparisons(cli,root,tmp,runs)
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
