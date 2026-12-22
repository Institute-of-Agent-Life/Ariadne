"""Synthetic P15 preference, grant, identity and projection calculations."""
from copy import deepcopy
from records import width, aligned, unique, Versions, decide, events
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
    need(isinstance(decisions,dict) and set(decisions)==set(supersedes)<=set(active),
         "restore","one decision per superseded correction")
    for key,scope in active.items():
        choice=decisions.get(key,"leave_empty")
        need(choice in ("restore","leave_empty"),"restore."+key,"decision")
        if key not in supersedes:
            rest[key]=undo[key]=list(scope)
            continue
        need(set(supersedes[key])<=set(scope),key,"supersedes range")
        rest[key]=[x for x in scope if x not in supersedes[key]]
        undo[key]=rest[key]+(supersedes[key] if choice=="restore" else [])
    return list(rest.values()),list(undo.values())


def publish(steps):
    state="initial"
    revoked=False
    for op in steps:
        if op=="revoke":
            need(state not in ("checked","committed"),"locks.revoke","protected interval")
            revoked=True
        elif op in ("check","commit","confirm"):
            need(state in ("initial","checked"),"locks."+op,"order")
            state="restricted" if revoked else {"check":"checked","commit":"committed","confirm":"published"}[op]
        else:
            transitions={("committed","publish"):"published",("committed","crash"):"interrupted",
                         ("interrupted","recover"):"published"}
            need((state,op) in transitions,"locks."+op,"invalid recovery")
            state=transitions[state,op]
    need(state in ("published","restricted"),"locks","unfinished")
    return state,revoked and state=="published"


def preview_inputs(d,verify=True):
    p=deepcopy(d["preview"])
    store=Versions()
    refs=[]
    for j in d["judgments"]:
        need(type(j["version"]) is int and j["version"]>0,"judgments.version","positive integer")
        refs.append(store.put("_person","habit",j["id"],j["version"],j))
    lookup={ref["id"]:store.get(ref,"habit") for ref in refs}
    need(p["items"] and all(i in lookup for i in p["items"]),"preview.items","unknown judgment")
    selected=lookup[p["items"][0]]
    cite=selected["cites"][0]
    base=next((r for r in d["feedback"] if r["type"]=="shown" and r["suggestion_id"]==cite),None)
    need(base,"judgments.cites","missing shown")
    scope=d["edits"][0]
    active=(selected["about"]=="layout" and d["decisions"].get(selected["id"])=="confirmed"
            and base["round_id"]["node"] in scope)
    before=rank_layouts(d["layouts"],{})
    after=rank_layouts(before,{base["layout_id"]:"up"} if active else {})
    for key,value in (("habits",[ref["version"] for ref in refs]),
                      ("output_before",before),("output_after",after)):
        need(not verify or encode(p[key])==encode(value),"preview."+key,"registered versions and recomputed snapshot")
        p[key]=value
    p.update(scope=scope,judgments=refs,decisions=d["decisions"],feedback=d["feedback"],events=d["events"],
             input=dict(settings=d["settings"],contexts=p["contexts"],models=d["models"],
                        decision_seq=d["decision_seq"],history=d["history"],candidates=p["candidates"]))
    return deepcopy(p)


def revisions(d):
    """One change to the current records per stale preview."""
    changes={}
    for key in (*d["preview"],"scope","decisions","judgments","events","feedback","input"):
        row=changes[key]=dict(d,preview=deepcopy(d["preview"]))
        p=row["preview"]
        if key in ("settings","corrections"):
            p[key][0]+=1
        elif key=="candidates":
            p[key][0]["version"]+=1
        elif key=="habits":
            row["judgments"]=[dict(j,version=j["version"]+1) for j in d["judgments"]]
            p[key]=[j["version"] for j in row["judgments"]]
        elif key=="items":
            other=[j["id"] for j in d["judgments"] if j["id"] not in p[key]]
            if other:
                p[key].append(other[0])
            else:
                p[key].pop()
        elif key=="contexts":
            choices=[r["round_id"]["node"] for r in d["feedback"] if r["type"]=="shown"
                     and r["round_id"]["node"] not in p[key]]
            if choices:
                p[key].append(choices[0])
            else:
                p[key].pop()
        elif key=="input":
            row["settings"]=dict(d["settings"],dnd=not d["settings"].get("dnd"))
        elif key=="decisions":
            ident=p["items"][0]
            row[key]=dict(d[key],**{ident:"kept" if d[key][ident]!="kept" else "confirmed"})
        elif key=="scope":
            row["edits"]=[d["edits"][0][1:]]+d["edits"][1:]
        elif key=="judgments":
            row[key]=[dict(j,confirmed=not j["confirmed"]) for j in d[key]]
        elif key in ("events","feedback"):
            src=next(r for r in d["feedback"] if r["type"]=="shown")
            at=max(r["at"] for r in d["feedback"]+d["events"])
            n=len(d["events"])
            node=src["round_id"]["node"]
            if key=="events":
                row[key]=d[key]+[dict(seq=n+1,at=at,type="applied",study=src["round_id"]["study"],
                                       node=node,layout_id=src["layout_id"],via="manual")]
            else:
                seq=len(d[key])+1
                fields=dict(node=node,env=src.get("env"),events_head=n,at=at,suggestion_id=digest(d[key]))
                row[key]=d[key]+[dict(src,seq=seq,**fields),dict(fields,seq=seq+1,type="response",response="accepted")]
        elif not key.startswith("output_"):
            p[key]+=1
        else:
            p[key].reverse()
    return changes


def habits(d):
    width(d["conflict"],4,"conflict")
    width(d["versions"],2,"versions")
    width(d["transitions"],2,"transitions")
    aligned(d["cache"],"stream","now")
    for k in ("items","corrections","habits","candidates","settings","contexts"):
        need(d["preview"][k],"preview."+k,"nonempty")
    for j in d["judgments"]:
        need(j["effect"] in ("up","down","suppress","none") and j["source"] in ("core_rule","helper","p09_setting")
             and j["about"] in ("layout","timing"),"judgments","effect, source, about")
    for h in d["history"]:
        need(set(h)<={"closed","ignored","accepted","manual_apply","other_accept","rejected"},"history","terminal")
    for r in d["reason"]:
        need(r["suggestion_id"] in [x["suggestion_id"] for x in d["feedback"]],"reason","reference")
    shown={}
    closed={}
    heard=[]
    records=deepcopy(d["feedback"])
    for row in records:
        if row["type"]=="shown":
            row.setdefault("node",row["round_id"]["node"])
            row.setdefault("env",None)
        need(row.get("events_head",0)<=len(d["events"]),"feedback.events_head","future row")
    terminal={}
    for n,row in enumerate(records,1):
        need(row.get("seq",n)==n,"feedback.seq","append order")
        need(row["type"] in ("shown","response"),"feedback.type","enum")
        tag=row["suggestion_id"]
        if row["type"]=="shown":
            need(tag not in shown,"feedback.suggestion_id","duplicate shown")
            shown[tag]=row
        else:
            need(tag not in terminal,"feedback.suggestion_id","duplicate terminal")
            if tag not in shown:
                continue
            need(row["response"] in ("closed","ignored","rejected","accepted"),"feedback.response","terminal")
            terminal[tag]=row
            need(row.get("node",shown[tag]["node"])==shown[tag]["node"] and row.get("env",shown[tag]["env"])==shown[tag]["env"],
                 "feedback.node","shown context")
            need(utc(row["at"])>=utc(shown[tag]["at"]),"feedback.at","response before shown")
            if row["response"]=="closed":
                closed[tag]=row
    need(terminal,"feedback","no linked terminal")
    unique([j["id"] for j in d["judgments"]],"judgments.id")
    first=d["preview"]["items"][0]
    selected=next((j for j in d["judgments"] if j["id"]==first),None)
    need(selected and selected["cites"] and selected["cites"][0] in terminal,"judgments.cites","target response")
    first=selected["cites"][0]
    base=shown[first]
    for r in d["reason"]:
        system=r["text"] in ("未說明","晚於忽略判定的關閉")
        origin=r.get("origin","system" if system else "researcher")
        need(origin in ("researcher","system") and not (origin=="researcher" and system),
             "reason.origin","system annotation")
        if origin=="researcher" and r["suggestion_id"]==first:
            heard.append(r["text"])
    line_refs={}
    for n,row in enumerate(d["feedback"],1):
        if row["type"]=="shown":
            line_refs[row["suggestion_id"]]=f"feedback.jsonl#{n}@{digest(row)}"
    for tag,ref in d.get("line_refs",line_refs).items():
        need(tag in line_refs and line_refs[tag]==ref,"feedback."+tag,"line sha256 mismatch")
    later={}
    for n,e in enumerate(d["events"],1):
        need(e["type"]=="applied" and e["via"] in ("manual","suggestion"),"events","apply record")
        need(e["seq"]==n,"events.seq","append order")
    for k,c in terminal.items():
        source=shown[k]
        def matches(study,layout):
            return study==source["round_id"]["study"] and layout==source["layout_id"]
        later[k]=[e for e in d["events"] if matches(e["study"],e["layout_id"]) and
                  e["via"]=="manual" and e.get("node") is not None and (
                  e["seq"]>c["events_head"] if "events_head" in c else
                  d.get("clock_trusted",True) and utc(e["at"])>utc(c["at"]))]
        later[k].extend(r for ident,r in terminal.items() if r["response"]=="accepted"
                        and matches(shown[ident]["round_id"]["study"],shown[ident]["layout_id"])
                        and records.index(r)>records.index(c))
        if c["response"]=="accepted":
            later[k]=[]
    for j in d["judgments"]:
        need(j["cites"] and set(j["cites"])<=shown.keys(),"judgments.cites","missing behaviour")
    cited=[j["id"] for j in d["judgments"] if first in j["cites"]]
    questioned=[j["id"] for j in d["judgments"] if j["about"]=="layout" and
                j["effect"]=="down" and any(later.get(k) or terminal.get(k,{}).get("response")=="accepted" for k in j["cites"])]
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
        moves={target:"up"} if selected["about"]=="layout" and selected["id"] in states[0] and base["node"] in scope else {}
        return rank_layouts(layouts,moves)
    original=advised([])
    suppression,moved=map(list,zip(*(preference(h) for h in d["history"])))
    old=d["legacy"]
    preview=preview_inputs(d)
    for name in ("habits","settings","version","researcher_setting","rule_version","corrections","candidates"):
        values=preview[name]
        values=values if isinstance(values,list) else [values]
        for v in values:
            version=v["version"] if isinstance(v,dict) else v
            need(type(version) is int and version>0,"preview."+name,"positive version")
    need(len(preview["settings"])==2,"preview.settings","two settings layers")
    need([c["id"] for c in preview["candidates"]]==layouts,"preview.candidates","layout order")
    need(len(preview["habits"])==len(d["judgments"]),"preview.habits","version coverage")
    need(set(preview["contexts"])<={r["node"] for r in shown.values()},"preview.contexts","node")
    need(set(d["modes"])<={"review","this_only"},"modes","correction")
    unique(d["models"],"models")
    for key in ("output_before","output_after"):
        need(sorted(preview[key])==sorted(layouts),"preview."+key,"layout permutation")
    for a,b,x,y in d["conflict"]:
        need(x in ("up","down","none") and y in ("up","down","none"),"conflict","effect")
    need(all(k in ("confirmed","kept","undecided") for pair in d["transitions"] for k in pair),
         "transitions","correction decision")
    def verify(p):
        return replay.confirm(preview,p)[0]
    # Show the current study first, then other affected corrections.
    active={k:d["effective"][k] for k in sorted(d["effective"],key=lambda key:(base["round_id"]["study"] not in d["effective"][key],key))}
    partial,revoked=partition(active,d["supersedes"],d["restore"])
    cache=d["cache"]
    invalidate=[not live or utc(now)>=utc(cache["valid_until"]) or utc(now)<utc(cache["last"])
                for now,live in zip(cache["now"],cache["stream"])]
    locks=list(map(publish,d["locks"]))
    lock=[x for x,_ in locks]
    helper=selected
    def scoped(inside,adopt):
        active=(helper["about"]=="layout" and helper["confirmed"] and inside and not adopt
                and terminal[first]["response"]!="accepted")
        return rank_layouts(layouts,{target:helper["effect"]} if active else {})
    def visibility(level):
        return level=="full",level in ("summary","full")
    before=encode([d["settings"],d["models"]])
    close_pairs=[(k,any(e.get("via")=="manual" and e.get("node")!=shown[k]["node"]
                             for e in later[k])) for k in closed]
    response=[r["response"] for k,r in terminal.items()
              if shown[k]["scenario"]==base["scenario"] and shown[k]["round_id"]["study"]==base["round_id"]["study"]]
    legacy=any("events_head" not in x or "seq" not in x for x in records)
    reorder=records if legacy else sorted(records,key=lambda x:(x["events_head"],x["seq"]))
    keys=[r.get("seq",n) for n,r in enumerate(reorder,1)]
    need(keys==list(range(1,len(records)+1)) and reorder==records,"feedback.seq","order")
    changed=revisions(d)
    need(d["switches"]==list(range(1,len(d["models"])+1)),"switches","table progression")
    need(set(d["signals"])==set("response manual settings correction habit share revoke".split()),
         "signals","habits_changed writers")
    need(set(d["cli"])==set("list correct attach decide export".split()),"cli","permitted operations")
    for row in shown.values():
        need(row["round_id"]["node"]==row["node"] and type(row["round_id"]["decision_seq"]) is int,
             "feedback.round_id","node and sequence")
    need(set(d["decisions"])=={j["id"] for j in d["judgments"]},"decisions","judgment coverage")
    need(cited,"judgments.cites","correction target")
    need(len(base["scenario"].split("/"))==2,"feedback.scenario","task/trigger")
    task,trigger=base["scenario"].split("/")
    context=dict(task=task,trigger=trigger,visible=False,failures=2,preview=True)
    versioned=replay.correction_versions(edits,d["decisions"],d["modes"],selected["id"])
    decision=d["decisions"][selected["id"]]
    audit=replay.correction_log(edits,layouts,target,decision,base["node"],selected["about"]=="layout")
    current=dict(base["round_id"],decision_seq=d["decision_seq"])
    dedup=any(shown[tag]["round_id"]==current and shown[tag]["layout_id"]==target
              and r["response"] in ("closed","ignored","rejected") for tag,r in terminal.items())
    suppress=(selected["about"]=="timing" and selected["effect"]=="suppress"
              and decision=="confirmed" and base["node"] in edits[0])
    need(audit["sizes"]==versioned["history"] and audit["replayed"]==[advised(e) for e in edits],
         "edits","snapshot and current scope disagree")
    return dict(layout_scenarios=len({row["scenario"] for row in shown.values()}),
                full_text=visibility(d["views"][0])[0],
                cross_node=sum(flag for _,flag in close_pairs),
                same_node=sum(any(e.get("node")==shown[k]["node"] for e in later[k]) for k in closed),
                potential=[j["id"] for j in d["judgments"] if j["confirmed"] and j["id"] not in questioned],
                single=int(replay.close_sequence(d.get("initial_feedback",response[:1])) is not None),
                reminders=[replay.remind(context,d["settings"],response,dedup or suppress) for _ in d["switches"]],rejected=response.count("rejected"),
                manual=any(e.get("via")=="manual" and utc(e["at"])>utc(d["finished"]) for e in later[first]),followed=sum(bool(x) for x in later.values()),
                said=heard,inferred_separate=helper["statement"] not in heard,no_reason=first in closed and "reason" not in terminal[first],
                no_dnd=not d["settings"].get("dnd"),questioned=questioned,direct=cited,similar_here=here,
                similar_elsewhere=elsewhere,difference=diff,before=original,after=advised(edits[0]),states=states,
                **versioned,undo=advised(edits[-1])==original,
                same_context=before==encode([d["settings"],d.get("preview_models",d["models"])]),suppression=suppression,moved=moved,
                p09=suppression==list(map(p09,d["history"])),ranking=[scoped(True,False),scoped(d.get("in_scope",False),False),scoped(True,bool(later[first]))],
                ordered=records==reorder,unknown=[not trusted or records[0]["at"]==records[2]["at"] for trusted in old["clocks"]],
                legacy_system=old["note"] in ("晚於忽略判定的關閉","未說明"),
                digest_reject=line_refs[first].split("@")[-1]!=digest(terminal[first]),missing="缺原始提醒" if old["orphan"] not in shown else None,
                old_suppression=p09(old["responses"]),old_node=old["node"],study_visible=sorted({shown[k]["round_id"]["study"] for k in here}),
                summary=visibility(d["views"][1])[0],admin_error="未能查" if "error" in d["views"] else None,
                revoked="已撤權" if "revoked" in d["views"] else None,
                restricted=[j["id"] for j in d["judgments"] if set(j["cites"])&set(elsewhere)],
                summary_effect=visibility(d["views"][1])[1],remaining=[n-1>=2 for n in d["counts"]],
                admin_only=not visibility(d["views"][2])[0],confirmed_disabled=helper["confirmed"] and not visibility("revoked")[1],
                preview={k:verify(v) for k,v in changed.items()},
                snapshots=audit["replayed"],active_round=base["round_id"]["decision_seq"]==d["decision_seq"],
                timing=p09(response),single_down=preference(response[:1])[1],
                conflicts=["correction_conflict" if set(a if isinstance(a,list) else [a]) & set(b if isinstance(b,list) else [b]) and x!=y else "ok" for a,b,x,y in d["conflict"]],
                updates=["active" if x==y else "needs_review" for x,y in d["versions"]],
                stored=encode(original)==encode(preview["output_before"]),
                recompute=["僅快照" if v not in d["rules"] else "相同" if orig==original else "不同"
                           for v,orig in [(1,original),(1,advised(edits[0])),(2,original)]],
                partial=partial,revoke=revoked,auto_restore=any(not scope for scope in d["supersedes"].values()),
                new_study=d["include_new"] or "戊" in sum(partial,[]),
                base_only=[set(row)=={"kept","undecided"} for row in d["transitions"]],
                lock=lock,recovered_restricted=locks[-1][1],mismatch=verify(changed["input"])==409,
                unregistered=preview["rule_version"]+1 not in d["rules"],cli_allowed=len(set(d["cli"])),
                cli_block=decide("researcher","habit edit"),cache=invalidate,signals=len(set(d["signals"])),
                fallback=["習慣暫不可用" for delay in [None,2] if delay is None or delay>=cache["timeout"]],
                fallback_order=rank_layouts(layouts,{}),unblocked=not p09(response),
                refresh=[d["settings"]["scenario"]!="write_draft/difficulty",digest(original)!=digest(layouts)],
                dedup=dedup)


def gate(d):
    for field,required in (("guard","resolve continue grant confirm"),
                           ("views","jobs detail show events stream error cost notice cli records export"),
                           ("access","read start forecast judge release need edit score finish tool recover"),
                           ("points","register start continue recover collect")):
        need(sorted(d[field])==sorted(required.split()),field,"operation coverage")
    need(set(d["identities"])=={"researcher","simulation","unknown","system",None},"identities","principals")
    for k in ("budgets","handoff","grants","usage"):
        width(d[k],3 if k=="usage" else 2,k)
    aligned(d,"batch","registered","costs")
    aligned(d,"lookup","guaranteed")
    need(len(d["grants"])==len(d["source"])+1 and len(d["grants"])>=3,"grants","renewal")
    need(all(x in ("enabled","disabled") for x in d["states"]),"states","settings")
    total=sum(d["costs"])
    valid,usage=replay.histories(d["states"],d["usage"])
    invalid=not valid
    allowed={"settings","list","export","delete","cancel","settle","resolve"}
    released=[total if not sent or receipt==d["execution"] else 0 for sent,receipt in d["handoff"]]
    lookup=[]
    for state,guaranteed in zip(d["lookup"],d["guaranteed"]):
        lookup.append(replay.resolve(state,guaranteed))
    first,new,other=d["grants"]
    need(all(type(x) is bool or x is None for group in d["protects"] for x in group),
         "protects","open state")
    need(all(x in ("answered","postponed","skipped") for x in d["opened"]),"opened","question state")
    need(first[0]==new[0] and first[1]<new[1],"grants","renewal version")
    need(d["owner"] in ("longterm",None),"owner","scope")
    role=d["role"]
    actor="simulation" if role=="twin" else role
    open_flags=[bool(group) and all(v is True for v in group) for group in d["protects"]]
    opened=[i for i,x in enumerate(d["opened"]) if x=="answered"]
    public=["group_started"]+["item_opened"]*len(opened)
    if open_flags[-1] and opened and len(opened)==len(d["opened"]):
        public.append("group_opened")
    for via,received in d.get("receipts",{}).items():
        expected=replay.project("group",d["protects"][0],{"route":via})
        need(via in d["views"] and encode(received)==encode(expected),"receipts."+via,"sealed projection")
    waiting=[s for s in d["batch"] if s=="waiting"]
    recovered,idempotent=replay.run_batch(d["costs"],d["registered"],d["batch"])
    pinned=[tuple(first)]
    aligned(d,"checkpoints","points")
    for i,event in enumerate(d["rights_log"],1):
        need(event["seq"]==i and event["op"] in ("withdraw","grant","downgrade")
             and [event["source"],event["version"]] in d["grants"],"rights_log","order or grant version")
    banned=[(e["source"],e["version"],e["op"]) for e in d["rights_log"]]
    expiry=utc(d["expires"]) if d["expires"] is not None else None
    checks=[]
    previous=(None,0,1)
    for phase,c in zip(d["points"],d["checkpoints"]):
        now,r,s=utc(c["at"]),c["rights"],c["states"]
        need(c["point"]==phase and (previous[0] is None or now>=previous[0])
             and type(r) is int and previous[1]<=r<=len(banned)
             and type(s) is int and previous[2]<=s<=len(d["states"]),"checkpoints","point or log cursor")
        previous=now,r,s
        checks.append(replay.authorized(phase,"disabled" not in d["states"][:s],
                                        pinned,banned[:r],now,expiry))
    return dict(unregistered=sum(not x for x in d["registered"]),
                points=checks,settled=[sum(usage.values()),not invalid],
                debits=len(usage),budget=[bool(replay.reserve(d["costs"],*b)[0]) for b in d["budgets"]],
                disabled=[op for op in d["operations"] if op not in allowed],invalidated=invalid,
                affected=[x==d["revoke"] for x in d["source"]],released=released,
                interrupt="unverified" if d["handoff"][-1]==[True,None] else "ready",
                recovered=recovered,waiting=len(waiting),idempotent=idempotent,
                remaining=replay.reserve(d["costs"],total,total,d["cancel"])[1],
                lookup=lookup,unknown=[total,d["resolver"]!="accept_unknown"],resolve="resolve" in allowed and "resolve" in d["operations"],
                renewed=replay.authorized("collect",True,pinned,banned,0,None),
                expired=not replay.authorized("start",True,pinned,[],utc(d["now"]),expiry),
                downgrade=not replay.authorized("start",True,pinned,[(s,v,"downgrade" if op=="withdraw" else op) for s,v,op in banned],0,None),
                unrelated=replay.authorized("start",True,pinned,[(*other,op) for _,_,op in banned],0,None),
                missing=[decide(None,op) for op in d["guard"]],
                invalid=replay.permission(actor,role,"cli",d["token_valid"]),
                spoof=replay.permission(actor,role,"http",True,d["claimed"]),
                replay=replay.permission(actor,role,"http",True,prior="cached"),
                inherited=role,automatic=decide("system")!="ok",own=[op in ("twin","panel") for op in d["outputs"]],
                tools=decide(actor)=="ok",protection=open_flags,sealed=[replay.project("group",d["protects"][0],{"route":r})==dict(group="group",kind="longterm",sealed=True) for r in d["views"]],
                public=public,internal=len(set(public)&set(d["internal"])),group=set(d["modes"])<={"disabled","failed_limit","budget"},
                opened=opened,owner_denied=sum(bool(d["owner"]) for _ in d["access"]),
                allowed=[x for x in d["operations"] if x in ("list","export","delete")],
                absent=encode(replay.owner_view({"grants":d["grants"]},d.get("original_owner")))==encode({"grants":d["grants"]}))


def decisions(d):
    result={}
    restricted={"edit","scope","revoke","decide"}
    for route,row in d["operations"].items():
        action=route.rsplit("/",1)[-1]
        if route.startswith("POST /v1/habits/corrections/") and action in restricted:
            need(row["cli"]=="habit "+action,route+" cli","requires desktop preview")
        actors=d["actors"]
        need(set(actors)=={"http","cli","tool","recovery","export"},"actors","channels")
        channels=[True,bool(row["cli"]),True,True,row["export"]]
        result[route]=[]
        for via,exists in zip(("http","cli","tool","recovery","export"),channels):
            principal=row.get("principals",{}).get(via,actors[via])
            code=decide(principal,row["cli"] if via=="cli" else route)
            need(code=="simulation_cannot_decide",route+" "+via,"simulation_cannot_decide")
            result[route].append("reject" if exists else "no_entry")
    return dict(matrix=result,dagger=[decide("simulation","habit edit"),decide("researcher","habit edit"),decide("researcher","habit decide",("kept","undecided"))])


def daily(d):
    projected=[]
    for phase in ("before","after"):
        workspace=d[phase]
        files=workspace["files"]
        result={}
        logs=files["daily/ledger.json"]
        external=workspace["extra"]["longterm/ledger"]
        for log,owner in [(logs,"daily"),(external,"longterm")]:
            path=phase+"."+owner+"/ledger"
            fields={"job","owner","charges","events"}|({"seat"} if owner=="longterm" else set())
            need(type(log) is list and log,path,"empty ledger")
            for i,r in enumerate(log):
                loc=f"{path}.{i}"
                need(type(r) is dict and set(r)==fields and r["owner"]==owner,loc,"fields and owner")
                for k in fields&{"job","seat"}:
                    need(type(r[k]) is str and r[k],loc+"."+k,"nonempty")
                need(type(r["charges"]) is list and all(type(v) is int and v>=0 for v in r["charges"]),
                     loc+".charges","nonnegative integer")
                need(type(r["events"]) is list and all(type(v) is str and v for v in r["events"]),
                     loc+".events","event name")
            unique([r["job"] for r in log],path+".job")
        blocked={v:key for r in external for key in ("seat","job","events")
                 for v in (r[key] if key=="events" else [r[key]])}
        def inspect(value,path):
            if type(value) is str:
                need(value not in blocked,path,"longterm "+blocked.get(value,""))
            elif isinstance(value,(list,dict)):
                for key,child in (value.items() if isinstance(value,dict) else enumerate(value)):
                    inspect(child,path+"."+str(key))
        for name,raw in files.items():
            need(name.startswith("daily/"),name,"daily source")
            inspect(raw,"GET /v1/"+name[6:-5]+" "+name)
        jobs=[r["job"] for r in logs]
        charges=[c for r in logs for c in r["charges"]]
        public=[e for r in logs for e in r["events"]]
        need(not set(jobs)&{r["job"] for r in external},"GET /v1/jobs jobs","longterm")
        checks={"overview":{"items":jobs},"jobs":{"jobs":jobs},"events":{"public":public},"budget":{"charges":charges}}
        for row in workspace["responses"]:
            route=row["route"]
            name=route[8:]
            reads=["daily/"+name+".json"]
            if name in checks or name=="overview":
                reads.append("daily/ledger.json")
            need(route not in result and row["reads"]==reads,route,"reads")
            source=files[row["reads"][0]]
            if name in checks:
                for k,v in checks[name].items():
                    need(encode(source)==encode({k:v}),route+" "+k,"ledger ownership")
                source=checks[name]
            inspect(row["body"],route+" body")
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
