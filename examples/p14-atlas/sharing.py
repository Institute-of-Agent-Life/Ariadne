"""Synthetic rights, target recovery and request ownership."""
from decimal import Decimal
from hashlib import sha256
from records import resolve, reference, stream
from check import need, utc, canonical, digest, local_copy, compare_results

USES = set("see search similar compare borrow run cite export".split())
SUMMARY = {"title","construct","conclusion_status"}


def decide(d, viewer, ref, use, field, revoked=False, local=False):
    if viewer==ref["study"]:
        return [viewer]
    allowed = []
    for grant in d["grants"]:
        if grant["to"]!=viewer or grant["from"]!=ref["study"]:
            continue
        if revoked or utc(grant["expires_at"])<=utc(d["at"]):
            if not local or grant["after_revoke"]!="keep" or use in ("borrow","export"):
                continue
        for item in grant["items"]:
            select = item["select"]
            matches = (select.get("ref")==ref or select.get("kind")==ref["kind"] and
                       (select.get("all") is True or select.get("id")==ref["id"] and select.get("versions")=="all"))
            if not matches or use not in item["uses"]:
                continue
            if use in ("borrow","compare","run") and item["level"]!="full":
                continue
            if item["level"]=="full" or field in SUMMARY or field=="excerpt" and item["level"]=="excerpt":
                allowed.append(grant)
    return allowed


def batch(d, viewer, requests, use="see"):
    def visible(node):
        if isinstance(node,list):
            return bool(node) and all(visible(v) for v in node)
        if isinstance(node,dict):
            if "sha256" in node:
                try:
                    resolve(d,node,"batch")
                except ValueError:
                    return False
                return bool(decide(d,viewer,node,use,"title"))
            return bool(node) and all(visible(v) for v in node.values())
        return True
    return "ok" if visible(requests) else "not_found"


def borrow(d,kind,revoked=False):
    b = d["borrows"][kind]
    ref = b["source"]
    source = resolve(d,ref,"borrows."+kind,kind)
    grant = resolve(d,b["grant"],"borrows."+kind+".grant","grant")
    if grant not in decide(d,b["viewer"],ref,"borrow","text",revoked):
        return dict(copy=None,edit=None,stop=["disabled",b["history"]])
    copy=resolve(d,d["copies"][kind],"copies."+kind,"borrow")
    revision=d["revisions"][kind]
    need(copy["before"]==source and copy["source"]==ref,"copies."+kind+" source binding")
    changed=(dict(body=source,annotation=revision) if kind in ("judgment_event","claim")
             else dict(source,**revision))
    need(copy["after"]==changed,"copies."+kind+" revision binding")
    result = local_copy(kind,d["edits"][kind],grant["after_revoke"],source,
                        d["revisions"][kind],d["probe"])
    need("stop" in result,"edits."+kind+" forbidden")
    result["stop"][1] &= b["history"]
    return result


def recovery(events):
    state,rights,writes,prior = None,True,0,False
    for op in events:
        if op=="revoke":
            rights=False
            prior = state in ("committed","pending","published")
        elif op=="prepare":
            if state is None:
                state="prepared" if rights else "void"
        elif op=="commit":
            need(state,"phases.commit needs prepare")
            if state=="prepared":
                state="committed" if rights else "void"
        elif op=="io_error":
            need(state=="committed","phases.io_error commit")
            state="pending"
        elif op in ("recover","publish"):
            if state=="prepared" and op=="recover":
                state="void"
            elif state in ("committed","pending"):
                state="published"
                writes+=1
            else:
                need(state in ("published","void"),"phases.recover state")
        elif op=="dispatch":
            need(state in ("committed","published"),"phases.dispatch commit")
            state="running" if rights else "blocked"
        else:
            raise ValueError("phases.op "+str(op))
    return state,writes,"撤回前已提交" if prior else None


def interrupted(d,kind):
    owners = {}
    records = d[kind]
    for row in records:
        s,q = row.get("study"),row["request_id"]
        need(s in d["studies"] and [s,q] in d["requests"],kind+".study first write")
        key = "s"+sha256((s+"\0"+q).encode()).hexdigest()[:40]
        need(key not in owners,kind+".study duplicate")
        owners[key]=s
    need(len(owners)==len(d["requests"]),kind+".study missing")
    return owners


def targets(d,results):
    seen = {}
    for row in d["targets"]:
        t = row["target"]
        tid = digest(t)[:40]
        study = t["local"]["study"]
        adoption = resolve(d,t["adoption"],"targets.adoption","borrow")
        dataset = resolve(d,t["dataset"],"targets.dataset","dataset")
        local = resolve(d,t["local"],"targets.local","ruleset")
        need(tid not in seen and adoption["local"]==t["local"] and
             adoption["source"]==reference(d["objects"]["甲R1"]) and t["scope"]==dataset and
             dataset["window"] in d["datasets"] and local["steps"] in d["forks"] and
             t["dataset"]["study"]==t["adoption"]["study"]==study,"targets identity scope")
        done = {}
        order = ["preview","check","approve","commit","rerun","result"]
        for event in stream(row["events"],"targets.events"):
            op = event["op"]
            request = event["request_id"]
            version = d["objects"]["甲R2"]["version"]
            need(request==f"p:{tid}:{op}:v{version}","targets.request_id")
            content = {k:v for k,v in event.items() if k!="seq"}
            if op in done:
                need(content==done[op],"targets.request_id conflict")
                continue
            need(len(done)<len(order) and op==order[len(done)],"targets.events order "+op)
            if op=="result":
                receipt=resolve(d,event["receipt"],"targets.receipt","target_result")
                need(receipt["target_id"]==tid and receipt["rerun"]==d["adoptions"][study].get("run"),
                     "targets.receipt identity")
            done[op]=content
        if "result" not in done or results[study] in ("restricted","not_run"):
            seen[tid]=results[study] if results[study]=="restricted" else "not_run"
        else:
            samples=resolve(d,receipt["rerun"],"targets.rerun","rerun")["samples"]
            seen[tid]=compare_results([tuple(Decimal(sum(r))/len(r) for r in samples)],"1e-9")
    return seen


def derive(d):
    from twins import projections
    refs = {name:reference(obj) for name,obj in d["objects"].items()}
    def can(s,key,use,f="text"):
        return bool(decide(d,s,refs[key],use,f))
    need(len(set(d["studies"]))==len(d["studies"]) and "丁" in d["studies"],"studies hidden control")
    for g in d["grants"]:
        need(g["purposes"].strip() and g["purposes"]==d["purpose"] and g["from"] in d["studies"] and g["to"] in d["studies"]
             and g["after_revoke"] in ("keep","stop") and g["items"],"grants purposes study")
        utc(g["expires_at"])
        for item in g["items"]:
            resolve(d,item["select"]["ref"],"grants.items.select.ref")
            uses = item["uses"]
            need(len(uses)==len(set(uses)) and set(uses)<=USES and
                 item["level"] in ("summary","excerpt","full") and
                 item["select"]["ref"]["study"]==g["from"],"grants items uses level")
    need(len(d["targets"])==len(d["datasets"])*len(d["forks"]),"targets incomplete")
    need(all(d["labels"].values()) and all(x in ("problem","fixed","unknown") for row in d["labels"].values()
         for x in row),"labels enum")
    need(set(d["fragments"])<={"title","text"},"fragments field")
    need(d["probe"] and all(q.strip() for q in d["probe"]),"probe text")
    for version in ("甲R1","甲R2"):
        steps=d["objects"][version]["content"]["steps"]
        need(steps and len(steps)==len(set(steps)) and set(steps)<={"keep","split","merge"},"objects.ruleset steps")
    need(set(d["objects"]["甲R2"]["content"]["steps"])-set(d["objects"]["甲R1"]["content"]["steps"]),
         "objects replacement steps")
    need(len(d["batch"]) and all(r["items"] for r in d["batch"]),"batch items")
    results,stages = {},{}
    for s,a in d["adoptions"].items():
        need(can(s,"甲R1","borrow"),"adoptions old version")
        need(not a["authorized"] or a["approved"],"adoptions."+s+" approval")
        if not a["authorized"]:
            need(set(a)=={"approved","authorized"},"adoptions."+s+" unauthorized run binding")
        if not can(s,"甲R2","borrow") or not can(s,"甲R2","run"):
            results[s]="restricted"
        elif not a["approved"] or not a["authorized"]:
            results[s]="not_run"
            stages[s]="待授權" if a["approved"] else "待採用"
        else:
            need(a.get("run"),"adoptions."+s+" missing run")
            rows = resolve(d,a["run"],"adoptions."+s+".run","rerun")["samples"]
            need(a["run"]["study"]==s and rows==a["samples"] and len(rows)==2 and
                 all(r and all(type(x) is int and x in (0,1) for x in r) for r in rows),"adoptions samples")
            results[s]=compare_results([tuple(Decimal(sum(r))/len(r) for r in rows)],"1e-9")
    need(all(not v["approved"] or can(s,"甲R2","borrow") or v["authorized"]
             for s,v in d["adoptions"].items()),"adoptions.approved restricted replacement")
    by_target = targets(d,results)
    rights = []
    locks = []
    for i,phase in enumerate(d["phases"]):
        ops=[]
        for event in stream(phase,"phases"):
            need(event["target"]==d["targets"][i]["target"] and
                 event["study"]==event["target"]["dataset"]["study"],"phases.target study")
            if event["op"]=="commit":
                need(event["locks"]==["coding","share","access"],"phases.locks order")
                locks=event["locks"]
            else:
                need(not event["locks"],"phases.locks unexpected")
            ops.append(event["op"])
        rights.append(recovery(ops))
    owners = interrupted(d,"refusal")
    need(owners==interrupted(d,"sweep"),"sweep.study inconsistent")
    from twins import catalog_for, project
    # The extra catalog is used for the byte comparison. The exhaustive per-route
    # projection over the full P04 logs is also checked in twins.verify.
    twin,base = projections(d,True),projections(d,False)
    fields = d["fragments"]
    withdrawn = set(d["objects"]["甲R1"]["content"]["steps"])
    need(all(d["objects"][k]["content"].get("title") for k in ("甲A1","乙B1")),"objects title")
    b=d["objects"]["乙B1"]["content"]
    need(b["estimates"] and len(b["estimates"])==len(b["definitions"]),"objects comparison columns")
    # Distinguish a surviving local permission from a newly permitted read.
    retained=sum(bool(decide(d,g["to"],it["select"]["ref"],u,"title",True,True))
                 for g in d["grants"] for it in g["items"] for u in it["uses"])
    return dict(retained_permissions=retained,inadequate=sum(it["level"]!="full" and "compare" in it["uses"] and
                                 utc(g["expires_at"])>utc(d["at"]) and g["to"]=="甲"
                                 for g in d["grants"] for it in g["items"]),
                probe_size=len(d["probe"]),access_counts={u:sum(bool(decide(d,g["to"],it["select"]["ref"],u,"title"))
                                    for g in d["grants"] for it in g["items"]) for u in sorted(USES)},
                excerpt="excerpt" in project(d,"戊",d["objects"]["乙B1"],"similar").get("fields",{}),
                checked=sum(len(row["items"]) for row in d["batch"]),
                changed_labels=len(set(d["labels"]["甲"]))>1,
                borrow={k:borrow(d,k) for k in d["borrows"]},requests=len(owners),owner=list(owners.values()),
                batch=batch(d,"甲",d["batch"]), nested="nested" in twin["outbound"]["fields"],
                visible=sorted({o["study"] for k,o in refs.items() if o["study"]!="甲" and can("甲",k,"search","title")}),
                denied=[can("甲","丙D1",u) for u in ("similar","borrow","see")],
                similar=[can("戊","乙B1","similar","title"),can("戊","乙B1","see")],
                after=[f for f in fields if decide(d,"乙",refs["甲A1"],"see",f,True,True)],
                fields=[len(decide(d,"乙",refs["甲A1"],"see",f)) for f in fields],
                propagation=results,stages=stages,summary="not_run" if stages else "complete",
                old_only=can("丙","甲R2","borrow"),effects=[v[0] for v in rights],
                publications=[list(v[1:]) for v in rights],independent="丁" not in results,
                inherited=[bool(withdrawn.intersection(f)) for f in d["forks"]],
                targets=len(by_target), target_results=list(by_target.values()),
                other_label=d["labels"]["乙"][-1],new_only="version" in d["version_events"] and "revoke" not in d["version_events"],
                private_equal=canonical(twin)==canonical(base),direct_equal=twin["direct"]==twin["missing"],
                detail=sorted(twin["detail"]),hidden_count="restricted" in twin["list"],
                locks=locks, announcement="latest" in twin["detail"])
