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
    for row in stream(d["actions"] if actions is None else actions,"actions"):
        op = row["op"]
        need(op in ("dispatch","stop","start","void","failed","result"),"actions.op")
        if op=="stop":
            stopped=True
            continue
        if stopped and op=="dispatch":
            results.append("exploration_stopped")
            continue
        ref = row["proposal"]
        p = resolve(d,ref,"actions.proposal","proposal_input")
        slot = integer(p["slot"])
        need(ref in d["proposals"] and slot<len(chosen) and chosen[slot]==p["combination"],
             "actions.proposal combination")
        if op=="dispatch":
            g = row["grant"]
            grant = resolve(d,g,"actions.grant","authorization_input")
            need(grant["proposal"]==ref,"actions.grant wrong proposal")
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
                del slots[slot]
    return dict(available=[x-y for x,y in zip(limits,spent)],override_balance=[x-y for x,y in zip(limits,override_spent)],
                registrations=registered,results=results,done=done,spent=spent)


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
    if p["lever"]=="restore_record" and not p.get("selection"):
        return "needs_setup"
    if (base!=dict(lever=p["lever"],value=p["old"]) or p["lever"]!="dedupe" or
            p["old"]==p["new"] or p["new"] not in ("all","text","user") or
            p["selection"] is not None or p["parent"] is not None):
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
