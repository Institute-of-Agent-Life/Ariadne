"""Synthetic P15 temporal classification, individual stages and matched contrasts."""
from fractions import Fraction
from itertools import combinations
import replay
from common import need, utc, digest, encode
from records import observations,bind_design,width,aligned,unique,exact, events, Versions


def classify(before, exposed):
    if before is None or exposed is None:
        return "unverified"
    return "prospective" if before and not exposed else "retrospective"


def fold(actions):
    state="pending"
    edges={("pending","answer"):"answered",("pending","postpone"):"postponed",
           ("pending","skip"):"skipped",("postponed","resume"):"pending",
           ("skipped","resume"):"pending",("answered","retake"):"answered"}
    for action in actions:
        need((state,action) in edges,"states "+action,"illegal transition")
        state=edges[state,action]
    return state


def forecast_history(d):
    registry=Versions()
    versions={}
    history=[]
    previous=None
    for event in events(d["forecast_log"],{"seal":["simulation"]},"forecast_log"):
        period=event["period"]
        moment=utc(event["at"])
        need(previous is None or moment>previous,"forecast_log.at","out of order")
        previous=moment
        need(period in d["forecast"],"forecast_log.period","unknown participant")
        seq=versions.get(period,0)+1
        need(type(event["version"]) is int and event["version"]==seq,"forecast_log.version","append only")
        versions[period]=seq
        choice=event["choice"]
        need(type(choice) is int and choice in (0,1),"forecast_log.choice","binary")
        ref=registry.put(d["study"],"prediction",period,seq,dict(choice=choice,sealed_at=event["at"]))
        history.append(ref)
    changes=[registry.get(a,"prediction")["choice"]!=registry.get(b,"prediction")["choice"]
             for a,b in zip(history,history[1:])]
    return changes,[dict(period=r["id"],version=r["version"],choice=registry.get(r,"prediction")["choice"])
                    for r in history]


def twin(d):
    aligned(d,"questions","states","action_at_reveal","participation","contexts","person","early","recent","reasons_shared")
    width(d["contexts"],2,"contexts")
    width(d["reasons"],len(d["questions"]),"reasons")
    need(len(d["reasons"])==3,"reasons","predictors and person")
    width(d["classification"],2,"classification")
    aligned(d,"periods","events","cutoffs","grid")
    width(d["grid"],len(d["events"]),"grid")
    need(set(d["binding"])=={"materials","base","candidates","graph"},"binding","preview fields")
    unique(d["paths"],"paths")
    grid=[]
    for cutoff,row in zip(d["cutoffs"],d["grid"]):
        need(all(utc(x)>=utc(cutoff) for x in row if x is not None),"grid","cutoff")
        grid.append([classify(utc(t)<utc(due),False) if t is not None else None for t,due in zip(row,d["events"])])
    times=list(map(utc,d["schedule"]))
    need(all(a<b for a,b in zip(times,times[1:])),"schedule","seal/start/submit/reveal/decision")
    need(len(set(d["periods"]))==len(d["grid"])==len(d["cutoffs"]),"periods","versions")
    need(set(d["projections"])==set("list detail notice search compare timeline stream export".split()),
         "projections","read channels")
    unique(d["periods"],"periods")
    need(all(type(pair) is list and len(pair)==2 and all(type(x) is int for x in pair)
             and 0<=pair[0]<len(d["questions"]) and 0<=pair[1]<len(d["versions"])
             for pair in d["sealed_events"]),"sealed_events","unknown participant")
    if d["sealed_events"]:
        unique(d["sealed_events"],"sealed_events")
    complete=True
    seals=[list(row) for row in d["participation"]]
    for i,row in enumerate(seals):
        for j,present in enumerate(row):
            need(type(present) is bool,"participation","boolean")
            complete &= present==([i,j] in d["sealed_events"])
            row[j]=present and [i,j] in d["sealed_events"]
    group=replay.question_set(seals,d["marked"],d["states"],d["action_at_reveal"],d["versions"],detail=True,complete=complete)
    ready,published,resumed=(group[k] for k in ("ready","opened","resumed"))
    pending=sum(not x for row in seals for x in row)
    valid=[{i for i in published+resumed if seals[i][v]} for v in range(len(d["versions"]))]
    try:
        fold(["answer","skip"])
    except ValueError:
        invalid=True
    else:
        invalid=False
    reasons=d["reasons"]
    pairs=[]
    for i,truth in enumerate(d["person"]):
        choices,why,factors=[],[],[]
        for v,key in enumerate(("early","recent")):
            if i not in valid[v]:
                choices.append(None)
                why.append(None)
                factors.append(None)
                continue
            choices.append(d[key][i]==truth)
            why.append(reasons[v][i]==reasons[-1][i])
            neighbors=[j for j in valid[v] if sum(x!=y for x,y in zip(d["contexts"][i],d["contexts"][j]))==1]
            factors.append(all((d[key][i]!=d[key][j])==(truth!=d["person"][j]) for j in neighbors)
                           if neighbors else None)
        pairs.append([choices,why,factors])
    note=d["note"]
    cut=utc(d["cutoffs"][0])
    amendment=replay.amend(d)
    found=amendment["found"]
    candidates=amendment["candidates"]
    graph=d["graph"]
    affected=amendment["attempts"]
    runs=amendment["rerun"]
    leak=found and d["today"] in note["text"]
    shared=d["reasons_shared"]
    need(d["peek"] in range(len(shared)),"peek","question")
    # An answer given after other items were revealed is counted apart, like one that shares
    # its reason with the item seen early.
    independent=sorted(i for i in set().union(*valid) if shared[i]!=shared[d["peek"]] and not group["seen"].get(i))
    prior=d["prediction"]==d["today"]
    reveal=times[4]
    sealed=[replay.sealed_question("group",d["questions"][0],d["schedule"][-1],
            {"choice":d["prediction"],"route":path},False,False) for path in d["projections"]]
    channels=dict(zip(d["projections"],sealed))
    def protected(key,required):
        routes=d[key]
        need(len(routes)==len(required) and set(routes)==required,key,"sealed channels")
        for via in routes:
            channels[via]=replay.sealed_question("group",d["questions"][0],d["schedule"][-1],
                                {"choice":d["prediction"],"route":via},False,False)
        return all(set(channels[v])=={"set","question","due","sealed"} and channels[v]["sealed"] for v in routes)
    before_answer=protected("before_routes",{"list","notice","branch"})
    due_sealed=protected("due_routes",{"question","notice","preview"})
    for via,received in d.get("receipts",{}).items():
        need(via in channels and encode(received)==encode(channels[via]),
             "receipts."+via,"sealed projection")
    orphan=replay.sealed_question("group",d["questions"][0],d["schedule"][-1],
                                   {"choice":d["prediction"]},True,True,d["orphan_event"])
    need(type(d["blank"]) is int and 0<=d["blank"]<len(reasons[0]),"blank","question")
    blank=list(reasons[0])
    blank[d["blank"]]=None
    revisions,retained=forecast_history(d)
    return dict(grid=grid,forecast_changes=revisions,recorded=[utc(t).day if t else None for t in d["grid"][0][::2]],
                grid_n=sum(x is not None for r in grid for x in r),
                independent_items=independent,
                note_leak=leak,note_class=classify(found if found else None,leak),
                backtest_hit=prior if d["today"] not in d["summary"] else None,
                retained_forecasts=retained,before_answer=before_answer,due_sealed=due_sealed,
                chronological=times==sorted(times),hidden=times[2]<reveal,history=times[-1]>reveal,
                peek=[i for i,v in enumerate(shared) if v==shared[d["peek"]]],
                trace=[d["actual"]==d["today"],prior,bool(d["independent"]),len(set(d["paths"]))],
                leaked=d["today"] in d["summary"],unanswered=None if d["unanswered"] is None else prior,
                visible=[sum(utc(t)<=utc(c) for t in d["events"]) for c in d["cutoffs"]],
                ready=ready,missing=pending,opened=published,orphan=orphan is not None,readings=sum(set(row)=={"set","question","due","sealed"} for row in sealed),
                classes=[classify(*row) for row in d["classification"]],new_set=len(set(d["versions"]))>1,
                legal=group["actions"],illegal=invalid,
                blocked=any(fold(row[:-1])=="pending" for row in d["states"]),
                resumed_open=resumed,after_group=published if resumed else [],reset="predicting" if d["before_start_edit"] else "ready",
                late=times[-1]>times[2],matched=pairs,
                correct=[q for q,r in zip(d["questions"],pairs) if r[0][0]],
                different=[q for q,r in zip(d["questions"],pairs) if r[0][0] is False and r[2][0] is False],
                reason_pair=[r[0] if 0 in v else None for r,v in zip(reasons,valid)],blank="待核實" if not blank[d["blank"]] else None,
                prospective_pair=sum(bool(v) and times[1]<times[2] for v in valid),
                old_intact=utc(note["ingested_at"])>cut,late_found=found,excluded_unknown=d["unknown"] is None,
                candidates=amendment['candidates'],direct=amendment['direct'],indirect=amendment['indirect'],
                unrelated=not any(k in affected for k,v in graph.items() if not v),preview_versions=0,
                pending=amendment["pending"],stale=replay.amend_binding(d["binding"],note,d["base"],candidates,graph),
                excluded=amendment["excluded"],amend_states=amendment["states"],rerun=amendment['rerun'],remaining=amendment['remaining'],
                retained=runs[-1]>=runs[0],future=len(set(d["forecast"])))


def verdict(predicted,wrong,due,correct):
    if not predicted:
        return "未預測"
    if wrong:
        return "錯"
    if not due:
        return "未到期"
    return "對" if correct else "未知"


def evaluate(kind,work,stops,negative,limit,observed,gap=14):
    for name,seq in (("work",work),("stop",stops)):
        need(all(type(v) is int and v>=0 for v in seq) and seq==sorted(set(seq)),name,"chronological evidence")
    times=[x for x in work if x<=observed]
    stop=next((x for x in stops if x<=observed),None)
    first=times[0] if times else None
    yes=first is not None and first<=limit
    late=first is not None and first>limit
    no=negative is not None and limit<=negative<=observed
    if kind=="by":
        right,wrong=yes,late or (not yes and no)
    elif kind=="no":
        right,wrong=late or no,yes
    elif kind=="stop":
        right=stop is not None and stop<=limit
        wrong=not right and (stop is not None or any(t>limit for t in times))
    elif kind=="yes":
        end=None
        for t in times:
            if (stop is not None and t>stop) or (end is not None and t-end>gap):
                break
            end=t
        right=yes and end is not None and end>=limit
        wrong=stop is not None and stop<limit
    else:
        need(kind is None,"kind","forecast enum")
        right=wrong=False
    return verdict(kind is not None,wrong,observed>=limit,right)


def action(d):
    width(d["checks"],4,"checks")
    width([d["plan"]],3,"plan")
    index=d["reassess"]["forecast"]
    need(type(index) is int and 0<=index<len(d["forecasts"]),"reassess.forecast","unknown prediction")
    for row in d["episodes"]:
        need(set(row)=={"want","decide","start","work","id","helper","stop"},"episodes","stage fields")
        need(not row["stop"] or row["start"] is not None and min(row["stop"])>=row["start"],
             "episodes.stop","stop before start")
        need(row["helper"]==sorted(set(row["helper"])),"episodes.helper","chronological evidence")
    unique([r["id"] for r in d["episodes"]],"episodes.id")
    start,short,long=d["plan"]
    registry=Versions()
    rows=d["episodes"]
    by_id={row["id"]:row for row in rows}
    plans={(key,i):registry.put(d["study"],"experience",key,i,
              dict(horizon=h,max_gap=d["max_gap"])) for key in by_id for i,h in enumerate(d["plans"],1)}
    need(d["plan"][-1]==d["plans"][0],"plan","sealed horizon")
    sealed=d["sealed_plan"]
    need(type(sealed) is int and 0<=sealed<len(d["plans"]),"sealed_plan","version")
    def assess(row,pred,version=None):
        need(len(pred)==4 and all(x in ("yes","no",None) for x in pred),"forecasts","stage enum")
        version=sealed+1 if version is None else version
        need(type(version) is int and (row["id"],version) in plans,"plan_versions","unknown plan")
        plan=registry.get(plans[row["id"],version],"experience")
        long=plan["horizon"]
        for k in ("work","stop"):
            need(row[k]==sorted(set(row[k])),"episodes."+k,"chronological evidence")
        row=observations(row,d["observed"])
        out=[]
        for stage,f in zip(("want","decide","start","continue"),pred):
            cont=stage=="continue"
            work=row["work"] if cont else ([] if row[stage] is None else [row[stage]])
            kind=(("yes" if f=="yes" else "stop") if cont else ("by" if f=="yes" else "no")) if f else None
            deadline=(long if f=="yes" else short) if cont else start
            out.append(evaluate(kind,work,row["stop"] if cont else [],None,deadline,d["observed"],plan["max_gap"]))
        return out
    def first(result):
        return next((k for k,v in zip(["want","decide","start","continue"],result) if v=="錯"),None)
    for key in ("forecast_experiences","plan_versions"):
        need(key in d and len(d[key])==len(d["forecasts"]),key,"one per forecast")
    ids,versions=d["forecast_experiences"],d["plan_versions"]
    need(ids and all(i in by_id for i in ids),"forecast_experiences","unknown experience")
    stages=[assess(by_id[key],p,v) for key,p,v in zip(ids,d["forecasts"],versions)]
    name=d["reassess"]["experience"]
    need(name in by_id,"reassess.experience","unknown experience")
    others=[row for row in rows if row["id"]!=name]
    original=[assess(row,d["forecasts"][0],versions[0]) for row in others]
    # The unrecorded experience is the one without a start, wherever it is listed.
    unrecorded=[result[-1] for row,result in zip(others,original) if row["start"] is None]
    active=by_id[name]
    additions=[t for t in d["offline"] if t<=d["observed"]]
    updated=dict(active,work=sorted(set(active["work"]+additions)))
    restarts={}
    for row in rows:
        obs=observations(updated if row["id"]==name else row,d["observed"])
        dates=set()
        for day in obs["stop"]:
            following=[t for t in obs["work"] if t>day]
            if following:
                dates.add(min(following))
        restarts[row["id"]]=sorted(dates)
    checks=[evaluate(*args,short if args[0]!="yes" else short+1,d["observed"],d["max_gap"])
            for args in d["checks"]]
    resumed=[x for _,work,stops,_ in d["checks"] if stops for x in work if stops[0]<x<=d["observed"]]
    changes=[assess(row,d["forecasts"][index],versions[index]) for row in (active,updated)]
    preference=[]
    for pair in combinations(range(5),2):
        preference.append(verdict(0 not in pair,1 in pair,2 not in pair,3 in pair))
    uncertain=["首次可證實的偏離，之前有未知階段" if "錯" in row and "未知" in row[:row.index("錯")] else None
               for row in stages]
    return dict(observations=original,stages=stages,reassessment=list(map(first,changes)),restart=[checks[9],resumed],first=list(map(first,original)),unique=len(set(ids)),
                unknown=min(unrecorded,key=("未知","未到期","錯","對","未預測").index,default=None),progress=changes[0][-1],
                helper="只有助手紀錄" if any(short<x<=d["observed"] for x in active["helper"])
                and not any(short<x<=d["observed"] for x in active["work"]) else None,
                revised=replay.trial_stages(d)==[False,True] and d["plans"][0]!=d["plans"][-1],original=d["plans"][d["sealed_plan"]],
                conflict=d["deadline"]>d["reschedule"],
                uncertain=uncertain,first_by_forecast=list(map(first,stages)),restarts=restarts,
                history=1+int(bool(additions)),not_due=evaluate("yes",[],[],None,long,short),checks=checks,
                resumed=resumed,priority=preference)


def contrast(*columns):
    need(columns and all(isinstance(c,dict) for c in columns),"columns","mapping")
    common=sorted(set.intersection(*(set(c) for c in columns)))
    if not common:
        return [],None
    values=[sum(c[q] for q in common) for c in columns]
    diff=values[1]-values[0]
    if len(values)==4:
        diff=values[3]-values[2]-diff
    return common,Fraction(100*diff,len(common))


def validity(state,reference,actual,expected,leak,score):
    if state!="done":
        return state
    if actual!=expected:
        return "invalid_inputs"
    if leak:
        return "leaked"
    if reference is None:
        return "no_reference"
    return "valid" if score is not None else "unscored"


def cross(d,alternatives=None):
    need(len(d["joint"])==2,"joint","pair")
    aligned(d,"models","available")
    aligned(d,"confirmed","importance","budgets")
    need(all(type(x) is bool for x in d["confirmed"]),"confirmed","boolean approval")
    unique(d["versions"],"versions")
    questions=d["questions"]
    need(type(d["selected"]) is int and all(r is None or 0<=d["selected"]<len(r)
         for r in d["references"]),"selected","reference answer")
    unique(d["questions"],"questions")
    aligned(d,"questions","references")
    store,design_ref,materials=bind_design(d)
    need(encode(d["design_ref"])==encode(design_ref),"cross.json design_ref","declaration mismatch")
    refs,hashes,missing=replay.binding_trace(d,store,design_ref)
    cells,states=replay.score_cells(d,store,design_ref,materials)
    common,interaction=contrast(*cells)
    pp=[contrast(cells[i],cells[j])[1] for i,j in [(0,1),(2,3),(0,2),(1,3)]]+[interaction]
    joint=[{q:x for q,x in zip(questions,r) if x is not None} for r in d["joint"]]
    subset,delta=contrast(*joint)
    usage=[]
    for plan in replay.sample_plans(d["models"],d["sources"],questions,d["budgets"],d["importance"],d["cost"]):
        need(len({tuple(v) for v in plan.values()})==1,"budgets","same questions")
        usage.append([len(next(iter(plan.values()))),sum(map(len,plan.values()))*d["cost"]])
    gap=replay.cross_cell(d["models"][0],d["models"][0] if d["available"][0] else None,
                          questions[0],refs[0],([],[]),1)
    model=d["models"][0]
    variants=[dict(reference=None),dict(executed=False),dict(materials=(hashes[0],[])),
              dict(leaked=True),dict(graded=False)]
    statuses=[]
    for change in variants:
        params=dict(model=model,actual=model,question=questions[0],reference=1,
                    output=0,materials=(hashes[0],hashes[0]))
        params.update(change)
        record=replay.cross_cell(**params)
        need(record["score"] is None,"exceptions","ineligible score")
        statuses.append(record.get("validity",record["state"]))
    statuses.append(validity("failed",1,None,1,False,None))
    need(statuses==d["exceptions"],"exceptions","coverage")
    design=[refs,d["rubric"],d["common"]]
    def revised(i):
        other=list(design)
        other[i]=alternatives[i] if alternatives is not None else None
        return digest(other)!=digest(design)
    contrasts=[]
    for group in [(0,1),(2,3),(0,2),(1,3),tuple(range(len(cells)))]:
        keys,value=contrast(*(cells[i] for i in group))
        contrasts.append(dict(questions=keys,n_common=len(keys),pp=exact(value)))
    dispatch=[len(cells) if b and sample[0] else 0 for b,sample in zip(d["confirmed"],usage)]
    return dict(full=dict(correct=[sum(c.values()) for c in cells],n=list(map(len,cells)),pp=list(map(exact,pp)),contrasts=contrasts,states=states,
                          gain=sum(cells[3][q]>cells[2][q] for q in contrasts[1]["questions"]),
                          loss=sum(cells[3][q]<cells[2][q] for q in contrasts[1]["questions"]),common=common),
                pair=[len(subset),exact(delta)],interaction=len(contrast(*joint,*cells[2:])[0]),
                empty=exact(contrast({questions[i]:v for i,v in enumerate(d["sparse"]) if v is not None},cells[0])[1]),unavailable=exact(contrast(cells[0] if d["available"][0] else {},cells[1])[1]),
                raw_warning=set(joint[0])!=set(joint[1]),plan=[len(cells),dispatch[0]],usage=usage,
                not_run=[gap.get(k) for k in ("run","output","score","reason")],
                dispatch=dispatch,history=bool(cells[0]) and len(d["versions"])>1,personal="缺少依據" if d["early_answer"] is None else "可比較",
                statuses=statuses,inputs_different=hashes[0]!=hashes[1] and all(v!="invalid_inputs" for v in states[1].values()),selected=len(refs)==len(questions),
                redesign=list(map(revised,range(3))),version_missing=missing,
                same_design=all(set(column)==set(questions) for column in states),unscored=None if "unscored" in statuses else 0,
                valid_only=len(subset))
