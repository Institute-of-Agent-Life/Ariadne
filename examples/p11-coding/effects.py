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


def revise(d,accept):
    need(isinstance(accept,dict) and accept.get("mode") in ("items","rule"),PATH+"accept.mode","items or rule")
    def hit(target):
        return d["labels"][0] in d["comments"].get(target["item"],"")
    locked=d["locked"]
    target={k:locked[k] for k in ("dataset","item")}
    manual=d["manual"]
    need(manual and len(set(map(canonical,manual)))==len(manual) and all(map(hit,manual))
         and target not in manual,PATH+"manual","unique unlocked hits")
    need(locked["item"] in d["comments"],PATH+"locked.item","comment reference")
    need(locked["label"] in d["exclusive"] and locked["by"]=="researcher" and locked["reason"].strip(),
         PATH+"locked","label, researcher and reason")
    conflicts=[locked] if hit(locked) and locked["label"]!=d["exclusive"][0] else []
    if accept["mode"]=="items":
        chosen=accept.get("items")
        need(chosen and len(set(map(canonical,chosen)))==len(chosen) and
             all(x in manual for x in chosen),PATH+"accept.items","preview subset")
        later=[x for x in d["later"] if x in chosen]
    else:
        need(accept.get("ruleset")==d["ruleset"],PATH+"accept.ruleset","fixed version")
        scope=accept.get("scope",{}).get("dataset")
        need(scope and any(x["dataset"]==scope for x in manual),PATH+"accept.scope","preview dataset")
        chosen=[x for x in manual if x["dataset"]==scope]
        later=[x for x in d["later"] if x["dataset"]==scope and x!=target and hit(x)]
    return dict(accepted=chosen,next_batch=later,locked_reason=locked["reason"],conflicts=conflicts)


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
