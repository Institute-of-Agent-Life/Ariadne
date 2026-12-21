"""Synthetic P15 temporal classification, individual stages and matched contrasts."""
from fractions import Fraction
from itertools import combinations
import replay
from common import need, utc, digest, encode
from panel import closure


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


def twin(d):
    grid=[]
    for cutoff,row in zip(d["cutoffs"],d["grid"]):
        need(min(map(utc,row))>=utc(cutoff),"grid","cutoff")
        grid.append([classify(utc(t)<utc(due),False) for t,due in zip(row,d["events"])])
    times=list(map(utc,d["schedule"]))
    need(all(a<b for a,b in zip(times,times[1:])),"schedule","seal/start/submit/reveal/decision")
    ready,published=replay.question_set(d["participation"],d["marked"],d["states"],d["action_at_reveal"],d["versions"])
    pending=sum(not x for row in d["participation"] for x in row)
    states=[fold(row[:n]) for row,n in zip(d["states"],d["action_at_reveal"])]
    opened=[i for i,s in enumerate(states) if s=="answered"]
    answered=[fold(row) for row in d["states"]]
    try:
        fold(["answer","skip"])
    except ValueError:
        invalid=True
    else:
        invalid=False
    reasons=d["reasons"]
    pairs=[]
    for i,truth in enumerate(d["person"]):
        choices=[d[k][i]==truth for k in ("early","recent")]
        why=[r[i]==reasons[-1][i] for r in reasons[:2]]
        factors=[]
        for key in ("early","recent","person"):
            factors.append({axis for j,c in enumerate(d["contexts"]) for axis in (0,1)
                            if d["contexts"][i][axis]!=c[axis] and d["contexts"][i][1-axis]==c[1-axis]
                            and d[key][i]!=d[key][j]})
        pairs.append([choices,why,[x==factors[-1] for x in factors[:2]]])
    note=d["note"]
    cut=utc(d["cutoffs"][0])
    found=utc(note["formed_at"])<=cut<utc(note["ingested_at"])
    candidates=[i for i,x in enumerate(d["subjects"]) if x==note["anchor"] and
                utc(d["events"][i])>utc(note["formed_at"])]
    amendment=replay.amend(d)
    graph=d["graph"]
    direct=[k for k,v in graph.items() if d["base"] in v]
    affected=closure(graph,direct)
    runs=[]
    for budget in d["budgets"]:
        runs.append(sum(sum(d["costs"][:i+1])<=budget for i in range(len(affected))))
    shared=d["reasons_shared"]
    prior=d["prediction"]==d["today"]
    reveal=times[4]
    sealed=[replay.sealed_question("group",d["questions"][0],d["schedule"][-1],
            {"choice":d["prediction"],"route":path},False,False) for path in d["projections"]]
    orphan=replay.sealed_question("group",d["questions"][0],d["schedule"][-1],
                                   {"choice":d["prediction"]},True,True,False)
    blank=list(reasons[0])
    blank[d["blank"]]=None
    return dict(grid=grid,recorded=[utc(t).day for t in d["grid"][0][::2]],
                chronological=times==sorted(times),hidden=times[2]<reveal,history=times[-1]>reveal,
                peek=[i for i,v in enumerate(shared) if v==shared[d["peek"]]],
                trace=[d["actual"]==d["today"],prior,bool(d["independent"]),len(set(d["paths"]))],
                leaked=d["today"] in d["summary"],unanswered=None if d["unanswered"] is None else prior,
                visible=[sum(utc(t)<=utc(c) for t in d["events"]) for c in d["cutoffs"]],
                ready=ready,missing=pending,opened=published,orphan=orphan is not None,readings=sum(set(row)=={"set","question","due","sealed"} for row in sealed),
                classes=[classify(*row) for row in d["classification"]],new_set=len(set(d["versions"]))>1,
                legal=sum(len(row) for row in d["states"]),illegal=invalid,
                blocked=any(fold(row[:-1])=="pending" for row in d["states"]),
                after_group=opened if states!=answered else [],reset="predicting" if pending else "ready",
                late=times[-1]>times[2],matched=pairs,
                correct=[q for q,r in zip(d["questions"],pairs) if r[0][0]],
                different=[q for q,r in zip(d["questions"],pairs) if not r[0][0] and not r[2][0]],
                reason_pair=[r[0] for r in reasons[:2]],blank="待核實" if not blank[d["blank"]] else None,
                prospective_pair=sum(classify(times[1]<times[-1],False)=="prospective" for _ in d["versions"]),
                old_intact=utc(note["ingested_at"])>cut,late_found=found,excluded_unknown=d["unknown"] is None,
                candidates=amendment['candidates'],direct=amendment['direct'],indirect=amendment['indirect'],
                unrelated="無關" not in affected,preview_versions=int(not candidates),
                pending=None in d["choices"],stale=replay.amend_binding(d["binding"],note,d["base"],candidates,graph),
                excluded="另案" not in affected,rerun=amendment['rerun'],remaining=amendment['remaining'],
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
    start,short,long=d["plan"]
    def assess(row,pred):
        out=[]
        for stage,f in zip(("want","decide","start","continue"),pred):
            cont=stage=="continue"
            work=row["work"] if cont else ([] if row[stage] is None else [row[stage]])
            kind=(("yes" if f=="yes" else "stop") if cont else ("by" if f=="yes" else "no")) if f else None
            deadline=(long if f=="yes" else short) if cont else start
            out.append(evaluate(kind,work,row["stop"] if cont else [],None,deadline,d["observed"],d["max_gap"]))
        return out
    def first(result):
        return next((k for k,v in zip(["want","decide","start","continue"],result) if v=="錯"),None)
    rows=d["episodes"]
    stages=[assess(rows[0],p) for p in d["forecasts"]]
    original=[assess(row,d["forecasts"][0]) for row in rows[:3]]
    active=rows[3]
    updated=dict(active,work=sorted(active["work"]+d["offline"]))
    checks=[evaluate(*args,short if args[0]!="yes" else short+1,d["observed"],d["max_gap"])
            for args in d["checks"]]
    resumed=[x for _,work,stops,_ in d["checks"] if stops for x in work if x>stops[0]]
    changes=[assess(row,d["forecasts"][1]) for row in (active,updated)]
    preference=[]
    for pair in combinations(range(5),2):
        preference.append(verdict(0 not in pair,1 in pair,2 not in pair,3 in pair))
    pending_history=original[-1][:3]+[stages[0][-1]]
    first_error=pending_history.index("錯") if "錯" in pending_history else 0
    return dict(stages=stages,reassessment=list(map(first,changes)),restart=[checks[9],resumed],first=list(map(first,original)),unique=len({rows[0]["id"] for _ in stages}),
                unknown=original[-1][-1],helper="只有助手紀錄" if any(x>short for x in active["helper"])
                and not any(x>short for x in active["work"]) else None,
                revised=replay.trial_stages(d)==[False,True] and d["plans"][0]!=d["plans"][-1],original=d["plans"][0],
                conflict=d["deadline"]>d["reschedule"],
                uncertain="首次可證實的偏離，之前有未知階段" if "未知" in pending_history[:first_error] else None,
                history=len(changes),not_due=evaluate("yes",[],[],None,long,short),checks=checks,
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


def cross(d):
    questions=d["questions"]
    refs,hashes,missing=replay.binding_trace(d)
    cells=replay.score_cells(d)
    common,interaction=contrast(*cells)
    pp=[contrast(cells[i],cells[j])[1] for i,j in [(0,1),(2,3),(0,2),(1,3)]]+[interaction]
    joint=[{q:x for q,x in zip(questions,r) if x is not None} for r in d["joint"]]
    subset,delta=contrast(*joint)
    usage=[]
    for plan in replay.sample_plans(d["models"],d["sources"],questions,d["budgets"],d["importance"],d["cost"]):
        need(len({tuple(v) for v in plan.values()})==1,"budgets","same questions")
        usage.append([len(next(iter(plan.values()))),sum(map(len,plan.values()))*d["cost"]])
    gap=replay.cross_cell(d["models"][0],d["models"][0] if d["available"][0] else None,
                          questions[0],refs[0],([],[]),None)
    model=d["models"][0]
    variants=[dict(reference=None),dict(executed=False),dict(materials=(hashes[0],hashes[1])),
              dict(leaked=True),dict(graded=False)]
    statuses=[]
    for change in variants:
        params=dict(model=model,actual=model,question=questions[0],reference=refs[0],
                    output=d["cells"][0]["output"][0],materials=(hashes[0],hashes[0]))
        params.update(change)
        record=replay.cross_cell(**params)
        need(record["score"] is None,"exceptions","ineligible score")
        statuses.append(record.get("validity",record["state"]))
    statuses.append(validity("failed",1,None,1,False,None))
    need(statuses==d["exceptions"],"exceptions","coverage")
    design=[refs,d["rubric"],d["common"]]
    def revised(i):
        other=list(design)
        other[i]=None
        return digest(other)!=digest(design)
    need(all(p.denominator==1 for p in pp),"full.pp","fractional benchmark")
    return dict(full=dict(correct=[sum(c.values()) for c in cells],n=list(map(len,cells)),pp=list(map(int,pp)),
                          gain=sum(cells[3][q]>cells[2][q] for q in common),
                          loss=sum(cells[3][q]<cells[2][q] for q in common),common=common),
                pair=[len(subset),int(delta)],interaction=len(contrast(*joint,*cells[2:])[0]),
                empty=contrast({},cells[0])[1],unavailable=contrast(cells[0] if d["available"][0] else {},cells[1])[1],
                raw_warning=set(joint[0])!=set(joint[1]),plan=[len(cells),len(cells)*d["confirmed"][0]],usage=usage,
                not_run=[gap.get(k) for k in ("run","output","score","reason")],
                history=bool(cells[0]) and len(d["versions"])>1,personal="缺少依據" if "no_reference" in statuses else None,
                statuses=statuses,inputs_different=hashes[0]!=hashes[1],selected=len(refs)==len(questions),
                redesign=list(map(revised,range(3))),version_missing=missing,
                same_design=len({len(c) for c in cells})==1,unscored=None if "unscored" in statuses else 0,
                valid_only=len(subset))
