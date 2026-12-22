"""Synthetic review rounds, structural revisions and researcher decisions."""
from datetime import timedelta
from check import need, digest, utc
from records import resolve, stream


def reply_id(row):
    """A reply is named by what it answers. Pointing it elsewhere makes another reply."""
    return "reply-"+digest([row[k] for k in ("by_opinion","on","evidence","pair","structure")])[:40]


def fold(d,log):
    sealed={}
    opened=False
    opinions={}
    reply=None
    revised=False
    trail={}
    own=None
    latest=None
    absent=[]
    pair=resolve(d,d["pair"],"pair","structure_pair")
    for row in stream(log,"rounds",d["seats"]+["researcher"]):
        op=row["op"]
        need(row["pair"]==d["pair"],"rounds.pair stale")
        need(op in ("seal","absent","open","reply","revise"),"rounds.op")
        if op=="open":
            need(row["actor"]=="researcher","rounds.open actor")
            need(not opened and latest and latest<utc(row["at"]) and
                 len(sealed)==len(d["seats"])*len(d["structures"]),"rounds.open before complete")
            need(utc(row["at"])<=utc(pair["deadline"]),"rounds.open after deadline")
            opened=True
            continue
        seat,ref=row["seat"],row["structure"]
        kind=ref["id"]
        key=(seat,kind)
        need(seat in d["seats"] and row["actor"]==seat,"rounds.seat actor")
        need(ref==pair["joint" if kind=="merged" else "split"],"rounds.structure version")
        if op in ("seal","absent"):
            need(not opened and key not in sealed,"rounds.seal duplicate or visible")
            latest=max(latest or utc(row["at"]),utc(row["at"]))
            sealed[key]=row["opinions"]
            if op=="absent":
                need(not row["opinions"],"rounds.absent opinions")
                absent.append(list(key))
                continue
            papers=set()
            for r in row["opinions"]:
                opinion=resolve(d,r,"rounds.opinions","opinion")
                p=opinion["paper_key"]
                need(opinion["pair"]==row["pair"] and opinion["structure"]==ref and opinion["seat"]==seat,
                     "rounds.opinions seat pair")
                need(opinion["item"] in d["structures"][kind].get(p,[]),"rounds.opinions item")
                proof=resolve(d,opinion["evidence"],"rounds.evidence","evidence")
                need(proof["item"]==opinion["item"],"rounds.evidence claim")
                need(digest(r) not in opinions,"rounds.opinions duplicate")
                trail[digest(r)]=dict(opinion=r,seat=seat,original=opinion["item"],current=opinion["item"],history=["initial"])
                papers.add(p)
                opinions[digest(r)]=opinion
            need(papers and papers==set(d["structures"][kind]),"rounds.opinions missing paper")
        else:
            need(opened and op in ("reply","revise") and sealed.get(key),"rounds.reply absent or sealed")
            if op=="reply":
                origin=opinions.get(digest(row["on"]))
                need(origin and origin["structure"]==ref and origin["seat"]!=seat,"rounds.on opinion")
                need(row["evidence"]==origin["evidence"],"rounds.reply evidence")
                own=row["by_opinion"]
                need(own in sealed[key] and not reply,"rounds.reply by_opinion")
                need(row["id"]==reply_id(row),"rounds.reply identity differs from its opinion, evidence, pair or structure")
                reply=row
            else:
                need(reply and not revised and row["reply"]==reply["id"] and row["id"]!=row["reply"]
                     and row["id"],"rounds.revise original reply")
                need(row["own_opinion"]==own and own in sealed[key] and seat==reply["seat"],
                     "rounds.revise own_opinion seat")
                item=trail[digest(own)]
                action=row["action"]
                need(action in ("narrow","retain","withdraw") and row["scope"] in
                     d["structures"][kind][opinions[digest(own)]["paper_key"]],"rounds.revise action scope")
                item.update(current={"retain":item["original"],"withdraw":None,"narrow":row["scope"]}[action],
                            reply={k:reply[k] for k in ("id","on","evidence","pair","structure")},revision=row["id"])
                item["history"].append(action)
                revised=True
    need(opened and revised,"rounds.open reply revision")
    return (len(sealed)-len(absent),sum(len(v) for (_,k),v in sealed.items() if k=="split"),
            origin,absent,list(trail.values()))


def derive(d):
    need(len(d["rounds"])==2,"rounds missing control")
    need(all(len(r)==2 and set(r)<={0,1} for r in d["arms"]) and len(d["feelings"])>=2,
         "arms feelings factorial")
    need(len(d["history"]["schedule"])==len(d["unit"])==2 and d["unit"][0]!=d["unit"][1],"unit schedule")
    need(d["synthesis"] and set(d["synthesis"])==set(d["needs"]) and
         all(set(row)<=set(d["structures"]["merged"]["p1"]) for row in d["needs"].values()),"synthesis needs")
    need(all(len(v)==len(d["structures"]) for v in d["work"].values()),"work estimates")
    pair=resolve(d,d["pair"],"pair","structure_pair")
    for kind,k in (("merged","joint"),("split","split")):
        need(resolve(d,pair[k],"pair."+kind,"paper_structure")==d["structures"][kind],"pair."+kind+" structure")
    need(pair["goals"]==d["goals"][0] and pair["deadline"]==d["deadline"] and
         pair["shared_work"]==d["common"],"pair goals deadline shared_work")
    reviews,split_opinions,reply,missing,full=fold(d,d["rounds"][0])
    _,_,_,absent,partial=fold(d,d["rounds"][1])
    need(not missing and absent,"rounds.absent control")
    options={}
    for o in d["destinations"]:
        need(o["id"] not in options and o["kind"] in ("extension","separate_study"),"destinations kind")
        need(o["core_question"] in ("time","motivation","accuracy") and o["missing"] in ("sample","check","draft") and o["overlap"] and
             utc(o["due"])<=utc(d["deadline"]) and o["cost"]>0,"destinations question missing due")
        for ref in o["overlap"]:
            proof=resolve(d,ref,"destinations.overlap","experiment")
            need(proof["name"]==ref["id"] and proof["name"] in d["structures"]["merged"]["p1"],
                 "destinations.overlap experiment")
        options[o["id"]]=o
    choices=[]
    deferred=False
    for event in stream(d["decisions"],"decisions"):
        if event["op"]=="adopt":
            option=resolve(d,event["option"],"decisions.option","mechanism_option")
            need(option["destinations"]==d["destinations"] and option["mechanisms"]==d["mechanisms"],
                 "decisions.option stale destinations")
            need(event["destination"] in options,"decisions.destination")
            choices.append(options[event["destination"]])
        else:
            need(event["op"]=="defer" and event["pair"]==d["pair"] and
                 event["reason"]==d["follow"] and event["reason"].strip(),"decisions.defer reason")
            deferred=True
    merged = d["structures"]["merged"]["p1"]
    split = d["structures"]["split"]
    lost = [k for k,v in d["needs"].items() if k in merged and not set(v)<=set(merged)-{d["moved"]}]
    end = utc(d["deadline"])
    work = [max(sum(d["work"]["joint"]),sum(d["work"]["split"])+delta) for delta in (0,d["change"])]
    old,new,a,b=d["reopen"]
    t=utc(old)
    month=t.month+6
    anniversary=t.replace(year=t.year+(month-1)//12,month=(month-1)%12+1)
    h=d["history"]
    need(h["review_pair"]==d["pair"] and not h["confirmed"],"history.review_pair stale")
    need(h["last"]=="defer" and h["reason"] in ("缺版本","缺樣本") and h["review"] in merged and
         h["added"]==d["restored"],"history.reopen prerequisites")
    need(set(d["goals"])<={"speed","independence","quality"},"goals direction")
    need(all(set(row)<={"plot","other"} for row in d["figures"]),"figures id")
    need(set(d["unit"])<={"s","min","hours"},"unit scale")
    need(h["constraints"]==["short","long"],"history.constraints goals")
    need(set(d["mechanisms"])<={"effort","accuracy","confidence"},"mechanisms registered")
    need(len(set(d["seats"]))==len(d["seats"]),"seats duplicate")
    return dict(questions=len({o["core_question"] for o in choices}),
                evidence_gaps=sum(o["missing"] in merged for o in choices),
                critical_gap=abs(sum(d["work"]["joint"])-sum(d["work"]["split"])),
                groups=len(set(map(tuple,d["arms"]))),
                distinguish=any(x!=y for x,y in d["feelings"]),retained=len(set(d["mechanisms"])),
                destinations=[o["kind"] for o in choices],costs=[o["cost"] for o in choices],
                waiting=not d["confirmed"],defer=deferred,reviews=reviews,split_opinions=split_opinions,
                opinions=[full,partial],sealed=not missing,reply=bool(reply),absent=len(absent),unreturned=absent,unsupported=lost,
                stale=reply["item"] in lost,changed=d["goals"][0]!=d["goals"][-1],
                old=d["moved"] in merged and h["before"]==h["after"] and len(set(h["schedule"]))==1,
                figures=[row.index("plot")+1 for row in d["figures"]],
                units=[d["unit"][-1] for row in d["figures"] if "plot" in row],
                leak=any(set(items)&set(d["synthesis"]) for items in split.values()),
                minutes=work,decide_by=[(end-timedelta(minutes=t)).strftime("%Y-%m-%dT%H:%M:%SZ") for t in work],
                reuse=d["change"]==0,reopen=utc(new)>=anniversary and h["original"]==a!=b==h["latest"]
                and digest(d["restored"])==d["lost"],
                placeholder=d["placeholder"].startswith("[") and h["draft"]==d["placeholder"])
