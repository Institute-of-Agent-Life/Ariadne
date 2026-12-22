"""Real synthetic baseline chain. Manifests and all receipts live in TMPDIR."""
from decimal import Decimal
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys


sys.dont_write_bytecode=True
sys.path.insert(0,str(Path(__file__).resolve().parent))
from records import ESTIMATE_STEP, archive, loads, csv_rows, decimal, read as load, scores as score_rows


def need(ok, why):
    if not ok:
        raise ValueError(why)


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def link(up, down):
    path = "out/unit.csv"
    receipt = load(up/"run.json")
    archived = up/"outputs"/path
    entry, = [e for e in load(down/"manifest.json")["files"] if e["path"]=="input.csv"]
    actual = digest(down/"evidence/files/input.csv")
    archived_entry, = [row for row in receipt["outputs"] if row["path"]==path]
    downstream = load(down/"run.json")
    actual_entry, = [row for row in downstream["files"] if row["path"]=="input.csv"]
    need(receipt["run_id"]==up.name and downstream["run_id"]==down.name and
         downstream["status"]=="succeeded" and archived_entry["step"]==ESTIMATE_STEP and
         archived_entry["sha256"]==digest(archived) and actual_entry["sha256"]==actual and
         receipt["status"]=="succeeded" and entry["role"]=="input" and
         digest(archived)==entry["sha256"]==actual, "下游輸入不是本次上游輸出")
    print("chain",up.name,path,digest(archived),down.name,"input.csv",entry["sha256"],actual)


def recalc(source, downstream):
    data = score_rows(source,not downstream)
    scores = [Decimal(r["numerator"])/Decimal(r["denominator"])*(100 if downstream else 1) for r in data]
    n = len(scores)
    point = sum(scores)/n
    error = ((sum(x*x for x in scores)-n*point*point)/(n*(n-1))).sqrt()
    return data,scores,point,error


def verify_outputs(run, source, downstream):
    data,scores,point,error = recalc(source,downstream)
    out = run/"outputs/out"
    membership=csv_rows(out/"membership.csv",["record","unit","kept","weight"])
    need(membership==[[r["unit"]+"-aggregate",r["unit"],"1","1"] for r in data],"membership.csv rows")
    need(csv_rows(out/"sample.csv",["unit"])==[[r["unit"]] for r in data],"sample.csv rows")
    header=["unit","numerator","denominator","score"]
    units=csv_rows(out/"unit.csv",header)
    need(len(units)==len(data),"unit.csv length")
    for r,y,row in zip(data,scores,units):
        field="unit.csv."+r["unit"]
        need(row[:-1]==[r[k] for k in header[:-1]],field+" counts")
        need(decimal(row[-1],field+".score")==y,field+".score")
    report = load(out/"report.json")
    n = len(data)
    need(type(report) is dict,"report.json object required")
    need(set(report)=={"n","estimate","se","term"} and type(report["n"]) is int and
         report["n"]==n and report["term"]=="mean","report.json n/term/fields")
    for k in ("estimate","se"):
        need(type(report[k]) in (int,Decimal),"report.json."+k+" number")
    lines=(out/"estimate.txt").read_text().splitlines()
    need(len(lines)==4,"estimate.txt lines expected 4")
    count,head,fit,end=lines
    need(len(fit.split())==3,"estimate.txt fit fields")
    term,b,se = fit.split()
    need([count,head,term,end]==["N= "+str(n),"term estimate se","mean","END MODEL"],"estimate.txt")
    for got,want in [(b,point),(se,error),(report["estimate"],point),(report["se"],error)]:
        need(abs(decimal(str(got),"estimate.txt/report.json estimate/se")-want)<=Decimal("1e-12"),"estimate/se")
    return point


def baseline(root, tmp, label, mode, src, sidecar=None):
    cli = tmp/"ariadne"
    stage = tmp/label
    stage.mkdir()
    shutil.copyfile(root/"estimate.py",stage/"estimate.py")
    shutil.copyfile(src,stage/"input.csv")
    if sidecar:
        shutil.copyfile(sidecar,stage/"measurement.json")
    files = [dict(path=p.name,sha256=digest(p),role="script" if p.suffix==".py" else "input")
             for p in sorted(stage.iterdir())]
    files_by_path = {f["path"]:f["sha256"] for f in files}
    data,_,mean,error = recalc(src,mode=="down")
    (stage/"ref.csv").write_text("unit\n"+"".join(r["unit"]+"\n" for r in data))
    (stage/"ref.txt").write_text(f"N= {len(data)}\nterm estimate se\nmean {mean} {error}\nEND MODEL\n")
    cmd = dict(workdir=".",pipeline=[["/usr/bin/python3","estimate.py",mode]])
    spec = dict(sample="all",model="score ~ 1",parameters="iid")
    out = "out/estimate.txt"
    probe = ["/usr/bin/python3","-c","import sys; print(sys.version.split()[0])"]
    ref = dict(kind="output", files={out:"ref.txt"},sample_file="ref.csv",
               spec=spec,commands=dict(estimate=cmd),file_sha256=files_by_path,
               env={"python_version":subprocess.check_output(probe,text=True).strip()},values=None,image=None)
    m = dict(schema="ariadne.baseline/v1",study="合成回覆",synthetic=True,confirmation=None,
             target=dict(term="mean",label="合成平均值"),spec=spec,files=files,
             env_probes=[dict(name="python_version",argv=probe,timeout_seconds=30)],
             steps=[dict(name=ESTIMATE_STEP,role="original",**cmd,stdout=out,timeout_seconds=60,
                         outputs=["out/"+s for s in ("membership.csv","unit.csv","sample.csv","report.json")])],
             extract=dict(block=dict(file=out,start="^N= ",start_occurrence=1,end="^END MODEL$",
                                     require=["^term estimate se$","^mean "]),
                          estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                          n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                          sample=dict(file="out/sample.csv",key_cols=["unit"])),
             tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),reference=ref)
    path = stage/"manifest.json"
    path.write_text(json.dumps(m))
    checksum = subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
    m["confirmation"] = dict(by="synthetic-fixture",digest=checksum)
    path.write_text(json.dumps(m))
    p = subprocess.run([cli,"baseline","run","-manifest",path,"-runs",tmp/"runs"],
                       cwd=tmp,capture_output=True,text=True,timeout=120)
    fail = mode=="fail"
    need(p.returncode==int(fail),label+" "+p.stdout+p.stderr)
    _,rid,_,checksum = p.stdout.strip().splitlines()[-1].split()
    run = tmp/"runs"/rid
    receipt = load(run/"run.json")
    need(receipt["run_id"]==rid and receipt["status"]==("failed" if fail else "succeeded") and
         digest(run/"run.json")==checksum and not receipt.get("derivation") and
         receipt["manifest_sha256"]==digest(path)==digest(run/"manifest.json"),label+" receipt")
    for name,sha in files_by_path.items():
        need(digest(run/"evidence/files"/name)==sha,label+" input "+name)
    print(label,rid,p.returncode,receipt["status"],files_by_path)
    if fail:
        step, = receipt["steps"]
        stage = step["stages"][-1]
        reason = "synthetic estimate stopped before membership"
        need(step["name"]=="estimate" and stage["exit_code"]==1 and
             reason in (run/stage["stderr"]).read_text(),label+" reason")
        print(step["name"],reason)
        return run,None
    subprocess.run([cli,"baseline","compare",run],check=True,cwd=tmp,capture_output=True)
    comp = load(run/"comparison.json")
    need(comp["reproduced"] is True and comp["run_json_sha256"]==checksum,label+" comparison "+str(comp)[:600])
    verified=archive(run,rid,checksum)
    need(verified["n"]==len(data) and verified["term"]=="mean",label+" report binding")
    point = verify_outputs(run,src,mode=="down")
    print("reproduced true",point)
    return run,point


def verify(root,tmp):
    subprocess.run(["go","build","-o",tmp/"ariadne","./cmd/ariadne"],cwd=root.parents[1],check=True)
    (tmp/"runs").mkdir()
    def upstream(label, source, mode="up"):
        return baseline(root,tmp,label,mode,root/(source+".csv"),root/source/"measurement.json")
    old,a = upstream("old","old")
    new,b = upstream("new","new")
    need(a!=b,"estimate unchanged")
    up,c = upstream("upstream","new")
    down,d = baseline(root,tmp,"downstream","down",up/"outputs/out/unit.csv")
    link(up,down)
    need(c==b and d==c*100,"chain estimate")
    wrong,_ = baseline(root,tmp,"stale","down",old/"outputs/out/unit.csv")
    try:
        link(up,wrong)
    except ValueError as exc:
        need(str(exc)=="下游輸入不是本次上游輸出","wrong rejection")
        print("REJECT",exc)
    else:
        raise ValueError("accepted stale chain")
    link(up,down)
    upstream("failed","new","fail")
    subprocess.run([sys.executable,"-I",root/"live.py",root.parent/"p07-app"],cwd=tmp,
                   env=dict(os.environ,TMPDIR=str(tmp)),check=True)
    return new


if __name__=="__main__":
    # Run the existing cleaning lever against a private copy of the P07 data.
    sys.dont_write_bytecode = True
    tmp = Path.cwd()
    prior = Path(sys.argv[1])
    base = tmp/"p07"
    manifest = prior/"s001.manifest.json"
    paths = [f["path"] for f in load(manifest)["files"]]
    for name in paths+["s001.manifest.json","check.py","verify.py","specgrid.json","reference/s001.txt","reference/s001.csv"]:
        (base/name).parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(prior/name,base/name)
    sys.path.insert(0,str(base))
    import verify as app
    work = tmp/"workspace"
    work.mkdir()
    run = app.baseline(base/manifest.name,tmp/"runs")
    data = app.Data(base)
    m = load(manifest)
    flags,term = app.flags_of(m),m["target"]["term"]
    point = app.artifacts(run,data,flags,term)
    child = app.derive(run,work)
    # A second grant for exactly the same proposal must not replace the selection.
    binding=load(child/"run.json")["derivation"]
    pid=binding["proposal"]
    args=["-runs",run.parent,"-workspace",work,"-proposal",pid]
    rc,out,err=app.confirm([app.CLI,"branch","authorize",*args,"-preview",str(binding["preview"]["version"]),
                            "-by",app.AUTHOR,"-limit","1","-note","合成第二次授權"])
    need(rc==0 and "确认：" in err,"second authorization")
    other=loads(out,"branch authorize")["id"]
    result=loads(app.cli("branch","run",*args,"-authorization",other,"-request-id",
                               "p13-another","-by",app.AUTHOR),"branch run")
    peer=run.parent/result["run"]
    second=load(peer/"run.json")["derivation"]
    need(result["status"]=="succeeded" and digest(peer/"run.json")==result["run_sha256"]
         and second==load(peer/"manifest.json")["derivation"]
         and second["authorization"]==other!=binding["authorization"] and peer!=child
         and second["request_id"]=="p13-another" and
         all(second[k]==binding[k] for k in ("base_run","base_run_sha256","proposal",
                                              "content_sha256","preview","changes")),"second binding")
    need(abs(app.artifacts(peer,data,flags,term,"all")-
             app.artifacts(child,data,flags,term,"all"))<=1e-12,"same proposal estimate")
    sys.path.append(str(Path(__file__).resolve().parent))
    from impact import propagate, resolve, selection
    lineage=[dict(source=binding["base_run"],consumer=child.name,map="unknown",certainty="certain")]
    paths=propagate(lineage,run.name,"all")
    need(paths[child.name]["paths"]==[[run.name,child.name]] and
         paths[child.name]["state"]=="needs_review","derived impact")
    attempts=[(peer.name,other,True),(child.name,binding["authorization"],True)]
    need(selection(binding["authorization"],attempts)==child.name,"unrelated result selected")
    outputs={k.name:digest(k/"outputs/out/sample.csv") for k in (child,peer)}
    need(resolve(outputs,outputs[child.name])=="possible","same bytes provenance")
    print("branch run 0 succeeded second grant",other,peer.name)
    for archive in (run,child,peer):
        receipt=load(archive/"run.json")
        need(receipt["run_id"]==archive.name and receipt["status"]=="succeeded","derived run id")
        for artifact in receipt["outputs"]:
            need(artifact["sha256"]==digest(archive/"outputs"/artifact["path"]),"archive output")
    invalid=tmp/"forbidden"
    invalid.mkdir()
    refusal=subprocess.run([tmp/"ariadne","baseline","run","-manifest",child/"manifest.json",
                            "-runs",invalid],capture_output=True,text=True)
    need(refusal.returncode==2 and not list(invalid.rglob("run.json")),"derived baseline refusal")
    print("derived baseline run rejected",refusal.returncode,"no run.json")
    need(abs(app.artifacts(child,data,flags,term,"all")-point)>1e-6,"cleaning effect")
    print("baseline run 0 succeeded",run.name,"branch run 0 succeeded",child.name,
          load(child/"run.json")["derivation"])
