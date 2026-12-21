"""Synthetic semantic census. Mutations in one file never stand for another."""
from collections import Counter
import copy
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import check
import contract

# Explicit per-file survival ledger. No identifier/time/version exemptions.
ALLOW = {}


def mutations(obj,path=(),all_rows=False):
    if isinstance(obj,dict) and obj:
        for k,v in obj.items():
            yield from mutations(v,path+(k,),all_rows)
        return
    if isinstance(obj,list):
        yield path,obj[:-1] if obj else [1]
        for i,v in enumerate(obj):
            yield from mutations(v,path+(i,),all_rows)
    elif isinstance(obj,dict):
        yield path,{"extra":1}
    elif isinstance(obj,bool):
        yield path,not obj
    elif isinstance(obj,int):
        yield path,obj+1
    else:
        yield path,"present" if obj is None else obj+"x"


def update(doc,path,value):
    node=doc
    for k in path[:-1]:
        node=node[k]
    node[path[-1]]=value


def sync(name,doc,path):
    if name=="share" and path[0]=="objects" and path[2]=="content":
        for key in ("丙D1","甲R1","甲R2","乙B1","甲A1"):
            obj=doc["objects"][key]
            for ref in [item["select"]["ref"] for grant in doc["grants"] for item in grant["items"]]+[
                    doc["objects"]["甲A1"]["content"]["nested"]]:
                if key==path[1] and ref["study"]+ref["id"]+str(ref["version"])==key:
                    ref["sha256"]=check.digest(obj["content"])
        if path[1]=="丙D1":
            for grant in doc["grants"]:
                ref=grant["items"][0]["select"]["ref"]
                if ref["id"]=="A":
                    ref["sha256"]=check.digest(doc["objects"]["甲A1"]["content"])
    if name=="paper" and path==("restored",):
        doc["lost"]=check.digest(doc["restored"])


def classify(name,original,path,value,baseline):
    if name=="contract" and path[0]=="operations" and len(path)>2:
        key=path[1]
        row=copy.deepcopy(original["operations"][key])
        update(row,path[2:],value)
        contract.operation(key,row)
        return "survived"
    doc=copy.deepcopy(original)
    update(doc,path,value)
    sync(name,doc,path)
    if name=="expected":
        check.compare(baseline,doc,"expected.json")
    elif name=="contract":
        contract.verify(doc)
    elif check.solve(name,doc)!=baseline:
        return "changed"
    return "survived"


class Census(unittest.TestCase):
    def test_census(self):
        started=time.monotonic()
        total=Counter()
        survivors={}
        for name in list(check.SOLVERS)+["contract","expected"]:
            file=name+".json"
            data=check.read(ROOT/file)
            baseline=check.solve(name,data) if name in check.SOLVERS else data
            count=Counter()
            for path,value in mutations(data):
                count["total"]+=1
                try:
                    status=classify(name,data,path,value,baseline)
                except ValueError as exc:
                    status="rejected" if file in str(exc) and "Traceback" not in str(exc) else "unnamed"
                except Exception as exc:
                    print("exception",name,path,repr(exc))
                    status="unnamed"
                if status=="survived":
                    k=(file,path)
                    if k in ALLOW:
                        status="allowed"
                        survivors[k]=ALLOW[k]
                    else:
                        print("survived",k)
                count[status]+=1
            total.update(count)
            self.report(file,count)
        self.report("TOTAL",total)
        self.assertEqual(total["survived"]+total["unnamed"],0)
        self.assertEqual(survivors,ALLOW)
        self.assertLess(time.monotonic()-started,60)

    def report(self,file,c):
        print(file,"總數、語義拒絕、結論改變、允許、存活、未具名例外",
              *(c[k] for k in ("total","rejected","changed","allowed","survived","unnamed")))

    def test_isolated_30(self):
        with tempfile.TemporaryDirectory() as tmp:
            dest=Path(tmp)
            for name in list(check.SOLVERS)+["contract","expected"]:
                (dest/(name+".json")).write_bytes((ROOT/(name+".json")).read_bytes())
            for name in check.SOLVERS:
                file=name+".json"
                original=check.read(ROOT/file)
                selected = [(p,v) for p,v in mutations(original) if "results" not in p]
                for path,value in selected[::max(1,len(selected)//6)][:6]:
                    altered=copy.deepcopy(original)
                    update(altered,path,value)
                    sync(name,altered,path)
                    (dest/file).write_bytes(check.canonical(altered))
                    with self.assertRaises(ValueError) as raised:
                        check.solve(name,altered)
                    p=subprocess.run([sys.executable,"-I",ROOT/"check.py","--root",dest],capture_output=True,text=True)
                    self.assertEqual(p.returncode,1)
                    self.assertIn(str(raised.exception),p.stderr)
                (dest/file).write_bytes(check.canonical(original))


if __name__=="__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
