"""Synthetic P11 item acceptance, rule effectiveness and intent replay."""
from contracts import canonical, need, integer, ref

PATH="rules.json."


def effect(actions):
    latest={}
    intents={}
    committed=set()
    writes={}
    heads={}
    for row in actions:
        op=row["op"]
        study=row["study"]
        ruleset=row["ruleset"]
        source=ruleset["study"]["id"]
        version=canonical(ruleset)
        owner=(source,version)
        local=(study,version)
        seq=integer(row["effect_seq"],PATH+"actions.effect_seq")
        intent=row["intent"]
        scope=row["scope"]
        if op in ("approve","withdraw"):
            need(intent is None,PATH+"actions.intent","effect only")
            need(seq==heads.get(study,0)+1,PATH+"actions.effect_seq","sequence")
            heads[study]=seq
            need(latest.get(owner,{}).get("op")!="withdraw",PATH+"actions","rule_withdrawn")
            if op=="withdraw":
                need(local==owner and owner in latest,PATH+"actions.ruleset","source approval")
            else:
                need(scope["dataset"]["study"]["id"]==study,PATH+"actions.scope","study")
                need(local==owner or owner in latest,PATH+"actions.ruleset","source approval")
            latest[local]=row
            continue
        need(op in ("prepare","commit","publish") and intent,PATH+"actions.intent","operation")
        if op!="prepare":
            need(intent in intents,PATH+"actions.intent","prepare required")
            for field in ("study","ruleset","scope","effect_seq"):
                need(row[field]==intents[intent][field],PATH+"actions."+field,"prepare binding")
        revoked=latest.get(owner,{}).get("op")=="withdraw"
        if op=="publish":
            if intent in committed:
                writes.setdefault(intent,dict(study=study,ruleset=ruleset,effect_seq=seq,key=intent+"#0",
                                              status="撤回前已處理" if revoked else "已處理"))
            continue
        need(not revoked,PATH+"actions","rule_withdrawn")
        approval=latest.get(local)
        need(approval and approval["op"]=="approve",PATH+"actions.study","approval")
        need(seq==approval["effect_seq"],PATH+"actions.effect_seq","latest approval")
        need(scope==approval["scope"],PATH+"actions.scope","approved scope")
        if op=="prepare":
            need(intent not in intents,PATH+"actions.intent","duplicate prepare")
            intents[intent]=row
        else:
            committed.add(intent)
    return list(writes.values())


def matches(d,text):
    words,labels=d["labels"],d["exclusive"]
    need(len(words)==len(labels)>0 and len(set(labels))==len(labels),PATH+"labels","exclusive mapping")
    return {label for word,label in zip(words,labels) if word in text}


def subject(row):
    return dict(dataset=row["dataset"],item=row["item"])


def classifier(d):
    """Index preview rows once. Comment-only subjects have no group or score gate."""
    def identity(obj,field):
        path=PATH+field
        need(isinstance(obj,dict) and set(obj)=={"dataset","item"},path,"dataset and item fields only")
        item=obj["item"]
        need(isinstance(item,str) and item,path+".item","item reference")
        ds=obj["dataset"]
        need(isinstance(ds,dict) and isinstance(ds.get("study"),dict),path+".dataset","fixed dataset")
        study=ds["study"].get("id")
        name=ds.get("id")
        need(study in d["studies"] and name and ds==ref("dataset",name,1,dict(study=study,batch=name),study),
             path+".dataset","fixed version")
        return canonical(ds),item

    exceptions={identity(obj,"exceptions") for obj in d["exceptions"]}
    rows={}
    winners={}

    def exclude(key,row,text):
        if row and row["language"]!=d["language"]:
            return "out_of_scope"
        if key in exceptions:
            return "exception"
        if d["drop"] in text:
            return "filtered"

    for row in d["rows"]:
        need("dataset" in row and "item" in row,PATH+"rows","dataset and item")
        key=identity(subject(row),"rows")
        need(key not in rows,PATH+"rows","unique dataset and item")
        rows[key]=row
        if exclude(key,row,row["text"]):
            continue
        group=(key[0],row["group"])
        score=row["score"]
        need(score is None or type(score) is int,PATH+"rows.score","nullable integer")
        rank=(score is None,-score if score is not None else 0,key[1].encode())
        if group not in winners or rank<winners[group][0]:
            winners[group]=(rank,key)

    def classify(obj,field):
        key=identity(obj,field)
        row=rows.get(key)
        item=obj["item"]
        need(row or item in d["comments"],PATH+field+".item","comment reference")
        text=row["text"] if row else d["comments"][item]
        reason=exclude(key,row,text)
        if reason:
            return reason,set()
        if row:
            if winners[key[0],row["group"]][1]!=key:
                return "merged",set()
            if row["score"] is None:
                return "ambiguous",set()
        hits=matches(d,text)
        return ("conflict" if len(hits)>1 else "applied" if hits else "no_match"),hits

    return classify


def revise(d,accept):
    need(isinstance(accept,dict) and accept.get("mode") in ("items","rule"),PATH+"accept.mode","items or rule")
    locked=d["locked"]
    target={k:locked[k] for k in ("dataset","item")}
    need(locked["label"] in d["exclusive"] and locked["by"]=="researcher" and locked["reason"].strip(),
         PATH+"locked","label, researcher and reason")

    classify=classifier(d)

    def preview(items,field):
        path=PATH+field
        need(isinstance(items,list) and items,path,"nonempty preview")
        for obj in items:
            route,_=classify(obj,field)
            at=path+"."+obj["item"]
            need(obj!=target,at,"locked")
            need(route=="applied",at,route)
        need(len(set(map(canonical,items)))==len(items),path,"unique items")

    def conflict(obj,hits):
        return dict(obj,labels=[x for x in d["exclusive"] if x in hits])

    manual=d["manual"]
    preview(manual,"manual")
    _,hits=classify(target,"locked")
    conflicts=[]
    if len(hits)>1:
        conflicts.append(conflict(locked,hits))
    elif hits and locked["label"] not in hits:
        conflicts.append(locked)

    by_item=accept["mode"]=="items"
    if by_item:
        chosen=accept.get("items")
        preview(chosen,"accept.items")
        need(all(x in manual for x in chosen),PATH+"accept.items","preview subset")
    else:
        need(accept.get("ruleset")==d["ruleset"],PATH+"accept.ruleset","fixed version")
        scope=accept.get("scope",{}).get("dataset")
        need(scope and any(x["dataset"]==scope for x in manual),PATH+"accept.scope","preview dataset")
        chosen=[x for x in manual if x["dataset"]==scope]

    later=[]
    held=[]
    for obj in d["later"]:
        route,hits=classify(obj,"later")
        if by_item or obj==target or obj["dataset"]!=scope:
            continue
        if route=="applied":
            later.append(obj)
        elif route=="conflict":
            conflicts.append(conflict(obj,hits))
        elif route in ("exception","ambiguous"):
            held.append(dict(obj,reason=route))
    return dict(accepted=chosen,next_batch=later,held=held,locked_reason=locked["reason"],conflicts=conflicts)


def corrections(d):
    ruleset=d["ruleset"]
    body={k:d[k] for k in ("language","labels","exclusive","steps","order")}
    need(ruleset==ref("ruleset","review",d["version"],body,"jia"),PATH+"ruleset","fixed version")
    seen=set()
    for adoption in d["adoptions"]:
        key=adoption["study"]
        need(key not in seen and adoption["ruleset"]==ruleset and adoption["preview"] is True,
             PATH+"adoptions","unique study, preview and version")
        seen.add(key)
    need(seen and seen==set(d["studies"])==d["corrections"].keys(),PATH+"studies","adopted")
    need(set(d["corrections"].values())<={"keep_original","accept_correction"},PATH+"corrections","decision")
    need(d["later"] and all(x["item"] in d["comments"] for x in d["later"]),PATH+"later","comment reference")
    need(d["actions"] and d["actions"][-1]["op"]=="publish",PATH+"actions","publication attempted")
    need(any(row["op"]=="withdraw" for row in d["actions"]),PATH+"withdraw","correction requires withdrawal")
    for row in d["actions"]:
        need(row["ruleset"]==ruleset and row["study"] in seen,PATH+"actions.ruleset","adoption")
    for obj in d["manual"]+d["later"]+[d["locked"],d["misuse"]]+[r["scope"] for r in d["actions"]]:
        ds=obj["dataset"]
        study=ds["study"]["id"]
        name=ds["id"]
        need(ds==ref("dataset",name,1,dict(study=study,batch=name),study)
             and study in seen,PATH+"dataset","fixed version")
    err=d["misuse"]
    need(err["version"]==d["version"] and {err["actual"],err["reviewed"]}==set(d["exclusive"]),PATH+"misuse","version/label")
    branch=dict(parent=err["version"],version=err["version"]+1,
                items=[{k:err[k] for k in ("dataset","item")}])
    accepted=sorted(k for k in seen if d["corrections"][k]=="accept_correction")
    return dict(branch=branch,corrected=accepted,original_preserved=bool(seen-set(accepted)))
