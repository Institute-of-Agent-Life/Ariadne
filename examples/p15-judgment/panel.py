"""Independent synthetic panel, paired repeats and branches."""
from decimal import Decimal as D
from itertools import combinations
from collections import Counter
from fractions import Fraction
import replay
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
            reason = ("absent" if who not in rows else "invalid" if who in invalid else
                      "known_result" if who in known else "cannot_judge" if score=="cannot_judge"
                      else "valid")
            totals[reason]+=1
            if reason!="valid":
                continue
            need(type(score) is int and 0<=score<=100, "scores."+key,"integer scale")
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


def panel(d):
    people=d["invited"]
    authors=d["authors"]
    scores={k:dict(zip(people,s)) for k,s in d["scores"].items()}
    original=encode([scores,d["decision"]])
    first=rank(authors,people,scores)[0]
    submitted=dict(zip(people,d["submit"]))
    need(set(submitted)==set(people) and len(d["submit"])==len(people),"submit","missing seat")
    for who,timestamp in submitted.items():
        need(utc(timestamp)<utc(d["reveal"]),"submit."+who,"reveal before submission")
    altered={k:v.copy() for k,v in scores.items()}
    altered["甲"][authors["甲"]]=d["change"]
    absent={k:v.copy() for k,v in scores.items()}
    del absent["甲"][d["missing"]]
    flags=d["blind"]
    blind=absent["乙"].copy()
    blind.pop(flags["absent"])
    blind[flags["cannot"]]="cannot_judge"
    counts=rank({"乙":authors["乙"]},people,{"乙":blind},[flags["known"]])[1]
    records=d["series"]
    usable=[r for r in records if r["version"] is not None and d["people"][r["seat"]]=="seat"]
    groups={(r["question"],r["material"]) for r in usable}
    split=[]
    for condition in [True,False]:
        rows=[x for r in usable if r["prior"]==condition for x in r["answers"]]
        need(rows,"series","empty condition")
        split.append([sum(rows),len(rows)])
    memory=dict(cases=len(groups),valid=sum(n for _,n in split),
                pp=int(100*(Fraction(*split[0])-Fraction(*split[1]))),by_condition=split,
                unknown=sum(len(r["answers"]) for r in records if r["version"] is None),
                filtered=sum(len(r["answers"]) for r in usable if r["seat"]=="agy" and r["version"]=="v1"),
                groups=len(set(r["seat"] for r in records if r["version"] is None)))
    proposals=sorted(authors,key=lambda k:people.index(authors[k]))
    agree=[k for k,v in zip(proposals,d["opinions"]) if v==d["decision"]]
    supported=[k for k,v in zip(proposals,d["reasons"]) if v==d["finding"]]
    follow=[d["finding"] if permitted else "缺口" for permitted in d["permissions"]]
    verifiable=[d["finding"] in p for p in d["predictions"]]
    if False in verifiable:
        follow.append("推演")
    unchanged=original==encode([scores,d["decision"]])
    material={"署名":d["labels"][1],"證據":[]}
    def attribution(changes):
        altered=dict(material)
        if "署名" in changes:
            altered["署名"]=d["labels"][2]
        if "證據" in changes:
            altered["證據"]=[d["finding"]]
        factors=[key for key in material if material[key]!=altered[key]]
        return factors[0] if len(factors)==1 else "無法歸於單一因素"
    return dict(ranking=first,hundred=rank(authors,people,altered)[0],
                missing=rank(authors,people,absent)[0],blind=counts,
                self_count=first["counts"][0]-first["counts"][1],
                hidden=[utc(t)<utc(d["reveal"]) for t in d["submit"]],
                rubric_groups=len(set(d["rubrics"])),original=unchanged,memory=memory,
                paused_paper=d["control"]=="pause" and len(d["paper"])>1,
                from_review=d["review"].startswith("review-") and d["task"]=="測量",agreement=agree,
                supported=supported,unsupported=[k for k in agree if k not in supported],
                unknown_reason=[r for r in ["新版漏記"] if r not in d["finding"]],
                follow=follow,verifiable=verifiable,follow_origin=next(k for k in proposals if k not in agree),
                mainline=unchanged,styles=["限" not in s for s in d["texts"]],
                controls=sum("限" in t for t in d["texts"])*len(d["labels"]),
                self_unchanged=unchanged and authors["甲"]!=d["labels"][-1],
                attributes=list(map(attribution,d["factors"])))


RULES = dict(rounds="round",submit="initial",absent="absent",seal="sealed",lookback="own",
             question="anonymous",revise="revised",materials="new_round",discussions="discussion",
             recommend="recommendation",open="revealed")


def rounds(d):
    allowed=["問題","證據"]
    additions={"open":[],"anonymous_options":["匿名方案"],"sources_revealed":["來源"],"outcome":["結果"]}
    seen=set()
    sizes=[]
    extra=[]
    history={}
    diagnosis=[]
    gaps=[]
    reconsider=[]
    for i,stage in enumerate(d["rounds"]):
        allowed+=additions[stage]
        prior=[]
        for row in d["attempts"]:
            if row["round"]!=stage:
                continue
            seat=row["seat"]
            need(row["session"] not in seen,"attempts.session","old session")
            seen.add(row["session"])
            need(row["received"]==allowed,"attempts.received "+seat+" "+stage,"independent only")
            need(row["revisit"]==history.get(seat),"attempts.revisit","own prior only")
            if row["basis"] in d["supplement"] and row["initial"]=="解除":
                diagnosis.append(seat)
            if row["initial"]=="推廣" and "可比性" not in allowed:
                gaps.append(seat)
            if row["initial"]!=row["revised"]:
                reconsider.append([row["revisit"],row["initial"],row["revised"]])
            history[seat]=row["initial"]
            prior.append(seat)
        need(prior==d["seats"],stage,"complete seats")
        extra.append(d["extras"][i] not in allowed)
        sizes.append(len(allowed))
    def exposure_for(condition,received):
        planned=set(d["arms"][condition])
        if set(received)!=planned:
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
    isolated=not set(d["shared"]) & {"結果","舊意見","反向"}
    writes={}
    for rid,action in list(enumerate(d["transitions"]))*2:
        writes.setdefault(rid,RULES[action])
    return dict(clean=len(seen),receipts=sizes*len(d["seats"]),extra_invalid=extra,
                exposed=bool(set(d["old"])-set(d["shared"])),other_rounds=len(d["other"]),
                unchanged=d["rounds"][:len(d["other"])]==d["other"],diagnosis=diagnosis,gap=gaps,
                dialogue=d["response"][:2]==d["challenge"][1::-1] and d["response"][2]=="待證",
                revisions=len(reconsider),isolated=isolated,
                own_only=sum("prior/"+r["seat"] in v for r,v in zip(d["attempts"],looks)),
                no_history=sum(r["received"]==v for r,v in zip(d["attempts"],looks)),reconsider=reconsider[0],
                supplemental=bool(diagnosis),formal=d["confirmed"] and bool(diagnosis),
                parallel=[s in {"核心","異常"} for s in d["triggers"]],
                matched=all(set(v)-{"舊意見","反向"}==base for v in fields.values()),exposure=exposure,
                contaminated=exposure_for("without",fields["without"]+["舊意見"])=="contaminated",
                confounded=sorted((base|{d["extra"]})-base),causal=len([r for r in d["attempts"] if r["initial"]!=r["revised"]])>1 and len(set(exposure))==1,
                history_sizes=list(map(len,d["conditions"])),direction_only=left[0]==right[0] and left[1]!=right[1],
                leak=any(v[1] in d["leaked"] for v in (left,right)),
                export_isolated=left[0]=="模擬" and right[0] not in d["history"],
                blind=[x==d["shared"] and isolated for x in pre],
                transitions=list(writes.values()),replay_once=len(writes)==len(RULES),
                distinct=len(set(writes.values()))==len(writes),**replay.experiments(d))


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


def stop(d):
    def judge(s,**kw):
        return stopping(s,d["window"],d["minimum"],ratio(d["delta"]),d["cap"],d["attempts"],**kw)
    stats=[]
    for s in d["series"]:
        for i in range(1,len(s)+1):
            state=judge(s[:i])
            if state!="continue":
                break
        stats.append([state,i,max(Counter(s[:i]).values())*4<3*i and state=="stable_share"])
    pairs=replay.repeated(["with","without"],d["pair"])
    empty=replay.repeated(["with","without"],[d["pair"][0][1:],d["pair"][1][1:]])
    priority=[]
    for a,b in combinations(range(5),2):
        cases=(a,b)
        s=d["series"][0]
        if 3 in cases:
            s=s.ljust(d["cap"],"1")
        if 2 in cases:
            s+="-----"
        priority.append(judge(s,manual=0 in cases,budget=1 not in cases))
    return dict(alternate=stats[0],volatile=stats[1],converged=stats[2],failures=stats[3][:2],
                continuing=stats[-1][0],resumed=stats[0][1] if d["modes"][-1]=="auto" else d["progress"][0],
                budget=[judge("",budget=v>=sum(d["batch"])) for v in d["budgets"]],
                pairs=list(pairs),unpaired=empty[1],
                active=[judge(d["series"][0][:i])=="continue" for i in d["progress"]],
                paused_both=any(d["paused"]),priority=priority)


def closure(graph, roots):
    reached=set(roots)
    while True:
        more={k for k,v in graph.items() if reached.intersection(v)}-reached
        if not more:
            return reached
        reached.update(more)


def branches(d):
    graph=d["graph"]
    origin=d["origin"]
    removed=closure(graph,[origin])
    visible=set(graph)-removed
    recovery=d["rediscovery"]
    arms=d["intervention"]
    options=d["options"]
    actual=d["positions"][-1]
    choices={"wait_me":"waiting_choice","fix_original":actual,"explore":len(options)}
    paths=d["paths"]
    trial=d["changes"]
    axes=["期限","時間","協助"]
    trial_result=replay.fork(trial,d["outcomes"],d["stop"],d["evidence"],d["start_week"])
    return dict(trace=[graph["決定"][0],graph["改判"][0],d["chronological"][3]],
                adjacent="stated" if d["chronological"][-2] in graph["決定"] else "temporal",
                versions=len(d["links"]),decision=actual,
                divergence=next(i+1 for i,(a,b) in enumerate(zip(*paths)) if a!=b),
                original=d["supply"][0] is None,unresolved=paths[0]!=paths[1],
                without_choice=actual if d["confirmed"] else None,
                arms=[["日誌" in arm,"先查" in arm] for arm in arms],
                matched=arms[1]+arms[2]==arms[3],tone=[("限" in t)!=("限" in d["tone"][0]) for t in d["tone"][1:]],
                removed=[k for k in ["摘要","發言","論文","改判"] if k in removed],
                hidden=not visible.intersection(["摘要","論文"]),rediscovered=[recovery["source"],utc(recovery["at"]).day],
                convergence=max(i+1 for i,(a,b) in enumerate(zip(*paths)) if a==b),
                alternatives=[p["sample"] for p in d["planned"] if p["model"] and not p["executed"]],
                traceable=sum(p["sample"] in options and p["evidence"] in graph[origin] for p in d["planned"]),
                numbers=[p["value"] for p in d["planned"] if p["value"] is not None],
                edit_isolated=d["edit"]!=0 and not d["confirmed"],waiting=[choices[c] for c in d["choices"]],
                adopted=d["confirmed"] and bool(d["choices"]),origins=len(set(d["origin_types"])),
                uncertain=len(set(d["clocks"]))==1,joint=2**len(d["explanations"])-1,
                counter=sum(bool(e["against"] and e["supports"]) for e in d["explanations"]),
                early=utc(d["opposite"])<utc(d["failure"]),temporal="待核實" if "temporal" in d["links"] else "有證",
                comparable=d["evidence"][0][1]==d["evidence"][-1][1],
                missing="證據缺口" if not d["confirmed"] else "已核",attribution_versions=len(d["links"]),
                factors=[[axis for axis,used in zip(axes,row) if used] for row in trial],
                same_start=trial_result["simulations"]==len(trial),
                outcome_split=[d["outcomes"].count(k) for k in ["續","停"]],unaffected=trial_result["unchanged"],
                real_cases=trial_result["real"])
