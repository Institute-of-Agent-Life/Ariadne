"""Synthetic acceptance ledger: check coverage and test references, not execution."""
import ast
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent
PIN = "f4b8e08e939b5419dbeb567a3571f33cbb8c84bb9727d452105c80ab79b435b1"


def need(ok, why):
    if not ok:
        raise ValueError(why)


def unique(pairs):
    need(len(dict(pairs))==len(pairs),"duplicate key")
    return dict(pairs)


def tests():
    repo = ROOT.parents[2] if (ROOT.parents[2]/"go.mod").is_file() else Path.cwd()
    need((repo/"go.mod").is_file(),"repository root")
    names = set()
    for folder,dirs,files in os.walk(repo):
        dirs[:] = [d for d in dirs if not d.startswith(".") and d not in {"node_modules","vendor","dist","__pycache__"}]
        for f in files:
            path = Path(folder)/f
            if f.startswith(".") or path.is_symlink():
                continue
            if f.endswith("_test.go"):
                names.update(re.findall(r"(?m)^func\s+(Test\w+)\s*\(\s*\w*\s*\*testing.T\s*\)",path.read_text()))
            elif f.endswith(".py") and (f.startswith("test_") or f.endswith("_test.py")):
                names.update(n.name for n in ast.walk(ast.parse(path.read_text()))
                             if isinstance(n,(ast.FunctionDef,ast.AsyncFunctionDef)) and n.name.startswith("test_"))
            elif re.search(r"\.(spec|test)\.[jt]sx?$",f):
                names.update(re.findall(r"""(?m)^\s*(?:test|it)\(\s*["']([^"']+)["']\s*,""",path.read_text()))
    return names


def check():
    scope,ledger = [json.loads((ROOT/f).read_bytes(),object_pairs_hook=unique) for f in ("scope.json","p08.json")]
    need(hashlib.sha256(json.dumps(scope,sort_keys=True).encode()).hexdigest()==PIN,"scope changed")
    need(type(ledger["final"]) is bool,"final")
    items = ledger["items"]
    need(items.keys()==scope.keys(),"coverage "+str(scope.keys()^items.keys()))
    indexed = None
    for key,s in scope.items():
        row = items[key]
        status = row["synthetic"]
        need(row["scope"]==s,"scope "+key)
        need(status in ("pending","pass","n/a"),f"{key} fail or invalid status")
        if s=="deferred":
            need(status=="n/a" and row["reason"]=="追問，不在本階段任務正文範圍","deferred "+key)
        elif s=="real_pending":
            need(row.get("real")=="pending","real "+key)
            need(status!="n/a","synthetic "+key)
        if status=="pass":
            names = row.get("evidence")
            need(type(names) is list and names,"evidence "+key)
            if indexed is None:
                indexed = tests()
            for name in names:
                need(type(name) is str and name in indexed,f"{key} missing test {name}")
        if ledger["final"] and s!="deferred":
            need(status=="pass","final "+key)
    print("PASS synthetic ledger",len(items),dict(Counter(scope.values())),"final",ledger["final"])


if __name__=="__main__":
    try:
        check()
    except (ValueError,TypeError,KeyError,OSError) as e:
        sys.exit(f"FAIL {e}")
