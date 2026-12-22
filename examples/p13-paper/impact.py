"""Dependency and preview calculations on synthetic observations."""
import ast
from collections import defaultdict
from io import StringIO
import re
import tokenize
from records import canonical,sha,need,sequence,decimal
from records import checked
from revision import bookmark


@checked("graph.json")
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
            row["parts"]="all" if selected=="all" or row.get("parts")=="all" else sorted(set(row.get("parts",[]))|set(selected))
            if not uncertain:
                row["state"]="needs_review"
                row["unknown"] |= unknown
            visit(path+[dest],selected or "all",uncertain)
    visit([origin],parts,False)
    return results


def reconcile(preview,actual,term,formal,n,inputs_match):
    if (not inputs_match or set(preview)!={"membership","unit","sample"} or
        not all(preview.values()) or canonical(preview)!=canonical(actual) or term!=formal or
        type(n) is not int or n!=len(preview["sample"])):
        return "preview_mismatch"
    return "verified"


@checked("graph.json")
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


@checked("changes.json")
def classify(lang,before,after):
    if lang not in ("py","R","do"):
        return "undecided"
    def tokens(src):
        if lang=="py":
            # 3.9 can tokenize a malformed hex literal as separate NUMBER and NAME.
            tree=ast.parse(src)
            if any(isinstance(n,ast.Call) and isinstance(n.func,ast.Name) and n.func.id in ("exec","eval")
                   for n in ast.walk(tree)):
                raise ValueError("dynamic call")
            stream=tokenize.generate_tokens(StringIO(src).readline)
            skip=(tokenize.COMMENT,tokenize.NL,tokenize.ENDMARKER)
            return [(k,s if k!=tokenize.NEWLINE else "\n") for k,s,*_ in stream if k not in skip]
        pat = (r"""r"[(].*?[)]"|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|#[^\n]*"""
               if lang=="R" else r"""(?m:^[ \t]*\*[^\n]*)|⟪.*?⟫|`".*?"'|"[^"]*"|///[^\n]*\n?|//[^\n]*|(?s:/\*.*?\*/)|/\*""")
        out=[]
        for t in re.findall(pat+r"|\w+|\n|[^\s]",src):
            if lang=="do" and re.match(r"^[ \t]*\*",t) and (len(t)>1 or not out or out[-1][1]=="\n"):
                continue
            if t=="/*":
                raise ValueError("unterminated comment")
            if (t.startswith("#") if lang=="R" else t.startswith(("//","/*"))):
                continue
            kind=tokenize.STRING if t.startswith(('"',"'",'r"','⟪')) else tokenize.NAME if t.isidentifier() else tokenize.OP
            out.append((kind,t))
        return out
    def directives(src):
        if lang=="do":
            lines=[]
            current=[]
            for _,word in tokens(src)+[(tokenize.NEWLINE,"\n")]:
                if word!="\n":
                    current.append(word)
                    continue
                if current[:1]==["version"] or current[:2]==["#","delimit"]:
                    lines.append(current)
                current=[]
            return src.startswith("\ufeff"),set(re.findall(r"\r\n|\r|\n",src)),lines
        return (src.startswith("\ufeff"),set(re.findall(r"\r\n|\r|\n",src)),
                [s for i,s in enumerate(src.splitlines()) if re.match(
                    r"\s*(?:#!|#\||#\s*%%|#\s*options|version\b|#delimit)",s)
                 or lang=="py" and i<2 and re.match(r"\s*#.*?coding[:=]",s)])
    try:
        if directives(before)!=directives(after):
            return "undecided"
        a,b=tokens(before),tokens(after)
    except (tokenize.TokenError,SyntaxError,ValueError):
        return "undecided"
    def code(stream):
        return [v if k!=tokenize.STRING else "<string>" for k,v in stream]
    for stream in (a,b):
        lex=code(stream)
        for i,v in enumerate(lex):
            if (v in ("eval","exec") and lex[i+1:i+2]==["("] or
                v=="parse" and lex[i+1:i+4]==["(","text","="] or
                v=="do" and (i==0 or lex[i-1] in (";","\n")) and lex[i+1:i+2] in (["$"],["`"])):
                return "undecided"
    if a==b:
        return "cosmetic"
    def filters(stream):
        lex=code(stream)
        conditions=[]
        for i,v in enumerate(lex):
            if v in ("keep","sample","subset") and ((lang=="do" and (i==0 or lex[i-1] in (";","\n"))) or lang!="do" and lex[i+1:i+2] in (["="],["("],["<"])):
                end=next((j for j in range(i,len(lex)) if lex[j] in (";","\n")),len(lex))
                conditions.append(stream[i:end])
        return conditions
    return "sample" if filters(a)!=filters(b) else "value"


@checked("changes.json")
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


@checked("graph.json")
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
    pair={k for k,v in files.items() if v=="input"}
    if paths&pair and (not pair<=paths):
        return "pair_required"
    return "ready"


@checked("graph.json")
def trace(graph):
    """Resolve the recorded endpoints before traversing either direction."""
    nodes=graph["nodes"]
    origin,focus=graph["origin"],graph["focus"]
    def kind(k):
        need(k in nodes,"graph.json.nodes missing "+str(k))
        return nodes[k]["kind"]
    need(kind(origin)=="ruleset" and kind(focus)=="hypothesis","graph.json focus/origin")
    bodies=graph["contents"]
    need(nodes.keys()==bodies.keys(),"graph.json.contents node coverage")
    for key,body in bodies.items():
        path="graph.json.contents."+key
        need(body["name"]==key and body["kind"]==kind(key) and body["study"]==nodes[key]["study"],
             path+" node identity")
        need(body["study"]["id"] in graph["studies"],
             "graph.json.nodes."+key+".study "+body["study"]["id"]+" not registered")
        refs=body["sources"]
        need(len({canonical(x) for x in refs})==len(refs) and all(x in nodes.values() for x in refs),
             path+".sources unresolved or duplicate")
    need(not bodies[origin]["sources"],"graph.json.contents."+origin+".sources origin")
    # Every dependency, whether recorded as a use or only listed by its consumer.
    links={(src,dst):("graph.json.uses."+src+"."+dst,record)
           for src,group in graph["uses"].items() for dst,record in group.items()}
    for dst,body in bodies.items():
        for i,source in enumerate(body["sources"]):
            src=next(k for k in nodes if nodes[k]==source)
            links.setdefault((src,dst),("graph.json.contents."+dst+".sources."+str(i)+" "+src,None))
    required={"coding":"ruleset","measurement":"coding","run":"measurement","hypothesis":"run"}
    reverse=defaultdict(list)
    edges=[]
    for (src,dst),(path,record) in links.items():
        need(src!=dst,path+" self source")
        wanted=required.get(kind(dst),kind(src))
        need(kind(src)==wanted,path+(" support " if wanted=="run" else " ")+wanted+" gap")
        pairs="unknown"
        if record is not None:
            need(isinstance(record,dict) and record.get("ref")==nodes[src] and
                 record.get("consumer")==nodes[dst],path+" ref endpoints")
            need(nodes[src] in bodies[dst]["sources"],path+" sources gap")
            if record["map"] is not None:
                pairs=[dict(source_part=a,consumer_part=b) for a,b in record["map"].items()]
        edges.append(dict(source=src,consumer=dst,map=pairs,certainty="certain"))
        reverse[dst].append(src)
    for key in nodes:
        # A hypothesis may lose its support, which is reported as a gap below.
        if kind(key) in required and kind(key)!="hypothesis":
            need(reverse[key],"graph.json.uses."+key+" "+required[kind(key)]+" gap")
    support=[k for k in reverse[focus] if kind(k)=="run"]
    impact=propagate(edges,focus,graph["changed"]) if support else {}
    direct=set(propagate(edges,focus,"all")) if support else set()
    shared=set()
    for run in support:
        shared.update(propagate(edges,run,"all"))
    shared-=direct|{focus}
    revoked=False
    for e in graph["effects"]:
        need(e["ref"]==nodes[origin],"graph.json.effects ref")
        need(not revoked,"graph.json.effects after withdrawal")
        revoked=e["kind"]=="withdrawn"
    rule=propagate(edges,origin,"all") if revoked else {}
    places=set(graph["locations"])
    need(places<=nodes.keys(),"graph.json.locations missing node")
    for key in places.intersection(rule):
        for path in rule[key]["paths"]:
            need([kind(k) for k in path[:4]]==["ruleset","coding","measurement","run"],
                 "graph.json.uses."+key+" coding/measurement/run gap")
    certainty=resolve(graph["outputs"],graph["input"])
    positions={k:dict(study=nodes[k]["study"],kind=kind(k)) for k in places}
    return dict(positions=positions,review=sorted(impact),unknown=sorted(k for k,v in impact.items() if v["unknown"]),
        unaffected=sorted(direct-set(impact)),shared_basis=sorted(shared),
        paths={k:v["paths"] for k,v in impact.items()},withdraw=sorted(rule),
        places=sorted(places.intersection(rule)),gap=(sorted(places-set(rule)) if revoked else [])+
        ([] if support else ["support run"]),withdraw_paths={k:rule[k]["paths"] for k in places if k in rule},
        sentences=sorted(set(graph["uses"][graph["element"]])&set(impact)),
        parts={k:v["parts"] for k,v in impact.items()},
        certainty={k:"certain" if v["state"]=="needs_review" else "possible" for k,v in impact.items()},
        producer="maybe_stale" if certainty=="possible" else certainty)


@checked("graph.json")
def reading(g,affected):
    original={k:v["state"] for k,v in g["contents"].items() if v["kind"] in ("sentence","talk","figure","table")}
    unrelated=original.keys()-set(affected["withdraw"])
    need(unrelated,"graph.json.reading unrelated content required")
    states={k:original[k] if k in unrelated else "needs_review" for k in original}
    grants={x["study"]:x["allow"] for x in g["grants"]}
    need(len(grants)==len(g["grants"]) and set(grants)==set(g["studies"]),"graph.json.grants studies")
    saved=None
    modes=[]
    for e in sequence(g["reading"],"graph.json.reading"):
        s=e["sentence"]
        need(s in states,"graph.json.reading sentence missing "+s)
        if e["op"]=="decide":
            states[s]={"accept":"accepted","discuss":"conflict"}[e["action"]]
            continue
        need(g["nodes"][s]["study"]["id"]==e["document"],"graph.json.reading document")
        need(states[s]==e["state"],"graph.json.reading state "+s)
        current=(e["document"],s,e["state"])
        if not modes:
            saved=current
        elif e["op"]=="switch":
            need(current[0]!=saved[0],"graph.json.reading switch different study required")
        elif e["op"] in ("dual","single"):
            need(saved==current,"graph.json.reading returned sentence/state")
        modes.append(e["op"])
    need(modes==["dual","single","switch","dual"],"graph.json.reading mode")
    for k in unrelated:
        need(states[k]==original[k],"graph.json.reading unrelated state "+k)
    return dict(forks=sorted(k for k in grants if grants[k] and affected["withdraw"]),states=states,
        unrelated={k:states[k] for k in sorted(unrelated)},
        returned=bookmark(saved[1],modes,states)==saved[1],auto_apply=g["effects"][-1]["kind"]=="approved")


def inputs(rows):
    """Input identity by unique path. The order of the archived list carries no meaning."""
    index={x["path"]:x["sha256"] for x in rows}
    return index if len(index)==len(rows) else None


@checked("graph.json")
def verify_receipt(preview,r):
    # The score is numeric. Retain the byte-level output digest separately for propagation.
    def semantic(tables):
        units=[]
        for row in tables["unit"]:
            if len(row)!=4:
                return dict(tables,unit=None)
            score=decimal(row[-1],"graph.json.plan.receipts.tables.unit.score")
            units.append(row[:-1]+[score.as_integer_ratio()])
        return dict(tables,unit=units)
    expected,actual=semantic(preview["tables"]),semantic(r["tables"])
    if expected["unit"] is None or actual["unit"] is None:
        return "preview_mismatch"
    return reconcile(expected,actual,preview["term"],r["term"],r["n"],
                     inputs(preview["inputs"])==inputs(r["inputs"])!=None)


@checked("graph.json")
def fold(plan):
    """Replay one authorization stream; immutable runs, idempotent seq, causal invalidation."""
    where="graph.json.plan."
    deps,root=plan["deps"],plan["root"]
    need(root in deps and not deps[root],where+"root")
    replay(deps,{})
    receipts={}
    auth=set()
    for i,r in enumerate(plan["receipts"]):
        field=where+"receipts."+str(i)
        k=r["run"]
        need(k not in receipts,field+" contradictory run "+k)
        need(r["authorization"] not in auth,field+" authorization already used")
        auth.add(r["authorization"])
        need(type(r["n"]) is int and r["n"]>0,field+".n integer")
        receipts[k]=r
    need(set(plan["trusted"])<=receipts.keys() and len(plan["trusted"])==len(set(plan["trusted"])),
         where+"trusted receipt reference")
    need(len({x["job"] for x in receipts.values()})==len(receipts),where+"receipts duplicate job")
    bindings={(x["authorization"],x["job"],x["proposal"]) for x in plan["grants"]}
    need(len(bindings)==len(plan["grants"])==len(receipts),where+"grants coverage")
    for k,r in receipts.items():
        need((r["authorization"],r["job"],r["proposal"]) in bindings,where+"grants receipt authorization/job")
    by_auth={x["authorization"]:x for x in plan["grants"]}
    need(len(by_auth)==len(auth),where+"grants authorization unique")
    attempts={}
    origins={}
    event_seq=selected=first=None
    generation=dict.fromkeys(deps,1)
    states=dict.fromkeys(deps,"waiting")
    owner=plan["owner"]
    need(owner in auth,where+"owner authorization")
    superseded=[]
    def register(a,gen,owned=False):
        bound=by_auth[a]["bound"]
        if bound:
            need(bound["step"]==root and bound["rerun"]==by_auth[plan["owner"]]["bound"]["rerun"] and
                 bound["gen"]==gen,where+"grants.bound generation")
        need(not owned or bound is not None,where+"grants.bound owner")
        origins[a]=gen
        attempts[a]=dict(authorization=a,state="owned",run=None)
    register(owner,1,True)
    for e in sequence(plan["events"],where+"events"):
        op=e["op"]
        path=where+"events."+str(e["seq"]-1)+"."
        if op=="failed":
            need(e["authorization"]==owner and not selected and attempts[owner]["state"]=="owned",
                 path+"failed authorization")
            failed=next(k for k,r in receipts.items() if r["authorization"]==owner)
            attempts[owner].update(state="failed",run=failed)
            states=replay(deps,{root:"failed"})
            continue
        if op=="retry":
            a=e["authorization"]
            need(states[root]=="failed" and a in auth and a not in attempts,path+"retry authorization consumed")
            register(a,generation[root]+1,True)
            owner=a
            superseded.append(root+":"+str(generation[root]))
            generation[root]+=1
            states=replay(deps,{})
            continue
        run=e["run"]
        need(run in receipts,path+"unknown run "+run)
        r=receipts[run]
        a=r["authorization"]
        if a not in attempts:
            need(op in ("receipt","replace"),path+"events reselect missing receipt")
            register(a,generation[root])
        attempt=attempts[a]
        need(attempt["state"]!="failed",path+"failed run "+run)
        need(origins[a]==generation[root],path+"original generation "+run)
        if op=="receipt":
            need(attempt["state"]=="owned",path+"consumed authorization")
            attempt.update(run=run,state="consumed")
            if a!=owner or selected or run not in plan["trusted"]:
                continue
            need(states[root]=="waiting",path+"receipt retry required")
            selected=first=run
            event_seq=e["seq"]
            attempt["state"]="selected"
            states[root]="done"
            continue
        need(selected and op in ("replace","reselect"),path+"selection before receipt")
        need(run in plan["trusted"],path+"untrusted run "+run)
        need(op!="reselect" or attempt["run"]==run,path+"events reselect missing receipt")
        prev=receipts[selected]
        need((r["proposal"],r["content_sha256"])==(prev["proposal"],prev["content_sha256"]),
             where+"proposal binding")
        if selected==run:
            continue
        old,new=prev["outputs"],r["outputs"]
        paths="all" if op=="reselect" else [p for p in old.keys()|new.keys() if old.get(p)!=new.get(p)]
        updated=generations(deps,[(root,paths)])[0]
        for k in sorted(updated):
            if updated[k]>1:
                superseded.append(k+":"+str(generation[k]))
                generation[k]+=1
                states[k]="waiting"
        attempts[prev["authorization"]]["state"]="consumed"
        attempt.update(run=run,state="selected")
        selected=run
        event_seq=e["seq"]
    return dict(first=first,selected=selected,event_seq=event_seq,attempts=[attempts[k] for k in sorted(attempts)],
                generations=generation,states=states,superseded=superseded,
                needs_authorization=sorted(k for k,s in states.items() if s=="waiting" and generation[k]>1))


@checked("graph.json")
def stream(graph,name):
    """Distinct events of one stream. A verbatim replay never shifts the switch point."""
    plan=graph["plan"]
    if name=="switch":
        return list(sequence(plan["events"],"graph.json.plan.events"))[:-1]+[graph["switch"]]
    return list(sequence(plan[name],"graph.json.plan.events"))


@checked("graph.json")
def snapshots(graph,name):
    """The folded plan after each distinct event."""
    events=stream(graph,name)
    return [fold(dict(graph["plan"],events=events[:i])) for i in range(1,len(events)+1)]


@checked("graph.json")
def race(case):
    """Each intent owns a separate commit. Only a published revocation changes rights."""
    events=case["events"]
    required=set(case["required"])
    need(required and len(required)==len(case["required"]),"graph.json.races required unique")
    owner=None
    step=None
    committed=set()
    published=set()
    interrupted=set()
    waited=None
    recovered=visible=ready=refused=renamed=looked=False
    initial=checked=None
    reads=0
    recoveries=0
    for e in sequence(events,"graph.json.races"):
        who,op=e["intent"],e["op"]
        msg="graph.json.races."+str(e["seq"])+"."+who+"."+op+" "
        if op=="lock":
            need(not owner,msg+"missing unlock, lock already held")
            # A committed revocation stays pending until its own next lock recovers it.
            need(who=="rights" or "rights" not in committed-published,msg+"rights recover required first")
            if who=="export":
                need(initial is not None,msg+"precheck required")
                need(not ready and not refused,msg+"delivery terminal")
                checked=None
            owner=who
            step="lock"
        elif op=="wait":
            need(not waited and owner=="export" and who=="rights" and who not in committed,msg+"lock")
            waited=msg
        elif op=="precheck":
            need(who=="export" and not owner and initial is None,msg+"precheck")
            initial="rights" not in published
        elif op=="interrupt" and who=="paper":
            need(not owner and who in committed and who not in published,msg+"committed")
            interrupted.add(who)
        elif op=="recover" and who=="paper":
            need(not owner and who in committed,msg+"recover committed paper")
            published.add(who)
            recoveries+=1
        else:
            need(owner==who,msg+"lock required")
            if op=="unlock":
                if who=="rights":
                    need(step in ("publish","recover"),msg+"publish before unlock")
                if who=="paper":
                    need(step=="commit",msg+"commit required")
                if who=="export":
                    need(ready or refused,msg+"READY or refusal")
                if who=="lookup":
                    need(step=="snapshot",msg+"snapshot required")
                owner=None
            elif op=="snapshot":
                need(who=="lookup",msg+"lookup")
                step="snapshot"
                looked=True
                visible="paper" in published and "rights" not in published
            elif op=="commit":
                need(who in ("rights","paper") and who not in committed,msg+"commit")
                need(step=="lock",msg+"lock then commit")
                committed.add(who)
                step="commit"
            elif op=="interrupt":
                need(who in committed and who not in published,msg+"committed")
                need(step=="commit",msg+"recover required after interrupt")
                interrupted.add(who)
                owner=None
            elif op in ("publish","recover"):
                need(who=="rights" and who in committed,msg+"commit required")
                need(op=="recover" or who not in published,msg+"duplicate publish")
                need(step==("lock" if op=="recover" else "commit") or op==step=="recover",msg+"same lock")
                step=op
                need((op=="recover")==("rights" in interrupted),msg+"recover required")
                recovered=op=="recover"
                published.add(who)
            elif op=="recheck":
                need(who=="export" and "paper" in published,msg+"paper recover required")
                need(checked is None,msg+"duplicate recheck")
                checked="rights" not in published
            elif op=="rename":
                need(who=="export" and checked is True and not renamed,msg+"recheck required")
                renamed=True
            elif op=="read":
                need(who=="export" and renamed and not ready,msg+"read before READY")
                reads+=1
            elif op=="ready":
                need(who=="export" and renamed and not ready and checked and reads,msg+"rename/read required")
                ready=True
            elif op=="refuse":
                need(who=="export" and checked is False and not renamed,msg+"recheck deny required")
                refused=True
            else:
                raise ValueError(msg+"unknown operation")
    need(not owner,"graph.json.races unlock required")
    need(not waited or "rights" in published,str(waited)+"must acquire the lock and publish after the holder unlocks")
    complete=published | ({"export"} if ready or refused else set()) | ({"lookup"} if looked else set())
    if waited:
        complete.add("wait")
    need(complete==required,"graph.json.races required intents "+str(sorted(required^complete)))
    need(committed==published and "paper" in published,"graph.json.races recover/publish required")
    need((looked if initial is None else ready or refused),"graph.json.races incomplete delivery")
    return dict(internal="paper" in published,ready=ready,refused=refused,visible=visible,initial=initial,
        waited=waited is not None,interrupted="paper" in interrupted,recovered_rights=recovered,recoveries=recoveries,
        publications=int("paper" in published),readable_before_ready=False)



@checked("graph.json")
def resolve(producers,content):
    need(isinstance(producers,dict) and producers and all(type(v) is str and v for v in producers.values()),
         "graph.json.outputs nonempty bytes")
    need(type(content) is str and content,"graph.json.input nonempty bytes")
    matches=[k for k,v in producers.items() if sha(v.encode())==sha(content.encode())]
    if not matches:
        return "gap"
    return "possible" if len(matches)>1 else "certain"


@checked("graph.json")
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

@checked("graph.json")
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

@checked("graph.json")
def check_pair(changes,old,new):
    """One measurement, two files. Their hashes differ from the version hash."""
    from records import loads
    before,after=loads(old,"old sidecar"),loads(new,"new sidecar")
    if len(changes)!=2 or {x["source"]["file"] for x in changes}!={"csv","sidecar"}:
        return "pair_required"
    for c in changes:
        kind=c["source"]["file"]
        a,b=(before["csv_sha256"],after["csv_sha256"]) if kind=="csv" else (sha(old),sha(new))
        if c["role"]!="input" or c["old_sha256"]!=a or c["sha256"]!=b:
            return "out_of_scope"
        if c["source"]["measurement"]!=after["measurement"]:
            return "pair_required"
    return "ready"
