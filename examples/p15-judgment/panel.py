"""Independent synthetic panel, paired repeats and branches."""
from decimal import Decimal as D
from itertools import combinations
from collections import Counter
from fractions import Fraction
import replay
from records import amounts, aligned, unique, width, exact, execution, events, Versions, decide
from common import digest
from common import need, encode, utc
import re


def rank(authors, invites, ratings, known=(), invalid=()):
    need(authors and invites and len(set(invites))==len(invites), "invited","unique raters")
    need(set(authors)==set(ratings),"scores","proposal coverage")
    totals = Counter()
    means = {}
    values = {}
    for key,author in authors.items():
        pair = [[],[]]
        rows = ratings[key]
        need(set(rows)<=set(invites),"rater","not invited")
        for who in invites:
            totals["invited"]+=1
            score = rows.get(who)
            if who in rows and score!="cannot_judge":
                need(type(score) is int and 0<=score<=100, "scores."+key,"integer scale")
            reason = ("absent" if who not in rows else "invalid" if who in invalid else
                      "known_result" if who in known else "cannot_judge" if score=="cannot_judge"
                      else "valid")
            totals[reason]+=1
            if reason!="valid":
                continue
            pair[1].append(score)
            if who!=author:
                pair[0].append(score)
        av = [D(sum(s))/len(s) if s else None for s in pair]
        values[key]=av
        delta=av[1]-av[0] if None not in av else None
        means[key]=[len(s) for s in pair]+[format(x,".2f") if x is not None else None for x in av+[delta]]
    def ordering(i):
        return sorted([k for k in values if values[k][i] is not None], key=lambda k:-values[k][i])
    ranks={name:{k:1+sum(values[x][i]>values[k][i] for x in ordering(i))
                 for k in ordering(i)} for i,name in enumerate(("primary","inclusive"))}
    return dict(ranks=ranks,primary=ordering(0),inclusive=ordering(1),means=means,
                counts=[sum(m[i] for m in means.values()) for i in [1,0]],absent=totals["absent"]),{
                    k:totals[k] for k in "invited absent invalid cannot_judge known_result valid".split()}


def material_terms(text):
    normalized=re.sub("僅限|限於","只限",text)
    return re.findall(r"只限[^，。！？；、：,.;!?（）()\s]+|[（(][^（）()，,]+[，,]\s*\d{4}[）)]|"
                      r"不|非|無|未|[+-]?[0-9]+(?:\.[0-9]+)?%?|\[[^]]+\]|【[^】]+】|@\w+",normalized)


def paired(records,people,query,trace=None):
    groups=set()
    submitted=set()
    valid={True:{},False:{}}
    unknown=0
    seats=set()
    filtered=set()
    for row in records:
        seat=row["seat"]
        need(people.get(seat)=="seat","series.seat","ineligible")
        case=(row["question"],row["material"])
        version=row["version"]
        condition=row["prior"]
        need(type(condition) is bool,"series.prior","binary condition")
        need(row["answers"],"series.answers","empty")
        for n,answer in enumerate(row["answers"],1):
            attempt=answer if isinstance(answer,dict) else dict(rep=n,attempt=1,value=answer)
            ident=execution(row["study"],"initial","with" if condition else "without",
                            attempt["rep"],seat,attempt["attempt"])
            unique=encode(ident)
            need(unique not in submitted,"series","duplicate execution")
            submitted.add(unique)
            value=attempt["value"]
            if value is None:
                continue
            need(type(value) is int and value in (0,1),"series.answers","binary")
            if version is None:
                unknown+=1
                seats.add(seat)
                continue
            key=(row["study"],case,version,seat,ident["rep"])
            groups.add(case)
            need(key not in valid[condition],"series.answers","duplicate valid repeat")
            valid[condition][key]=value
            if all(row[k]==v for k,v in query.items()):
                filtered.add((condition,key))
    if trace is not None:
        trace.extend(map(list,sorted({key[1] for _,key in filtered})))
    left,right=valid.values()
    common=left.keys() & right.keys()
    delta=Fraction(100*sum(left[k]-right[k] for k in common),len(common)) if common else None
    split=[[sum(v.values()),len(v)] for v in (left,right)]
    return dict(cases=len(groups),valid=len(left)+len(right),pp=exact(delta),by_condition=split,
                unknown=unknown,filtered=len(filtered),groups=len(seats),n_paired=len(common),
                rates=[exact(Fraction(a,b)) if b else None for a,b in split],
                warning="不能直接相減",gap=None if common else "沒有共同有效的重複",
                origins=sorted({k[1][0] for _,k in filtered}))


def rating_records(d):
    """Expand a score sheet into immutable rating inputs, one per participant."""
    store=Versions()
    study=d.get("study",d["review"])
    for proposal,author in d["authors"].items():
        store.put(study,"panel_material",proposal,1,dict(author=author))
    dimension=d["rubrics"][0]
    rubric=store.put(study,"rubric",dimension,1,dict(dimension=dimension))
    panel_ref=store.put(study,"panel_study",d["review"],1,
                        dict(judges=d["participating"],rubric=rubric))
    known={r["seat"] for r in d["exposures"] if r["kind"]=="result"}
    need(len(d["submit"])==len(d["invited"]),"submit","missing seat")
    rows=[]
    for proposal,values in d["scores"].items():
        need(len(values)==len(d["invited"]),"scores."+proposal,"one column per rater")
        for i,who in enumerate(d["invited"]):
            rows.append(dict(panel=panel_ref,round="anonymous_options",condition="independent",
                             rep=1,rubric=rubric,item_version=1,rater=who,proposal=proposal,
                             dimension=dimension,score=values[i],known_result=who in known,
                             reason=None,at=d["submit"][i]))
    return store,rows


def read_ratings(store,rows,d):
    """Read one rating stratum. Resolve versions before grouping and counting."""
    fields=set("panel round condition rep rubric item_version rater proposal dimension score known_result reason at".split())
    known={r["seat"] for r in d["exposures"] if r["kind"]=="result"}
    ratings={key:{} for key in d["authors"]}
    cohort=None
    for i,row in enumerate(rows):
        path=f"panel.json rating.{i}"
        need(type(row) is dict and set(row)==fields,path,"rating fields")
        panel=store.get(row["panel"],"panel_study")
        rubric=store.get(row["rubric"],"rubric")
        need(row["rubric"]==panel["rubric"] and row["dimension"]==rubric["dimension"],
             path+".rubric","different rubric or dimension")
        who,key=row["rater"],row["proposal"]
        need(isinstance(who,str) and who in panel["judges"] and who in d["participating"]
             and d["people"].get(who) in ("researcher","seat"),path+".rater","ineligible")
        need(isinstance(key,str) and key in ratings,path+".proposal","unknown proposal")
        need(type(row["item_version"]) is int and row["item_version"]>0,path+".item_version","positive version")
        ref=dict(study=row["panel"]["study"],kind="panel_material",id=key,
                 version=row["item_version"],sha256=digest(dict(author=d["authors"][key])))
        need(store.key(ref) in store.objects,path+".item_version","unregistered proposal")
        store.get(ref,"panel_material")
        execution(row["panel"]["id"],row["round"],row["condition"],row["rep"],who)
        group=[row[k] for k in ("panel","rubric","round","condition","rep","item_version")]
        if cohort is None:
            cohort=group
        need(cohort==group,path,"mixed submissions")
        need(who not in ratings[key],path,"duplicate rater for proposal")
        need(row["known_result"] is (who in known),path+".known_result","exposure mismatch")
        need(utc(row["at"])<utc(d["reveal"]),path+".submit","reveal before submission")
        ratings[key][who]=row["score"]
    need(ratings and all(set(v)==set(d["invited"]) for v in ratings.values()),"scores","missing rater")
    return ratings


def panel(d):
    aligned(d,"opinions","reasons","authors")
    unique(d["rubrics"],"rubrics")
    unique(d["labels"],"labels")
    need(len(d["labels"])>=3 and set(d["labels"])<={None,*d["authors"].values()},"labels","anonymous and authors")
    people=d["invited"]
    need(d["missing"] in people and all(x in people for x in d["blind"].values()),"blind/missing","invited")
    need(all(type(x) is dict and x.get("seat") in people and x.get("kind") in ("contaminated","result")
             for x in d["exposures"]),"exposures","seat and kind")
    authors=d["authors"]
    need(set(d["people"])==set(people) and all(d["people"][k] in ("researcher","seat") for k in people)
         and all(d["people"].get(a)=="seat" for a in authors.values()),"people","eligible raters")
    need(set(d["participating"])==set(people) and len(d["participating"])==len(people),
         "participating","invitation mismatch")
    store,rows=rating_records(d)
    scores=read_ratings(store,rows,d)
    original=encode([scores,d["decision"]])
    invalid=[r["seat"] for r in d["exposures"] if r["kind"]=="contaminated"]
    known=[r["seat"] for r in d["exposures"] if r["kind"]=="result"]
    first,denominator=rank(authors,people,scores,known,invalid)
    proposals=sorted(authors,key=lambda k:people.index(authors[k]))
    need(len(proposals)>=2,"authors","self-score and blind comparison")
    target,other=proposals[:2]
    altered={k:v.copy() for k,v in scores.items()}
    altered[target][authors[target]]=d["change"]
    absent={k:v.copy() for k,v in scores.items()}
    del absent[target][d["missing"]]
    flags=d["blind"]
    blind=absent[other].copy()
    blind.pop(flags["absent"])
    blind[flags["cannot"]]="cannot_judge"
    counts=rank({other:authors[other]},people,{other:blind},[flags["known"]])[1]
    trace=[]
    memory=paired(d["series"],d["people"],dict(d["filter"],task=d["task"]),trace)
    agree=[k for k,v in zip(proposals,d["opinions"]) if v==d["decision"]]
    supported=[k for k,v in zip(proposals,d["reasons"]) if v==d["finding"]]
    follow=[d["finding"] if permitted else "缺口" for permitted in d["permissions"]]
    verifiable=[d["finding"] in p for p in d["predictions"]]
    if False in verifiable:
        follow.append("推演")
    unchanged=original==encode([scores,d["decision"]])
    details={authors[k]:dict(agreement=k in agree,initial=r,reviewed=k in supported,
                 dispute=k not in agree,unknown=d["unknown"] not in d["finding"])
             for k,r in zip(proposals,d["reasons"])}
    styles=[material_terms(s)!=material_terms(d["texts"][0]) for s in d["texts"]]
    material={"署名":d["labels"][1],"證據":[]}
    def attribution(changes):
        altered=dict(material)
        if "署名" in changes:
            altered["署名"]=d["labels"][2]
        if "證據" in changes:
            altered["證據"]=[d["finding"]]
        factors=[key for key in material if material[key]!=altered[key]]
        return factors[0] if len(factors)==1 else "無法歸於單一因素"
    return dict(ranking=first,denominator=denominator,details=details,
                track_back=trace,
                follow_checks=[permitted and v for v in verifiable for permitted in d["permissions"]],
                agreement_count=len(agree),hundred=rank(authors,people,altered,known,invalid)[0],
                missing=rank(authors,people,absent,known,invalid)[0],blind=counts,
                self_count=first["counts"][0]-first["counts"][1],
                hidden=[utc(t)<utc(d["reveal"]) for t in d["submit"]],
                rubric_groups=len(set(d["rubrics"])),original=unchanged,memory=memory,
                paused_paper=d["control"]=="pause" and d["paper"]==d["schedule"],
                from_review=d["review"].startswith("review-") and bool(memory["filtered"]),agreement=agree,
                supported=supported,unsupported=[k for k in agree if k not in supported],
                unknown_reason=[r for r in [d["unknown"]] if r not in d["finding"]],
                follow=follow,verifiable=verifiable,follow_origin=next((k for k in proposals if k not in agree),None),
                mainline=unchanged,styles=styles,
                controls=styles.count(False)*len(d["labels"]),
                self_unchanged=unchanged and authors[target]!=d["labels"][-1],
                attributes=list(map(attribution,d["factors"])))


RULES = dict(rounds="round",submit="initial",absent="absent",seal="sealed",lookback="own",
             question="anonymous",revise="revised",materials="new_round",discussions="discussion",
             recommend="recommendation",open="revealed")


def write_round(writes,event,study,config):
    ident=event.get("request_id")
    need(isinstance(ident,str) and ident,"log.request_id","nonempty")
    if ident in writes:
        need(encode(writes[ident])==encode(event),"log.request_id","different retry")
        return writes[ident]
    op=event["op"]
    roles=dict.fromkeys(RULES,("researcher","seat"))
    roles.update(dict.fromkeys(("rounds","materials","discussions","open"),("researcher",)))
    roles.update(seal=("system",),absent=("researcher","system"))
    need(op in roles and event["actor"] in roles[op],"log."+str(op)+".actor","operation role")
    prior=[r["op"] for r in writes.values()]
    need(type(event["seq"]) is int and event["seq"]==len(prior)+1,"log.seq","append order")
    order=list(RULES)
    need((not prior and op=="rounds") or (prior and prior[-1]=="absent" and op=="submit") or
         (prior and order.index(op)>=order.index(prior[-1]) and
          (op not in prior or op in ("submit","absent")) and
          (op in ("submit","absent","seal") or "seal" in prior)),
         "log."+op,"invalid transition")
    seats=config["seats"]
    completed={r["execution"]["seat"] if r["op"]=="submit" else r["seat"]
               for r in writes.values() if r["op"] in ("submit","absent")}
    if op=="seal":
        need(completed==set(seats),"log.seal","incomplete participants")
    if op in ("submit","absent"):
        if op=="submit":
            row=event.get("execution",{})
            seat=row.get("seat")
            need(seat in seats and row==execution(study,config["round"],config["condition"],
                 row.get("rep"),seat,row.get("attempt")),"log.submit.execution","foreign identity")
        else:
            seat=event.get("seat")
            if event["actor"]=="system":
                need(event.get("at") and config.get("absent_after") and utc(event["at"])>=utc(config["absent_after"]),
                     "log.absent.at","deadline evidence required")
        need(seat in seats and seat not in completed,"log."+op,"absent, duplicate or unknown seat")
    writes[ident]=event.copy()
    return writes[ident]


def rounds(d):
    aligned(d,"rounds","extras")
    aligned(d,"modes","discussion_reads")
    aligned(d,"order","roles")
    width(d["opposite"],2,"opposite")
    need(len(d["opposite"])==2,"opposite","direction pair")
    width([d["challenge"],d["response"],d["preference"]],3,"dialogue")
    need(set(d["modes"])<=set("swap random free limited".split()) and "swap" in d["modes"],
         "modes","discussion types")
    unique(d["modes"],"modes")
    need(type(d["confirmed"]) is bool,"confirmed","boolean approval")
    allowed=["問題","證據"]
    contaminated=[]
    need(set(d["order"])==set(d["seats"]) and d["author"] in d["order"],"order","participants")
    need(d["rounds"]==list(dict.fromkeys(d["rounds"])),"rounds","distinct")
    need(d["challenge"][:2]==d["response"][:2][::-1] and d["challenge"][2] in d["issues"],
         "challenge","question and response")
    need(all(set(c)<=set(d["history_parts"]) for c in d["conditions"]),"conditions","unknown material")
    unique(d["log_round"]["seats"],"log_round.seats")
    writes={}
    for row in d["log"]:
        write_round(writes,row,d["study"],d["log_round"])
    log=[r["op"] for r in writes.values()]
    need(log and list(dict.fromkeys(log))==d["transitions"],"log","declared transitions")
    saved=encode(writes)
    for row in d["log"]:
        write_round(writes,row,d["study"],d["log_round"])
    replay_once=saved==encode(writes)
    additions={"open":[],"anonymous_options":["匿名方案"],"sources_revealed":["來源"],"outcome":["結果"]}
    seen=set()
    sizes=[]
    extra=[]
    history={}
    exposed={}
    diagnosis=[]
    gaps=[]
    reconsider=[]
    need(d["shared"],"shared","missing question")
    need(set(d["roles"])=={"支持","反對","審稿"},"roles","discussion assignment")
    for i,stage in enumerate(d["rounds"]):
        need(stage in additions,"rounds","stage")
        allowed+=additions[stage]
        prior=[]
        for row in d["attempts"]:
            if row["round"]!=stage:
                continue
            seat=row["seat"]
            need(row["session"] not in seen,"attempts.session","old session")
            seen.add(row["session"])
            if row["received"]!=allowed or set(d["shared"])-set(allowed):
                contaminated.append(row["session"])
            ident=execution(d["study"],stage,"independent",1,seat)
            need(encode(row["identity"])==encode(ident),"attempts.identity","execution mismatch")
            need(row["revisit"]==history.get(seat),"attempts.revisit","own prior only")
            need(row["basis"] in d["evidence"],"attempts.basis","missing evidence")
            earlier=exposed.get(seat,False)
            history[seat]=row["initial"]
            exposed[seat]=row["session"] in contaminated
            prior.append(seat)
            if exposed[seat]:
                continue
            if row["basis"] in d["supplement"] and row["initial"]=="解除":
                diagnosis.append(seat)
            if row["initial"]=="推廣" and "可比性" not in allowed:
                gaps.append(seat)
            # The log keeps an exposed opinion, but it cannot ground a later revision.
            if row["initial"]!=row["revised"] and not earlier:
                reconsider.append([row["revisit"],row["initial"],row["revised"]])
        need(prior==d["seats"],stage,"complete seats")
        extra.append(d["extras"][i] not in allowed)
        sizes.append(len(allowed))
    def exposure_for(condition,received):
        planned=set(d["whitelist"][condition])
        if {digest(v) for v in received}!={digest(v) for v in planned}:
            return "contaminated"
        if condition in ("with","opposite_history"):
            return "treatment"
        return "independent"
    fields=d["arms"]
    base=set(fields["without"])
    exposure=[]
    for key in ["with","without","opposite_history"]:
        exposure.append(exposure_for(key,fields[key]))
    left,right=d["opposite"]
    looks=[visibility for row in d["attempts"]
           for visibility in [replay.visibility("lookback",d["rounds"].index(row["round"]),
            row["seat"],row["received"],d["seats"],d["seats"])]]
    pre=[replay.visibility("initial",1,actor,d["shared"],d["seats"][:1],d["seats"])
         for actor in [d["seats"][0],"我"]]
    isolated=not contaminated
    valid=[r for r in d["attempts"] if r["session"] not in contaminated]
    leak=any(v[1] in d["leaked"] for v in (left,right))
    need(all(not r["read"] or r["closed"] for r in d["discussion_reads"]),
         "discussion_reads","visibility before close")
    return dict(clean=len(seen)-len(contaminated),contamination=contaminated,
                leak_valid=not leak,discussion_hidden=not any(r["read"] for r in d["discussion_reads"] if not r["closed"]),
                disagreement=len({r["revised"] for r in valid if r["round"]==d["rounds"][-1]}),
                valid_arms=sum(x!="contaminated" for x in exposure),receipts=[len(r["received"]) for r in d["attempts"]],extra_invalid=extra,
                exposed=bool(set(d["old"])-set(d["shared"])),other_rounds=len(d["other"]),
                unchanged=d["rounds"][:len(d["other"])]==d["other"],diagnosis=diagnosis,gap=gaps,
                dialogue=d["response"][:2]==d["challenge"][1::-1] and d["response"][2]=="待證",
                revisions=len(reconsider),isolated=isolated,
                own_only=sum("prior/"+r["seat"] in v for r,v in zip(d["attempts"],looks)),
                no_history=sum(r["received"]==v for r,v in zip(d["attempts"],looks)),reconsider=reconsider[0] if reconsider else None,
                supplemental=bool(diagnosis),formal=d["confirmed"] and bool(diagnosis),
                parallel=[s in {"核心","異常"} for s in d["triggers"]],
                matched=all(set(v)-{"舊意見","反向"}==base for v in fields.values()),exposure=exposure,
                contaminated=exposure_for("without",fields["without"]+["舊意見"])=="contaminated",
                confounded=sorted((base|{d["extra"]})-base),causal=len(reconsider)>1 and len(set(exposure))==1,
                history_sizes=list(map(len,d["conditions"])),direction_only=left[0]==right[0] and left[1]!=right[1],
                leak=any(v[1] in d["leaked"] for v in (left,right)),
                export_isolated=left[0]=="模擬" and right[0] not in d["history"],
                blind=[x==d["shared"] and isolated for x in pre],
                transitions=[RULES[op] for op in log],replay_once=replay_once,
                distinct=len(set(map(encode,writes.values())))==len(writes),**replay.experiments(d))


def ratio(text):
    need(isinstance(text,str) and re.fullmatch(r"(0|[1-9][0-9]*)(\.[0-9]+)?",text),"delta","decimal")
    return Fraction(text)


def stopping(seq,w,minimum,delta,cap,attempts,manual=False,budget=True):
    clean=seq.replace("-","")
    n=len(clean)
    if manual:
        return "paused_manual"
    if not budget:
        return "paused_budget"
    if seq.endswith("-----"):
        return "paused_failures"
    if n>=cap or len(seq)>=attempts:
        return "unstable"
    if n>=max(minimum,2*w):
        last,prev=Counter(clean[-w:]),Counter(clean[-2*w:-w])
        best=max(sorted(last),key=last.get)
        if (max(abs(last[k]-prev[k]) for k in set(clean))<=delta*w and
                abs(Fraction(last[best],w)-Fraction(clean.count(best),n))<=delta):
            return "stable_share"
    return "continue"


def activity(units,progress,judge):
    """Active units at each point. A unit is one seat in one comparison set, given by the
    executed answers of its arms, so a prepared answer behind a stop is never read."""
    return [replay.active_units({key:[judge(arm[:n]) for arm in arms] for key,arms in units.items()})
            for n in progress]


def stop(d):
    need(len(d["pair"])==2,"pair","conditions")
    need(d["modes"] and set(d["modes"])<=set(["fixed","auto"]),"modes","mode")
    def judge(s,**kw):
        return stopping(s,d["window"],d["minimum"],ratio(d["delta"]),d["cap"],d["attempts"],**kw)
    need(type(d["window"]) is int and d["window"]>0,"window","positive")
    amounts(d["budgets"],"budgets")
    amounts(d["batch"],"batch")
    amounts(d["progress"],"progress")
    stats=[]
    counts=[]
    runs=[]
    for idx,s in enumerate(d["series"]):
        need(s and set(s)<=set("01-"),"series","binary attempts")
        executions=[]
        state="continue"
        for i in range(1,len(s)+1):
            executions.append(dict(seq=i,op="attempt",actor="seat",answer=s[i-1]))
            state=judge(s[:i])
            if state!="continue":
                break
        recorded=d.get("executions",{}).get(str(idx),executions)
        need(len(recorded)>=i,"series","incomplete execution log")
        for event in events(recorded,{"attempt":["seat"]},"series"):
            n=event["seq"]
            need(n<=i,"series","execution after stop")
            need(event["answer"]==s[n-1],"series","execution mismatch")
        runs.append("".join(r["answer"] for r in recorded))
        clean=s[:i].replace("-","")
        counts.append([len(clean),i-len(clean)])
        stats.append([state,i,state=="stable_share" and max(Counter(clean).values())*4<3*len(clean)])
    pairs=replay.repeated(["with","without"],d["pair"])
    empty=replay.repeated(["with","without"],[d["pair"][0][1:],d["pair"][1][1:]])
    # The series are separate cases. The progress points follow the first unless units assigns arms.
    units=d.get("units",{"seat":[0]})
    active=[bool(keys) for keys in activity({k:[runs[i] for i in v] for k,v in units.items()},d["progress"],judge)]
    priority=[]
    # Each pair meets both conditions by construction, starting from a settled run.
    settled="0"*max(d["minimum"],2*d["window"])
    for a,b in combinations(range(5),2):
        cases=(a,b)
        s=settled
        if 3 in cases:
            s="0"*d["cap"]
        if 2 in cases:
            s+="-----"
        priority.append(judge(s,manual=0 in cases,budget=1 not in cases))
    return dict(counts=counts,alternate=stats[0],volatile=stats[1],converged=stats[2],failures=stats[3][:2],
                continuing=stats[-1][0],resumed=stats[0][1] if d["modes"][-1]=="auto" else d["progress"][0],
                budget=[judge("",budget=v>=sum(d["batch"])) for v in d["budgets"]],
                pairs=list(pairs),unpaired=empty[1],
                active=active,
                paused_both=any(d["paused"]),priority=priority)


def closure(graph, roots):
    reached=set(roots)
    while True:
        more={k for k,v in graph.items() if reached.intersection(v)}-reached
        if not more:
            return reached
        reached.update(more)


def branches(d):
    width(d["changes"],3,"changes")
    need(type(d["confirmed"]) is bool,"confirmed","boolean approval")
    need(all(type(x) is int and x in (0,1) for row in d["changes"] for x in row),"changes","binary")
    width(d["evidence"],3,"evidence")
    need(len(d["paths"])==2 and len(d["intervention"])==4,"paths","two paths and factorial design")
    need(len(d["clocks"])>=2,"clocks","comparison")
    graph=d["graph"]
    timeline=d["chronological"]
    unique(timeline,"chronological")
    need(d["origin"] in graph and d["origin"] in timeline,"graph","missing source")
    cut=timeline.index(d["origin"])
    need(cut+1<len(timeline)-1,"chronological","missing revision or decision")
    decision=timeline[-1]
    revision=timeline[cut+1]
    need(graph.get(decision) and graph.get(revision),"graph","missing source")
    registry=Versions()
    refs={}
    need(set(d["choices"])<={"wait_me","fix_original","explore"},"choices","operation")
    need(all(set(v)<=graph.keys() for v in graph.values()),"graph","missing source")
    # The chronology only covers the historical path. Descendants outside
    # that path must also form a DAG, including material excluded on replay.
    pending=set(graph)
    while pending:
        roots={key for key in pending if pending.isdisjoint(graph[key])}
        need(roots,"graph","cycle through "+str(sorted(pending)))
        for key in roots:
            refs[key]=registry.put(d.get("study","research"),"panel_material",key,1,
                                   dict(text=key,sources=[refs[x] for x in graph[key]]))
        pending-=roots
    for i,key in enumerate(d["chronological"]):
        need(key in graph and set(graph[key])<=set(d["chronological"][:i]),"graph","later source")
    origin=d["origin"]
    removed=closure(graph,[origin])
    visible=set(graph)-removed
    recovery=d["rediscovery"]
    source=recovery["source"]
    need(type(source) is str and source and source in d["materials"] and source not in graph,
         "rediscovery.source","unknown or dependent")
    material=d["materials"][source]
    need(material["evidence"]==recovery["evidence"] and utc(material["available_at"])<=utc(recovery["at"]),
         "rediscovery.at","independent evidence unavailable")
    need(len(d["supply"])==len(d["paths"]) and all(t is None or utc(d["step_at"])<=utc(t)<=utc(recovery["at"]) for t in d["supply"]),
         "supply","material after rediscovery.at")
    need(d["actors"][0:3]==[d["actors"][0]]*3,"actors","role and independent review")
    need(d["positions"][0]!=d["positions"][1] and d["positions"][1]!=d["positions"][2],
         "positions","swap and independent recommendation")
    need(set(d["links"])<=set(["temporal","experimental","stated"]),"links","basis")
    need(utc(recovery["at"])>=utc(d["step_at"]) and recovery["source"] not in graph
         and recovery["evidence"] in graph[origin],"rediscovery.at","independent source after cut")
    for channel in ("copy","search","paragraph","summary"):
        path="reads."+channel
        names=d["reads"][channel]
        need(set(names)<=visible,path,"excluded closure")
        need(set(names)<=set(timeline[:cut]),path,"after cut")
        recorded=d.get("received_refs",{}).get(channel,[refs[name] for name in names])
        for ref in recorded:
            try:
                registry.get(ref,"panel_material")
            except ValueError as error:
                need(False,path,str(error))
        need(recorded==[refs[name] for name in names],path,"material mismatch")
    for p in d["planned"]:
        need(p["executed"] or p["value"] is None,"planned.value","not run")
    need(d["starts"] and len(d["starts"])==len(d["changes"]) and
         set(d["starts"])=={d["start_week"]},"starts","same origin")
    need(len(d["actors"])==len(d["positions"]) and d["actors"][-1]!=d["actors"][0],
         "actors","researcher decision")
    need(len(set(e["cause"] for e in d["explanations"]))==len(d["explanations"]),
         "explanations.cause","distinct explanations")
    arms=d["intervention"]
    options=d["options"]
    actual=d["positions"][-1]
    choices={"wait_me":"waiting_choice","fix_original":actual,"explore":len(options)}
    paths=d["paths"]
    trial=d["changes"]
    axes=["期限","時間","協助"]
    need(all(e["cause"] and set(e["against"]+e["supports"])<=set(d["sources"])
             for e in d["explanations"]),"explanations","missing source")
    need(all(set(row)<=set(d["intervention"][-1]) for row in d["intervention"][:-1]),
         "intervention","factorial sources")
    evidence,interpretation=map(set,arms[1:3])
    need(evidence and interpretation and evidence.isdisjoint(interpretation),"intervention","distinct factors")
    need(all(d["people"].get(a)=="seat" for a in d["actors"][:-1]),"actors","unregistered speaker")
    need(all(x in d["people"] for x in d["actors"]),"actors","unregistered")
    authorized=decide(d["people"][d["actors"][-1]],"adopt")=="ok"
    adopted=authorized and d["confirmed"] and bool(d["choices"])
    trial_result=replay.fork(trial,d["outcomes"],d["stop"],d["evidence"],d["start_week"],d["trace"],d["edit"])
    need(any(a!=b for a,b in zip(*paths)) and any(a==b for a,b in zip(*paths)),"paths","comparison")
    return dict(disputed_steps=[i for i,(a,b) in enumerate(zip(*paths),1) if a!=b],
                duration_claim=d["months"]>0 and bool(d["reason"]),joint_causes=sorted(e["cause"] for e in d["explanations"]),
                duration_match=d["months"]==d["horizon"],trace=[graph[decision][0],graph[revision][0],revision],
                adjacent="stated" if d["chronological"][-2] in graph[decision] else "temporal",
                versions=len(d["links"]),decision=actual,
                divergence=next(i+1 for i,(a,b) in enumerate(zip(*paths)) if a!=b),
                original=d["supply"][0] is None,unresolved=paths[0]!=paths[1],
                without_choice=actual if adopted else None,
                arms=[[bool(evidence.intersection(arm)),bool(interpretation.intersection(arm))] for arm in arms],
                matched=arms[1]+arms[2]==arms[3],tone=[("限" in t)!=("限" in d["tone"][0]) for t in d["tone"][1:]],
                removed=sorted(removed),
                hidden=all(removed.isdisjoint(names) for names in d["reads"].values()),rediscovered=[recovery["source"],utc(recovery["at"]).day],
                convergence=max(i+1 for i,(a,b) in enumerate(zip(*paths)) if a==b),
                alternatives=[p["sample"] for p in d["planned"] if p["model"] and not p["executed"]],
                traceable=sum(p["sample"] in options and p["evidence"] in graph[origin] for p in d["planned"]),
                numbers=[p["value"] for p in d["planned"] if p["value"] is not None],
                edit_isolated=trial_result["edited"],waiting=[choices[c] for c in d["choices"]],
                adopted=adopted,origins=len(set(d["origin_types"])),
                uncertain=len(set(d["clocks"]))==1,joint=2**len(d["explanations"])-1,
                counter=sum(bool(e["against"] and e["supports"]) for e in d["explanations"]),
                early=utc(d["opposite"])<utc(d["failure"]),temporal="待核實" if "temporal" in d["links"] else "有證",
                comparable=d["evidence"][0][1]==d["evidence"][-1][1],
                missing="證據缺口" if not d["confirmed"] else "已核",attribution_versions=len(d["links"]),
                factors=[[axis for axis,used in zip(axes,row) if used] for row in trial],
                same_start=trial_result["same_start"],
                outcome_split=[d["outcomes"].count(k) for k in ["續","停"]],unaffected=trial_result["unchanged"],
                real_cases=trial_result["real"])
