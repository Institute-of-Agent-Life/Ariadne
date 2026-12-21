"""Dependency and preview calculations on synthetic observations."""
from collections import defaultdict
from io import StringIO
import re
import tokenize


def propagate(edges,origin,parts):
    by_source=defaultdict(list)
    for e in edges:
        by_source[e["source"]].append(e)
    results={}
    def visit(path,changed,possible):
        for e in by_source[path[-1]]:
            dest=e["consumer"]
            if dest in path:
                continue
            uncertain=possible or e["certainty"]=="possible"
            mapping=e["map"]
            unknown=changed!="all" and mapping=="unknown"
            selected="all" if changed=="all" or unknown else sorted({
                m["consumer_part"] for m in mapping if m["source_part"] in changed})
            if not selected and not uncertain:
                continue
            row=results.setdefault(dest,dict(paths=[],state="maybe_stale",unknown=False))
            row["paths"].append(path+[dest])
            if not uncertain:
                row["state"]="needs_review"
                row["unknown"] |= unknown
            visit(path+[dest],selected or "all",uncertain)
    visit([origin],parts,False)
    return results


def reconcile(preview,actual,term,formal,n,inputs_match):
    if (not inputs_match or set(preview)!={"membership","unit","sample"} or
        not all(preview.values()) or preview!=actual or term!=formal or
        type(n) is not int or n!=len(preview["sample"])):
        return "preview_mismatch"
    return "verified"


def generations(dependencies,changes):
    """Propagate changed output paths, or invalidate all descendants on reselection."""
    generations={node:1 for node in dependencies}
    history=[]
    for node,paths in changes:
        queue=[(node,paths)]
        seen={node}
        while queue:
            src,touched=queue.pop()
            for consumer,inputs in dependencies.items():
                if consumer not in seen and src in inputs and (touched=="all" or set(touched)&set(inputs[src])):
                    generations[consumer]+=1
                    seen.add(consumer)
                    queue.append((consumer,"all"))
        history.append(dict(generations))
    return history


def classify(lang,before,after):
    if lang not in ("py","R","do"):
        return "undecided"
    def tokens(src):
        if lang=="py":
            stream=tokenize.generate_tokens(StringIO(src).readline)
            skip=(tokenize.COMMENT,tokenize.NL,tokenize.ENDMARKER)
            return [(k,s if k!=tokenize.NEWLINE else "\n") for k,s,*_ in stream if k not in skip]
        pat = (r"""r"[(].*?[)]"|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|#[^\n]*"""
               if lang=="R" else r"""⟪.*?⟫|"[^"]*"|///[^\n]*|//[^\n]*|/\*.*?\*/""")
        return [t for t in re.findall(pat+r"|\w+|\n|[^\s]",src)
                if not (t.startswith("#") if lang=="R" else t.startswith(("//","/*")))]
    def directives(src):
        return (src.startswith("\ufeff"),set(re.findall(r"\r\n|\r|\n",src)),
                [s for i,s in enumerate(src.splitlines()) if re.match(
                    r"\s*(?:#!|#\||#\s*%%|#\s*options|version\b|#delimit)",s)
                 or i<2 and re.search(r"#.*coding[:=]",s)])
    if directives(before)!=directives(after) or any(
            re.search(r"\b(?:eval|exec)\s*\(|parse\s*\(\s*text\s*=|\bdo\s+[$\x60]",s) for s in (before,after)):
        return "undecided"
    try:
        a,b=tokens(before),tokens(after)
    except (tokenize.TokenError,IndentationError):
        return "undecided"
    if a==b:
        return "cosmetic"
    return "sample" if re.search(r"\b(?:keep|sample|subset)\b",after) else "value"


def figure(old,new):
    if not old.get("spec") or not new.get("spec"):
        return "undecided"
    diff={k for k in old["spec"] if old["spec"][k]!=new["spec"].get(k)}
    if diff & {"variables","units","scale","direction","groups","range"}:
        return "value"
    if (diff or old["data"]!=new["data"] or classify("py",old["script"],new["script"])!="cosmetic"
        or not set(new["style"])<={"font","size","colour","width","resolution","margin","legend"}):
        return "undecided"
    return "cosmetic"


def replacement(files,changes,declared):
    if not declared:
        return "needs_setup"
    if not changes:
        return "no_replacement"
    paths={c["path"] for c in changes}
    if len(paths)!=len(changes):
        return "out_of_scope"
    for c in changes:
        path=c["path"]
        if (path not in files or path in ("levers.json","model.json") or path.endswith(".lineage.json")
            or files[path]!=c["role"] or c["role"]!="input"):
            return "out_of_scope"
    pair={"input.csv","measurement.json"}
    if paths&pair and (not pair<=paths or len({c["version"] for c in changes if c["path"] in pair})!=1):
        return "pair_required"
    return "ready"


def trace(graph):
    edges=[]
    for source,consumers in graph["uses"].items():
        for c,mapping in consumers.items():
            pairs="unknown" if mapping is None else [
                dict(source_part=k,consumer_part=v) for k,v in mapping.items()]
            edges.append(dict(source=source,consumer=c,map=pairs,certainty="certain"))
    def destinations(src,parts):
        return sorted(propagate(edges,src,parts))
    impact=propagate(edges,"hypothesis",graph["changed"])
    rule=destinations("ruleset","all") if any(
        e["kind"]=="withdrawn" for e in graph["effects"]) else []
    direct=destinations("hypothesis","all")
    shared=set(destinations("run","all"))-set(direct)-{"hypothesis"}
    certainty=resolve(graph["outputs"],graph["input"])
    return dict(review=sorted(impact),unknown=sorted(k for k,v in impact.items() if v["unknown"]),
                unaffected=sorted(set(direct)-set(impact)),shared_basis=sorted(shared),
                paths={k:v["paths"] for k,v in impact.items()},withdraw=rule,
                places=sorted(set(rule)&set(graph["locations"])),
                producer="maybe_stale" if certainty=="possible" else certainty)


def race(events):
    rights=True
    committed=published=ready=blocked=False
    seen=False
    for e in events:
        if e=="commit":
            committed=True
        elif e=="recover":
            published=committed
        elif e=="revoke":
            rights=False
        elif e=="snapshot":
            seen=published
        elif e=="rename":
            ready=rights and published
            blocked=not ready
    return dict(internal=published,ready=ready,refused=blocked,visible=seen and rights)

def resolve(producers,content):
    matches=[k for k,v in producers.items() if v==content]
    if not matches:
        return "gap"
    return "possible" if len(matches)>1 else "certain"


def replay(deps,events):
    pending=set(deps)
    states={}
    while pending:
        ready=sorted(k for k in pending if deps[k].keys()<=states.keys())
        if not ready:
            raise ValueError("graph.json deps cycle/missing predecessor")
        for k in ready:
            failed=any(states[p] in ("failed","blocked","invalidated") for p in deps[k])
            states[k]="blocked" if failed else events.get(k,"waiting")
            pending.remove(k)
    return states


def selection(owner,attempts):
    eligible=[run for run,auth,trusted in attempts if auth==owner and trusted]
    if len(eligible)>1:
        raise ValueError("one grant selected multiple runs")
    return eligible[0] if eligible else None

def assign(files,changes,selected):
    result={}
    for c in changes:
        source=c["source"]["pending"]
        path=c["path"]
        if path in result or c["role"]!="input" or files.get(path)!=c["role"]:
            return "out_of_scope"
        produced=selected.get(source["step"],{})
        if source["path"] not in produced:
            return "source_missing"
        result[path]=produced[source["path"]]
    return result

def check_pair(changes,old,new):
    """One measurement, two files. Their hashes differ from the version hash."""
    import json
    from hashlib import sha256

    def hashes(sidecar):
        raw=(json.dumps(sidecar,ensure_ascii=False,indent=2)+"\n").encode()
        return {"input.csv":sidecar["csv_sha256"],"measurement.json":sha256(raw).hexdigest()}

    before,after=hashes(old),hashes(new)
    if len(changes)!=len(before) or {c["path"] for c in changes}!=before.keys():
        return "pair_required"
    for c in changes:
        path=c["path"]
        if c["role"]!="input" or c["old_sha256"]!=before[path] or c["sha256"]!=after[path]:
            return "out_of_scope"
        kind="csv" if path.endswith(".csv") else "sidecar"
        if c["source"]!={"measurement":new["measurement"],"file":kind}:
            return "pair_required"
    return "ready"

def sentences(graph):
    affected=trace(graph)
    mapped=set(graph["uses"]["element"])
    return sorted(mapped.intersection(affected["review"]))


def by_grant(trusted,owner):
    return selection(owner,[(k,v,True) for k,v in trusted.items()])
