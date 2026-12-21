"""Synthetic P11 semantic mutations, separately keyed by file and leaf."""
from collections import Counter
from copy import deepcopy
from decimal import Decimal
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
from report import tests


ALLOW={
    "unknown1.csv.0.text":"第一檔匿名評論加字不建立可靠標識，臨時鍵仍由批次、檔序與行號決定",
    "unknown2.csv.0.text":"第二檔匿名評論加字既不與第一檔對齊，也不在五月凍結窗口內",
    "rules.json.locked.reason":"原理由仍非空，僅詳情顯示的原話不同，鎖定與去向不變",
}
COLUMNS=("total","semantic","changed","allowed","survived","exception")


def mutations(v,path=()):
    if isinstance(v,dict):
        if not v:
            yield path,{"extra":1}
        for k,child in v.items():
            yield from mutations(child,path+(k,))
        return
    if isinstance(v,list):
        for i,child in enumerate(v):
            yield from mutations(child,path+(i,))
        other=v[:-1] if v else ["extra"]
    elif v is None:
        other="filled"
    elif isinstance(v,bool):
        other=not v
    elif isinstance(v,str):
        other=v+"x"
    else:
        other=v+1
    yield path,other


def modified(obj,path,value):
    if not path:
        return value
    new=obj.copy()
    field=path[0]
    new[field]=modified(new[field],path[1:],value)
    return new


def refresh(data,name,path):
    if name.endswith("/features.csv"):
        manifest=name.replace("features.csv","manifest.json")
        m=data[manifest]=deepcopy(data[manifest])
        sha=check.digest(check.export(data[name]))
        m["files"][0]["sha256"]=m["reference"]["file_sha256"]["features.csv"]=sha
    if name.endswith("/manifest.json"):
        m=data[name]=deepcopy(data[name])
        if path[0] in ("target","spec","tolerance","extract"):
            m["confirmation"]["digest"]=check.digest(check.canonical(
                {k:m[k] for k in ("target","spec","tolerance","extract")}))
        if path[0]=="files":
            for f in m["files"]:
                if f["path"] in m["reference"]["file_sha256"]:
                    m["reference"]["file_sha256"][f["path"]]=f["sha256"]


def mutation(data,name,path,value):
    new=dict(data)
    new[name]=modified(data[name],path,value)
    refresh(new,name,path)
    return new


def conclusions(result):
    # The original reason is a required display assertion, not independent evidence.
    return dict(result,rules={k:v for k,v in result["rules"].items() if k!="locked_reason"})


def verdict(data,original):
    try:
        result=check.derive(data)
    except check.Invalid as exc:
        return "semantic",str(exc)
    return ("changed" if conclusions(result)!=conclusions(original) else "survived"),""


class Census(unittest.TestCase):
    def test_semantics(self):
        started=time.monotonic()
        data=check.documents(ROOT)
        original=check.derive(data)
        totals=Counter()
        allowed=set()
        problems=[]
        print("file",*COLUMNS)
        for name,value in sorted(data.items()):
            if name.endswith(".py"):  # Executable program, not a data file.
                continue
            stats=Counter()
            for path,other in mutations(value):
                stats["total"]+=1
                key=name+"."+".".join(map(str,path))
                try:
                    result,reason=verdict(mutation(data,name,path,other),original)
                    if result=="semantic":
                        self.assertIn(name,reason)
                        self.assertNotIn("digest mismatch",reason)
                        if path and path[0]!="confirmation":
                            self.assertNotIn("confirmation.digest",reason)
                    if result=="survived":
                        if key in ALLOW:
                            allowed.add(key)
                            result="allowed"
                        else:
                            problems.append(key)
                except Exception as exc:
                    problems.append((key,repr(exc)))
                    result="exception"
                stats[result]+=1
            totals.update(stats)
            print(name,*(stats[k] for k in COLUMNS))
        print("TOTAL",*(totals[k] for k in COLUMNS))
        self.assertFalse(problems,problems[:15])
        self.assertEqual(allowed,set(ALLOW))
        self.assertLess(time.monotonic()-started,60)

    def test_all_answers(self):
        original=check.derive(check.documents(ROOT))
        want=check.decode((ROOT/"expected.json").read_bytes(),"expected.json")
        check.equal(original,want,"expected.json")
        n=0
        for path,other in mutations(want):
            with self.assertRaises(check.Invalid,msg=path):
                check.equal(original,modified(want,path,other),"expected.json")
            n+=1
        print("expected.json rejected",n)

    def test_processes(self):
        data=check.documents(ROOT)
        original=check.derive(data)
        # Select designed input failures, not mutations of the answer or an outer digest.
        chosen={
            "labels":"versions.0.r1 versions.1.r2 versions.2.r4 timeline.1",
            "bounds":"cases.3.constraints.0.basis groups.0.positive",
            "raw":"batches.1.received_pages batches.3.truncated batches.4.failures product.1.platform_id frozen.schema",
            "windows":"right.2.2 exchange.1 days merge.2",
            "rules":"manual order script.min_score actions.2 misuse.actual corrections.jia",
            "audit":"large.3.english small.1.applied pending.0.unjudged empty.0.applied",
            "sample":"random_n zero.1 public.1.names",
            "journal":"suggestions.0.confidence",
            "leak":"history.rank.1.arrived_at",
        }
        cases=[]
        for stem,fields in chosen.items():
            name=stem+".json"
            index={".".join(map(str,k)):(k,v) for k,v in mutations(data[name])}
            cases.extend((name,*index[field]) for field in fields.split())
        self.assertEqual(len(cases),30)
        with tempfile.TemporaryDirectory() as tmp:
            root=shutil.copytree(ROOT,Path(tmp)/"trial",ignore=shutil.ignore_patterns("._*","__pycache__"))
            for name,path,value in cases:
                changed=mutation(data,name,path,value)
                status,reason=verdict(changed,original)
                self.assertIn(status,("changed","semantic"),(name,path))
                file=root/name
                file.write_text(json.dumps(changed[name],ensure_ascii=False))
                p=subprocess.run([sys.executable,"-I",root/"check.py"],capture_output=True,text=True)
                self.assertEqual(p.returncode,1,(name,path,p.stderr))
                self.assertIn(reason if status=="semantic" else "expected.json.windows.pairs",p.stderr)
                shutil.copyfile(ROOT/name,file)
            print("PASS 30 independent processes")


if __name__=="__main__":
    tests(__file__)
