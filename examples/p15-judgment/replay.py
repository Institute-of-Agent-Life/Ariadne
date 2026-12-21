"""Synthetic stimuli drive these pure reducers. No case IDs or fixture constants."""
from common import need, digest, encode, utc


def remind(context,settings,history,closed):
    if settings.get("dnd") or closed:
        return False
    trigger=context["trigger"]
    scenario=context["task"]+"/"+trigger
    if trigger=="difficulty":
        if context["visible"] or context["failures"]<2 or not context["preview"]:
            return False
    elif trigger=="after_decision":
        if not context["committed"]:
            return False
    elif trigger not in settings.get("when",[]):
        return False
    override=settings.get("scenarios",{}).get(scenario)
    if override is not None:
        return override=="allow"
    count=0
    for item in history:
        if item=="accepted":
            count=0
        elif item=="rejected":
            count+=1
    return count<2


def reserve(costs,total,budget,cancel=None):
    need(costs and all(type(c) is int and c>0 for c in costs),"costs","positive batch")
    if sum(costs)>min(total,budget):
        return [],0
    active=[i for i in range(len(costs)) if i!=cancel]
    return active,sum(costs[i] for i in active)


def resolve(status,guaranteed):
    if status=="not_found":
        return "released" if guaranteed else "reserved"
    if status=="unsupported":
        return "await"
    need(status in ("accepted","running","finished"),"lookup","provider state")
    return status


def amend(d):
    note=d["note"]
    eligible=utc(note["formed_at"])<=utc(d["cutoffs"][0])
    selected=[i for i,k in enumerate(d["subjects"]) if k==note["anchor"] and
              eligible and utc(d["events"][i])>utc(note["formed_at"])]
    decisions=[d["choices"][i] for i in selected]
    graph=d["graph"]
    roots=[k for k,v in graph.items() if d["base"] in v]
    alternatives=[k for k,v in graph.items() if "排除" in v]
    candidates=roots+alternatives
    need(len(candidates)==len(selected),"graph","one reason per candidate")
    pending=any(x is None for x in decisions)
    direct=[k for k,choice in zip(candidates,decisions) if choice=="include"] if not pending else []
    affected=direct.copy()
    for source in affected:
        for k,v in graph.items():
            if k not in affected and source in v:
                affected.append(k)
    counts=[]
    attempts={}
    for budget in d["budgets"]:
        for k,cost in zip(affected,d["costs"]):
            if budget<cost:
                break
            budget-=cost
            if k not in attempts:
                attempts[k]=1
        counts.append(len(attempts))
    return dict(rerun=counts,attempts=attempts,direct=direct,indirect=affected[len(direct):],
                remaining=len(affected)-counts[0],pending=pending,candidates=selected)


def project(group,protects,content):
    if protects and all(v is True for v in protects):
        return content
    return dict(group=group,kind="longterm",sealed=True)


def check_bound(binding,new):
    return 200 if digest(binding)==digest(new) else 409


def histories(events,inputs):
    state=None
    disabled=set()
    paid={}
    for seq,event in enumerate(events):
        if event=="disabled":
            disabled.add(0)
        state=event
    for job,receipt,amount in inputs:
        key=(job,receipt)
        need(paid.setdefault(key,amount)==amount,"usage","receipt mismatch")
    return state=="enabled" and 0 not in disabled,paid


def owner_view(obj,owner=None):
    return dict(obj,owner=owner) if owner else dict(obj)


def sample_plans(models,sources,bank,budgets,importance,cost):
    pairs=[(m,s) for m in models for s in sources]
    need(pairs and len(set(pairs))==len(pairs),"cells","distinct combinations")
    for budget,weight in zip(budgets,importance):
        size=min(2*weight,budget//(len(pairs)*cost),len(bank))
        yield {pair:bank[:size] for pair in pairs}


def cross_cell(model,actual,question,reference,materials,output,executed=True,leaked=False,graded=True):
    if not executed or actual!=model:
        return dict(state="not_run",run=None,output=None,score=None,reason="model_unavailable" if actual!=model else "budget")
    required,seen=materials
    if digest([question,required])!=digest([question,seen]):
        validity="invalid_inputs"
    elif leaked:
        validity="leaked"
    elif reference is None:
        validity="no_reference"
    elif not graded:
        validity="unscored"
    else:
        validity="valid"
    return dict(state="done",validity=validity,output=output,score=int(output==reference) if validity=="valid" else None)


def score_cells(d):
    cells=[]
    bank=d["questions"]
    actual=d["models"]
    for n,record in enumerate(d["cells"]):
        col={}
        visible=d["sources"][n%len(d["sources"])]
        for i,q in enumerate(bank):
            ref=d["references"][i][d["selected"]]
            context=[d["common"],[visible]]
            output=cross_cell(actual[n//len(d["sources"])],record["model"],q,ref,
                              (context,[d["common"],record["visible"]]),record["output"][i])
            need(output.get("validity")=="valid","cells."+q,"model or material mismatch")
            col[q]=output["score"]
        cells.append(col)
    return cells


def correction_versions(edits,decisions,modes,selected):
    immutable=encode(decisions)
    history=[]
    for scope in edits:
        history.append(tuple(scope) if decisions[selected]=="confirmed" else ())
    data=tuple(history)
    frozen=encode(data)
    only=[selected] if "this_only" in modes else list(decisions)
    return dict(reopened=list(history[0]),shrink=sorted(set(data[0])-set(data[1])),
                history=list(map(len,data)),this_only=only,
                unrelated=encode(decisions)==immutable and encode(data)==frozen and
                all(decisions[k]!="confirmed" for k in decisions if k not in only))


def permission(actor,role,via,token_valid,request_by=None,prior=None):
    # Body by and a prior receipt deliberately cannot establish principal.
    if actor is None:
        return "actor_missing"
    if via=="cli" and not token_valid:
        return "unknown"
    if role=="twin" or actor=="simulation":
        return "simulation_cannot_decide"
    if actor!="researcher":
        return "researcher_required"
    return prior or "ok"


def visibility(stage,round_index,seat,documents,submitted,expected):
    permitted=list(documents)
    if set(expected)!=set(submitted):
        return permitted
    if round_index and stage=="lookback":
        return permitted+["prior/"+seat]
    if stage in ("question","revise","recommend"):
        return permitted+["anonymous/"+str(i) for i in range(len(expected))]
    if stage=="open":
        return permitted+["author","outcome"]
    return permitted


def experiments(d):
    order=d["order"]
    sessions={}
    done={}
    assignments={}
    for mode in d["modes"]:
        roles={}
        for i,seat in enumerate(order):
            if mode=="random":
                role=d["roles"][i]
            elif mode=="swap":
                role=d["preference"][1] if seat==d["author"] else d["preference"][0]
            else:
                role="facts" if mode=="limited" else "free"
            roles[seat]=role
        assignments[mode]=roles
        sessions[mode]=[]
        for step in ("question","revise","recommend"):
            for seat in order:
                identity=(mode,step,seat)
                request=digest(identity)
                need(request not in done,"modes","unique execution")
                done[request]=(roles[seat],step)
                sessions[mode].append(request)
    selected=d["requested"] or ["swap"]
    author=d["author"]
    before=d["preference"][0]
    role=assignments["swap"][author]
    after=d["preference"][2]
    active={k:v for k,v in sessions.items() if k!=d["paused"]}
    isolated=all(not set(first)&set(second) for key,first in sessions.items()
                 for other,second in sessions.items() if other!=key)
    return dict(discussions=len(assignments),default=selected,isolated_modes=isolated,
                separated=[before,role,after],independent=isolated and role!=after,
                paused_others=len(active),no_overwrite=before!=role and role!=after)


def trial_stages(data):
    actual=data["episodes"][3]
    plan=data["plan"]
    # Compare two evidence cuts, without transferring helper activity to the person.
    observed=actual["work"]
    amended=sorted(observed+data["offline"])
    cutoff=plan[1]
    personal=[any(day>cutoff for day in trace) for trace in (observed,amended)]
    return personal


def repeated(conditions,attempts):
    # Only completed, valid attempts enter a matched set.
    valid={}
    for condition,answers in zip(conditions,attempts):
        valid[condition]={i:x for i,x in enumerate(answers) if x is not None}
    keys=sorted(set.intersection(*(set(v) for v in valid.values())))
    if not keys:
        return 0,None
    x,y=valid.values()
    return len(keys),sum(x[i]-y[i] for i in keys)


def run_batch(costs,registered,waiting):
    jobs={i:"waiting" for i,x in enumerate(registered) if x}
    # Reconcile all records from the reservation before issuing any intent.
    if len(jobs)!=len(costs):
        jobs.update({i:"waiting" for i in range(len(costs))})
    count=len(jobs)
    receipts={}
    for _ in range(2):
        for i in jobs:
            if i not in receipts and jobs[i]=="waiting" and waiting[i]=="waiting":
                receipts[i]=(i,costs[i])
                jobs[i]="intent"
    return [count,0],len(receipts)==count


def question_set(participation,marked,states,cut,versions):
    need(participation and all(len(r)==len(versions) for r in participation),"participation","versions")
    missing={(i,j) for i,row in enumerate(participation) for j,flag in enumerate(row) if not flag}
    ready=[]
    for research_mark in marked:
        covered=missing if research_mark else set()
        ready.append(len(missing-covered)==0)
    actions=[x[:n] for x,n in zip(states,cut)]
    published=[i for i,x in enumerate(actions) if x and x[-1] in ("answer","retake")]
    return ready,published


def amend_binding(names,materials,base,candidates,graph):
    was=dict(zip(names,[materials,base,candidates,graph]))
    return [check_bound(was,dict(was,**{k:None})) for k in names]


def close_sequence(events):
    conclusion=None
    rejection=0
    for action in events:
        if action=="rejected":
            rejection+=1
            if rejection>=2:
                conclusion="suppress"
        if action=="accepted":
            rejection=0
            conclusion=None
    return conclusion


class Versions:
    """Content-address the in-memory versions before following a Ref."""
    def __init__(self):
        self.objects={}

    def put(self,study,kind,ident,version,value):
        import json
        key=(study,kind,ident,version)
        need(type(version) is int and version>=0 and key not in self.objects,ident,"duplicate version")
        self.objects[key]=json.loads(encode(value))
        return dict(study=study,kind=kind,id=ident,version=version,sha256=digest(value))

    def get(self,ref):
        key=tuple(ref[x] for x in ("study","kind","id","version"))
        need(key in self.objects,str(key),"missing version")
        value=self.objects[key]
        need(digest(value)==ref["sha256"],str(key),"sha256 mismatch")
        return value


def correction_log(scopes,layouts,target,decision):
    need(scopes and layouts and target in layouts,"edits","nonempty correction")
    versions=Versions()
    saved=[]
    old=set()
    for i,scope in enumerate(scopes,1):
        active=scope if decision=="confirmed" else []
        moves=[target]+[x for x in layouts if x!=target] if active else layouts
        row=dict(active=active,removed=sorted(old-set(active)),output=moves,
                 parent=saved[-1] if saved else None)
        saved.append(versions.put("_person","correction","layout",i,row))
        old=set(active)
    chain=[]
    pointer=saved[-1]
    while pointer:
        row=versions.get(pointer)
        chain.insert(0,row)
        pointer=row["parent"]
    need(len(chain)==len(scopes),"edits","incomplete version chain")
    return dict(removed=[r["removed"] for r in chain],sizes=[len(r["active"]) for r in chain],
                replayed=[r["output"] for r in chain])


def sealed_question(group,question,due,record,answered,revealed,sealed_event=True):
    if not sealed_event:
        return None
    if answered and revealed:
        return record
    return dict(set=group,question=question,sealed=True,due=due)


def authorized(phase,enabled,pinned,events,now,expiry):
    need(phase in ("register","start","continue","recover","collect"),"points","gate")
    if not enabled or (expiry is not None and now>=expiry):
        return False
    return not any((source,version) in pinned and event in ("withdraw","downgrade","expire")
                   for source,version,event in events)


def fork(changes,outcomes,stop,evidence,week):
    need(changes and len(changes)==len(outcomes) and 0<=stop<len(changes),"changes","complete branches")
    real=dict(origin=week,evidence=evidence)
    original=encode(real)
    branches=[dict(origin=week,conditions=row,choice=outcomes[i],state="running",simulated=True)
              for i,row in enumerate(changes)]
    before=list(map(encode,branches))
    branches[stop]=dict(branches[stop],state="stopped")
    after=list(map(encode,branches))
    return dict(unchanged=original==encode(real) and before[:stop]+before[stop+1:]==after[:stop]+after[stop+1:],
                stopped=[i for i,row in enumerate(branches) if row["state"]=="stopped"],
                simulations=sum(x["simulated"] for x in branches),
                real=sum(not x.get("simulated",False) for x in [real]+branches))


def binding_trace(d):
    # Only synthetic, unimplemented question and answer objects are registered.
    registry=Versions()
    items=[]
    for q,answers in zip(d["questions"],d["references"]):
        question=registry.put("甲","question",q,d["versions"][0],dict(prompt=q,visible=d["common"]))
        refs=[registry.put("甲","answer",f"{q}-{i}",0,dict(question=question,choice=choice))
              for i,choice in enumerate(answers)]
        items.append((question,refs[d["selected"]]))
    answers=[registry.get(answer)["choice"] for question,answer in items]
    hashes=[]
    for cell in d["cells"]:
        hashes.append([digest([question,d["common"],cell["visible"]]) for question,answer in items])
    missing=dict(items[0][0],version=max(d["versions"])+1)
    from common import Invalid
    try:
        registry.get(missing)
    except Invalid as error:
        failed="missing version" in str(error)
    else:
        failed=False
    return answers,hashes,failed
