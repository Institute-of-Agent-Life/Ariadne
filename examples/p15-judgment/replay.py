"""Synthetic stimuli drive these pure reducers. No case IDs or fixture constants."""
from records import amounts, bind_design, read_answer, Versions, decide, events, execution, fold_questions, aligned, unique
from common import need, digest, encode, utc


def remind(context,settings,history,closed):
    local=settings.get("study",{})
    person=settings.get("researcher",settings)
    quiet=local.get("dnd",person.get("dnd",False))
    if closed or quiet is True or (isinstance(quiet,list) and any(
            all(context.get(k)==v for k,v in rule.items()) for rule in quiet)):
        return False
    trigger=context["trigger"]
    if trigger not in ("difficulty","after_decision","after_end_discussion","after_close_editor","after_node_switch"):
        return False
    scenario=context["task"]+"/"+trigger
    allow=local.get("allow",person.get("allow",{}))
    mode=allow.get("mode","default")
    need(mode in ("default","only"),"settings.allow.mode","enum")
    if trigger not in allow.get("when",settings.get("when",[])) and (
            mode=="only" or trigger not in ("difficulty","after_decision")):
        return False
    if trigger=="difficulty":
        if context["visible"] or context["failures"]<2 or not context["preview"]:
            return False
    elif trigger=="after_decision":
        if not context.get("committed"):
            return False
    override=local.get("scenarios",{}).get(scenario,person.get("scenarios",{}).get(scenario))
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
    amounts([total,budget],"budgets")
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
    aligned(d,"subjects","events","prediction_ids","decision_ids","choices")
    need(set(d["decision_ids"])==set(d["prediction_ids"]),"decision_ids","one per prediction")
    note=d["note"]
    formed=utc(note["formed_at"]) if note["formed_at"] is not None else None
    ingested=utc(note["ingested_at"])
    need(formed is None or ingested>=formed,"note.ingested_at","before formation")
    eligible=formed is not None and formed<=utc(d["cutoffs"][0])<ingested
    graph=d["graph"]
    need(all(set(v)<=set(graph)|set(d["anchors"]) for v in graph.values()),"graph","missing source")
    need(d["base"] in d["anchors"],"base","unknown original judgment")
    registry=Versions()
    bindings={}
    for i,name in enumerate(d["prediction_ids"]):
        need(name in graph,"prediction_ids","missing prediction")
        bindings[name]=registry.put(d["study"],"prediction",name,1,
            dict(anchor=d["subjects"][i],event_at=d["events"][i],sources=graph[name]))
    selected=[i for i,k in enumerate(d["subjects"]) if k==note["anchor"] and
              eligible and utc(d["events"][i])>utc(note["formed_at"])]
    candidates=[d["prediction_ids"][i] for i in selected]
    log=[dict(seq=i,actor="researcher",op="decide",prediction=bindings[name],decision=value)
         for i,(name,value) in enumerate(zip(d["decision_ids"],d["choices"]),1)]
    by_ref={}
    for event in events(d.get("amend_log",log),{"decide":["researcher"]},"amend_log"):
        registry.get(event["prediction"],"prediction")
        need(event["decision"] in (None,"include","exclude"),"choices","enum")
        by_ref[event["prediction"]["id"]]=event["decision"]
    # A decided candidate keeps its own state. Only dispatch waits for the whole batch.
    pending=any(by_ref.get(k) is None for k in candidates)
    direct=[k for k in candidates if by_ref.get(k)=="include"]
    amounts(d["budgets"],"budgets")
    amounts(d["costs"],"costs",1)
    affected=direct.copy()
    for source in affected:
        for k,v in graph.items():
            if k not in candidates and k not in affected and source in v:
                affected.append(k)
    counts=[]
    attempts={}
    for budget in d["budgets"]:
        for i,k in enumerate(affected if not pending else []):
            cost=d["costs"][min(i,len(d["costs"])-1)]
            if k in attempts:
                continue
            if budget<cost:
                break
            budget-=cost
            if k not in attempts:
                attempts[k]=1
        counts.append(len(attempts))
    excluded=[key for key in candidates if by_ref.get(key)=="exclude"]
    for source in excluded:
        excluded.extend(k for k,v in graph.items() if source in v and k not in candidates
                        and k not in affected and k not in excluded)
    states={k:("excluded" if k in excluded else "done" if k in attempts else
               "waiting_resources" if k in affected else "undecided" if k in candidates else "unaffected")
            for k in graph}
    return dict(found=eligible,excluded=bool(excluded) and not set(excluded).intersection(attempts),
                states=states,rerun=counts,attempts=attempts,direct=direct,indirect=affected[len(direct):],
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
    # A negative size would slice from the end of the bank.
    amounts(budgets,"budgets")
    amounts(importance,"importance")
    amounts([cost],"cost",1)
    pairs=[(m,s) for m in models for s in sources]
    need(pairs and len(set(pairs))==len(pairs),"cells","distinct combinations")
    for budget,weight in zip(budgets,importance):
        size=min(2*weight,budget//(len(pairs)*cost),len(bank))
        yield {pair:bank[:size] for pair in pairs}


def cross_cell(model,actual,question,reference,materials,output,executed=True,leaked=False,graded=True):
    if not executed or actual!=model:
        return dict(state="not_run",run=None,output=None,score=None,reason="model_unavailable" if actual!=model else "budget")
    need(type(output) is int and output in (0,1),"output","done needs binary output")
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


def score_cells(d,store,design_ref,materials):
    design=store.get(design_ref,"cross_design")
    cells=[]
    statuses=[]
    bank=[row["question"]["id"] for row in design["items"]]
    need(bank==d["questions"],"questions","fixed design")
    need(bank and len(set(bank))==len(bank)==len(d["references"]),"questions","coverage")
    need(len(d["cells"])==len(d["models"])*len(d["sources"]),"cells","design coverage")
    for n,record in enumerate(d["cells"]):
        col={}
        status={}
        requirement=design["cells"][n]
        model=requirement["model"]
        need(model==d["models"][n//len(d["sources"])],"cells.model","fixed design")
        need(record["model"]==model,"cells.model","different probed version")
        need(len(record["output"])==len(bank),"cells.output","question coverage")
        for i,q in enumerate(bank):
            item_def=design["items"][i]
            ref=read_answer(store,item_def)
            question=item_def["question"]
            expected=requirement["expected"][q]["inputs_sha256"]
            value=record["output"][i]
            item=value if type(value) is dict else {"state":"done","output":value}
            state=item["state"]
            need(state in ("done","failed","not_run"),"cells.state","enum")
            if state!="done":
                need(item.get("reason") and all(item.get(k) is None for k in ("score","output","validity"))
                     and (state!="not_run" or item.get("run") is None),"cells."+q,"inactive fields")
                status[q]=state
                continue
            actual_visible=item.get("visible",record["visible"])
            common=store.get(question,"question")["materials"]
            actual=digest([question,common,[materials.get(k) for k in actual_visible]])
            if item.get("inputs_sha256",actual)!=actual:
                actual=None
            output=cross_cell(model,record["model"],question,ref,(expected,actual),item.get("output"),
                              leaked=item.get("leaked",False),graded=item.get("graded",True))
            status[q]=output["validity"]
            if status[q]=="valid":
                col[q]=output["score"]
        cells.append(col)
        statuses.append(status)
    return cells,statuses


def correction_versions(edits,decisions,modes,selected):
    immutable=encode(decisions)
    history=[]
    for scope in edits:
        history.append(tuple(scope) if any(decisions[k]=="confirmed" for k in selected) else ())
    data=tuple(history)
    frozen=encode(data)
    only=list(selected) if "this_only" in modes else list(decisions)
    return dict(reopened=list(history[0]),shrink=sorted(set(data[0])-set(data[1])),
                history=list(map(len,data)),this_only=only,
                unrelated=encode(decisions)==immutable and encode(data)==frozen and
                all(decisions[k]!="confirmed" for k in decisions if k not in only))


def permission(actor,role,via,token_valid,request_by=None,prior=None):
    # Body by and a prior receipt deliberately cannot establish principal.
    if via=="cli" and not token_valid:
        return "unknown"
    code=decide("simulation" if role=="twin" and actor is not None else actor,via)
    return prior if code=="ok" and prior else code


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
                identity=execution(d["study"],step,"discussion",1,seat,discussion=mode)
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
    actual=next(r for r in data["episodes"] if r["id"]==data["reassess"]["experience"])
    plan=data["plan"]
    # Compare two evidence cuts, without transferring helper activity to the person.
    observed=actual["work"]
    amended=sorted(observed+data["offline"])
    cutoff=plan[1]
    personal=[any(cutoff<day<=data["observed"] for day in trace) for trace in (observed,amended)]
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


def run_batch(costs,registered,waiting,permitted,trace=None):
    """Return the reconciled jobs, the intents issued by this recovery and whether a rerun adds none."""
    # Reconcile all records from the reservation before issuing any intent.
    jobs=[i for i,x in enumerate(registered) if x]
    jobs+=[i for i in range(len(costs)) if i not in jobs]
    pending=[i for i in jobs if waiting[i]=="waiting"]
    receipts={}
    issued=[]
    for _ in range(2):
        for i in pending:
            if permitted and i not in receipts:
                issued.append(i)
                receipts[i]=(i,costs[i])
    if trace is not None:
        trace.update(intents=issued,receipts=receipts)
    return [len(jobs),len(issued)],len(pending)==len(jobs) and len(issued)==len(receipts)


def question_set(participation,marked,states,cut,versions,*,detail=False,complete=True):
    need(participation and all(len(r)==len(versions) for r in participation),"participation","versions")
    need(len(states)==len(cut)==len(participation) and marked,"states","one cut per question")
    registry=Versions()
    questions=[registry.put("set","question",str(i),1,dict(index=i)) for i in range(len(states))]
    twins=[registry.put("set","twin_version",str(v),v,dict(version=v)) for v in versions]
    log=[]
    def append(op,actor="researcher",**data):
        log.append(dict(seq=len(log)+1,op=op,actor=actor,**data))
    missing=set()
    for i,row in enumerate(participation):
        for j,present in enumerate(row):
            if present:
                ref=registry.put("set","prediction",f"{i}-{j}",1,dict(question=questions[i],twin_version=twins[j]))
                append("seal","system",prediction=ref)
            else:
                missing.add((i,j))
    ready=[]
    prefix=len(log)
    for mark in marked:
        del log[prefix:]
        need(type(mark) is list,"marked","missing decisions")
        if type(mark) is list:
            need(all(type(x) is list and len(x)==2 and all(type(n) is int for n in x)
                     for x in mark),"marked","version/question pair")
            need(len(set(map(tuple,mark)))==len(mark),"marked","duplicate decision")
        covered={tuple(x) for x in mark}
        need(covered<=missing,"marked","missing requires unsealed pair")
        for i,j in sorted(covered):
            append("missing",question=questions[i],twin_version=twins[j])
        ready.append(complete and fold_questions(log,registry,questions,twins)["ready"])
    if not ready[-1]:
        blank=dict(ready=ready,opened=[],resumed=[],seen={},actions=0,public=[])
        return blank if detail else (ready,[])
    append("start")
    pending=False
    from twin import fold
    for i,(actions,n) in enumerate(zip(states,cut)):
        need(type(n) is int and 0<=n<=len(actions),"action_at_reveal","action range")
        for action in actions[:n]:
            append(action,question=questions[i])
        pending |= fold(actions[:n])=="pending"
    if not pending:
        append("submit")
        append("reveal")
    result=fold_questions(log,registry,questions,twins)
    published=[i for i,q in enumerate(questions) if encode(q) in result["opened"]]
    if not detail:
        return ready,published
    if result["submitted"]:
        for i,(actions,n) in enumerate(zip(states,cut)):
            for op in actions[n:]:
                append(op,question=questions[i])
                if op=="answer":
                    append("submit")
                    append("reveal")
        result=fold_questions(log,registry,questions,twins)
    number={encode(q):i for i,q in enumerate(questions)}
    seen={number[q]:sorted(number[x] for x in before) for q,before in result["after"].items()}
    return dict(ready=ready,opened=published,resumed=sorted(seen),seen=seen,public=result["public"],
                actions=sum("question" in e and e["op"]!="missing" for e in log))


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


def correction_log(scopes,layouts,target,decision):
    """A target is one layout, or a mapping from each layout to the nodes where it was closed."""
    nodes=target if isinstance(target,dict) else {target:None}
    need(scopes and layouts and set(nodes)<=set(layouts),"edits","nonempty correction")
    versions=Versions()
    saved=[]
    old=set()
    for i,scope in enumerate(scopes,1):
        active=scope if decision=="confirmed" else []
        lifted=[x for x in layouts if x in nodes and active and (nodes[x] is None or nodes[x]&set(active))]
        row=dict(active=active,removed=sorted(old-set(active)),output=lifted+[x for x in layouts if x not in lifted],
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


def fork(changes,outcomes,stop,evidence,week,trace=None,edit=None):
    need(sorted(changes)==[[0,0,1],[0,1,0],[1,0,0],[1,1,1]] and len(changes)==len(outcomes),
         "changes","single factors and combination")
    need(type(stop) is int and 0<=stop<len(changes),"stop","unknown arm")
    original=[dict(start=week,conditions=row,choice=outcomes[i],state="running")
              for i,row in enumerate(changes)]
    def compare(before,after,n,key,value,path):
        need(len(before)==len(after),path,"incomplete arms")
        for i,row in enumerate(before):
            want=dict(row,**{key:value}) if i==n else row
            need(encode(want)==encode(after[i]),path+"."+str(i),"other branch changed or wrong operation")
        return True
    if trace is None:
        # Single stop control with no edit.
        before=edited=original
        stopped=[dict(row,state="stopped") if i==stop else row for i,row in enumerate(original)]
        edit_ok=False
    else:
        need(type(edit) is int and 0<=edit<len(original) and edit!=stop,"edit","target must be distinct")
        before,edited,stopped=(trace[k] for k in ("before","after_edit","after_stop"))
        need(encode(before)==encode(original),"trace.before","start, condition and choice")
        need(outcomes[edit] in ("續","停"),"edit","unknown choice")
        edit_ok=compare(before,edited,edit,"choice","停" if outcomes[edit]=="續" else "續","trace.after_edit")
    records=[dict(simulated=False,evidence=evidence)]+[dict(simulated=True,arm=row) for row in stopped]
    return dict(unchanged=compare(edited,stopped,stop,"state","stopped","trace.after_stop"),
                same_start=all(r["start"]==week for r in before),edited=edit_ok,
                stopped=[i for i,row in enumerate(stopped) if row["state"]=="stopped"],
                simulations=len(before),real=sum(not item["simulated"] for item in records))


def binding_trace(d,registry,design_ref):
    design=registry.get(design_ref,"cross_design")
    answers=[read_answer(registry,item) for item in design["items"]]
    hashes=[[v["inputs_sha256"] for v in row["expected"].values()] for row in design["cells"]]
    missing=dict(design["items"][0]["question"],version=max(d["versions"])+1)
    from common import Invalid
    try:
        registry.get(missing)
    except Invalid as error:
        failed="missing version" in str(error)
    else:
        failed=False
    return answers,hashes,failed


def confirm(binding,current):
    from policy import preview_inputs
    need("preview" in current,"confirm","current records required")
    rebuilt=preview_inputs(current,verify=False)
    submitted=dict(rebuilt,**{k:current["preview"][k] for k in ("output_before","output_after","habits")})
    code=max(check_bound(binding,rebuilt),check_bound(binding,submitted))
    return code,"preview_changed" if code==409 else "ok"


def active_units(groups):
    """Each key denotes a seat and comparison set, not a single arm."""
    active=set()
    for key,states in groups.items():
        need(states,"active","empty condition set")
        if "continue" in states and not any(s.startswith("paused_") or s=="unstable" for s in states):
            active.add(key)
    return active
