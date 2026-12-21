"""Synthetic P15 recalculation. No generator or test dependency."""
import argparse
from pathlib import Path
import sys
sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))
import premises
from common import Invalid, read, need, encode, select
from panel import panel,rounds,branches,stop
from policy import habits,gate,decisions,daily
from twin import twin,action,cross

FUNCTIONS={f.__name__:f for f in (panel,rounds,stop,habits,gate,decisions,daily,twin,action,cross,branches)}


def compare(a,b,path):
    if type(a) is dict and type(b) is dict:
        need(a.keys()==b.keys(),path,"fields "+str(a.keys()^b.keys()))
        for k,v in a.items():
            compare(v,b[k],path+"."+k)
    elif type(a) is list and type(b) is list:
        need(len(a)==len(b),path,"length")
        for i,(x,y) in enumerate(zip(a,b)):
            compare(x,y,path+"."+str(i))
    else:
        need(type(a) is type(b) and a==b,path,"independent result differs")


def derive(key,d):
    premises.structure(key,d)
    premises.condition(key,d)
    try:
        return FUNCTIONS[key](d)
    except Invalid as exc:
        raise Invalid(key+".json "+str(exc)) from exc


def design(a):
    for key,expected in {
        "panel.ranking.means":{"甲":[3,4,"82.67","85.75","3.08"],"乙":[3,4,"83.67","86.75","3.08"],
                               "丙":[3,4,"78.33","82.25","3.92"]},
        "panel.hundred.means.甲.3":"87.00","panel.ranking.counts":[12,9],
        "panel.memory.by_condition":[[8,10],[5,10]],"panel.memory.pp":30,
        "cross.full.pp":[10,15,20,25,5],"cross.full.correct":[11,13,15,18],
        "cross.full.gain":4,"cross.full.loss":1,"cross.full.n":[20]*4,
        "stop.alternate":["stable_share",16,True],"twin.correct":["甲","丁"],
        "action.resumed":[20],"daily.equal":22}.items():
        compare(select(a,key),expected,key+" design")


def compute(root):
    docs={k:read(root/(k+".json")) for k in FUNCTIONS}
    for k,d in docs.items():
        premises.structure(k,d)
    a={"synthetic":True}
    for key,d in docs.items():
        try:
            a[key]=derive(key,d)
        except (TypeError,KeyError,IndexError,AttributeError,StopIteration,ZeroDivisionError) as exc:
            raise Invalid(f"{key}.json structure invalid fields {exc}") from exc
    design(a)
    compare(a,read(root/"expected.json"),"expected.json")
    if (root/"observed.json").exists():
        claim=read(root/"observed.json")
        need(set(claim)=={"synthetic","field","value"} and claim["synthetic"] is True,"observed.json","claim")
        path=claim["field"]
        compare(select(a,path),claim["value"],"observed.json "+path)
    return a


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("--root",type=Path,default=ROOT)
    parser.add_argument("--json",type=Path)
    args=parser.parse_args()
    try:
        results=compute(args.root)
        if args.json:
            args.json.write_bytes(encode(dict(kind="python",file="examples/p15-judgment/check.py",
                                    tests=[dict(name=k,outcome="passed") for k in FUNCTIONS])))
        print("PASS synthetic P15",len(FUNCTIONS),"groups, 22 daily routes,",len(results["decisions"]["matrix"]),"decisions")
    except (OSError,ValueError,TypeError,KeyError,IndexError,AttributeError) as error:
        sys.exit(f"FAIL {error}" if isinstance(error,(OSError,ValueError)) else f"FAIL observed.json field structure {error}")
