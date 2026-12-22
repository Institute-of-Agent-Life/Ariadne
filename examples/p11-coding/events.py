"""Synthetic P11 request transport and replay of complete dataset events."""
from contracts import canonical, digest, eligible, integer, need, number, ref, utc

PATH="journal.json."


def suggestion(doc,key):
    matches=[s for s in doc["suggestions"] if s["id"]==key]
    need(len(matches)==1,PATH+"suggestion","unique id")
    return matches[0]


def definition(doc,v):
    need(1<=integer(v,PATH+"definition")<=len(doc["definitions"]),PATH+"definition","existing version")
    return ref("definition","tone",v,doc["definitions"][v-1])


COMMON={"seq","set","request_id","at","by"}
CHILD={"item","type","prev","body"}
BATCH=COMMON|{"type","events"}
SINGLE=COMMON|CHILD
REQUEST={"request_id","at","caller","definition"}
ACTION={"type","item","label","quote","prev"}
INPUTS={"judged":ACTION,"returned":ACTION,"seen":{"type","item","suggestion"}}
BODIES={"judged":{"definition","labels","reason","undetermined_reason","reason_code","evidence"},
        "returned":{"definition","reason"},"seen":{"suggestion"}}


def fields(value,allowed,path):
    need(isinstance(value,dict),PATH+path,"object")
    diff=sorted(set(value)^allowed)
    need(not diff,PATH+path,"event fields "+str(diff))


def request_fields(a):
    need(isinstance(a,dict),PATH+"request","object")
    kind=a.get("type")
    need(kind in ("judged","returned","seen","batch"),PATH+"type","operation")
    outer=REQUEST|({"delivery"} if "delivery" in a else set())
    fields(a,outer|({"type","items"} if kind=="batch" else INPUTS[kind]),"request")
    if kind=="batch":
        need(isinstance(a["items"],list) and a["items"],PATH+"items","nonempty batch")
        for i,action in enumerate(a["items"]):
            need(isinstance(action,dict) and action.get("type") in ("judged","returned","seen"),
                 PATH+f"items.{i}.type","operation")
            fields(action,INPUTS[action["type"]],f"items.{i}")


def event_line(a,seq,doc):
    request_fields(a)
    caller=doc["callers"].get(a.get("caller"))
    need(caller and caller["id"] and caller["role"]=="researcher",
         PATH+"caller","registered researcher")
    version=a["definition"]
    fixed=definition(doc,version)

    def child(action):
        kind=action["type"]
        item=action["item"]
        need(item in doc["text"],PATH+"item","registered subject")
        body=dict(definition=fixed)
        if kind=="seen":
            s=suggestion(doc,action["suggestion"])
            need((s["item"],s["definition"])==(item,version),PATH+"suggestion","item and version")
            body=dict(suggestion=dict(id=s["id"],sha256=digest(canonical(s))))
        else:
            need(action["quote"]==doc["text"][item],PATH+"quote","evidence")
            if kind=="judged":
                label=action["label"]
                span=dict(span=[0,len(action["quote"])],quote=action["quote"])
                roles=dict(speaker="author",reporter="author",target="app",behaviour="review",stance=label)
                claim=dict(label=label,count=1,roles=roles,spans=[span])
                body.update(labels=[claim],reason="原句",undetermined_reason=None,reason_code="text",evidence=[span])
            else:
                need(kind=="returned" and action["label"] is None,PATH+"type","return")
                body.update(reason="重判")
        return dict(item=item,type=kind,prev=0 if kind=="seen" else action["prev"],body=body)

    common=dict(seq=seq,set=None,request_id=a["request_id"],at=a["at"],by=caller["role"])
    if a["type"]=="batch":
        return dict(common,type="batch",events=[child(v) for v in a["items"]])
    return dict(common,**child(a))


def body_definition(child,doc):
    kind=child["type"]
    body=child["body"]
    need(kind in ("judged","returned","seen"),PATH+"events.type","operation")
    fields(body,BODIES[kind],"body")
    if kind=="seen":
        link=body["suggestion"]
        fields(link,{"id","sha256"},"suggestion")
        s=suggestion(doc,link["id"])
        need(link["sha256"]==digest(canonical(s)) and child["item"]==s["item"],PATH+"suggestion","fixed content")
        return definition(doc,s["definition"])
    binding=body["definition"]
    need(isinstance(binding,dict) and binding==definition(doc,binding.get("version")),PATH+"definition","fixed content")
    need(isinstance(body["reason"],str) and body["reason"],PATH+"body.reason","text")
    return binding


def changes(row,doc,states):
    """Validate the entire row against the same state before applying any child."""
    seq=row["seq"]
    need(row.get("type") in ("batch","judged","returned","seen"),PATH+"events.type","operation")
    batch=row["type"]=="batch"
    fields(row,BATCH if batch else SINGLE,"events")
    need(row["set"] is None,PATH+"set","dataset journal")
    children=row.get("events") if batch else [row]
    need(children and isinstance(children,list),PATH+"events","nonempty")
    fixed=None
    for i,child in enumerate(children):
        need(isinstance(child,dict),PATH+"events","event object")
        if batch:
            fields(child,CHILD,f"events.{i}")
        need(child["item"] in doc["text"],PATH+"events.item","registered item")
        binding=body_definition(child,doc)
        need(fixed is None or binding==fixed,PATH+"definition","one fixed definition per batch")
        fixed=binding
    v=fixed["version"]
    updates={}
    opened=[]
    stale=[]
    for i,child in enumerate(children):
        body,item,kind=child["body"],child["item"],child["type"]
        if kind=="seen":
            eligible(states.get((item,v),{}).get("label"),PATH+"seen")
            opened.append(dict(item=item,definition=v,seq=seq))
            continue
        key=(item,v)
        need(key not in updates,PATH+"events","unique keys")
        latest=states.get(key,{}).get("seq",0)
        if integer(child.get("prev"),PATH+"prev")!=latest:
            stale.append(dict(item=item,definition=v,seq=latest))
        label=None
        if kind=="judged":
            claims=body.get("labels")
            need(isinstance(claims,list) and len(claims)==1,PATH+"labels","one judgment")
            claim=claims[0]
            fields(claim,{"label","count","roles","spans"},"labels")
            fields(claim["roles"],{"speaker","reporter","target","behaviour","stance"},"labels.roles")
            need(all(isinstance(x,str) for x in claim["roles"].values()),PATH+"labels.roles","text")
            integer(claim["count"],PATH+"labels.count")
            need(isinstance(body["reason_code"],str) and
                 (body["undetermined_reason"] is None or isinstance(body["undetermined_reason"],str)),
                 PATH+"body.reason_code/undetermined_reason","text")
            label=claim["label"]
            need(isinstance(label,str) and label in {r["id"] for r in doc["definitions"][v-1]["labels"]},
                 PATH+"label","definition")
            text=doc["text"][item]
            spans=[dict(span=[0,len(text)],quote=text)]
            need(body["evidence"]==claim["spans"]==spans,PATH+"quote","evidence")
        else:
            eligible(states.get(key,{}).get("label"),PATH+"returned")
        event=f"tone#{seq}"+(f".{i}" if batch else "")
        updates[key]=dict(seq=seq,label=label,event=event)
    return updates,opened,stale


def fold(events,doc):
    states={}
    seen=[]
    saved=set()
    previous=None
    for seq,row in enumerate(events,1):
        need(isinstance(row,dict),PATH+"events","event object")
        need(integer(row.get("seq"),PATH+"seq")==seq and row.get("request_id") and
             row["request_id"] not in saved,PATH+"seq","continuous, unique request_id")
        need(row.get("by")=="researcher",PATH+"by","researcher")
        stamp=utc(row.get("at"),PATH+"at")
        need(previous is None or stamp>=previous,PATH+"at","order")
        previous=stamp
        saved.add(row["request_id"])
        updates,opened,stale=changes(row,doc,states)
        need(not stale,PATH+"prev","stale event "+str(stale))
        states.update(updates)
        seen.extend(opened)
    versions={}
    for (item,v),state in states.items():
        versions.setdefault(str(v),{})[item]=state
    return versions,seen


def simulate(attempts,doc):
    events=[]
    results=[]
    states={}
    saved={}
    previous=None
    for a in attempts:
        seq=len(events)+1
        event=event_line(a,seq,doc)
        stamp=utc(a["at"],PATH+"at")
        need(previous is None or stamp>=previous,PATH+"at","order")
        previous=stamp
        delivery=a.get("delivery","normal")
        need(delivery in ("normal","torn","lost_ack"),PATH+"delivery","transport")
        request=a["request_id"]
        need(request,PATH+"request_id","required")
        payload=canonical({k:v for k,v in a.items() if k not in ("at","delivery")})
        result=dict(request_id=request,seq=None)
        results.append(result)
        if request in saved:
            prior,old_seq=saved[request]
            result.update(outcome="replayed" if payload==prior else "content_differs",seq=old_seq)
            continue
        updates,_,stale=changes(event,doc,states)
        if stale:
            result.update(outcome="conflict",latest=stale)
            continue
        line=canonical(event)+b"\n"
        if delivery=="torn":
            line=line[:len(line)//2]
        if not line.endswith(b"\n"):
            result.update(outcome="torn")
            continue
        events.append(event)
        states.update(updates)
        saved[request]=(payload,seq)
        result.update(outcome="lost_ack" if delivery=="lost_ack" else "accepted",seq=seq)
    return events,results


def journal(doc):
    need(doc["callers"] and all(c["id"] and c["role"] in ("assistant","researcher") for c in doc["callers"].values()),
         PATH+"callers","roles")
    for index,spec in enumerate(doc["definitions"]):
        need(spec["schema"]=="ariadne.definition/v1" and spec["parent"]==(index or None) and
             spec["labels"] and all(x["role"]=="topic" for x in spec["labels"]),PATH+"definitions","version and labels")
        utc(spec["valid"]["from"],PATH+"valid.from")
        need(spec["construct"] is None or isinstance(spec["construct"],dict),PATH+"construct","optional Ref")
        need(spec["valid"]["app_versions"] is None or isinstance(spec["valid"]["app_versions"],list),
             PATH+"valid.app_versions","optional list")
        need(spec["valid"]["languages"] and spec["roles"] is True,PATH+"valid.languages/roles","label claims")
        need(all(isinstance(x,dict) for x in spec["constraints"]),PATH+"constraints","constraint objects")
        if spec["valid"]["to"] is not None:
            utc(spec["valid"]["to"],PATH+"valid.to")
        for example in spec["examples"]:
            need(isinstance(example,dict) and example["record"] in doc["text"] and example["version"]==1
                 and example["span"]==[0,len(doc["text"][example["record"]])] and example["role"]=="boundary",
                 PATH+"examples","record version, role and range")
    events,requests=simulate(doc["attempts"],doc)
    states,seen=fold(events,doc)
    v=integer(doc["revision"],PATH+"revision")
    definition(doc,v)
    examples={e["record"] for e in doc["definitions"][v-1]["examples"]}
    counts={k:dict(correct=0,n=0) for k in ("used","unused")}
    conflict=[]
    covered=set()
    ids=set()
    keys=set()
    population=set()
    for s in doc["suggestions"]:
        item,version=s["item"],s["definition"]
        definition(doc,version)
        need(s["id"] and s["id"] not in ids and (item,version) not in keys,PATH+"suggestions","unique")
        ids.add(s["id"])
        keys.add((item,version))
        population.add(item)
        need(doc["text"].get(item)==s["quote"] and s["quote"],PATH+"suggestions.quote","evidence")
        need(s["label"] in {r["id"] for r in doc["definitions"][version-1]["labels"]},
             PATH+"suggestions.label","definition")
        confidence=number(s["confidence"],PATH+"suggestions.confidence")
        need(0<=confidence<=1,PATH+"suggestions.confidence","range")
        label=states.get(str(version),{}).get(item,{}).get("label")
        if label is None:
            continue
        if version==v-1 and label!=s["label"] and confidence>=number(doc["threshold"],PATH+"threshold"):
            conflict.append(item)
        if version==v:
            covered.add(item)
            bucket=counts["used" if item in examples else "unused"]
            bucket["n"]+=1
            bucket["correct"]+=int(label==s["label"])
    active={k for layer in states.values() for k,r in layer.items() if r["label"] is not None}
    population.update(active)
    return dict(requests=requests,states=states,seen=seen,conflict=sorted(conflict),
                conflicts=sum(r["outcome"]=="conflict" for r in requests),
                torn=sum(r["outcome"]=="torn" for r in requests),persisted=len(events),
                remaining=len(doc["text"])-len(active),recovered=sorted(active),
                not_covered=sorted(population-covered),**counts)
