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
    if name=="paper.json":
        p=json.loads(raw)
        original_p=json.loads(original[name])
        if any(p[k]!=original_p[k] for k in ("candidates","text")):
            for candidate in p["candidates"]:
                text=p["text"]
                if any(len(part["span"])!=2 for part in candidate["pieces"]):
                    continue
                for part in sorted(candidate["pieces"],key=lambda x:x["span"],reverse=True):
                    left,right=part["span"]
                    text=text[:left]+part["text"]+text[right:]
                for record in p["revisions"]+p["decisions"]:
                    if record.get("version",record.get("item_version"))==candidate["version"]:
                        record["candidate_sha256"]=sha(text.encode())
            for record in p["decisions"]:
                record["old_sha256"]=sha(p["text"].encode())
            changes[name]=encode(p)
    if name=="review.json":
        r=json.loads(raw)
        if r["binding"]!=json.loads(original[name])["binding"]:
            children([name],r["rerun"]["sha256"],sha(canonical(r["binding"])))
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
    for run in [k for k in original if k.startswith("receipts/") and k.endswith("/run.json")]:
        prefix=run[:-8]
        for path in ("input.csv","measurement.json"):
            source="new.csv" if path=="input.csv" else "new/measurement.json"
            key=prefix+"files/"+path
            if key in original and source in changes:
                changes[key]=changes[source]
        for key in list(changes):
            if key.startswith(prefix) and key!=run:
                file(key,[run])
        file(run,[graph]+comparisons)
    if graph not in changes:
        return changes
    a,b=json.loads(original[graph]),json.loads(get(graph))
    old,new=[sha(canonical(x["replace"])) for x in (a,b)]
    if old!=new:
        children([graph,"review.json"],old,new)
        rev=json.loads(get("review.json"))
        children(["review.json"],rev["rerun"]["sha256"],sha(canonical(rev["binding"])))
    b=json.loads(get(graph))
    refresh_nodes(a,b)
    changes[graph]=json.dumps(b,ensure_ascii=False).encode()
    for key in comparisons:
        file(key,["evidence.json"]+uses)
    return changes


def write(root,original,name,raw):
    for rel,data in rebound(original,name,raw).items():
        (root/rel).write_bytes(data)


def refresh_nodes(original,graph):
    """Update parent digests after changing a content record or archive."""
    def replace_digest(old,new):
        for body in graph["contents"].values():
            for ref in body["sources"]:
                if isinstance(ref,dict) and ref.get("sha256")==old:
                    ref["sha256"]=new
        for edges in graph["uses"].values():
            for edge in edges.values():
                for ref in (edge["ref"],edge["consumer"]):
                    if isinstance(ref,dict) and ref.get("sha256")==old:
                        ref["sha256"]=new
    for key,body in graph["contents"].items():
        if key in ("run","ruleset","measure","coding"):
            continue
        if original["contents"].get(key)!=body:
            node=graph["nodes"][key]
            old=node["sha256"]
            node["sha256"]=sha(canonical(body))
            replace_digest(old,node["sha256"])
