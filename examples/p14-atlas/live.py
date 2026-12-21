"""Materialize synthetic manifest inputs, verify the complete real P01 archives."""
from decimal import Decimal
from hashlib import sha256
from pathlib import Path
import shutil
import subprocess
import tempfile

from check import canonical, compare, digest, need, read


def sha(path):
    return sha256(path.read_bytes()).hexdigest()


def run(cli,runs,root,study,values,seed):
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        shutil.copyfile(root/"estimate.py",folder/"estimate.py")
        (folder/"sample.json").write_bytes(canonical(values))
        out = "out/estimate.txt"
        files = [dict(role=role,path=name,sha256=sha(folder/name))
                 for name,role in (("estimate.py","script"),("sample.json","input"))]
        python = "/usr/bin/python3"
        probe = [python,"-c","import sys; print(sys.version.split()[0])"]
        cmd = dict(workdir=".",pipeline=[[python,"estimate.py",str(seed)]])
        spec = dict(sample="all",model="share",parameters="indicator")
        ref = dict(kind="output",files={out:"ref.txt"},sample_file="ref.csv",spec=spec,
                   commands=dict(estimate=cmd),file_sha256={x["path"]:x["sha256"] for x in files},
                   env=dict(version=subprocess.check_output(probe,text=True).strip()),values=None,image=None)
        manifest = dict(schema="ariadne.baseline/v1",study=study,synthetic=True,confirmation=None,
                        target=dict(term="share",label="合成占比"),spec=spec,files=files,
                        env_probes=[dict(name="version",argv=probe,timeout_seconds=30)],
                        steps=[dict(name="estimate",role="original",**cmd,stdout=out,timeout_seconds=30,
                                    outputs=["out/sample.csv","out/metrics.json"])],
                        extract=dict(block=dict(file=out,start="^N= ",start_occurrence=1,end="^END MODEL$",
                                                require=["^term estimate se$","^share "]),
                                     estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                                     n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                                     sample=dict(file="out/sample.csv",key_cols=["unit"])),
                        tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),reference=ref)
        n = len(values)
        ones = list(values.values()).count(1)
        rate = Decimal(ones)/n if n else Decimal(0)
        se = (Decimal(ones)*(n-ones)/Decimal(n)**3).sqrt() if n else Decimal(0)
        keys = sorted(values)
        (folder/"ref.txt").write_text(f"N= {n}\nterm estimate se\nshare {rate} {se}\nEND MODEL\n")
        sample = ("unit\n"+"\n".join(keys)+"\n").encode()
        (folder/"ref.csv").write_bytes(sample)
        path = folder/"manifest.json"
        path.write_bytes(canonical(manifest))
        token = subprocess.check_output([cli,"baseline","digest","-manifest",path],text=True).strip()
        manifest["confirmation"] = dict(by="synthetic-fixture",digest=token)
        path.write_bytes(canonical(manifest))
        p = subprocess.run([cli,"baseline","run","-manifest",path,"-runs",runs],text=True,capture_output=True)
        expected_exit = 0 if values else 1
        need(p.returncode==expected_exit,f"{study} exit {p.returncode} {p.stdout} {p.stderr}")
        _,run_id,_,checksum = p.stdout.splitlines()[-1].split()
        archive = runs/run_id
        receipt = read(archive/"run.json")
        need(receipt["status"]==("succeeded" if values else "failed") and sha(archive/"run.json")==checksum and
             receipt["manifest_sha256"]==sha(path)==sha(archive/"manifest.json") and
             not receipt.get("derivation"),"run.json binding "+run_id)
        for item in files:
            need(sha(archive/"evidence/files"/item["path"])==item["sha256"],item["path"])
        if not values:
            stage,=receipt["steps"][0]["stages"]
            need(stage["exit_code"]==1 and (archive/stage["stderr"]).read_text().strip()=="synthetic empty sample",
                 "failed reason or script exit")
            print(study,run_id,"exit 1 failed synthetic empty sample")
            return receipt["status"]
        output = archive/"outputs/out"
        need((output/"sample.csv").read_bytes()==sample,"sample.csv keys")
        metrics = read(output/"metrics.json")
        point,error = metrics.pop("rate"),metrics.pop("se")
        compare(dict(n=n,units=keys,seed=seed,positive=ones),metrics,"metrics.json")
        lines = (output/"estimate.txt").read_text().splitlines()
        need(len(lines)==4 and lines[:2]==[f"N= {n}","term estimate se"] and lines[-1]=="END MODEL","estimate")
        term,b,s = lines[2].split()
        need(term=="share","term")
        for actual,wanted in [(point,rate),(error,se),(Decimal(b),rate),(Decimal(s),se)]:
            need(abs(actual-wanted)<=Decimal("1e-9"),"metrics estimate/se")
        p = subprocess.run([cli,"baseline","compare",archive],text=True,capture_output=True)
        need(p.returncode==0,p.stdout+p.stderr)
        result = read(archive/"comparison.json")
        need(result["reproduced"] is True and result["run_json_sha256"]==checksum,"reproduced")
        print(study,run_id,"exit 0 succeeded compare 0 reproduced true",point,flush=True)
        binding = dict(study=study,kind="run",id=run_id,version=0,sha256=checksum)
        return binding,point,digest([ref["file_sha256"],spec,cmd["pipeline"][0][:-1]]),digest(cmd)


def verify(root):
    from sharing import decide, interrupted
    from records import resolve
    from replay import chain
    retro = read(root/"retro.json")
    atlas = read(root/"atlas.json")
    share = read(root/"share.json")
    expected = read(root/"expected.json")
    with tempfile.TemporaryDirectory() as tmp:
        cli = Path(tmp)/"ariadne"
        runs = Path(tmp)/"runs"
        runs.mkdir()
        subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
        bindings = {}
        for study,entry in share["adoptions"].items():
            if not entry["authorized"]:
                need("samples" not in entry,"unbound "+study)
                continue
            rerun=resolve(share,entry["run"],"adoptions.run","rerun")
            need(entry["run"]["study"]==study and rerun["samples"]==entry["samples"],"rerun binding")
            rows = [run(cli,runs,root,study,dict(zip(["x","y"],sample)),0) for sample in rerun["samples"]]
            bindings[study] = [r[0] for r in rows]
            result = "changed" if abs(rows[0][1]-rows[1][1])>Decimal("1e-9") else "unchanged"
            need(result==expected["share"]["propagation"][study],study+" rerun")
            print(study,result,bindings[study])
        need(set(bindings)=={"乙","戊"},"己 not_run")
        # Resolve the script by its real P01 archive path. The receiving study
        # previews a changed copy without touching the sealed source.
        origin = bindings["乙"][0]["id"]
        archive = runs/origin
        item, = [f for f in read(archive/"manifest.json")["files"] if f["role"]=="script"]
        source = archive/"evidence/files"/item["path"]
        script_ref = dict(study="乙",kind="script",id=origin+"/"+item["path"],version=0,sha256=sha(source))
        need(script_ref["sha256"]==item["sha256"],"borrow script source")
        request=share["borrows"]["script"]
        template=resolve(share,request["grant"],"script.grant","grant")
        need(template["items"][0]["select"]["ref"]==request["source"] and
             template in decide(share,request["viewer"],request["source"],"borrow","text"),"script.borrow")
        # Bind the selected synthetic input to the run id allocated by P01.
        need(resolve(share,request["source"],"script.source")["path"]==item["path"],"script.path")
        actual=dict(template,items=[dict(template["items"][0],select=dict(ref=script_ref))])
        need(decide(dict(share,grants=[actual]),"甲",script_ref,"borrow","text"),"script.archive borrow")
        folder = Path(tmp)/"share"/"甲"/"scripts"/"indicator"/"v1"
        folder.mkdir(parents=True)
        local = folder/item["path"]
        shutil.copyfile(source,local)
        need(sha(local)==script_ref["sha256"],"script_copy digest")
        revised=folder.parent/"v2"
        revised.mkdir()
        (revised/item["path"]).write_bytes(local.read_bytes()+b"\n# synthetic local edit\n")
        (revised/"sample.json").write_bytes(canonical({"u":1,"v":0}))
        subprocess.run(["/usr/bin/python3",item["path"],"0"],cwd=revised,capture_output=True,check=True)
        preview=read(revised/"out/metrics.json")
        need(preview["rate"]==Decimal("0.5") and preview["n"]==2 and sha(source)==sha(local)==item["sha256"],
             "script_copy preview or source changed")
        repeats = [run(cli,runs,root,"甲",atlas["setting"]["input"],seed) for seed in atlas["seeds"]]
        compare([len({row[0]["id"] for row in repeats}),len({row[2] for row in repeats}),
                 len({row[3] for row in repeats})-1],expected["atlas"]["repeat"],"V97")
        for platform in atlas["platforms"]:
            run(cli,runs,root,"乙",{k:int(k=="y") for k in platform},0)
        data = {}
        for batch in atlas["batches"]:
            data.update({k:int(k=="r10") for k in batch})
            run(cli,runs,root,"丙",data,0)
        endpoints = {False:[], True:[]}
        for changed,pair in zip(endpoints,retro["traces"]):
            for row in pair:
                values=chain(retro,row)
                result=run(cli,runs,root,"甲",values,0)
                sentence=resolve(retro,row["sentence"],"traces.sentence")
                need(sentence["estimate"]==row["estimate"] and result[0]["study"]==row["estimate"]["study"],
                     "V104 sentence receipt")
                print("V104",result[0]["id"],row["estimate"]["id"],sentence["text"])
                endpoints[changed].append(result[1])
        compare([abs(v[1]-v[0])<=Decimal("1e-9") for v in endpoints.values()],
                expected["retro"]["endings"],"V104 historical rerun")
        need(run(cli,runs,root,"甲",{},0)==expected["atlas"]["states"][7],"failed target")
        selection_control(cli,runs,Path(tmp),root)
        print("PASS real synthetic P01",len(list(runs.glob("*/run.json"))))


def selection_control(cli,runs,folder,root):
    """Exercise the existing dispatcher with only the required selection missing."""
    source = folder/"control"
    shutil.copytree(root.parent/"p02-three-maps/t01",source,ignore=shutil.ignore_patterns("._*"))
    manifest = source/"base.manifest.json"
    p = subprocess.run([cli,"baseline","run","-manifest",manifest,"-runs",runs],
                       text=True,capture_output=True)
    need(p.returncode==0,"P03 control "+p.stderr)
    _,run_id,_,checksum = p.stdout.splitlines()[-1].split()
    path = runs/run_id
    need(read(path/"run.json")["status"]=="succeeded" and sha(path/"run.json")==checksum,"control status")
    subprocess.run([cli,"baseline","compare",path],check=True,capture_output=True)
    need(read(path/"comparison.json")["reproduced"] is True,"control reproduced")
    work = folder/"workspace"
    work.mkdir()
    proposal = folder/"input.json"
    proposal.write_bytes(canonical(dict(base=dict(run=run_id),request_id="req",scope="record",
                                        reason="synthetic",label="synthetic",purpose="test",created_by="researcher",
                                        changes=[dict(lever="restore_record",add=["c00650"])])))
    p = subprocess.run([cli,"branch","propose","-runs",runs,"-workspace",work,"-in",proposal],
                       capture_output=True,text=True)
    need(p.returncode==2 and "提案范围不符" in p.stderr and not list(work.glob("proposals/*/proposal.json")),
         "missing selection "+p.stdout+p.stderr)
    from sharing import interrupted
    from records import resolve
    share=read(root/"share.json")
    refusal,=[read_line for read_line in (work/"refusals.jsonl").read_bytes().splitlines()]
    from check import parse
    refusal=parse(refusal)
    subprocess.run(["go","run",root/"events.go","sweep",runs,work,"req",run_id],check=True)
    sweep=read(work/"http-requests/sweep/req.json")
    need(not sweep["complete"] and not (work/"sweeps"/sweep["id"]/"sweep.json").exists(),"sweep prepublish")
    for kind,record in (("refusal",refusal),("sweep",sweep)):
        records = [dict(record,study=row["study"]) for row in share[kind]]
        need(interrupted(dict(share,**{kind:records}),kind)==interrupted(share,kind),kind+" interrupted owner")
    explore=read(root/"explore.json")
    test=explore["challenge"]["test"]
    plan=resolve(explore,test["proposal"],"challenge.test.proposal")
    need(plan==test["combination"] and plan["base"]["id"]=="t01","P03 test proposal")
    args=dict(base=dict(run=run_id),request_id="challenge",scope="batch",reason=explore["challenge"]["why"],
              label="synthetic",purpose=test["analysis"],created_by="researcher",
              changes=[{k:plan[k] for k in ("lever","old","new")}])
    proposal.write_bytes(canonical(args))
    proc=subprocess.run([cli,"branch","propose","-runs",runs,"-workspace",work,"-in",proposal],
                        text=True,capture_output=True)
    need(proc.returncode==0,"P03 proposal "+proc.stderr)
    bound=parse(proc.stdout)
    need(bound["base"]["run"]==run_id and bound["changes"][0]["new"]==plan["new"],"P03 change binding")
    print("P03 validated",bound["id"],"refusal/sweep interrupted",sweep["id"])
    print("P03",run_id,"exit 0 succeeded compare 0 reproduced true; restore_record",p.returncode,p.stderr.strip())
