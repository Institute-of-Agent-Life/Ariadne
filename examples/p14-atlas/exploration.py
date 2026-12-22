"""Synthetic dispatch ledger and participant evidence."""
from records import resolve, stream
from check import need, integer, utc, digest


def dispatch(d, chosen, actions=None, budget=None):
    limits = budget or d["resources"]
    spent = [0,0,0]
    limits = [integer(limits[k]) for k in ("runs","cost","minutes")]
    seen, slots, done = set(), {}, {}
    stopped = False
    results = []
    registered = 0
    override_spent = [0,0,0]
    # Dictionaries keep the order of the results. The plan order stays in first and adaptive.
    completed={}
    sent=[]
    version=1
    first=d["first"]
    eligible=set(first)
    adaptive=chosen[len(first):len(first)+d["quotas"][1]]
    for row in stream(d["actions"] if actions is None else actions,"actions"):
        op = row["op"]
        if op=="discovery":
            finding=d["discovery"]
            basis=[k for k in completed if k in first]
            need(version==1 and set(basis)==set(first) and row["receipts"]==[completed[k] for k in basis],
                 "actions.discovery first results in completion order")
            need(finding["after"]==basis[-1],"actions.discovery after last first result")
            need(row["evidence"] and row["evidence"]==finding["evidence"],"actions.discovery evidence")
            version=2
            eligible.update(adaptive)
            continue
        need(op in ("dispatch","stop","start","void","failed","result"),"actions.op")
        if op=="stop":
            stopped=True
            continue
        if op=="dispatch":
            need(integer(row["plan_version"]) in (1,2) and row["plan_version"]<=version,
                 "actions.dispatch plan_version")
        ref = row["proposal"]
        p = resolve(d,ref,"actions.proposal","proposal_input")
        slot = integer(p["slot"])
        need(ref in d["proposals"] and slot<len(chosen) and chosen[slot]==p["combination"],
             "actions.proposal combination")
        need(p["base"]==d["baseline"] and resolve(d,p["base"],"actions.base","baseline_input")
             ==dict(lever="dedupe",value="text"),"actions.proposal base")
        if op=="dispatch":
            required=2 if p["combination"] in adaptive else 1
            need(row["plan_version"]==required and version>=required and
                 (p["combination"] in eligible or slot>=len(first)+len(adaptive)),
                 "actions.dispatch plan_version before discovery")
            g = row["grant"]
            grant = resolve(d,g,"actions.grant","authorization_input")
            need(grant["proposal"]==ref,"actions.grant wrong proposal")
            if stopped:
                results.append("exploration_stopped")
                continue
            need(digest(g) not in seen,"actions.grant duplicate")
            seen.add(digest(g))
            charge = [1,integer(row["cost"]),integer(row["minutes"])]
            need(min(charge)>0,"actions.cost minutes")
            if slot in slots or slot in done:
                results.append("occupied")
                continue
            ledger = override_spent if slot==d["budget"] else spent
            total = [x+y for x,y in zip(ledger,charge)]
            if any(x>y for x,y in zip(total,limits)):
                results.append("exploration_budget")
                continue
            ledger[:] = total
            slots[slot]=(ref,charge,"reserved")
            results.append("registered")
            registered+=1
            if ledger is spent:
                sent.append(p["combination"])
        else:
            need(slot in slots and slots[slot][0]==ref,"actions."+op+" without reservation")
            _,charge,state=slots[slot]
            if op=="start":
                need(state=="reserved","actions.start order")
                slots[slot]=(ref,charge,"running")
            elif op=="void":
                need(state=="reserved","actions.void started")
                ledger = override_spent if slot==d["budget"] else spent
                ledger[:] = [x-y for x,y in zip(ledger,charge)]
                del slots[slot]
            else:
                need(op in ("result","failed") and state=="running","actions.result order")
                if op=="result":
                    outcome = resolve(d,row["receipt"],"actions.receipt","trial_result")
                    need(outcome==dict(proposal=ref,combination=p["combination"]),"actions.result binding")
                    done[slot]=outcome["combination"]
                    completed[p["combination"]]=row["receipt"]
                del slots[slot]
    return dict(plan_version=version,available=[x-y for x,y in zip(limits,spent)],override_balance=[x-y for x,y in zip(limits,override_spent)],
                registrations=registered,results=results,done=done,spent=spent,sent=sent)


def attention(people,records,window,listed,seq=None,readable=True):
    if (not people or listed!=records or not readable or
            seq is not None and seq!=list(range(1,len(records)+1)) or
            {r[0] for r in records if r[1]=="judgment"}!=set(people)):
        return "cannot_verify",[]
    hits=[]
    for i,(who,kind,value) in enumerate(records,1):
        need(who in people and kind in ("judgment","run","discussion","filter"),"attention type participant")
        need(value in ("month","days","week"),"attention value")
        if window==value:
            hits.append([i,who,kind])
    return ("already_seen" if hits else "confirmed"),hits


def proposal(d,c):
    t=c["test"]
    if not (c["claim"].strip() and c["falsifier"].strip() and isinstance(t,dict)
            and t.get("analysis") and t.get("expects") and t.get("combination")):
        return "rejected"
    combo = t["combination"]
    p = resolve(d,t["proposal"],"challenge.test.proposal","proposal_input")
    if t["analysis"]!="compare rates" or t["expects"] not in ("increase","decrease"):
        return "rejected"
    if combo!=p:
        return "rejected"
    base = resolve(d,p["base"],"challenge.test.base","baseline_input")
    if (p["base"]!=d["baseline"] or p["base"]["id"]!="t01" or
            base!=dict(lever="dedupe",value="text") or p.get("parent") is not None):
        return "rejected"
    if p["lever"]=="restore_record":
        if (set(p)-{"selection"}!={"base","lever","add","parent"} or
                p["add"]!=d["levers"]["restore_record"] or len(p["add"])!=1):
            return "rejected"
        if not p.get("selection"):
            return "needs_setup"
        return "direct" if p["selection"]==p["add"][0] else "rejected"
    if (set(p)!={"base","lever","old","new","selection","parent"} or
            p["lever"]!="dedupe" or p["old"]!=base["value"] or
            p["old"]==p["new"] or p["new"] not in d["levers"]["dedupe"] or p["selection"] is not None):
        return "rejected"
    return "direct"


def evidence(d):
    people,rows,c=d["people"],d["attention"],d["challenge"]
    need(people.get("researcher")=="researcher" and all(v=="seat" for k,v in people.items()
         if k!="researcher"),"people role")
    state,hits=attention(people,rows,c["window"],rows,d["record_seq"],d["readable"])
    missing=attention(people,rows[1:],c["window"],rows[1:])[0]
    seen=attention(people,rows,rows[0][2],rows)[0]
    review=d["review"]
    need(d["levers"]==dict(dedupe=["text","all","user"],restore_record=["c00650"]),
         "levers t01 declaration")
    valid = proposal(d,c)
    days = [(utc(t)-utc(c["release"])).days for t in c["comments"]]
    need(c["basis"]=="month" and c["why"].strip()
         and days and min(days)>=0,"challenge.basis release")
    offer=valid!="rejected" and any(k=="run" and v==c["basis"] for _,k,v in rows)
    setup=d["setup"]
    need(setup["lever"]=="restore_record","setup.lever")
    return dict(challenge_state=valid,challenge_next="先選一條記錄" if valid=="needs_setup" else None,
                remaining_days=c["edit"]-max(days),challenge=offer,untestable=proposal(d,dict(c,test=None))!="rejected",hits=hits,
                attention=[state,missing,seen],scope=attention(people,rows,c["window"],rows[1:])[0],
                monthly=any(k=="run" for _,k,v in rows) and all(v==c["basis"] for _,k,v in rows if k=="run"),days=days,
                authorized=[p and offer for p in d["permissions"]],
                back=review["branch"]==review["back"]==c["window"] and bool(days),
                modified=review["control"]==["assistant","researcher"] and c["edit"]>max(days),
                draft=offer and review["actions"]==["modify","accept"],
                preserved=[a==b for a,b in zip(review["before"],review["after"])],
                veto=review["decision"]=="reject",
                setup="needs_setup" if setup["selection"] is None else "validate",
                setup_reason="先選一條記錄" if setup["selection"] is None else None)
