"""Real baseline archives of synthetic studies. Never write to an example."""
import json
import re
import runpy
import shutil
import subprocess

from check import check_report, compute, documents, equal, need, read, records, sha, table


def baseline(cli, path, runs):
    manifest = read(path)
    need(manifest["synthetic"] is True and not manifest.get("derivation"),"synthetic baseline only")
    p = subprocess.run([cli,"baseline","run","-manifest",path,"-runs",runs],
                       capture_output=True,text=True,stdin=subprocess.DEVNULL,timeout=120)
    need(p.returncode==0, f"{path} exit {p.returncode} {p.stdout} {p.stderr}")
    _,run_id,_,checksum = p.stdout.splitlines()[-1].split()
    run = runs/run_id
    receipt = read(run/"run.json")
    need(receipt["status"]=="succeeded" and sha(run/"run.json")==checksum
         and sha(path)==sha(run/"manifest.json")==receipt["manifest_sha256"] and
         not receipt.get("derivation"), path.name+" run.json")
    subprocess.run([cli,"baseline","compare",run],check=True,capture_output=True,timeout=60)
    comp = read(run/"comparison.json")
    need(comp["run_json_sha256"]==checksum and comp["reproduced"] is True,path.name+" reproduced")
    print(path.name, "exit", p.returncode, "run.json", receipt["status"], "reproduced",comp["reproduced"])
    return run


def artifacts(run):
    m,receipt = read(run/"manifest.json"),read(run/"run.json")
    src, out = run/"evidence/files", run/"outputs/out"
    model,audit = read(src/"model.json"),read(src/"audit.json")
    spec = m["steps"][0]["pipeline"][0][-1]
    setting = dict(model["base"],**model["flags"]["--spec"][spec])
    target = m["target"]["term"]
    valid,_ = table(src,model,audit)
    candidates = records(src/audit["candidates"]["table"],"unit")
    frame,units,members = {},{},{}
    for k,r in candidates.items():
        rid = r["record"]
        units[k] = dict(unit=k,person=r["person"],month=r["month"],fast="100" if r["speed"]=="1" else "0",
                        numerator=r["speed"],denominator="1",status="computable",in_sample=str(int(k in valid)))
        members[rid] = dict(record=rid,unit=k,kept="1",weight="1",reason_code="kept",
                            reason="合成單次回信",in_numerator=r["speed"],group=rid,representative=rid,
                            rule="all",rule_version="all/v1",label_version="v1")
        if k in valid:
            frame[k] = dict(unit=k,**{name:r[v["column"]] for name,v in model["variables"].items()})
            for t in setting["terms"]:
                if ":" in t:
                    a,b = t.split(":")
                    frame[k][t] = str(int(r[a])*int(r[b]))
    lineage, = [f["path"] for f in m["files"] if f["path"].endswith(".lineage.json")]
    rules = read(src/lineage)["rules"]["all"]
    actual = records(out/"membership.csv","record")
    observed = records(out/"units.csv","unit")
    need(rules["weights"]=="等權" and setting["weights"] is None and all(
         r["weight"]=="1" for r in actual.values()),
         "out/membership.csv weight=1 required by rules.all.weights and model.weights=null")
    need(rules["dedupe"]=="保留全部" and actual.keys()==members.keys() and all(
         r["group"]==r["representative"]==rid for rid,r in actual.items()),
         "out/membership.csv rules.all.dedupe retain each record")
    need(rules["threshold"]=="無" and all(r["kept"]=="1" and r["reason_code"]=="kept"
         for r in actual.values()),"out/membership.csv rules.all.threshold no exclusions")
    need(rules["missing"]=="完整個案" and {k for k,r in observed.items() if r["in_sample"]=="1"}==valid.keys(),
         "out/units.csv in_sample rules.all.missing complete cases among eligible people")
    equal(actual,members,"out/membership")
    equal(observed,units,"out/units")
    for name,key,wanted in [("sample","unit",{k:dict(unit=k) for k in valid}),("frame","unit",frame)]:
        equal(records(out/(name+".csv"),key),wanted,"out/"+name)
    engine = model["engines"][setting["engine"]]
    probe, = [p for p in receipt["env_probes"] if p["name"]==engine["probe"]]
    need(probe["exit_code"]==0 and not probe["timed_out"] and probe["argv"]==engine["argv"]
         and probe["program"]==engine["argv"][0],"probe")
    raw = (run/probe["stdout"]).read_text().removesuffix("\n")
    version = re.fullmatch(engine["version"],raw)
    need(version is not None and raw==m["reference"]["env"][probe["name"]],"engine version")
    report = read(out/"model.json")
    b,se = check_report(report,setting,target,valid,version[1])
    count,header,estimate,end = (out/"estimate.txt").read_text().splitlines()
    term,point,error = estimate.split()
    equal([count,header,term,float(point),float(error),end],
          ["N= "+str(len(frame)),"term estimate se",target,b,se,"END MODEL"],"out/estimate.txt")
    return report


def verify(root, tmp):
    need(shutil.which("Rscript"),"Rscript required")
    cli = tmp/"ariadne"
    subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
    runs = tmp/"runs"
    runs.mkdir()
    data = documents(root)
    reports = {}
    for spec in data["model"]["flags"]["--spec"]:
        run = baseline(cli,root/(spec+".manifest.json"),runs)
        reports[spec] = artifacts(run)
    actual = compute(root,data,reports)
    print("T05", {k:v["state"] for k,v in actual["match"].items()})
    # Mutate only a private output copy, never a sealed archive.
    clone = tmp/"control"
    shutil.copytree(run,clone)
    model = clone/"outputs/out/model.json"
    original = model.read_bytes()
    corrupt = read(model)
    corrupt["inference"]["df"] += 1
    model.write_text(json.dumps(corrupt))
    try:
        artifacts(clone)
    except ValueError as exc:
        need("df" in str(exc),"control "+str(exc))
    else:
        raise ValueError("model.df corruption accepted")
    model.write_bytes(original)
    artifacts(clone)
    for name,base in (("p06-app","A"),("p07-app","s001")):
        prior = root.parent/name
        run = baseline(cli,prior/(base+".manifest.json"),runs)
        oracle = runpy.run_path(str(prior/"check.py"))
        if base=="A":
            oracle["verify"](run,base,oracle["oracle"].compute())
        else:
            manifest = read(run/"manifest.json")
            oracle["artifacts"](run,oracle["Data"](prior),oracle["flags_of"](manifest),manifest["target"]["term"])
