"""Run and verify synthetic exports with the actual P01 runner."""
from copy import deepcopy
import subprocess

import check


def pair(ids,manifests,exports):
    check.need(len(ids)==len(manifests)==len(exports)==2 and ids[0]!=ids[1],"pair.run_id","two distinct runs")
    normalized=[]
    for side,m,rows in zip(("before","after"),manifests,exports):
        m=deepcopy(m)
        digest=check.digest(check.export(rows))
        check.need(m["files"][0]["path"]=="features.csv" and m["files"][0].pop("sha256")==digest
                   and m["reference"]["file_sha256"].pop("features.csv")==digest,side+".features.csv","input digest")
        normalized.append(m)
    check.equal(*normalized,"pair.manifest")


def run(root,tmp):
    cli=tmp/"ariadne"
    subprocess.run(["go","build","-o",cli,"./cmd/ariadne"],check=True)
    runs=tmp/"runs"
    runs.mkdir()
    ids=[]
    manifests=[]
    _,exports=check.leak(check.documents(root)["leak.json"])
    for side,rows in zip(("before","after"),exports):
        path=root/side/"manifest.json"
        p=subprocess.run([cli,"baseline","run","-runs",runs,"-manifest",path],
                         text=True,capture_output=True,timeout=90)
        check.need(p.returncode==0,side+" baseline run",str((p.returncode,p.stderr,p.stdout)))
        _,rid,_,checksum=p.stdout.strip().splitlines()[-1].split()
        ids.append(rid)
        folder=runs/rid
        record=check.decode((folder/"run.json").read_bytes(),side+" run.json")
        check.need(record["status"]=="succeeded" and check.digest((folder/"run.json").read_bytes())==checksum,
                   side+".run.json","status")
        check.need((folder/"manifest.json").read_bytes()==path.read_bytes(),side+".manifest","sealed")
        manifests.append(check.decode((folder/"manifest.json").read_bytes(),side))
        evidence=folder/"evidence/files"
        check.need((evidence/"features.csv").read_bytes()==check.export(rows),side+".features.csv","actual input")
        check.manifest(manifests[-1],rows,(evidence/"metrics.py").read_bytes(),side)
        compare=subprocess.run([cli,"baseline","compare",folder],capture_output=True,text=True,timeout=60)
        check.need(compare.returncode==0,side+" compare",compare.stderr)
        comparison=check.decode((folder/"comparison.json").read_bytes(),side+".comparison")
        check.need(comparison["reproduced"] is True and not comparison["gaps"] and
                   comparison["run_json_sha256"]==checksum,side+".comparison","reproduced")
        out=folder/"outputs/out"
        check.equal(check.metrics(rows),check.decode((out/"metrics.json").read_bytes(),"metrics.json"),side+".metrics")
        check.estimate((out/"estimate.txt").read_text().splitlines(),rows,side+".estimate")
        check.equal([dict(unit=r["unit"]) for r in rows],check.csv_rows((out/"sample.csv").read_bytes(),"sample"),
                    side+".sample")
        print(side,rid,"run",p.returncode,record["status"],"compare",compare.returncode,
              "reproduced",comparison["reproduced"],"input",check.digest(check.export(rows)))
    pair(ids,manifests,exports)
    for field in ("features.csv","study"):
        changed=deepcopy(manifests)
        if field=="study":
            changed[1]["study"]+="x"
        else:
            changed[1]["files"]=changed[0]["files"]
            changed[1]["reference"]["file_sha256"]=changed[0]["reference"]["file_sha256"]
        try:
            pair(ids,changed,exports)
        except check.Invalid as exc:
            check.need(field in str(exc),field,"wrong cause")
            print("REJECT",exc)
        else:
            raise AssertionError("accepted "+field)
    pair(ids,manifests,exports)
    print("PASS synthetic P11 P01 pair and all products")
