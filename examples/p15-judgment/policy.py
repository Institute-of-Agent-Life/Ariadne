"""Synthetic P15 preference, grant, identity and projection calculations."""
from collections import Counter
import replay
from common import need, digest, encode, utc


def p09(history):
    rejects=0
    for act in history:
        if act=="accepted":
            rejects=0
        if act=="rejected":
            rejects+=1
    return rejects>=2


def preference(history):
    recent=history[::-1]
    suppression=recent[:recent.index("accepted") if "accepted" in recent else None].count("rejected")>=2
    adopted=any(a in ("accepted","manual_apply","other_accept") for a in history)
    return suppression,history.count("rejected")>=2 and not adopted


def rank_layouts(layouts,moves):
    return sorted(layouts,key=lambda l:{"up":-1,"none":0,"down":1}[moves.get(l,"none")])


def partition(active,supersedes,decisions):
    rest={}
    undo={}
    for (key,scope),choice in zip(active.items(),decisions):
        need(set(supersedes[key])<=set(scope),key,"supersedes range")
        rest[key]=[x for x in scope if x not in supersedes[key]]
        undo[key]=rest[key]+(supersedes[key] if choice=="restore" else [])
    return list(rest.values()),list(undo.values())


def habits(d):
    shown={}
    closed={}
    heard=[]
    records=d["feedback"]
    for row in records:
        tag=row["suggestion_id"]
        if row["type"]=="shown":
            need(tag not in shown,"feedback.suggestion_id","duplicate shown")
            shown[tag]=row
        else:
            need(tag in shown and tag not in closed,"feedback.suggestion_id","unique response")
            need(utc(row["at"])>=utc(shown[tag]["at"]),"feedback.at","response before shown")
            if row["response"]=="closed":
                closed[tag]=row
    first=next(iter(closed))
    base=shown[first]
    for r in d["reason"]:
        if r["origin"]=="researcher" and r["suggestion_id"]==first:
            heard.append(r["text"])
    later={}
    for k,c in closed.items():
        source=shown[k]
        later[k]=[e for e in d["events"] if e["layout_id"]==source["layout_id"] and
                  e["study"]==source["round_id"]["study"] and e["node"]==source["node"] and
                  e["seq"]>c["events_head"] and e["via"]=="manual"]
    cited=[j["id"] for j in d["judgments"] if first in j["cites"]]
    questioned=[j["id"] for j in d["judgments"] if j["about"]=="layout" and
                j["effect"]=="down" and any(later[k] for k in j["cites"])]
    similar=[k for k in closed if k!=first and shown[k]["layout_id"]==base["layout_id"]]
    here=[k for k in similar if shown[k]["round_id"]["study"]==base["round_id"]["study"]]
    elsewhere=[k for k in similar if k not in here]
    diff=[name for name,changed in [("節點",any(shown[k]["node"]!=base["node"] for k in similar)),
          ("屏幕",any(shown[k]["env"]!=base["env"] for k in similar)),
          ("後續",any(bool(later[k])!=bool(later[first]) for k in similar))] if changed]
    states=[[k for k,v in d["decisions"].items() if v==choice] for choice in ("confirmed","kept","undecided")]
    layouts=d["layouts"]
    edits=d["edits"]
    target=base["layout_id"]
    def advised(scope):
        moves={target:"up"} if set(cited)&set(states[0]) and base["node"] in scope else {}
        return rank_layouts(layouts,moves)
    original=advised([])
    suppression,moved=map(list,zip(*(preference(h) for h in d["history"])))
    old=d["legacy"]
    preview=d["preview"]
    def verify(p):
        return replay.check_bound(preview,p)
    partial,revoked=partition({k:d["effective"][k] for k in ("old","another")},d["supersedes"],d["restore"])
    cache=d["cache"]
    invalidate=[not live or utc(now)>=utc(cache["valid_until"]) or utc(now)<utc(cache["last"])
                for now,live in zip(cache["now"],cache["stream"])]
    lock=[]
    for steps in d["locks"]:
        committed=False
        restricted=False
        published=False
        for s in steps:
            if s=="revoke":
                restricted=True
            if s in ("confirm","commit") and not restricted:
                committed=True
            if s in ("recover","confirm") and committed:
                published=True
        lock.append("published" if published else "restricted")
    helper=d["judgments"][0]
    def scoped(inside,adopt):
        active=helper["confirmed"] and inside and not adopt
        return rank_layouts(layouts,{target:helper["effect"]} if active else {})
    def visibility(level):
        return level=="full",level in ("summary","full")
    before=encode([d["settings"],d["models"]])
    response=[r["response"] for r in records if r["type"]=="response"]
    reorder=sorted(records,key=lambda x:(x["events_head"],x["seq"]))
    keys=[r["seq"] for r in reorder]
    need(keys==list(range(1,len(records)+1)) and reorder==records,"feedback.seq","order")
    changed=[dict(preview,**{key:None}) for key in preview]
    task,trigger=base["scenario"].split("/")
    context=dict(task=task,trigger=trigger,visible=False,failures=2,preview=True)
    versioned=replay.correction_versions(edits,d["decisions"],d["modes"],cited[0])
    audit=replay.correction_log(edits,layouts,target,d["decisions"][cited[0]])
    need(audit["sizes"]==versioned["history"] and audit["replayed"]==[advised(e) for e in edits],
         "edits","snapshot and current scope disagree")
    return dict(single=int(replay.close_sequence(response[:1]) is not None),
                reminders=[replay.remind(context,d["settings"],response,first in closed) for _ in d["switches"]],rejected=response.count("rejected"),
                manual=utc(later[first][0]["at"])>utc(d["finished"]),followed=sum(bool(x) for x in later.values()),
                said=heard,inferred_separate=helper["statement"] not in heard,no_reason="reason" not in closed[first],
                no_dnd=not d["settings"]["dnd"],questioned=questioned,direct=cited,similar_here=here,
                similar_elsewhere=elsewhere,difference=diff,before=original,after=advised(edits[0]),states=states,
                **versioned,undo=advised(edits[-1])==original,
                same_context=before==encode([d["settings"],d["models"]]),suppression=suppression,moved=moved,
                p09=suppression==list(map(p09,d["history"])),ranking=[scoped(True,False),scoped(False,False),scoped(True,True)],
                ordered=records==reorder,unknown=[not trusted or records[0]["at"]==records[2]["at"] for trusted in old["clocks"]],
                legacy_system=old["note"] in ("晚於忽略判定的關閉","未說明"),
                digest_reject=digest(base)!=digest(closed[first]),missing="缺原始提醒" if old["orphan"] not in shown else None,
                old_suppression=p09(old["responses"]),old_node=old["node"],study_visible=sorted({shown[k]["round_id"]["study"] for k in here}),
                summary=visibility(d["views"][1])[0],admin_error="未能查" if "error" in d["views"] else None,
                revoked="已撤權" if "revoked" in d["views"] else None,
                restricted=[j["id"] for j in d["judgments"] if set(j["cites"])&set(elsewhere)],
                summary_effect=visibility("summary")[1],remaining=[n-1>=2 for n in d["counts"]],
                admin_only=not visibility("none")[0],confirmed_disabled=helper["confirmed"] and not visibility("revoked")[1],
                preview=[verify(p) for p in changed],
                conflicts=["correction_conflict" if a==b and x!=y else "ok" for a,b,x,y in d["conflict"]],
                updates=["active" if x==y else "needs_review" for x,y in d["versions"]],
                stored=encode(original)==encode(layouts),
                recompute=["僅快照" if v not in d["rules"] else "相同" if orig==original else "不同"
                           for v,orig in [(1,original),(1,advised(edits[0])),(2,original)]],
                partial=partial,revoke=revoked,auto_restore=partial[0]==list(d["effective"].values())[0],
                new_study=d["include_new"] or "戊" in sum(partial,[]),
                base_only=[set(row)=={"kept","undecided"} for row in d["transitions"]],
                lock=lock,recovered_restricted=published and restricted,mismatch=verify(changed[0])==409,
                unregistered=preview["rule_version"]+1 not in d["rules"],cli_allowed=len(set(d["cli"])),
                cli_block=decide("researcher",True),cache=invalidate,signals=len(set(d["signals"])),
                fallback=["習慣暫不可用" for delay in [None,2] if delay is None or delay>=cache["timeout"]],
                fallback_order=rank_layouts(layouts,{}),unblocked=not p09(response),
                refresh=[d["settings"]["scenario"]!="write_draft/difficulty",digest(original)!=digest(layouts)],
                dedup=first in closed)


def decide(actor,desktop=False):
    if not actor:
        return "actor_missing"
    if actor=="simulation":
        return "simulation_cannot_decide"
    if actor!="researcher":
        return "researcher_required"
    return "preview_requires_desktop" if desktop else "ok"


def gate(d):
    total=sum(d["costs"])
    valid,usage=replay.histories(d["states"],d["usage"])
    invalid=not valid
    allowed={"settings","list","export","delete","cancel","settle","resolve"}
    released=[total if not sent or receipt==d["execution"] else 0 for sent,receipt in d["handoff"]]
    lookup=[]
    for state,guaranteed in zip(d["lookup"],d["guaranteed"]):
        lookup.append(replay.resolve(state,guaranteed))
    first,new,other=d["grants"]
    role=d["role"]
    actor="simulation" if role=="twin" else "researcher"
    open_flags=[bool(group) and all(v is True for v in group) for group in d["protects"]]
    opened=[i for i,x in enumerate(d["opened"]) if x=="answered"]
    public=["group_started"]+["item_opened"]*len(opened)
    if open_flags[-1]:
        public.append("group_opened")
    waiting=[s for s in d["batch"] if s=="waiting"]
    recovered,idempotent=replay.run_batch(d["costs"],d["registered"],d["batch"])
    pinned=[tuple(first)]
    banned=[(*first,"withdraw"),(*new,"grant")]
    checks=[replay.authorized(phase,not invalid,pinned,[],0,None)
            for phase in d["points"]]
    return dict(points=checks,settled=[sum(usage.values()),not invalid],
                debits=len(usage),budget=[bool(replay.reserve(d["costs"],*b)[0]) for b in d["budgets"]],
                disabled=[op for op in d["operations"] if op not in allowed],invalidated=invalid,
                affected=[x==d["revoke"] for x in d["source"]],released=released,
                interrupt="unverified" if d["handoff"][-1]==[True,None] else "ready",
                recovered=recovered,waiting=len(waiting),idempotent=idempotent,
                remaining=replay.reserve(d["costs"],total,total,d["cancel"])[1],
                lookup=lookup,unknown=[total,d["resolver"]!="accept_unknown"],resolve="resolve" in allowed,
                renewed=replay.authorized("collect",True,pinned,banned,0,None),
                expired=not replay.authorized("start",True,pinned,[],utc(d["now"]),utc(d["expires"])),
                downgrade=not replay.authorized("start",True,pinned,[(*first,"downgrade")],0,None),
                unrelated=replay.authorized("start",True,pinned,[(*other,"withdraw")],0,None),
                missing=[decide(None) for _ in d["guard"]],
                invalid=replay.permission(actor,role,"cli",d["token_valid"]),
                spoof=replay.permission(actor,role,"http",True,d["claimed"]),
                replay=replay.permission(actor,role,"http",True,prior="cached"),
                inherited=role,automatic=decide("system")!="ok",own=[op in ("twin","panel") for op in d["outputs"]],
                tools=decide(actor)=="ok",protection=open_flags,sealed=[replay.project("group",d["protects"][0],{"route":r})==dict(group="group",kind="longterm",sealed=True) for r in d["views"]],
                public=public,internal=len(set(public)&set(d["internal"])),group=set(d["modes"])<={"disabled","failed_limit","budget"},
                opened=opened,owner_denied=sum(bool(d["owner"]) for _ in d["access"]),
                allowed=[x for x in d["operations"] if x in ("list","export","delete")],
                absent=encode(replay.owner_view({"grants":d["grants"]}))==encode({"grants":d["grants"]}))


def decisions(d):
    result={}
    for route,row in d["operations"].items():
        channels=[True,bool(row["cli"]),True,True,row["export"]]
        result[route]=["reject" if exists and decide("simulation")!="ok" else "no_entry" for exists in channels]
    return dict(matrix=result,dagger=[decide("simulation",True),decide("researcher",True),decide("researcher")])


def daily(d):
    projected=[]
    for phase in ("before","after"):
        workspace=d[phase]
        files=workspace["files"]
        result={}
        for row in workspace["responses"]:
            route=row["route"]
            need(route not in result and row["reads"]==["daily/"+route[8:]+".json"],route,"reads")
            source=files[row["reads"][0]]
            if route=="GET /v1/events":
                body=dict(seq=list(range(1,len(source["public"])+1)))
            elif route=="GET /v1/budget":
                body=dict(used=sum(source["charges"]))
            elif route=="GET /v1/habits/effective":
                body=dict(suppress=source["rejected"]>=2)
            else:
                body=source
            for key in set(body)|set(row["body"]):
                need(key in body and key in row["body"] and encode(body[key])==encode(row["body"][key]),
                     route+" body."+key,"daily projection")
            result[route]=encode(body)
        projected.append(result)
    left,right=projected
    need(left==right and encode(d["before"]["files"])==encode(d["after"]["files"]),"files","daily bytes")
    return dict(equal=len(left),isolated=encode(d["before"]["extra"])!=encode(d["after"]["extra"]))
