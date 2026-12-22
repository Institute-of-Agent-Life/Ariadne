"""Synthetic P08 projection boundary. The live driver belongs to P08-C."""
import argparse
from pathlib import Path
import sys

sys.dont_write_bytecode = True
sys.path.insert(0,str(Path(__file__).resolve().parent))
from study import equal, read, require


def project(packet,bindings=None):
    """Normalize only bound dynamic values. No filtering or array sorting."""
    require(type(packet) is dict and set(packet)=={"projection"}, "projection fields")
    inverse = {v:k for k,v in (bindings or {}).items()}
    require(len(inverse)==len(bindings or {}),"ambiguous bindings")

    def visit(obj):
        if isinstance(obj,dict):
            return {k:visit(v) for k,v in obj.items()}
        if isinstance(obj,list):
            return [visit(x) for x in obj]
        return inverse.get(obj,obj) if isinstance(obj,str) else obj
    return visit(packet["projection"])


def compare(observed, expected, path=""):
    if type(expected) is dict and type(observed) is dict:
        keys = set(expected)^set(observed)
        require(not keys, path+" fields "+str(sorted(keys)))
        for key in expected:
            compare(observed[key], expected[key], (path+"."+key).lstrip("."))
    elif type(expected) is list and type(observed) is list:
        require(len(observed)==len(expected),path+" length")
        for i,item in enumerate(expected):
            compare(observed[i],item,f"{path}.{i}")
    else:
        equal(observed,expected,path)


if __name__=="__main__":
    parser = argparse.ArgumentParser()
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--core",type=Path)
    source.add_argument("--input",type=Path)
    parser.add_argument("--bindings",type=Path)
    parser.add_argument("--expected",type=Path,default=Path(__file__).with_name("expected.json"))
    args = parser.parse_args()
    if args.core:
        sys.exit("FAIL P08-C live driver pending")
    try:
        compare(project(read(args.input),read(args.bindings) if args.bindings else None),read(args.expected))
        print("PASS synthetic projection")
    except (OSError,ValueError,TypeError,KeyError) as exc:
        sys.exit(f"FAIL {exc}")
