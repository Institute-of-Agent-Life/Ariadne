"""Test-only reference maintenance. Update parents, never repair the leaf under test."""
import json
from records import sha,canonical


def encode(obj):
    return (json.dumps(obj,ensure_ascii=False,indent=2)+"\n").encode()


def snapshot(root):
    return {p.relative_to(root).as_posix():p.read_bytes() for p in root.rglob("*")
            if p.is_file() and p.suffix in (".json",".csv",".tex",".md",".docx")
            and p.name not in ("expected.json","README.md") and "acceptance" not in p.parts
            and not p.name.startswith("._")}


def rebound(original,name,raw):
    """Return only changed files in dependency order."""
    changes={name:raw}
    def get(key):
        return changes.get(key,original[key])
    def children(keys,old,new):
        if old==new:
            return
        for key in keys:
            if key not in original:
                continue
            src=get(key)
            if old.encode() in src:
                changes[key]=src.replace(old.encode(),new.encode())
    def file(key,targets):
        if key in changes:
            children(targets,sha(original[key]),sha(changes[key]))
    graph="graph.json"
    uses=[graph,"numbers.json"]
    comparisons=[k for k in original if k.startswith("comparison-")]
    if name=="paper.md":
        file(name,["paper.json"])
    if name=="plot.csv":
        file(name,["changes.json"])
    if name.startswith("comparison-"):
        file(name,["evidence.json"]+uses)
    for folder in ("old","new"):
        if not name.startswith((folder+"/",folder+".csv")):
            continue
        local=[folder+"/"+x+".json" for x in ("receipt","coding","version","measurement")]
        downstream=uses if folder=="new" else [graph]
        for x in ("dataset","definition","labels","identity","ruleset","denominator","window","undetermined_policy"):
            file(folder+"/"+x+".json",local+(downstream if folder=="new" else []))
        file(folder+".csv",local+downstream)
        for i,k in enumerate(local):
            file(k,local[i+1:]+downstream)
    if graph not in changes:
        return changes
    a,b=json.loads(original[graph]),json.loads(get(graph))
    old,new=[sha(canonical(x["replace"])) for x in (a,b)]
    if old!=new:
        children([graph,"review.json"],old,new)
        rev=json.loads(get("review.json"))
        children(["review.json"],rev["rerun"]["sha256"],sha(canonical(rev["binding"])))
    for prev,attempt in zip(a["plan"]["receipts"],json.loads(get(graph))["plan"]["receipts"]):
        body={k:v for k,v in attempt.items() if k not in ("run","run_sha256")}
        if prev["tables"]!=attempt["tables"]:
            for key,value in attempt["tables"].items():
                if prev["tables"][key]!=value:
                    body["outputs"][key]=sha(canonical(value))
            current=json.loads(get(graph))
            for row in current["plan"]["receipts"]:
                if row["run"]==attempt["run"]:
                    row["outputs"]=body["outputs"]
            changes[graph]=encode(current)
        children([graph]+comparisons,prev["run_sha256"],sha(canonical(body)))
    for key in comparisons:
        file(key,["evidence.json"]+uses)
    return changes


def write(root,original,name,raw):
    for rel,data in rebound(original,name,raw).items():
        (root/rel).write_bytes(data)
