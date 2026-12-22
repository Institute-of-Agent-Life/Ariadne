"""Synthetic release and alignment. No premise table or answer access."""
from decimal import Decimal, InvalidOperation
from records import KEY, stream, resolve
from check import align, utc, need


def available(d,ref,at,arm,allowed,trail=()):
    name=ref["id"]
    if d["materials"].get(name)!=ref or resolve(d,ref,"sources","material")!=d["sources"][name]:
        return False
    if name in trail or name not in allowed or not d["access"].get(name):
        return False
    if d["owners"][name] not in (None,arm):
        return False
    log,seq,recorded,arrived,parents=d["sources"][name]
    if utc(recorded)>at or arrived and utc(arrived)>at or not (arrived or parents):
        return False
    return all(available(d,p,at,arm,allowed,trail+(name,)) for p in parents)


def context(d,at,arm,heads=None):
    allowed={k for k,(log,seq,*_) in d["sources"].items() if heads is None or seq<=heads.get(log,0)}
    return sorted(k for k in allowed if available(d,d["materials"][k],at,arm,allowed))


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
                need(available(d,d["materials"][name],at,arm,pool|{name}),path+" sources "+name+" not_released")
            if arm=="natural":
                consumed.append(request)
            visible.update(names)
            batches.append(sorted(names))
            scored.append(bool(forecast))
            judgment=forecast=request=approval=None
    need(batches and not (judgment or forecast or request),arm+" incomplete release")
    return batches,scored


def fixed(d,initial):
    """Hold the model that the natural path ran and replay it on the material frozen at the cut."""
    change,=stream([d["model_step"]],"model_step")
    need(change["op"]=="model" and change["arm"]=="natural","model_step arm")
    path=d["paths"][change["arm"]]
    found=[i for i,step in enumerate(path) if step["op"]=="model"]
    need(len(found)==1 and change["key"]=="group:"+path[found[0]]["key"],"model_step key")
    at=found[0]
    received=[r for event in d["natural"] if event["op"]=="receive" for r in event["inputs"]]
    start=[d["materials"][name] for name in initial]
    need(change["inputs"][:len(start)]==start and change["inputs"][len(start):] and
         all(r in received for r in change["inputs"][len(start):]),"model_step natural inputs")
    need(change["required_field"] in [r["id"] for r in change["inputs"]],"model_step required_field")
    steps=list(stream(d["natural_fixed"],"natural_fixed"))
    need(len(steps)==1,"natural_fixed correspondence")
    step=steps[0]
    need(step["op"]=="model" and set(step)=={"op","seq","actor","inputs","change","key"},
         "natural_fixed independent "+step["op"])
    need(step["key"]==change["key"],"natural_fixed model key")
    need(step["inputs"]==start,"natural_fixed inputs")
    if any(s["status"] not in ("executed","replayed") or s["output"] is None for s in path[:at+1]):
        return "unknown"
    ran=member(d,change["arm"],"model",path[at]["output"])["value"]
    for field,declared in (("model_step",change),("natural_fixed",step)):
        need(declared["change"]==ran,"natural_fixed model binding "+field+".change differs from paths.natural.model")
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


def comparable(a,b,tol,doc=None):
    """Same content under the registered tolerance. Times, authorship and version labels do not count."""
    if isinstance(a,list) and isinstance(b,list):
        return len(a)==len(b) and all(comparable(x,y,tol,doc) for x,y in zip(a,b))
    if not isinstance(a,dict) or not isinstance(b,dict):
        return a==b
    if doc and "sha256" in a and "sha256" in b:
        return a==b or all(a[k]==b[k] for k in ("study","kind")) and comparable(
            resolve(doc,a,"paths.content"),resolve(doc,b,"paths.content"),tol,doc)
    for key in set(a)|set(b):
        if key in ("at","id","version","by"):
            continue
        if key not in a or key not in b:
            return False
        if key in ("value","se","interval") and "term" in a:
            x,y=([a[key]],[b[key]]) if key!="interval" else (a[key],b[key])
            try:
                if len(x)!=len(y) or any(abs(Decimal(i)-Decimal(j))>tol for i,j in zip(x,y)):
                    return False
            except (InvalidOperation,TypeError) as exc:
                raise ValueError("paths."+key+" decimal") from exc
        elif not comparable(a[key],b[key],tol,doc):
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
    tol=Decimal(tolerance)
    def same(x,y,field):
        return comparable(x,y,tol) if not doc else comparable(*(
            [resolve(doc,r,"paths."+field) for r in v] for v in (x,y)),tol,doc)
    a,b=index(origin),index(arm)
    out={k:[] for k in ("human_change","data","choice","result","unknown","reordered")}
    for key,reordered in merge_keys(list(a),list(b)):
        x,y=a.get(key),b.get(key)
        role=(y or x)["role"]
        if (key in missing or not y and key not in skip and not finished or
            any(s and (s["status"] not in ("executed","replayed") or s["output"] is None) for s in (x,y))):
            out["unknown"].append(key)
            continue
        if role=="human":
            out["human_change"].append(key)
            continue
        if reordered:
            out["reordered"].append(key)
        if (reordered or not x or not y or not same([x["output"]],[y["output"]],"output") or
                role=="technical" and not same(x.get("inputs",[]),y.get("inputs",[]),"inputs")):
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


# Every member of a path: its kind and the suffix of its own identity.
MEMBERS = dict(rule=("path_change","change"),data=("path_data","data"),model=("path_model","model"),
               outcome=("path_sample","sample"),result=("path_result","result"),
               clean=("cleaning","clean"),sample=("sample","members"),
               estimate=("estimate_input","estimate"),receipt=("receipt","receipt"),
               sentence=("sentence","sentence"))


def member(d,name,role,ref):
    """Resolve one member after checking that it belongs to this study, kind and path."""
    field="traces."+role+" paths."+name
    home={r["study"] for r in d["materials"].values()}
    kind,suffix=MEMBERS[role]
    body=resolve(d,ref,field)
    need({ref["study"]}==home,field+" study")
    need(ref["kind"]==kind,field+" kind "+kind)
    need(ref["id"]==name+"-"+suffix,field+" binding")
    return body


def chain(d,item,name):
    sample=member(d,name,"sample",item["sample"])
    clean=member(d,name,"clean",sample["clean"])
    version=member(d,name,"data",clean["data"])["value"]
    rule=member(d,name,"rule",clean["rule"])["value"]
    need(rule in ("merge","split") and version in d["versions_data"],"traces.clean rule data")
    counts={}
    values={}
    for row in d["versions_data"][version]:
        unit=row["unit"]
        counts[unit]=counts.get(unit,0)+1
        if rule=="merge" and counts[unit]>1:
            continue
        key=unit if counts[unit]==1 else unit+"#"+str(counts[unit])
        need(key not in values and type(row["value"]) is int and row["value"] in (0,1),
             "traces.data member value")
        values[key]=row["value"]
    n=len(values)
    path_sample=member(d,name,"outcome",sample["output"])
    need(n and list(values)==sample["members"]==path_sample["members"],"traces.sample members")
    need(n==sample["n"] and str(n)==path_sample["value"] and sample["eligible"] is (n>=d["threshold"]),
         "traces.sample eligibility")
    estimate=member(d,name,"estimate",item["estimate"])
    member(d,name,"model",estimate["model"])
    need(estimate["sample"]==item["sample"] and estimate["values"]==values and
         all(type(v) is int for v in estimate["values"].values()),"traces.estimate values sample binding")
    run=member(d,name,"receipt",item["receipt"])
    need(run["run"]==name and run["input"]==item["estimate"] and run["n"]==n,"traces.receipt input binding")
    result=member(d,name,"result",run["result"])
    p=Decimal(sum(values.values()))/n
    se=(p*(1-p)/n).sqrt()
    import re
    numbers=[result["se"],result["value"],run["estimate"]]+result["interval"]
    need(len(numbers)==5 and all(type(v) is str and re.fullmatch(r"-?[0-9]+(?:\.[0-9]+)?",v)
                                 for v in numbers),"traces.result decimal")
    need(result["n"]==n and result["term"]=="share" and result["estimand"]=="indicator"
         and result["unit"]=="product" and result["scale"]=="fraction" and
         result["status"]=="succeeded","traces.result specification")
    need(all(abs(Decimal(v)-wanted)<=Decimal("1e-9") for v,wanted in zip(numbers,[se,p,p,p,p])),
         "traces.receipt estimate result")
    sentence=member(d,name,"sentence",item["sentence"])
    need(sentence["receipt"]==item["receipt"] and
         sentence["text"]==f"樣本 {n}，正例 {sum(values.values())}","traces.sentence text")
    return values


def paths(d):
    rows=d["paths"]
    routes={"origin":("x","merge","m"),"then":("x","split","m"),
            "now":("y","split","n"),"natural":("y","split","m"),
            "v104-merge":("z","merge","m"),"v104-split":("z","split","m")}
    need(rows.keys()==routes.keys() and len(d["traces"])==len(rows),"traces.paths coverage")
    need(d["contrasts"]==[["origin","then"],["v104-merge","v104-split"]],"traces.contrasts")
    need(set(d["versions_data"])==set("xyz"),"versions_data declarations")
    for key,version in d["versions_data"].items():
        expected=d["units"][:-1] if key=="y" else d["units"]
        need([r["unit"] for r in version]==expected and
             [r["value"] for r in version]==[int(key=="y" or key=="z" and i==9)
                                              for i in range(len(expected))],"versions_data."+key+" units values")
    need(len({path[0]["key"] for path in rows.values()})==1,"paths.human change key")
    estimates={}
    counts=[]
    for name,item in zip(routes,d["traces"]):
        vals=chain(d,item,name)
        run=resolve(d,item["receipt"],"traces.receipt")
        sample=resolve(d,item["sample"],"traces.sample")
        clean=resolve(d,sample["clean"],"traces.clean")
        estimate=resolve(d,item["estimate"],"traces.estimate")
        expected={"change:14":clean["rule"],"model":estimate["model"],"data":clean["data"],
                  "sample":sample["output"],"result":run["result"]}
        prev=[]
        keys=[]
        for step in rows[name]:
            k=step["key"]
            path="paths."+name+"."+k
            need(step["status"] in ("executed","replayed","hypothetical","awaiting_authorization"),
                 path+".status")
            need(isinstance(step["op"],str) and step["op"].strip(),path+".op")
            if step["role"]=="technical":
                need(step["inputs"] and k not in expected,path+" technical inputs")
                for r in step["inputs"]:
                    resolve(d,r,path+".inputs")
                if step["output"] is not None:
                    resolve(d,step["output"],path+".output")
                continue
            role={"change:14":"human","sample":"choice","model":"choice","data":"data","result":"result"}
            need(k in role and step["op"]==k.split(":")[0] and step["role"]==role[k],path+".role key")
            keys.append(k)
            need(step["inputs"]==prev,path+" inputs")
            if step["output"] is not None:
                need(step["output"]==expected[k],path+" trace binding")
            prev=[expected[k]]
        need(keys==["change:14","sample","model","data","result"],"paths."+name+" steps order")
        signature=tuple(resolve(d,expected[k],"paths."+name)["value"] for k in ("data","change:14","model"))
        need(signature==routes[name],"paths."+name+" data rule model")
        estimates[name]=Decimal(sum(vals.values()))/len(vals)
        if name in d["contrasts"][0]:
            counts.append(len(vals))
    diffs=[divergence(rows["origin"],rows[k],d) for k in ("then","now","natural")]
    outcomes=[abs(estimates[a]-estimates[b])<=Decimal("1e-9") for a,b in d["contrasts"]]
    return diffs,counts,outcomes
