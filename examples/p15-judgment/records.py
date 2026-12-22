"""Wire records for synthetic scenarios. All hashes cover the canonical object."""
import json
from common import need, encode, digest


class Versions:
    def __init__(self):
        self.objects = {}

    @staticmethod
    def key(ref):
        fields = ("study", "kind", "id", "version")
        need(type(ref) is dict and set(ref) == {*fields, "sha256"}, "Ref", "fields")
        for name in fields[:3]:
            need(type(ref[name]) is str and ref[name], "Ref."+name, "nonempty string")
        need(type(ref["version"]) is int and ref["version"] >= 0, "Ref.version", "integer")
        return tuple(ref[k] for k in fields)

    def put(self, study, kind, ident, version, value):
        ref = dict(study=study, kind=kind, id=ident, version=version, sha256=digest(value))
        key = self.key(ref)
        need(key not in self.objects, ident, "duplicate version")
        self.objects[key] = json.loads(encode(value))
        return ref

    def get(self, ref, kind=None):
        key = self.key(ref)
        need(key in self.objects, str(key), "missing version")
        need(kind is None or kind == key[1], str(key), "wrong kind")
        value = self.objects[key]
        need(digest(value) == ref["sha256"], str(key), "sha256 mismatch")
        return json.loads(encode(value))


def events(rows, allowed, field):
    for i, event in enumerate(rows, 1):
        path = field+"."+str(i-1)
        need(type(event) is dict and type(event.get("seq")) is int and event["seq"] == i,
             path+".seq", "append order")
        op = event.get("op")
        need(isinstance(op, str) and op in allowed, path+".op", "unknown operation")
        need(event.get("actor") in allowed[op], path+".actor", "ineligible principal")
        yield event


def execution(study, stage, condition, rep, seat, attempt=1, discussion=None):
    identity = dict(panel_study=study, round=stage, condition=condition,
                    rep=rep, seat=seat, attempt=attempt, discussion=discussion)
    for key in ("rep", "attempt"):
        need(type(identity[key]) is int and identity[key] > 0, key, "positive execution index")
    for key in ("panel_study","round","condition","seat"):
        need(isinstance(identity[key],str) and identity[key], key, "execution identity")
    return identity


def decide(actor, operation=None, transition=None):
    if actor is None:
        return "actor_missing"
    if actor == "simulation":
        return "simulation_cannot_decide"
    if actor != "researcher":
        return "researcher_required"
    if operation=="habit decide" and transition in (("kept","undecided"),("undecided","kept")):
        return "ok"
    return "preview_requires_desktop" if operation in (
        "habit scope", "habit edit", "habit revoke", "habit decide") else "ok"


def exact(fraction):
    if fraction is None:
        return None
    return fraction.numerator if fraction.denominator == 1 else str(fraction)


def amounts(values, path, least=0):
    need(all(type(x) is int and x >= least for x in values), path, "integer of at least "+str(least))


def aligned(d, *keys):
    size = len(d[keys[0]])
    for key in keys:
        need(size and len(d[key]) == size, key, "aligned with "+keys[0])


def width(rows, n, path):
    for i, row in enumerate(rows):
        need(isinstance(row, list) and len(row) == n, f"{path}.{i}", f"expected {n} columns")


def unique(items, path):
    need(items and len({encode(x) for x in items}) == len(items), path, "unique and nonempty")


def fold_questions(log, registry, questions, versions):
    """Consume append-only records. Files without a seal event cannot unlock answers."""
    all_pairs = {(encode(v),encode(q)) for v in versions for q in questions}
    need(all_pairs, "sets", "no participants")
    states = {encode(q):"pending" for q in questions}
    covered, opened, late = set(), set(), []
    started = submitted = revealed = False
    after = {}
    edges = {("pending","answer"):"answered",("pending","postpone"):"postponed",
             ("pending","skip"):"skipped",("postponed","resume"):"pending",
             ("skipped","resume"):"pending",("answered","retake"):"answered"}
    actors = {op:("researcher",) for _,op in edges}
    actors.update(missing=("researcher",),seal=("system",),start=("researcher",),
                  submit=("researcher",),reveal=("researcher",))
    for e in events(log, actors, "states"):
        op = e["op"]
        if op in ("seal","missing"):
            if op=="seal":
                prediction = registry.get(e["prediction"],"prediction")
                q, v = prediction["question"], prediction["twin_version"]
            else:
                need(not started, "missing", "after start")
                q, v = e["question"], e["twin_version"]
            registry.get(q,"question")
            registry.get(v,"twin_version")
            pair = (encode(v), encode(q))
            need(pair in all_pairs, op, "foreign participant")
            if started:
                late.append(e["prediction"])
            else:
                need(pair not in covered,op,"duplicate participant")
                covered.add(pair)
        elif op=="start":
            need(not started and all_pairs==covered,"states.start","not ready")
            started = True
        elif op=="submit":
            need(started and "pending" not in states.values(),"states.submit","pending")
            submitted = True
        elif op=="reveal":
            need(submitted,"states.reveal","not submitted")
            revealed=True
            opened.update(q for q in states if states[q]=="answered")
        else:
            q = encode(e["question"])
            need(started and q in states and (states[q],op) in edges,"states."+op,"illegal transition")
            if revealed and op=="answer":
                after[q] = opened.copy()
            states[q] = edges[states[q],op]
            submitted = False
    return dict(ready=covered==all_pairs,submitted=submitted,opened=opened,after=after,late=late,
                public=(["group_started"] if started else [])+["item_opened"]*len(opened)+
                       (["group_opened"] if len(opened)==len(states) else []))


def bind_design(d):
    """Compile question declarations into immutable design inputs and answer references."""
    store=Versions()
    study=d["study"]
    version=d["versions"][0]
    rubric=store.put(study,"rubric",d["rubric"],version,{"dimension":d["rubric"]})
    materials={k:store.put(study,"panel_material",k,version,{"text":k})
               for k in set(d["common"]+d["sources"])}
    shared=[materials[k] for k in d["common"]]
    items=[]
    for q,choices in zip(d["questions"],d["references"]):
        ref=store.put(study,"question",q,version,dict(prompt=q,materials=shared))
        answers=[]
        for i,choice in enumerate(choices or ()):
            need(choice is None or type(choice) is int and choice in (0,1),"references."+q,"binary")
            answers.append(None if choice is None else store.put(study,"answer",q,i+1,
                            dict(choice=choice,question=ref)))
        reference=answers[d["selected"]] if answers else None
        items.append(dict(question=ref,reference=reference,target_period=d["period"],
                          rubric=rubric,visible_sha256=digest(shared)))
    benchmark=store.put(study,"benchmark",d["bank"],version,dict(items=items))
    twins={s:store.put(study,"twin_version",s,version,dict(sources=[materials[s]]))
           for s in d["sources"]}
    cells=[]
    for model in d["models"]:
        for source,ref in twins.items():
            visible=store.get(ref,"twin_version")["sources"]
            expected={item["question"]["id"]:dict(visible=visible,
                      inputs_sha256=digest([item["question"],shared,visible])) for item in items}
            cells.append(dict(model=model,twin_version=ref,expected=expected))
    design=dict(benchmark=benchmark,items=items,cells=cells)
    return store,store.put(study,"cross_design",d["bank"],version,design),materials


def read_answer(store,item):
    ref=item["reference"]
    if ref is None:
        return None
    row=store.get(ref,"answer")
    need(row["question"]==item["question"],"reference","answer to another question")
    return row["choice"]


def observations(row,until):
    """An action and a helper trace have distinct principals even at the same time."""
    raw=[]
    for op in ("want","decide","start","work","stop","helper"):
        dates=row[op] if isinstance(row[op],list) else [row[op]]
        for day in dates:
            if day is not None:
                need(type(day) is int and day>=0,"episodes."+op,"day")
                raw.append((day,op))
    raw.sort()
    log=[dict(seq=i,op=op,day=day,actor="helper" if op=="helper" else "person",
              experience=row["id"]) for i,(day,op) in enumerate(raw,1)]
    return fold_observations(log,row["id"],until)


def fold_observations(log,experience,until):
    allowed=dict.fromkeys(("want","decide","start","work","stop"),["person"])
    allowed["helper"]=["helper"]
    out=dict(want=None,decide=None,start=None,work=[],stop=[],helper=[])
    previous=-1
    for event in events(log,allowed,"episodes"):
        op=event["op"]
        day=event["day"]
        need(type(day) is int and day>=previous,"episodes."+op,"chronological evidence")
        previous=day
        if event["experience"]!=experience or day>until:
            continue
        if isinstance(out[op],list):
            out[op].append(day)
        elif out[op] is None:
            out[op]=day
    return out


def identities(scope):
    lines=["合成子項\t類型\t套件或檔案\t測試名\t斷言"]
    for plan in scope.values():
        if plan["scope"]!="in_round":
            continue
        for case in plan.get("cases",[plan]):
            for test in case["tests"]:
                lines.append("\t".join([case["id"],test["type"],test.get("package",test.get("file")),
                                        test["name"],test["assertion"]]))
    return "\n".join(lines)+"\n"
