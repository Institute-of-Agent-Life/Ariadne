"""Independent replay of the synthetic graph operations and sample audit."""
from collections import defaultdict
from copy import deepcopy
from functools import lru_cache
import math
import unicodedata


from contracts import need as require


def independent(a, b, items_a, items_b):
    keys = sorted(a.keys() & b.keys())
    if len(keys)<10 or not items_a or not items_b:
        return "unknown"
    x, y = [[float(col[k]) for k in keys] for col in (a,b)]
    def normalize(items):
        return {"".join(unicodedata.normalize("NFKC",s).casefold().split()) for s in items}
    if x==y or normalize(items_a) & normalize(items_b):
        return "no"
    x,y = [[v-sum(col)/len(col) for v in col] for col in (x,y)]
    denom = math.sqrt(sum(v*v for v in x)*sum(v*v for v in y))
    if not denom:
        return "unknown"
    r = sum(u*v for u,v in zip(x,y))/denom
    return "no" if abs(abs(r)-1)<=1e-12 else "yes"


@lru_cache(maxsize=128)
def rank_ok(columns):
    # No fixed effects in this fixture. Partial out the intercept before pivoted QR.
    work = [[x-mean for x in c] for c in columns for mean in [sum(c)/len(c)]]
    def norm(c):
        return math.sqrt(math.fsum(v*v for v in c))
    scale = max(map(norm,work))
    while work:
        c = work.pop(max(range(len(work)), key=lambda i:norm(work[i])))
        length = norm(c)
        if length <= 1e-10*scale:
            return False
        q = [x/length for x in c]
        for j,v in enumerate(work):
            coef = math.fsum(x*y for x,y in zip(q,v))
            work[j] = [x-coef*y for x,y in zip(v,q)]
    return True


def apply(parent, op):
    state = deepcopy(parent)
    edges, mods = state["edges"],state["mods"]
    kind = op["kind"]
    node = op.get("node")
    require(node is None or node in state["time"],kind+" node")
    if "moderation" in op:
        require(op["moderation"] in mods,kind+" moderation")
    def add(a,b):
        require(a in state["time"] and b in state["time"] and a!=b and (a,b) not in edges, "edge")
        edges.add((a,b))
    if kind in ("fork_order","insert_mediator","to_mediator"):
        if kind=="to_mediator":
            a,b = op["from"],op["to"]
            require(mods.pop(op["moderation"])==(node,a+"-"+b), "to_mediator")
        else:
            a,b = op["edge"].split("-")
        require((a,b) in edges,"insert edge")
        require(type(op["keep_direct"]) is bool,"keep_direct boolean")
        if not op["keep_direct"]:
            edges.remove((a,b))
        if kind=="fork_order":
            require(len(op["mediators"])==2 and op["branch"] in ("parallel","serial_a","serial_b"),
                    "fork_order mediators/branch")
            m,n = op["mediators"]
            paths = {"parallel":[[m],[n]], "serial_a":[[m,n]], "serial_b":[[n,m]]}[op["branch"]]
        else:
            paths = [[node]]
        for path in paths:
            for x,y in zip([a]+path,path+[b]):
                add(x,y)
    elif kind=="add_edge":
        add(*op["edge"].split("-"))
    elif kind=="reverse_edge":
        a,b = op["edge"].split("-")
        require((a,b) in edges,"reverse_edge target")
        edges.remove((a,b))
        add(b,a)
    elif kind in ("add_moderation","to_moderator"):
        if kind=="to_moderator":
            i,j = op["in_edge"].split("-")
            k,l = op["out_edge"].split("-")
            require(j==k==node and (i,j) in edges and (k,l) in edges,"mediator endpoints")
            edges.remove((i,j))
            edges.remove((k,l))
        target = op.get("edge") or op["target"]
        require(tuple(target.split("-")) in edges, "moderation target")
        mods["w-"+node] = (node,target)
    elif kind=="remove_moderation":
        del mods[op["moderation"]]
    elif kind=="add_joint":
        members = op["moderations"]
        require(len(set(members))>=2 and set(members)<=mods.keys() and len({mods[k][1] for k in members})==1,"joint members")
        state["joint"] = members
    elif kind=="add_control":
        require(op["reason"] and op["outcomes"] and set(op["outcomes"])<=state["time"].keys(), "control")
        state["controls"][node] = op["outcomes"]
    elif kind=="remove_control":
        require(node in state["controls"],"remove_control node")
        del state["controls"][node]
    elif kind=="redefine":
        require(op["element"] in state["time"],"redefine element")
        state["columns"][op["element"]] = op["column"]
    elif kind=="set_time":
        require(type(op["time"]) is int, "integer time")
        state["time"][node] = op["time"]
    else:
        require(False,"operation "+kind)
    for key,(m,edge) in list(mods.items()):
        if tuple(edge.split("-")) not in edges:
            state["pending"][key] = dict(id=key,moderator=m,status="pending",was=edge,target=None)
            del mods[key]
    return state


def term(s):
    return ":".join(sorted(s.split(":")))


def columns_for(terms):
    return {f for t in terms for f in t.split(":")}


def equations(state, rows, variables):
    eq = defaultdict(set)
    names = state["columns"]
    time = state["time"]
    blocked, retime = set(), set()
    children = defaultdict(set)
    for a,b in state["edges"]:
        children[a].add(b)
        x = names.get(a,a)
        if x not in variables:
            require(a in state["dictionary"],"unknown measurement column "+x)
            item = state["dictionary"][a]
            if not item["definition"]:
                blocked.add("no_definition")
            if not item["measure"]:
                blocked.add("no_measure")
            elif item["measure"]!="column":
                blocked.add("not_a_column")
        eq[b].add(x)
        if time[a] is not None and time[b] is not None:
            if time[a]>time[b]:
                blocked.add("time_reversed")
            elif time[a]==time[b]:
                retime.add(b)
    for start in time:
        visited, todo = set(), list(children[start])
        while todo:
            k = todo.pop()
            if k==start:
                blocked.add("cycle")
                break
            visited.add(k)
            todo.extend(children[k]-visited)
    for m,edge in state["mods"].values():
        a,b = edge.split("-")
        eq[b].update([m,term(a+":"+m)])
    if state["joint"]:
        (m,edge),(n,_) = [state["mods"][k] for k in state["joint"]]
        a,b = edge.split("-")
        eq[b].update([term(m+":"+n),term(a+":"+m+":"+n)])
    for c,targets in state["controls"].items():
        for y in targets:
            eq[y].add(c)
    samples = {}
    for y,terms in eq.items():
        required = columns_for(terms)|{names.get(y,y)}
        valid = {k:r for k,r in rows.items() if all(r.get(f) not in (None,"") for f in required)}
        samples[y] = set(valid)
        if valid and not rank_ok(tuple(tuple(math.prod(float(r[f]) for f in t.split(":"))
                                          for r in valid.values()) for t in sorted(terms))):
            blocked.add("collinear")
    return {k:sorted(v) for k,v in eq.items()}, sorted(blocked), sorted(retime), samples


def proposal(terms, target, blocked, model, lever, old):
    if blocked:
        return "not_executable", []
    if target not in terms:
        return "target_removed", []
    options = []
    for value,argv in lever["values"].items():
        spec = model["flags"][lever["flag"]][value]
        require(argv==dict(argv=[value]) and set(spec)=={"terms"},"lever "+value)
        if {term(t) for t in spec["terms"]}==set(terms):
            options.append(value)
    if old in options:
        return "no_change", []
    return ("ready" if options else "spec_gap"),sorted(options)


def projection(state, nodes):
    """Project active T05 paths and moderators, retaining isolated constructs."""
    paths, mods = state["edges"], state["mods"]
    mids = {a for a,b in paths} & {b for a,b in paths}
    moderators = {node for node,target in mods.values()}
    roles = {node:("moderator" if node in moderators else "mediator" if node in mids
                   else "construct") for node in nodes}
    columns = state["columns"]
    edges = {a+"-"+b:(a,b,"mediation" if a in mids or b in mids else "effect",columns.get(a,a))
             for a,b in paths}
    for key,(node,target) in mods.items():
        require(target in edges,"graph.json moderation target "+key)
        edges[key] = (node,target,"moderation",edges[target][3]+":"+columns.get(node,node))
    return roles,edges


def verify_projections(states, mapping, runs):
    full = states[mapping["full"]]
    nodes = {x for pair in full["edges"] for x in pair} | {m for m,_ in full["mods"].values()}
    _, complete = projection(full,nodes)
    require("w-trust" in complete,"graph.json mapping.full w-trust")
    for spec,key in mapping.items():
        path = ("t05" if spec=="full" else spec)+".lineage.json theory"
        roles,edges = projection(states[key],nodes)
        expected = {k:v for k,v in complete.items() if not (spec=="reduced" and k=="w-trust")}
        require(edges==expected,"graph.json mapping."+spec+" full graph difference")
        theory = runs[spec][1]
        require({n["id"]:n["kind"] for n in theory["nodes"]}==roles,path+".nodes role/id")
        actual = {e["id"]:(e["from"],e["to"],e["kind"],e["term"]) for e in theory["edges"]}
        require(actual.keys()==edges.keys(),path+".edges ids")
        for edge,wanted in edges.items():
            require(actual[edge]==wanted,path+".edges."+edge+" match from/to/kind/term")


def match(state, terms, theory, model, report, measures):
    y = model["base"]["outcome"]
    mids = {a for a,b in state["edges"]} & {b for a,b in state["edges"]}
    wanted = {(a,b,"mediation" if a in mids or b in mids else "effect")
              for a,b in state["edges"] if b==y}
    wanted.update((m,edge,"moderation") for m,edge in state["mods"].values() if edge.endswith("-"+y))
    wanted.update((c,y,"control") for c,targets in state["controls"].items() if y in targets)
    incoming = {e["id"]:e["from"]+"-"+e["to"] for e in theory["edges"] if e["to"]==y}
    got = {(e["from"],incoming.get(e["to"],e["to"]),e["kind"]) for e in theory["edges"]
           if e["to"]==y or e["to"] in incoming}
    formula = report["formula"] if report else {}
    actual = {term(t) for t in formula.get("terms",[])}
    missing, extra = set(terms)-actual, actual-set(terms)
    factors = [model["variables"].get(k,{}) for k in columns_for(terms)]
    file_same = all(measures.get(f,False) for f in columns_for(terms)|{y})
    if not file_same or wanted!=got or formula.get("outcome",y)!=y:
        verdict = "mismatch"
    elif not report or any("source" not in f for f in factors):
        verdict = "unverifiable"
    elif missing or extra or formula["fixed_effects"]!=model["base"]["fixed_effects"]:
        verdict = "partial"
    else:
        verdict = "match"
    return dict(state=verdict, missing=sorted(missing), extra=sorted(extra))


def replay(graph, model, lever, rows, shuffled, runs):
    items = graph["items"]
    require(items["warmth"]==items["copy"] and len(set(items.values()))==3,"copy item identity")
    independent_pairs = {}
    x = {k:r["warmth"] for k,r in rows.items()}
    for name in ("copy","shuffled","linear","ability"):
        col = "copy" if name=="shuffled" else name
        source = shuffled if name=="shuffled" else rows
        y = {k:source[k][col] for k in rows}
        independent_pairs[name] = independent(x,y,[items["warmth"]],[items[col]])
        if col=="copy":
            require(x==y, name+" keyed values")
    require(list(shuffled)!=list(rows) and set(shuffled)==set(rows),"shuffled order")
    time = graph["time"]
    require(all(t is None or type(t) is int for t in time.values()),"integer time")
    require(all(time[k] is not None and time[k]<time["speed"] for k in ("inside","outside")),
            "control timing")
    require(time["urgency"]<=time["speed"],"moderator timing")
    base = dict(edges={tuple(e.split("-")) for e in graph["initial"]},mods={},controls={},joint=[],
                columns={},time=time,pending={},dictionary=graph["dictionary"])
    require(all(len(e)==2 and set(e)<=time.keys() for e in base["edges"]),"initial edge")
    require(all(v["measure"] in (None,"scale","column","coding","manipulation")
                for v in graph["dictionary"].values()),"dictionary measure kind")
    states, output, members, ids = {}, {}, {}, {}
    y = graph["focal"]
    require(y==model["base"]["outcome"], "equation")
    for step in [dict(id="base",parent=None)] + graph["steps"]:
        k,p = step["id"],step["parent"]
        require(k not in states and (p is None or p in states), "parent "+k)
        state = base if p is None else apply(states[p],step["op"])
        states[k] = state
        edges,mods,controls = state["edges"],state["mods"],state["controls"]
        ids[k] = {"-".join(e) for e in edges}|set(mods)|set(state["pending"])|{"ctl-"+c for c in controls}
        if state["joint"]:
            ids[k].add("joint")
        prev = ids.get(p,set())
        eq,blocked,retime,samples = equations(state,rows,model["variables"])
        members[k] = samples.get(y,set())
        old = members.get(p,members[k])
        status,options = proposal(eq.get(y,[]), runs[lever["default"]][0], blocked, model, lever,
                                  lever["default"])
        roles = dict(mediator=sorted({a for a,b in edges}&{b for a,b in edges}),
                     moderator=sorted(m for m,e in mods.values()),control=sorted(controls))
        gap = None
        if status=="spec_gap":
            original = set(map(term,model["base"]["terms"]))
            gap = dict(missing_terms=sorted(set(eq[y])-original),extra_terms=sorted(original-set(eq[y])))
        output[k] = dict(gap=gap,roles=roles,equations=eq,blocked=blocked,retime=retime,proposal=status,
                         pending=[state["pending"][i] for i in sorted(state["pending"])],
                         unresolved={i:m["status"] for i,m in state["pending"].items()},options=options,
                         added=sorted(ids[k]-prev),removed=sorted(prev-ids[k]),before=len(old),
                         after=len(members[k]),excluded=sorted(old-members[k]),readmitted=sorted(members[k]-old))
    require({"uncontrol","inside","outside","drop_target","joint","linear"}<=output.keys(),"graph steps")
    verify_projections(states,graph["mapping"],runs)
    matches = {}
    for spec,(_,theory,report,measures) in runs.items():
        k = graph["mapping"][spec]
        require(k in states and y in output[k]["equations"],"mapping "+spec)
        matches[spec] = match(states[k],output[k]["equations"][y],theory,model,report,measures)
        if spec in ("full","reduced"):
            require(matches[spec]["state"]=="match",spec+" match")
    require(output["uncontrol"]["readmitted"]==output["inside"]["excluded"] and
            len(output["uncontrol"]["readmitted"])==1 and not output["outside"]["excluded"], "readmitted")
    require(output["drop_target"]["proposal"]=="target_removed" and output["joint"]["proposal"]=="spec_gap",
            "target_removed/spec_gap")
    require(matches["missing"]["state"]=="partial" and matches["missing"]["missing"]==["trust"]
            and not matches["missing"]["extra"] and
            set(runs["missing"][2]["formula"]["terms"])=={"speed","urgency","speed:urgency","speed:trust"},
            "match missing must omit only trust")
    require("collinear" in output["linear"]["blocked"],"linear dependence")
    require(graph["order"]=="fixed","fixed order")
    layouts = []
    for move in graph["layout"]:
        if "undo" in move:
            require(move["undo"] is True and layouts,"layout undo")
            layouts.pop()
        else:
            require(move["node"] in time and type(move["x"]) is type(move["y"]) is int,"layout")
            layouts.append(move)
    require(layouts,"layout history")
    return dict(layout=dict(current=layouts[-1],runs=[]),models=output,match=matches,independent=independent_pairs)
