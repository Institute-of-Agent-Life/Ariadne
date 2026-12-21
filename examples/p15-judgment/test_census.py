"""Synthetic semantic census. Each document is visited separately, including indices."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
import check
from common import Invalid,read,encode


ALLOW={}


def edits(x,path=()):
    if isinstance(x,dict):
        if not x:
            yield path,{"extra":1}
        for key,v in x.items():
            yield from edits(v,path+(key,))
    elif isinstance(x,list):
        yield path,x[:-1] if x else [1]
        for i,v in enumerate(x):
            yield from edits(v,path+(i,))
    else:
        yield path,(not x if type(x) is bool else x+1 if type(x) is int else
                    x+"x" if isinstance(x,str) else 1)


def change(d,path,new):
    result=copy.deepcopy(d)
    obj=result
    for key in path[:-1]:
        obj=obj[key]
    obj[path[-1]]=new
    return result


def classify(key,source,base):
    try:
        result=check.derive(key,source)
    except Invalid as e:
        if key+".json " not in str(e):
            raise
        return 1
    return 2 if encode(result)!=encode(base) else 4


class Census(unittest.TestCase):
    def test_semantics(self):
        start=time.monotonic()
        expected=check.compute(ROOT)
        total=[0]*6
        allowed=set()
        failures=[]
        print("檔案 總數 語義拒絕 結論改變 允許 存活 未具名例外")
        for key in list(check.FUNCTIONS)+["expected"]:
            file=key+".json"
            doc=read(ROOT/file)
            count=[0]*6
            for path,value in edits(doc):
                label=file+"."+ ".".join(map(str,path))
                modified=change(doc,path,value)
                count[0]+=1
                if key=="expected":
                    with self.assertRaises(Invalid,msg=label):
                        check.compare(expected,modified,"expected.json")
                    category=1
                else:
                    try:
                        category=classify(key,modified,expected[key])
                    except Exception as exc:
                        failures.append((label,repr(exc)))
                        category=5
                    if category==4:
                        if label in ALLOW:
                            allowed.add(label)
                            category=3
                        else:
                            failures.append((label,"survived"))
                count[category]+=1
            print(file,*count)
            total=[a+b for a,b in zip(total,count)]
        print("合計",*total)
        self.assertFalse(failures,failures[:30])
        self.assertEqual(allowed,set(ALLOW))
        self.assertLess(time.monotonic()-start,60)

    def test_subprocess_30(self):
        probes=[]
        for key in check.FUNCTIONS:
            doc=read(ROOT/(key+".json"))
            paths=list(edits(doc))
            for path,value in [paths[len(paths)//3],paths[len(paths)//2],paths[-1]]:
                probes.append((key,change(doc,path,value)))
        with tempfile.TemporaryDirectory() as tmp:
            for key,d in probes[:30]:
                path=Path(tmp)/(key+".json")
                path.write_bytes(encode(d))
                result=classify(key,d,check.derive(key,read(ROOT/path.name)))
                run=subprocess.run([sys.executable,"-I",__file__,"--probe",key,path],capture_output=True,text=True)
                self.assertEqual(run.returncode,0,run.stderr)
                self.assertEqual(int(run.stdout),result)


if __name__=="__main__":
    if sys.argv[1:2]==["--probe"]:
        key,path=sys.argv[2:]
        print(classify(key,read(Path(path)),check.derive(key,read(ROOT/(key+".json")))))
    else:
        import report
        report.run()
