"""Synthetic release and alignment. No premise table or answer access."""
from decimal import Decimal
from records import stream, resolve
from check import align, utc, need


def available(d,name,at,arm,allowed,trail=()):
    if name in trail or name not in allowed or not d["access"].get(name):
        return False
    if d["owners"][name] not in (None,arm):
        return False
    log,seq,recorded,arrived,parents=d["sources"][name]
    if utc(recorded)>at or arrived and utc(arrived)>at or not (arrived or parents):
        return False
    return all(available(d,p["id"],at,arm,allowed,trail+(name,)) for p in parents)


def context(d,at,arm,heads=None):
    allowed={k for k,(log,seq,*_) in d["sources"].items() if heads is None or seq<=heads.get(log,0)}
    return sorted(k for k in allowed if available(d,k,at,arm,allowed))


def fold(d,arm):
    start,end=utc(d["cut"]),utc(d["end"])
    clock=start
    visible=set(context(d,start,arm,d["heads"]))
    judgment=forecast=request=approval=None
    batches=[]
    scored=[]
    consumed=[]
    for event in stream(d[arm],arm):
        op=event["op"]
        batch=len(batches)+1
        path=f"{arm}.{op}.batch{batch}"
        at=utc(event["at"])
        need(clock<=at<=end,path+" time")
        clock=at
        need(event["arm"]==arm and event["arm_version"]==1 and event["batch"]==batch,path+" arm version")
        need(arm!="now" or batch==1,path+" only one batch")
        if op=="receive":
            need(approval,path+" need approval")
        if op in ("judge","forecast"):
            field="judgment" if op=="judge" else "forecast"
            obj=resolve(d,event[field],path+"."+field,field)
            need(obj=={k:event[k] for k in ("arm","arm_version","batch","at")},path+" seal")
            if op=="judge":
                need(not judgment,path+" duplicate judgment")
                judgment=event[field]
            else:
                need(not forecast,path+" duplicate forecast")
                forecast=event[field]
        elif op=="raise":
            need(arm=="natural" and not request and judgment,path+" need")
            request=event["need"]
            need(request not in consumed,path+" need already received")
            info=resolve(d,request,path,"need")
            need(info["basis"] and all(r["id"] in visible and d["materials"].get(r["id"])==r
                                       for r in info["basis"]),path+" basis")
        elif op=="approve":
            need(request and event["need"]==request and not approval,path+" need approval")
            approval=request
        else:
            need(op=={"now":"execute","then":"release","natural":"receive"}[arm],path+" op")
            need(judgment and event.get("judgment")==judgment,path+" judgment required")
            need(event.get("forecast")==forecast and (forecast or arm=="natural"),path+" forecast")
            inputs=event["inputs"]
            names={r["id"] for r in inputs}
            need(names and len(names)==len(inputs) and all(d["materials"].get(r["id"])==r for r in inputs),
                 path+" inputs")
            if arm=="natural":
                need(approval and approval==event.get("need"),path+" approved need")
                need(len(info["items"])==len(inputs) and all(r in info["items"] for r in inputs)
                     and info["kind"]=="collection" and
                     all(d["sources"][k][2][:10]==info["date"] and
                         (d["sources"][k][0]==info["source"] or
                          d["sources"][k][4] and all(r["id"] in names for r in d["sources"][k][4]))
                         for k in names),path+" need_mismatch")
            elif arm=="now":
                need(at==end and names==set(context(d,end,arm)),path+" inputs at start or foreign_arm")
            else:
                need(names==set(context(d,at,arm))-visible,path+" available_at or foreign_arm")
            for name in sorted(names):
                pool=visible if arm=="then" else visible|names
                need(available(d,name,at,arm,pool|{name}),path+" sources "+name+" not_released")
            if arm=="natural":
                consumed.append(request)
            visible.update(names)
            batches.append(sorted(names))
            scored.append(bool(forecast))
            judgment=forecast=request=approval=None
    need(batches and not (judgment or forecast or request),arm+" incomplete release")
    return batches,scored


def fixed(d,initial):
    change=d["model_step"]
    keys=[]
    for step in stream(d["natural_fixed"],"natural_fixed"):
        need(step["op"]=="model" and set(step)=={"op","seq","actor","inputs","change","key"},
             "natural_fixed independent "+step["op"])
        need(step["key"]==change["key"] and step["change"]==change["change"],"natural_fixed model key")
        need([r["id"] for r in step["inputs"]]==initial,"natural_fixed inputs")
        keys.append(step["key"])
    need(keys==[change["key"]],"natural_fixed correspondence")
    return "matched" if change["required_field"] in initial else "needs_setup"


def merge_keys(left,right):
    shared=align(left,right)
    i=j=0
    for key in shared+[None]:
        while i<len(left) and left[i]!=key:
            if left[i] not in right:
                yield left[i],False
            i+=1
        while j<len(right) and right[j]!=key:
            yield right[j],right[j] in left
            j+=1
        if key is not None:
            yield key,False
            i+=1
            j+=1


def comparable(a,b,tol):
    for key in set(a)|set(b):
        if key in ("at","id","version","by"):
            continue
        if key not in a or key not in b:
            return False
        if key in ("value","se","interval") and "term" in a:
            x,y=([a[key]],[b[key]]) if key!="interval" else (a[key],b[key])
            if len(x)!=len(y) or any(abs(Decimal(i)-Decimal(j))>tol for i,j in zip(x,y)):
                return False
        elif a[key]!=b[key]:
            return False
    return True


def divergence(origin,arm,doc=None,finished=True,skip=(),missing=(),tolerance="1e-9"):
    def index(steps):
        rows={}
        for s in steps:
            if isinstance(s,list):
                k,val=s
                role="human" if k.split(":")[0]=="change" else k if k in ("data","result") else "choice"
                s=dict(key=k,role=role,status="replayed",output=dict(value=val))
            k=s["key"]
            need(k not in rows,"paths duplicate key "+k)
            rows[k]=s
        return rows
    def value(row):
        return resolve(doc,row["output"],"paths.output") if doc else row["output"]
    a,b=index(origin),index(arm)
    out={k:[] for k in ("human_change","data","choice","result","unknown","reordered")}
    for key,reordered in merge_keys(list(a),list(b)):
        x,y=a.get(key),b.get(key)
        role=(y or x)["role"]
        if role=="human":
            out["human_change"].append(key)
            continue
        if (key in missing or not y and key not in skip and not finished or
            any(s and (s["status"] not in ("executed","replayed") or s["output"] is None) for s in (x,y))):
            out["unknown"].append(key)
            continue
        if reordered:
            out["reordered"].append(key)
        if reordered or not x or not y or not comparable(value(x),value(y),Decimal(tolerance)):
            category="data" if role=="technical" else role
            need(category in ("data","choice","result"),"paths role")
            out[category].append(key)
            if "first" not in out:
                out.update(first=key,category=category)
                if out["unknown"]:
                    out["note"]="首次可證實的分歧，之前有未知步驟"
    for cat in ("data","choice","result"):
        out["first_"+cat+"_divergence"]=next(iter(out[cat]),None)
    return out


def chain(d,item):
    sample=resolve(d,item["sample"],"traces.sample","sample")
    clean=resolve(d,sample["clean"],"traces.clean","cleaning")
    units=clean["units"]
    need(units==d["units"] and clean["rule"] in ("merge","split"),"traces.clean units")
    n=len(set(units)) if clean["rule"]=="merge" else len(units)
    need(n==sample["n"] and sample["eligible"] is (n>=d["threshold"]),"traces.sample eligibility")
    run=resolve(d,item["estimate"],"traces.estimate","estimate_input")
    need(run["sample"]==item["sample"] and set(run["values"])=={str(i) for i in range(n)},
         "traces.estimate sample binding")
    sentence=resolve(d,item["sentence"],"traces.sentence","sentence")
    need(sentence["estimate"]==item["estimate"] and
         sentence["text"]==f"樣本 {n}，正例 {sum(run['values'].values())}","traces.sentence text")
    return run["values"]


def paths(d):
    rows=d["paths"]
    counts=[len(set(d["units"])),len(d["units"])]
    need(len({path[0]["key"] for path in rows.values()})==1,"paths.human change key")
    for name,path in rows.items():
        prev=[]
        for step in path:
            need(step["status"] in ("executed","replayed","hypothetical","awaiting_authorization"),
                 "paths."+name+".status")
            k=step["key"]
            expected={"human":"change","choice":k,"data":"data","result":"result"}.get(step["role"])
            need(expected==k.split(":")[0] and step["output"]["kind"]=="path_"+expected and
                 (step["role"]!="choice" or k in ("model","sample")),"paths."+name+".role key")
            need(step["inputs"]==prev,"paths."+name+" inputs")
            obj=resolve(d,step["output"],"paths."+name)
            if k=="model":
                need(obj["value"] in ("m","n"),"paths.model declaration")
            if k=="data":
                need(obj["value"] in ("x","y"),"paths.data declaration")
            if step["role"]=="result":
                need(obj["n"]==int(resolve(d,path[1]["output"],"paths.sample")["value"]),
                     "paths.result sample size")
                import re
                need(obj["term"]=="share" and obj["estimand"]=="indicator" and obj["unit"]=="product"
                     and obj["scale"]=="fraction" and obj["status"]=="succeeded","paths."+name+" result specification")
                need(len(obj["interval"])==2 and all(re.fullmatch(r"-?[0-9]+(?:\.[0-9]+)?",x)
                     for x in [obj["value"],obj["se"]]+obj["interval"]),"paths.result decimal")
                need(Decimal(obj["interval"][0])<=Decimal(obj["value"])<=Decimal(obj["interval"][1]),
                     "paths.result interval")
                p=Decimal(obj["value"])
                need(0<=p<=1 and abs(Decimal(obj["se"])-(p*(1-p)/obj["n"]).sqrt())<=Decimal("1e-9")
                     and all(0<=Decimal(x)<=1 for x in obj["interval"]),"paths.result binary se interval")
            if step["key"]=="sample":
                need(obj["value"] in list(map(str,counts)),"paths."+name+".sample n")
            prev=[step["output"]]
    diffs=[divergence(rows["origin"],rows[k],d) for k in ("then","now","natural")]
    outcomes=[]
    for i,pair in enumerate(d["traces"]):
        a,b=[chain(d,item) for item in pair]
        for name,item in zip(("origin","then"),pair):
            step=rows[name][1]
            need(len(step["samples"])==len(d["traces"]) and step["samples"][i]==item["sample"] and
                 resolve(d,item["sample"],"traces.sample")["n"]==
                 int(resolve(d,step["output"],"paths.sample")["value"]),
                 "traces.sample "+name+" binding")
        outcomes.append(sum(a.values())*len(b)==sum(b.values())*len(a))
    values=[resolve(d,rows[k][-1]["output"],"paths.result")["value"] for k in ("origin","then","now")]
    need(outcomes==[values[0]==v for v in values[1:]],"paths.result traces")
    return diffs,counts,outcomes
