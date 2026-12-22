"""Rebuild synthetic manifests, references and the portable specification grid."""
import csv
import hashlib
import itertools
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
CLI = Path(os.environ["TMPDIR"])/"ariadne"
PYTHON = "/usr/bin/python3"


def read(p):
    return json.loads(p.read_bytes())


def save(p, value):
    if not isinstance(value,bytes):
        value = (json.dumps(value,ensure_ascii=False,indent=2)+"\n").encode()
    if not p.exists() or p.read_bytes()!=value:
        p.parent.mkdir(parents=True,exist_ok=True)
        p.write_bytes(value)


def sha(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def prepare(folder):
    root = ROOT/folder
    for file in ("scripts/estimate.py","scripts/estimate.R","scripts/pipeline.py",
                 "levers.json","model.json","timing.json","app.lineage.json"):
        save(root/file,(ROOT/file).read_bytes())
    if folder.endswith("python"):
        origin = root.parent
        model = read(origin/"model.json")
        model["base"]["engine"] = "python"
        save(root/"model.json",model)
        for p in (origin/"data").rglob("[a-z0-9]*.csv"):
            save(root/p.relative_to(origin),p.read_bytes())
        save(root/"audit.json",(origin/"audit.json").read_bytes())
        return
    audit = read(ROOT/"audit.json")
    if folder=="batch2":
        audit["time"]["range"][1] = "2025-09"
        audit["sources"][1]["from"]["files"]["2025-09"] = "data/exports/2025-09.csv"
    elif folder:
        for p in (ROOT/"data").rglob("[a-z0-9]*.csv"):
            content = p.read_bytes()
            if folder=="broken" and p.name=="panel.csv":
                lines = content.splitlines(keepends=True)
                fields = lines[2].split(b",")
                fields[3] = b"invalid"
                lines[2] = b",".join(fields)
                content = b"".join(lines)
            save(root/p.relative_to(ROOT),content)
    save(root/"audit.json",audit)
    if folder.startswith("retry/"):
        for name in ("publish.py","renderer.py","helper.py"):
            source = name
            if name=="helper.py" and folder!="retry/crash":
                source = "fixed.py"
            save(root/"scripts"/name,(ROOT/"replay"/source).read_bytes())
    for term in ("lag_active","lag_x"):
        if folder not in ("","broken"):
            continue
        decl = read(root/"app.lineage.json")
        decl["coefficient"] = dict(term=term,label="合成 "+term)
        decl["theory"]["edges"][0]["term"] = term
        save(root/(term+".lineage.json"),decl)


def manifest(folder,name,params,term,main=False):
    root = ROOT/folder
    lineage = ("app" if term=="x" else term)+".lineage.json"
    decl = read(root/lineage)
    model = read(root/"model.json")
    spec,sample,products,vcov,engine = params
    argv = [PYTHON,"scripts/pipeline.py","text","--spec",spec,"--sample",sample,
            "--products",products,"--vcov",vcov,"--engine",engine]
    outputs = ["out/"+x for x in ("membership.csv","product_month.csv","sample.csv","model.json","frame.csv")]
    if main:
        argv += ["--groupcheck","main"]
        outputs.append("out/groupcheck.json")
        with (root/"data/products.csv").open() as f:
            outputs += ["out/groupcheck/clean-"+r["app"]+".keys" for r in csv.DictReader(f) if r["in_original"]=="1"]
    command = dict(workdir=".",pipeline=[argv])
    steps = [dict(name="estimate",role="original",**command,stdout="out/estimate.txt",timeout_seconds=60,outputs=outputs)]
    if folder.startswith("retry/"):
        steps.append(dict(name="publish",role="adapter",workdir=".",pipeline=[[PYTHON,"-B","scripts/publish.py"]],
                          stdout="out/publish.txt",timeout_seconds=60,outputs=["out/table.csv"]))
    files = []
    for role,paths in [
        ("input",sorted((root/"data").rglob("[a-z0-9]*.csv"))),
        ("script",sorted((root/"scripts").glob("[a-z]*"))),
        ("support",[root/k for k in (lineage,"model.json","audit.json","levers.json","timing.json")])]:
        for p in paths:
            if not p.is_file():
                continue
            row = dict(path=p.relative_to(root).as_posix(),role=role,sha256=sha(p))
            if role=="input":
                row["rows"] = dict(format="csv")
            files.append(row)
    probes = [dict(name=e["probe"],argv=e["argv"],timeout_seconds=30) for e in model["engines"].values()]
    terms = model["flags"]["--spec"][spec]["terms"]
    info = dict(sample=products+" / "+sample,model="y ~ "+" + ".join(terms)+" + factor(app) + factor(month)",
                parameters="合成同文轉載 "+engine+" "+vcov)
    ref = dict(kind="output",files={},sample_file=None,spec=info,commands={"estimate":command},
               file_sha256={f["path"]:f["sha256"] for f in files},env=ENV,values=None,image=None)
    obj = dict(schema="ariadne.baseline/v1",study=decl["study"]["question"],synthetic=True,
               confirmation=None,target=decl["coefficient"],spec=info,files=files,env_probes=probes,steps=steps,
               extract=dict(block=dict(file="out/estimate.txt",start="^N= ",start_occurrence=1,end="^END MODEL$",
                                       require=["^term estimate se$","^"+term+r"\s"]),
                            estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                            n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                            sample=dict(file="out/sample.csv",key_cols=["unit"])),
               tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),reference=ref)
    with tempfile.TemporaryDirectory() as td:
        work = Path(td)
        if folder!="broken":
            for f in files:
                target = work/f["path"]
                target.parent.mkdir(parents=True,exist_ok=True)
                shutil.copyfile(root/f["path"],target)
            result = subprocess.check_output(argv,cwd=work)
            ref["files"] = {"out/estimate.txt":f"reference/{name}.txt"}
            ref["sample_file"] = f"reference/{name}.csv"
            save(root/ref["files"]["out/estimate.txt"],result)
            save(root/ref["sample_file"],(work/"out/sample.csv").read_bytes())
        draft = work/"draft.json"
        save(draft,obj)
        digest = subprocess.check_output([CLI,"baseline","digest","-manifest",draft],text=True).strip()
        obj["confirmation"] = dict(by="synthetic-fixture",digest=digest)
    path = root/(name+".manifest.json")
    save(path,obj)
    return dict(manifest=path.relative_to(ROOT).as_posix(),manifest_sha256=sha(path),supersedes=None,reason="合成初版")


def generate():
    for folder in ("","broken","batch2","python","batch2/python","retry/old","retry/crash","retry/fixed"):
        prepare(folder)
    model = read(ROOT/"model.json")
    jobs,grid = [],[]
    # Put all target/term combinations in the first block, in engine pairs.
    settings = itertools.product(("original","common_lag"),("original","reselect"),("iid","hc1","cluster_app"))
    choices = [(term,(spec,sample,products,vcov,engine))
               for sample,products,vcov in settings
               for spec,change in model["flags"]["--spec"].items()
               for term in change["terms"] if term!="x_dev3"
               for engine in ("r","python")]
    # Reserve the model change to --vcov cluster_app for the future derived manifest.
    reserved = ("x",("old","original","original","cluster_app","r"))
    choices.remove(reserved)
    for i,(term,params) in enumerate(choices[:99],1):
        name = f"s{i:03}"
        versions = []
        if i in (5,98,99):
            versions.append(manifest("broken",name,params,term))
            jobs.append(versions[0]["manifest"])
        if i<98:
            v = manifest("",name,params,term)
            if versions:
                v.update(supersedes=versions[0]["manifest_sha256"],reason="修正合成月度結果")
            versions.append(v)
            if i<=36 or i in (38,39,54,55):
                jobs.append(v["manifest"])
        grid.append(dict(spec_id=name,estimand=dict(outcome="y",term=term),versions=versions))
    grid.append(dict(spec_id="s100",estimand=dict(outcome="y",term="x"),versions=[]))
    for engine in ("r","python"):
        for folder in ("","batch2"):
            if engine=="python":
                folder = str(Path(folder)/"python")
            jobs.append(manifest(folder,"main-"+engine,(*reserved[1][:-2],"iid",engine),"x",True)["manifest"])
    for stage in ("old","crash","fixed"):
        jobs.append(manifest("retry/"+stage,"table",choices[0][1],"x")["manifest"])
    save(ROOT/"specgrid.json",grid)
    save(ROOT/"attempts.json",dict(synthetic=True,manifests=jobs))


if __name__=="__main__":
    ENV = {v["probe"]:subprocess.check_output(v["argv"],text=True).strip()
           for v in read(ROOT/"model.json")["engines"].values()}
    generate()
    print("PASS synthetic P07 manifests and references")
