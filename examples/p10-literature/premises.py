"""Hand-written premises for the synthetic P10 scenes only.

Nested keys are field paths. A list repeats its schema, a tuple has positional
roles, '*' is a keyed collection, '?' marks an optional key. Structural checks
run for every file before any enum, fixed value, reference or relation check.
"""
from contracts import need, nonempty, require_ols


def fields(names, kind=str):
    return dict.fromkeys(names.split(), kind)


def nullable(kind):
    return lambda value: type(None) if value is None else kind


def structure(value, schema, path):
    if isinstance(schema, dict):
        need(type(value) is dict, path+" object required")
        if "*" in schema:
            need(value and all(nonempty(k) for k in value),path+" nonempty map")
            for k,v in value.items():
                structure(v,schema["*"],path+"."+k)
            return
        required = {k for k in schema if not k.endswith("?")}
        extra = value.keys()-{k.rstrip("?") for k in schema}
        need(not extra and required<=value.keys(),
             path+" field set "+str(sorted(extra | (required-value.keys()))))
        for k,v in value.items():
            structure(v,schema[k] if k in schema else schema[k+"?"],path+"."+k)
    elif isinstance(schema,(list,tuple)):
        need(type(value) is list,path+" list required")
        if isinstance(schema,tuple):
            need(len(value)==len(schema),path+" ordered roles "+str(len(schema)))
        for i,v in enumerate(value):
            structure(v,schema[i] if isinstance(schema,tuple) else schema[0],path+"."+str(i))
    elif isinstance(schema,type):
        label = {str:"nonblank string",int:"integer",bool:"boolean",NULL:"null"}.get(schema)
        need(type(value) is schema and (schema is not str or nonempty(value)),path+" required "+label)
    else:
        structure(value,schema(value),path)


NULL = type(None)
LEVEL = fields("id operation element")
FACTOR = dict(node=str,kind=str,levels=[LEVEL])
CONTRAST = dict(id=str,elements=[str],weights={"*":int},failure=str)
SEARCH = {**fields("id library discipline query request lookup"),"reply":nullable(str),
          "lost":bool,"access":[str],"verification?":fields("client_token at state")}
CANDIDATE = dict(fields("claim edge indicator competitor test node expected opposite draft"),
                 theory=nullable(str),time=int)
STORY = dict(
    synthetic=bool,people={"*":dict(role=str,participates=bool)},setter=str,
    starts=dict(question=dict(original=str,question=fields(
        "subject comparison expected_difference time_order missing_evidence",NULL)),
        phenomenon=dict(original=str,scene=NULL,falsifiers=()),literature=dict(sources=[str]),empty={}),
    direction=dict(scene=str,falsifiers=[str],explanations=[str],predictions={"*":[str]},
                   evidence=(),measured=[str],next_test=str,stop_when=str),
    searches=[SEARCH],libraries={"*":[str]},candidates=[CANDIDATE],aliases={"*":str},
    draft=dict(id=str,by=str,model=str,n=nullable(int),factors=[FACTOR],planned_contrasts=[CONTRAST],
               order_conditions=[[str]],rule=fields("text on_missing discriminant order_evidence"),
               columns=[str],edges=[str]),
    display_n=int,submissions=[{"by":str,"basis?":[str],"patch":{
        "n?":int,"discriminant?":str,"order_evidence?":str}}],
    draft_edits=(dict(FACTOR,planned_contrasts=[CONTRAST]),dict(remove_group=str)),
    runs={"*":nullable(str)},views={"*":fields("surface run object")},
    events=fields("tree coefficient before late gap",[lambda x:str if type(x) is str else fields("run edge")]),
    preview=dict(model=str,element=str,before=[str],added=[str]))

LITERATURE = dict(
    synthetic=bool,sources={"*":fields("path sha256 edition data_id")},links=[(str,str,str)],
    quotes={"*":dict(source=str,page=int,paragraph=int,quote=str,span=(int,int),
                     corrected=nullable(dict(text=str)))},
    cell=dict(fields("table row col",int),**fields("row_header col_header text")),
    stat=dict(fields("kind value unit passage"),interval=(str,str),value_span=(int,int),interval_span=(int,int)),
    claims={"*":dict(support=[str],background=[str],relation=str)},uses={"*":[str]},
    corrections=(fields("source by_diff reason"),dict(fields("source reason status passage_sha256"),passages=[str])),
    reviews=[dict(settles=[int],keep=[str])],
    interview=dict(fields("refutes form inference_scope"),statistics=()))

OPS = {
    "fork_order":dict(edge=str,mediators=(str,str),keep_direct=bool,branch=str),
    "insert_mediator":dict(edge=str,node=str,keep_direct=bool),
    "add_moderation":fields("node edge"),"remove_moderation":dict(moderation=str),
    "add_joint":dict(moderations=[str]),
    "to_mediator":{"node":str,"moderation":str,"from":str,"to":str,"keep_direct":bool},
    "to_moderator":fields("node in_edge out_edge target"),
    "reverse_edge":dict(edge=str),"add_edge":dict(edge=str),"set_time":dict(node=str,time=int),
    "redefine":fields("element column"),"add_control":dict(node=str,outcomes=[str],reason=str),
    "remove_control":dict(node=str)}


def variant(obj, choices):
    kind = obj.get("kind") if type(obj) is dict else None
    return dict(choices.get(kind,{}) if type(kind) is str else {},kind=str)


GRAPH = dict(
    synthetic=bool,time=fields("speed resp warmth ability intent urgency trust inside outside blank scale",nullable(int)),
    items=fields("warmth copy ability linear"),initial=[str],focal=str,
    steps=[dict(id=str,parent=str,op=lambda v:variant(v,OPS))],order=str,mapping=fields("full reduced missing"),
    measurements={"*":fields("source column table file_sha256")},
    dictionary=fields("blank scale",dict(definition=nullable(str),measure=nullable(str))),
    layout=[lambda v:dict(undo=bool) if type(v) is dict and "undo" in v else dict(node=str,x=int,y=int)])

MODEL = dict(
    schema=str,output=str,stage=dict(step=int,stage=int),
    base=dict(fields("outcome sample engine products"),terms=[str],fixed_effects=[str],weights=nullable(str),
              inference=dict(se_type=str,cluster=nullable(str))),
    flags={"--spec":fields("full reduced missing",dict(terms=[str]))},
    engines=dict(python=dict(probe=str,argv=[str],version=str,files=[str])),
    products=dict(table=str,key=str,lists=dict(original=dict(column=str),reselect=dict(rank_by=str,top=int))),
    variables={"*":fields("source column")},samples=dict(original=dict(require=())))
AUDIT = dict(schema=str,time=dict(column=str,format=str,range=(str,str)),
             candidates=fields("table key entity time"),sources=[dict(id=str,table=str,key=[str])],
             frame=fields("file key"))
LEVERS = dict(schema=str,study=str,step=str,stage=int,gap_exit=int,preview=dict(append=[str],outputs=[str]),
              levers=[dict(fields("id kind flag default"),values=fields("full reduced missing",dict(argv=[str])))])
TARGET = fields("term label")
LINEAGE = dict(
    schema=str,synthetic=bool,study=fields("id question"),branch=dict(fields("id label purpose"),parent=NULL),
    coefficient=TARGET,rules=dict(all=fields("label dedupe weights missing threshold restore")),
    levels=dict(sample=fields("file key"),unit=dict(file=str,key=str,columns={"*":str}),
                **fields("record membership",dict(file=str,key=str,unit=str,columns={"*":str}))),
    theory=dict(nodes=[fields("id label kind")],edges=[fields("id from to kind term")]),
    flow=dict(nodes=[lambda v:variant(v,{"input":fields("id label file key"),
                                          "estimate":dict(id=str,label=str,terms=[str])})],
              edges=[fields("id from to")]),binds=[fields("theory flow relation")])
SPEC = fields("sample model parameters")
COMMAND = dict(workdir=str,pipeline=[[str]])
MANIFEST = dict(
    schema=str,synthetic=bool,study=str,confirmation=fields("by digest"),target=TARGET,spec=SPEC,
    files=[{"path":str,"role":str,"sha256":str,"rows?":dict(format=str)}],
    env_probes=[dict(name=str,argv=[str],timeout_seconds=int)],
    steps=[dict(COMMAND,name=str,role=str,stdout=str,timeout_seconds=int,outputs=[str])],
    extract=dict(block=dict(file=str,start=str,start_occurrence=int,end=str,require=[str]),
                 estimate=fields("occurrence term_field estimate_field se_field",int),
                 n=dict(line=str,occurrence=int,field=int),fit=(),sample=dict(file=str,key_cols=[str])),
    tolerance=fields("estimate_abs se_abs block_abs"),
    reference=dict(kind=str,files={"*":str},sample_file=str,spec=SPEC,commands={"*":COMMAND},
                   file_sha256={"*":str},env={"*":str},values=NULL,image=NULL))


# Each row identifies a display action, its place relative to the decision,
# formula availability, need for coverage, and the two independent verdicts.
EXPOSURES = {
    "tree":        ("tree",        True,  True,  True,  "after",   "after"),
    "coefficient": ("coefficient", True,  True,  True,  "after",   "after"),
    "before":      ("tree",        False, True,  True,  "before",  "before"),
    "late":        ("tree",        True,  False, True,  "unknown", "after"),
    "gap":         ("tree",        False, True,  False, "unknown", "unknown"),
}


def exposures(story):
    for name,(surface,prior,formula,covered,_,_) in EXPOSURES.items():
        path = "story.json events."+name
        actions = story["events"][name]
        need(actions.count("coverage_started")==int(covered) and
             (not covered or actions[0]=="coverage_started"),path+" coverage_started")
        need(actions.count("set")==1,path+" set once")
        shown = [(i,story["views"].get(a)) for i,a in enumerate(actions)
                 if type(a) is str and a not in ("coverage_started","set")]
        need(len(shown)==1 and shown[0][1],path+" displayed view")
        order,view = shown[0]
        need(view["surface"]==surface and (order<actions.index("set"))==prior,path+" surface/order")
        run = view["run"]
        need(run in story["runs"] and (story["runs"][run] is not None)==formula,path+" run formula")
        links = [(i,a) for i,a in enumerate(actions) if type(a) is dict]
        need(len(links)==int(covered) and all(i>max(order,actions.index("set")) and link["run"]==run
             and link["edge"] in story["draft"]["edges"] for i,link in links),path+" link run/edge")


def verdicts(result):
    for name,(*_,initial,final) in EXPOSURES.items():
        need((result["initial_timing"][name],result["timing"][name])==(initial,final),
             "story.json events."+name+" exposure verdict")


def design(story):
    draft = story["draft"]
    speeds = [f for f in draft["factors"] if f["node"]=="speed"]
    need(len(speeds)==1,"story.json draft.factors one speed")
    for factor,wanted in ((speeds[0],{"slow":"隔日回信","fast":"立刻回信"}),
                          (story["draft_edits"][0],{"low":"一個月後到職","high":"翌日到職"})):
        levels = factor["levels"]
        need(len(levels)==len(wanted) and {v["id"]:v["operation"] for v in levels}==wanted,
             "story.json "+factor["node"]+" levels.operation must match level ids")
    tests = draft["planned_contrasts"]
    path = "story.json draft.planned_contrasts"
    need(len(tests)==1 and tests[0]["elements"]==["speed-resp"],path+" contrast element speed-resp")
    need(tests[0]["weights"]=={"slow":-1,"fast":1},path+" weights fast minus slow")


def contrasts(rows):
    path = "story.json draft_edits.0.planned_contrasts"
    tests = {c["id"]:c for c in rows}
    need(len(rows)==len(tests) and set(tests)=={"low","high","interaction"},path+" low/high/interaction")
    for level in ("low","high"):
        test = tests[level]
        need(test["elements"]==["speed-resp"],path+"."+level+" contrast element speed-resp")
        need(test["weights"]=={"fast-"+level:1,"slow-"+level:-1},path+"."+level+" weights fast minus slow")
    joint = tests["interaction"]
    need(joint["elements"]==["w-urgency"],path+".interaction contrast element w-urgency")
    high, low = tests["high"]["weights"], tests["low"]["weights"]
    delta = {cell:high.get(cell,0)-low.get(cell,0) for cell in high.keys() | low.keys()}
    need(joint["weights"] in (delta,{k:-v for k,v in delta.items()}),path+".interaction weights difference")


# The survey explicitly limits the entire source to associations.
PASSAGES = {
    ("s2",1,2):"other", ("s2",1,3):"other", ("s2",1,4):"other",
    ("s5",1,1):"association", ("s5",1,2):"association",
}


def support_types(lit):
    kinds = {}
    for name,claim in lit["claims"].items():
        path = "literature.json claims."+name+".support"
        for key in claim["support"]:
            q = lit["quotes"][key]
            location = q["source"],q["page"],q["paragraph"]
            need(location in PASSAGES,path+" "+key+" unknown evidence "+str(location))
            kinds[key] = PASSAGES[location]
        if all(kinds[k]=="association" for k in claim["support"]):
            need(claim["relation"]=="association",path+" "+str(claim["support"])+" association only")
    return kinds


def candidates(story, claims):
    rows = story["candidates"]
    base = rows[0] if rows else {}
    need(len(rows)==5,"story.json candidates five controls")
    aliases = story["aliases"]
    for i,field in enumerate(("claim","node","expected","theory"),1):
        path = f"story.json candidates.{i}.{field}"
        row = rows[i]
        diff = {k for k in base if base[k]!=row[k]}
        need(diff=={field},path+" association/alias/direction/missing control, changed "+str(sorted(diff)))
    need(claims[base["claim"]]["relation"]!="association" and claims[rows[1]["claim"]]["relation"]=="association",
         "story.json candidates.1.claim association only")
    node,alias = base["node"],rows[2]["node"]
    need(aliases.get(alias,alias)==aliases.get(node,node),"story.json candidates.2.node alias")
    need({base["expected"],rows[3]["expected"]}=={"+","-"},"story.json candidates.3.expected opposite")
    need(rows[4]["theory"] is None,"story.json candidates.4.theory missing")


def unique(values):
    return bool(values) and len(values)==len(set(values))


def distinct(values):
    # Applies to lists of objects or tuples, not to event sequences.
    return bool(values) and all(item not in values[:i] for i,item in enumerate(values))


def unique_ids(rows):
    return unique([row["id"] for row in rows])


# Path -> fixed value, enum (set), @reference or relation. Each copy has its
# own file identity and spec, even when it uses the same field definitions.
STORY_RULES = {
    "synthetic":True,"setter":"@people","draft.by":"@people","submissions.*.by":"@people",
    "starts.literature.sources":unique,"libraries.*":unique,"direction.measured":unique,
    "starts.literature.sources.*":"@source","people.*.role":{"researcher","assistant"},
    "candidates.*.claim":"@claim","candidates.*.edge":"@candidate edge",
    "aliases.*":"@node","views.*.run":"@run","draft.model":"@spec",
    "searches.*.verification.client_token":"@lookup request",
    "draft.order_conditions.*":lambda row:len(row)==2 and unique(row),
    "draft_edits.0.kind":"manipulated","draft_edits.0.node":"urgency",
    "draft_edits.0.levels.*.element":"@node","draft.columns":unique,"draft.edges":unique,
    "draft.factors.*.node":"@node","draft.factors.*.kind":{"measured","manipulated"},
    "draft.planned_contrasts.*.elements":unique, "draft.order_conditions.*.*":"@node",
}
LITERATURE_RULES = {
    "synthetic":True,"quotes.*.source":"@source","stat.passage":"@passage",
    "links":distinct,"uses.*":unique,"claims.*.background":lambda items:not items or unique(items),
    "claims.*.support":unique,"claims.*.support.*":"@passage","claims.*.background.*":"@passage",
    "corrections.*.source":"@source","corrections.0.by_diff":"@source",
    "corrections.1.passages.*":"@passage","reviews.*.keep":unique,"reviews.*.keep.*":"@passage",
    "sources.*.edition":{"published","preprint","other","correction"},
}
GRAPH_RULES = {
    "synthetic":True,"initial":unique,"steps.*.op.kind":set(OPS),"steps.*.op.node":"@node",
    "steps.*.op.moderations":lambda ids:len(ids)==2 and unique(ids),"steps.*.op.outcomes":unique,"steps.*.op.mediators":unique,
    "steps.*.op.outcomes.*":"@node","steps.*.op.mediators.*":"@node",
    "mapping.*":"@step","focal":"@node","order":"fixed",
}
MODEL_RULES = {"variables.*.source":"@measurement source","flags.--spec.*.terms":unique,
               "base.terms":unique,"base.engine":"python"}
AUDIT_RULES = {"sources.*.key":unique,"time.format":"YYYY-MM"}
LEVER_RULES = {"preview.outputs":unique,"levers.*.default":"@spec","levers.*.flag":"--spec"}


def fit_flow(decl, name):
    nodes = decl["flow"]["nodes"]
    need(len(nodes)==2 and {n["id"] for n in nodes if n["kind"]=="estimate"}=={"fit"},
         name+" flow.nodes requires one input and one estimate fit")
    need(len(decl["flow"]["edges"])==1,name+" flow.edges requires one input edge")
    need(all(b["flow"]=="fit" for b in decl["binds"]),name+" binds.flow must target fit")


def lineage_rules():
    return {"rules.all.label":"單次回信","rules.all.dedupe":"保留全部","rules.all.missing":"完整個案",
            "rules.all.threshold":"無","rules.all.restore":"無","rules.all.weights":"等權",
            "synthetic":True,"binds":distinct,"flow.edges":unique_ids,"theory.nodes.*.id":"@node",
            "theory.edges.*.from":"@node","theory.edges.*.kind":{"moderation","mediation","effect"},
            "binds.*.relation":"estimated_by","flow.nodes.*.kind":{"input","estimate"}}


def manifest_rules(spec):
    return {"synthetic":True,"steps.*.outputs":unique,"steps.*.pipeline.*.3":spec,
            "extract.sample.key_cols":unique,"files.*.role":{"script","input","support"}}


TABLES = {
    "story":(STORY,STORY_RULES),"literature":(LITERATURE,LITERATURE_RULES),
    "graph":(GRAPH,GRAPH_RULES),"model":(MODEL,MODEL_RULES),"audit":(AUDIT,AUDIT_RULES),
    "levers":(LEVERS,LEVER_RULES),
    "t05.lineage":(LINEAGE,lineage_rules()),"reduced.lineage":(LINEAGE,lineage_rules()),
    "missing.lineage":(LINEAGE,lineage_rules()),
    "full.manifest":(MANIFEST,manifest_rules("full")),
    "reduced.manifest":(MANIFEST,manifest_rules("reduced")),
    "missing.manifest":(MANIFEST,manifest_rules("missing")),
}


def select(value, parts, path):
    if not parts:
        yield path,value
        return
    key = parts[0]
    if key=="*":
        children = enumerate(value) if type(value) is list else value.items()
    elif type(value) is list:
        need(len(value)>int(key),path+"."+key+" required position")
        children = [(key,value[int(key)])]
    elif key not in value:
        return  # Optional fields only. Structure has already checked required keys.
    else:
        children = [(key,value[key])]
    for part,child in children:
        yield from select(child,parts[1:],path+"."+str(part))


def validate(data):
    for name,(schema,_) in TABLES.items():
        structure(data.get(name),schema,name+".json")
    story,lit,graph = data["story"],data["literature"],data["graph"]
    refs = {"source":lit["sources"],"claim":lit["claims"],"passage":lit["quotes"],
            "node":graph["time"],"people":story["people"],"run":story["runs"],
            "lookup request":{q["id"] for q in story["searches"]},
            "step":{step["id"] for step in graph["steps"]},
            "spec":data["model"]["flags"]["--spec"],
            "candidate edge":{e["id"] for e in data["t05.lineage"]["theory"]["edges"]},
            "measurement source":{a["id"] for a in data["audit"]["sources"]}}
    for name,(_,rules) in TABLES.items():
        for pattern,rule in rules.items():
            for path,value in select(data[name],pattern.split("."),name+".json"):
                if callable(rule):
                    need(rule(value),path+" nonempty unique set or order")
                elif isinstance(rule,set):
                    need(value in rule,path+" allowed "+str(sorted(rule)))
                elif isinstance(rule,str) and rule.startswith("@"):
                    need(value in refs[rule[1:]],path+" unresolved "+rule[1:])
                else:
                    detail = " (membership.weight=1, model.weights=null)" if pattern=="rules.all.weights" else ""
                    need(value==rule,path+" required "+str(rule)+detail)
    require_ols(data["model"]["base"])
    contrasts(story["draft_edits"][0]["planned_contrasts"])
    design(story)
    exposures(story)
