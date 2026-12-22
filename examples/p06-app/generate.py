"""Regenerate synthetic T04 manifests and references from the local source inputs."""
import csv
import hashlib
import io
import json
import os
from itertools import product
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent
CLI = Path(os.environ["TMPDIR"])/"ariadne"
CELLS = {"A": ("old","original"), "B": ("old","common_lag"),
         "C": ("new","common_lag"), "D": ("new","original")}
# Unspecified settings are R, cluster by App, original product list.
CASES = {
    "joint-sample": dict(cell="A",joint="sample"), "joint-spec": dict(cell="B",joint="spec"),
    "stage-edit": dict(cell="A"), "bad-probe": dict(cell="A"),
}
for cell, vcov, engine, products in product(CELLS, ("cluster_app","iid","hc1"),
                                             ("r","python"), ("original","reselect")):
    name = "-".join(part for part in (engine if engine=="python" else "", cell,
                    vcov if vcov!="cluster_app" else "", products if products!="original" else "") if part)
    # Short names for comparisons against A where only one flag differs.
    name = {"A-iid":"iid","A-hc1":"hc1","A-reselect":"reselect"}.get(name,name)
    CASES[name] = dict(cell=cell,vcov=vcov,engine=engine,products=products)
VARIANTS = {
    "with-prior":"ABCD", "prior-only":"ABCD", "swap-months":"ABC", "swap-values":"C",
    "zero-fill":"ABCD", "zero-fill-silent":"ABCD", "drop-one":"BC",
    "frame-missing":"C", "frame-dup":"C", "report-lies":"C", "engine-default":"A",
    "y-edit":"A", "wrong-product":"A", "fe-smuggle":"B", "cross-study":"A",
}


def read(p):
    return json.loads(p.read_bytes())


def save(p, data):
    if isinstance(data, str):
        data = data.encode()
    if not p.exists() or p.read_bytes() != data:
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(data)


def write_json(p, obj):
    save(p, json.dumps(obj,ensure_ascii=False,indent=2)+"\n")


def csv_rows(p):
    return list(csv.DictReader(io.StringIO(p.read_text(encoding="utf8"))))


def save_csv(p, rows):
    buf = io.StringIO()
    writer = csv.DictWriter(buf, list(rows[0]), lineterminator="\n")
    writer.writeheader()
    writer.writerows(rows)
    save(p, buf.getvalue())


def patch(p, old, new):
    text = p.read_text(encoding="utf8")
    if text.count(old) != 1:
        raise ValueError(f"synthetic mutation requires one match: {p.name} {old}")
    save(p, text.replace(old,new))


def inputs(root):
    return sorted(p for p in (root/"data").glob("**/[a-z0-9]*.csv"))


def prepare(root, variant):
    if root != ROOT:
        for path in ["scripts/estimate.R","scripts/estimate.py","scripts/pipeline.py",
                     "t04.lineage.json","levers.json","model.json","audit.json","data/products.csv",
                     "data/notices.csv","data/panel.csv"]:
            save(root/path, (ROOT/path).read_bytes())
        for p in (ROOT/"data/exports").glob("2025-*.csv"):
            save(root/"data/exports"/p.name, p.read_bytes())
    exports = root/"data/exports"
    audit = read(ROOT/"audit.json")
    if variant in ("with-prior","prior-only"):
        save_csv(exports/"2024-12.csv",[dict(app=f"a{i:02}",active=50+i%7) for i in range(1,16)])
    if variant == "with-prior":
        may = exports/"2025-05.csv"
        save_csv(may,csv_rows(may)+[dict(app="a01",active=55)])
    files = {p.stem:p.relative_to(root).as_posix() for p in sorted(exports.glob("[0-9]*.csv"))}
    audit["sources"][1]["from"]["files"] = files
    write_json(root/"audit.json",audit)
    activity = [dict(app=r["app"],month=m,active=r["active"])
                for m,path in files.items() for r in csv_rows(root/path)]
    if variant in ("swap-months","swap-values"):
        a,b = [r for r in activity if r["app"]=="a02" and r["month"] in ("2025-03","2025-06")]
        field = "month" if variant=="swap-months" else "active"
        a[field],b[field] = b[field],a[field]
    save_csv(root/"data/activity.csv",activity)
    if variant == "base":
        save_csv(root/"repair/activity.csv",activity)
    script = root/"scripts/pipeline.py"
    if variant in ("zero-fill","zero-fill-silent"):
        patch(script,"lag = activity.get((app, prior))",
              'lag = "0" if m == 1 and state["sample"] == "original" and "lag_active" in state["terms"] else activity.get((app, prior))')
        if variant=="zero-fill":
            patch(script, 'missing=MISSING',
                  'missing="fill_zero" if state["sample"] == "original" and "lag_active" in state["terms"] else MISSING')
    elif variant == "drop-one":
        patch(script,'if app not in apps', 'if key == "a02-2025-04" or app not in apps')
    elif variant in ("frame-missing","frame-dup"):
        rows = "frame[1:]" if variant=="frame-missing" else "frame + frame[:1]"
        patch(script,"write_text(encode(frame))",f"write_text(encode({rows}))")
    elif variant == "report-lies":
        patch(script,'    (OUT/"model.json")','    report["formula"]["terms"] = ["x"]\n    (OUT/"model.json")')
    elif variant == "engine-default":
        patch(root/"scripts/estimate.py","CLUSTER_CORRECTION = True","CLUSTER_CORRECTION = False")
    elif variant == "y-edit":
        panel = csv_rows(root/"data/panel.csv")
        panel[0]["y"] = str(float(panel[0]["y"])+1)
        save_csv(root/"data/panel.csv",panel)
    elif variant == "wrong-product":
        patch(script,"ranked[:10]", "ranked[:9]+ranked[10:11]")
    elif variant == "fe-smuggle":
        decl = read(root/"model.json")
        decl["flags"]["--sample"]["common_lag"]["fixed_effects"] = ["app"]
        write_json(root/"model.json",decl)
    elif variant == "cross-study":
        for path in ("t04.lineage.json","levers.json"):
            decl = read(root/path)
            if path=="levers.json":
                decl["study"] = "t04-other"
            else:
                decl["study"]["id"] = "t04-other"
            write_json(root/path,decl)


def manifests(root, variant, cases, versions):
    decl = read(root/"t04.lineage.json")
    engines = read(root/"model.json")["engines"]
    files = []
    for role, paths in (("input",inputs(root)),
                        ("script", [root/"scripts"/f for f in ("pipeline.py","estimate.py","estimate.R")]),
                        ("support", [root/f for f in ("t04.lineage.json","model.json","audit.json","levers.json")])):
        for p in paths:
            f = dict(path=p.relative_to(root).as_posix(),role=role,sha256=hashlib.sha256(p.read_bytes()).hexdigest())
            if role=="input":
                f["rows"] = {"format":"csv"}
            files.append(f)
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        for f in files:
            path = work/f["path"]
            path.parent.mkdir(parents=True,exist_ok=True)
            shutil.copyfile(root/f["path"],path)
        for name, options in cases.items():
            cell = options.get("cell", name)
            spec, sample = CELLS[cell]
            engine = options.get("engine","r")
            products = options.get("products","original")
            vcov = options.get("vcov","cluster_app")
            argv = ["/usr/bin/python3","scripts/pipeline.py","--spec",spec,"--sample",sample,
                    "--vcov",vcov,"--engine",engine,"--products",products]
            if "joint" in options:
                argv.extend(["--joint",options["joint"]])
            stage2 = ["/bin/cat"] + (["-u"] if name=="stage-edit" else [])
            commands = dict(workdir=".",pipeline=[argv,stage2])
            step = dict(name="estimate",role="original",**commands,stdout="out/estimate.txt",timeout_seconds=90,
                        outputs=["out/membership.csv","out/product_month.csv","out/sample.csv",
                                 "out/frame.csv","out/model.json"])
            probes, env = [], {}
            for key, e in engines.items():
                probe = list(e["argv"])
                if name=="bad-probe" and key=="r":
                    probe[-1] = "cat(paste(R.version$major, strsplit(R.version$minor, '.',fixed=TRUE)[[1]][1],sep='.'))"
                if tuple(probe) not in versions:
                    versions[tuple(probe)] = subprocess.check_output(probe,cwd=work,text=True).strip()
                probes.append(dict(name=e["probe"],argv=probe,timeout_seconds=30))
                env[e["probe"]] = versions[tuple(probe)]
            if (work/"out").exists():
                shutil.rmtree(work/"out")
            output = subprocess.check_output(argv,cwd=work)
            ref = f"reference/{name}"
            save(root/ref/"estimate.txt",output)
            save(root/ref/"sample.csv",(work/"out/sample.csv").read_bytes())
            specification = dict(sample=f"{products} / {sample}",model="y ~ x"+(" + lag_active" if spec=="new" else "")+
                                 " + factor(app) + factor(month)",parameters=f"合成同文去重，x 按比例，{engine}，{vcov}")
            manifest = dict(schema="ariadne.baseline/v1",study=decl["study"]["question"],synthetic=True,
                confirmation=None,target=decl["coefficient"],spec=specification,files=files,env_probes=probes,steps=[step],
                extract=dict(block=dict(file=step["stdout"],start="^N= ",start_occurrence=1,end="^END MODEL$",
                                        require=["^term estimate se$",r"^x\s"]),
                             estimate=dict(occurrence=1,term_field=1,estimate_field=2,se_field=3),
                             n=dict(line="^N= ",occurrence=1,field=2),fit=[],
                             sample=dict(file="out/sample.csv",key_cols=["unit"])),
                tolerance=dict(estimate_abs="1e-9",se_abs="1e-9",block_abs="1e-9"),
                reference=dict(kind="output",files={step["stdout"]:ref+"/estimate.txt"},sample_file=ref+"/sample.csv",
                               spec=specification,commands={"estimate":commands},
                               file_sha256={f["path"]:f["sha256"] for f in files},env=env,values=None,image=None))
            draft = work/"draft.json"
            write_json(draft,manifest)
            digest = subprocess.check_output([CLI,"baseline","digest","-manifest",draft],text=True).strip()
            manifest["confirmation"] = dict(by="synthetic-fixture",digest=digest)
            write_json(root/(name+".manifest.json"),manifest)


if __name__=="__main__":
    versions = {}
    prepare(ROOT,"base")
    manifests(ROOT,"base",CASES,versions)
    for name, cells in VARIANTS.items():
        folder = ROOT/"variants"/name
        prepare(folder,name)
        options = {c: {} for c in cells}
        if name=="engine-default":
            options["A"]["engine"]="python"
        if name=="wrong-product":
            options["A"]["products"]="reselect"
        manifests(folder,name,options,versions)
    print("PASS synthetic manifests", len(CASES)+sum(map(len,VARIANTS.values())))
