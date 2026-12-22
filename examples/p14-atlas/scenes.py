"""Build the synthetic records used by generate.py, never loaded by the oracle."""
from copy import deepcopy
from records import add, digest, events, reference


def sharing(d):
    d["objects"]["乙B1"]["content"].update(excerpt="確認摘錄", confirmed=True, estimates=[1], definitions=["初稿"])
    for g in d["grants"]:
        item = g["items"][0]
        if item["select"]["ref"]["id"] == "B":
            item["select"]["ref"] = reference(d["objects"]["乙B1"])
    d["borrows"] = {}
    for kind, body in d.pop("samples").items():
        ref = add(d, kind, kind, body, 0 if kind in ("script", "judgment_event") else 1, "乙")
        g = dict(d["grants"][8], items=[dict(select=dict(ref=ref), uses=["borrow"], level="full")])
        d["grants"].append(g)
        d["borrows"][kind] = dict(source=ref, grant=add(d, "grant", "grant-"+kind, g, study="乙"),
                                  viewer="甲", history=True)
    d.pop("reason")
    d["copies"] = {}
    for kind,b in d["borrows"].items():
        src = b["source"]
        data = d["objects"][src["study"]+src["id"]+str(src["version"])]["content"]
        revision = d["revisions"][kind]
        if kind in ("judgment_event","claim"):
            after = dict(body=data,annotation=revision)
        else:
            after = dict(data,**revision)
        d["copies"][kind]=add(d,"borrow","copy-"+kind,dict(source=src,before=data,after=after))
    d["purpose"]="合成複核"
    # Interrupted pre-publication indexes, separate from the first study binding.
    d["indexes"] = {}
    for kind in ("refusal","sweep"):
        d[kind]=[]
        for study,q in d["requests"]:
            original=dict(base=reference(d["objects"][study+("A1" if study=="甲" else "B1")]),
                          request_id=q,kind=kind)
            record_id=digest(original)[:40]
            d["indexes"][record_id]=dict(record=original,checksum=digest(original))
            d[kind].append(dict(study=study,request_id=q,record_id=record_id))
    d["batch"] = [{"items":[{"ref":reference(d["objects"][k])} for k in ("甲A1","乙B1")]}]
    d["targets"] = []
    for study, adoption in d["adoptions"].items():
        if "samples" in adoption:
            adoption["run"] = add(d,"rerun","estimate",dict(samples=adoption["samples"]),study=study)
    copies = [add(d,"ruleset","fork"+str(i),dict(steps=steps),study="乙")
              for i,steps in enumerate(d["forks"])]
    for dataset in d["datasets"]:
        data = add(d,"dataset",dataset,dict(window=dataset),study="乙")
        for i,local in enumerate(copies):
            # Each fork can be used on both datasets.
            adoption = add(d,"borrow",dataset+str(i),dict(local=local,source=reference(d["objects"]["甲R1"])),study="乙")
            target = dict(adoption=adoption, local=local, dataset=data, scope={"window":dataset})
            plan = ["preview","check","approve","prepare","commit","publish","dispatch","rerun","result"]
            tid = digest(target)[:40]
            log = events(*[(op,dict(request_id=f"p:{tid}:{op}:v2")) for op in plan])
            run=add(d,"rerun","rerun-"+dataset+str(i),
                    dict(target_id=tid,samples=deepcopy(d["adoptions"]["乙"]["samples"])),0,"乙")
            log[-2]["run"]=run
            log[-1]["receipt"] = add(d,"target_result","outcome-"+dataset+str(i),
                                       dict(target_id=tid,rerun=run),0,"乙")
            d["targets"].append(dict(target=target, events=log))
    # The source study compares a rerun with the first decision only through an explicit grant.
    first=d["targets"][0]
    d["grants"].append(dict(d["grants"][8],items=[
        dict(select=dict(ref=ref),uses=["compare"],level="full")
        for ref in (first["target"]["adoption"],d["adoptions"]["乙"]["run"],first["events"][-1]["receipt"])]))
    controls=[]
    for i,row in enumerate(d["targets"]):
        t=row["target"]
        body=d["objects"]["乙"+t["adoption"]["id"]+"1"]["content"]
        controls.append(dict(t,adoption=add(d,"borrow","control-"+str(i),body,study="乙")))
    d["phases"] = [events(*[(op,dict(study="乙",target=controls[i],
                                     locks=["coding","share","access"] if op=="commit" else []))
                           for op in phase]) for i,phase in enumerate(d["phases"])]
    return d


def maps(d):
    d["cells"] = [[i] for i in range(18) if i not in (12,13)] + [[12,13]]
    d["mapping"] = {"first":[2,16]}
    d["setting"] = dict(input={"a":0,"b":1},script="estimate.py",command="indicator",sample=["a","b"])
    d["session"] = dict(before=deepcopy(d["presets"]), reopened=deepcopy(d["saved"]),
                        bookmark=[1,4], branch="edge-near", resumed="edge-near",
                        control=["assistant","researcher"], main=[1,1], legend="information",
                        source="cleaning", runs=[0,0], versions=[1,2])
    return d


def exploration(d):
    d["attention"] = [[k,"judgment","month"] for k in d["people"]] + d["attention"][1:]
    d["readable"] = True
    d["record_seq"] = list(range(1,len(d["attention"])+1))
    d["resources"] = dict(cost=36,minutes=12,runs=6)
    d["actions"] = []
    d["proposals"] = []
    base = add(d,"baseline_input","t01",dict(lever="dedupe",value="text"))
    d["baseline"]=base
    d["levers"]=dict(dedupe=["text","all","user"],restore_record=["c00650"])
    for slot, name in enumerate(["ab","ac","ad","af","ae","df","B"]):
        if slot==3:
            d["actions"].append(("discovery",dict(receipts=[info["receipt"] for op,info in d["actions"]
                                                              if op=="result"],evidence=d["discovery"]["evidence"])))
        prop = add(d,"proposal_input","proposal-"+name,dict(slot=slot,combination=name,base=base))
        d["proposals"].append(prop)
        grant = add(d,"authorization_input","grant-"+name,dict(proposal=prop))
        d["actions"].append(("dispatch",dict(proposal=prop,grant=grant,plan_version=2 if slot in (3,4) else 1,cost=6,minutes=2)))
        if not slot:
            other = add(d,"authorization_input","alternate",dict(proposal=prop))
            d["actions"].append(("dispatch",dict(proposal=prop,grant=other,plan_version=1,cost=6,minutes=2)))
        d["actions"] += [("start",dict(proposal=prop)),("result",dict(proposal=prop,
                         receipt=add(d,"trial_result","trial-"+name,dict(proposal=prop,combination=name))))]
    d["actions"] += [("stop",{}),("dispatch",dict(d["actions"][0][1]))]
    d["caps_actions"] = events(d["actions"][0],d["actions"][4])
    d["actions"] = events(*d["actions"])
    d["challenge"].update(claim="更新後重複增加",basis="month",why="月彙總遮蔽日差異")
    test = dict(base=base,lever="dedupe",old="text",new="all",selection=None,parent=None)
    d["challenge"]["test"] = dict(analysis="compare rates",expects="increase",combination=test,
                                  proposal=add(d,"proposal_input","all",deepcopy(test)))
    d["setup"] = dict(lever="restore_record",selection=None)
    d["review"] = dict(before=[1,1],after=[1,1],control=["assistant","researcher"],actions=["modify","accept"],
                       branch="days",back="days",decision="reject",plan=["ae","af"])
    return d


def replay(d):
    d["owners"] = {k:None for k in d["sources"]}
    d["access"] = {k:True for k in d["sources"]}
    refs = {}
    for k,row in d["sources"].items():
        row[4] = [refs[p] for p in row[4]]
        refs[k] = add(d,"material",k,row)
    d["materials"] = refs
    def log(arm, rows):
        judgment = forecast = need = None
        batch = 1
        result = []
        for op,t,items in rows:
            record = dict(at="2026-01-02T"+t+":00Z",arm=arm,arm_version=1,batch=batch)
            if op=="judge":
                judgment = add(d,"judgment",arm+str(batch),dict(record))
                record["judgment"] = judgment
            elif op=="forecast":
                forecast = add(d,"forecast",arm+"F"+str(batch),dict(record),0)
                record["forecast"] = forecast
            elif op=="raise":
                need = add(d,"need","raw-request",dict(source="raw",date="2026-01-02",kind="collection",
                                                        basis=[refs["base"]],items=[refs["comment"]]))
                record["need"] = need
            elif op=="approve":
                record["need"] = need
            else:
                record.update(judgment=judgment,forecast=forecast,inputs=[refs[k] for k in items])
                if need:
                    record["need"] = need
                batch += 1
            result.append((op,record))
        return events(*result)
    d["then"] = log("then",[(op,t[11:16],["comment","slow"] if i==2 else ["summary"])
                            for i,(op,t) in enumerate(d["then"])])
    d["now"] = log("now",[(op,"08:00",list(refs)) for op in d["now"]])
    d["natural"] = log("natural",[(op,t,["comment"]) for op,t in zip(d["natural"],["01:01","02:10","03:00","04:00"])])
    d.pop("need")
    d["natural_fixed"] = events(("model",dict(key="group:model",change="m",inputs=[refs["base"]])))
    d["model_step"] = dict(seq=1,actor="researcher",arm="natural",op="model",key="group:model",
                           change="m",required_field="base",inputs=[refs["base"],refs["comment"]])
    d["expensive"].append("hypothetical")
    d["versions_data"]={
        key:[dict(unit=u,value=int(key=="y" or key=="z" and i==9)) for i,u in enumerate(d["units"][:n])]
        for key,n in (("x",10),("y",9),("z",10))}
    d["contrasts"]=[["origin","then"],["v104-merge","v104-split"]]
    d["traces"]=[]
    for rule,n,rate in (("merge","9","0"),("split","10","0.1")):
        d["paths"]["v104-"+rule]=[["change",rule],["sample",n],["model","m"],["data","z"],["result",rate]]
    for arm,steps in d["paths"].items():
        declared=dict(steps)
        name=declared["data"]
        rule=declared["change"]
        n=int(declared["sample"])
        rate=declared["result"]
        members=list(d["units"][:n])
        if n==10:
            members[-1]="near#2"
        values={k:v["value"] for k,v in zip(members,d["versions_data"][name])}
        refs={}
        for key,value in steps:
            body=dict(value=value)
            if key=="sample":
                body.update(members=members)
            if key=="result":
                body.update(term="share",se="0.09486832980505138" if rate=="0.1" else "0",
                            interval=[rate,rate],n=n,estimand="indicator",unit="product",
                            scale="fraction",status="succeeded")
            refs[key]=add(d,"path_"+key,arm+"-"+key,body)
        chain=[]
        for (k,_),role in zip(steps,["human","choice","choice","data","result"]):
            chain.append(dict(key="change:14" if k=="change" else k,role=role,status="replayed",op=k,
                              inputs=[chain[-1]["output"]] if chain else [],output=refs[k]))
        d["paths"][arm]=chain
        clean=add(d,"cleaning",arm+"-clean",dict(data=refs["data"],rule=refs["change"]))
        sample=add(d,"sample",arm+"-members",dict(clean=clean,output=refs["sample"],
                   members=members,n=n,eligible=n>=d["threshold"]))
        estimate=add(d,"estimate_input",arm+"-estimate",dict(sample=sample,model=refs["model"],values=values))
        receipt=add(d,"receipt",arm+"-receipt",dict(run=arm,estimate=rate,n=n,input=estimate,
                    result=refs["result"]),0)
        sentence=add(d,"sentence",arm+"-sentence",dict(receipt=receipt,text=f"樣本 {n}，正例 {sum(values.values())}"))
        d["traces"].append(dict(sample=sample,estimate=estimate,receipt=receipt,sentence=sentence))
    d["retained"] = dict(before=[1,1,1],after=[1,1,1],forecast=deepcopy(d["forecasts"]),main=[1,1],
                         take="researcher",branch="mechanism",origin="merge")
    return d


def writing(d):
    refs = {k:add(d,"paper_structure",k,v) for k,v in d["structures"].items()}
    pair = add(d,"structure_pair","pair",dict(joint=refs["merged"],split=refs["split"],
               shared_work=d["common"],goals=d["goals"][0],deadline=d["deadline"]),0)
    d["pair"] = pair
    d["rounds"] = []
    for absent in (None,d.pop("absent")):
        rows = []
        for i,(seat,kind,submitted,opened,papers) in enumerate(d["initial"]):
            missing = [seat,kind]==absent
            opinions = []
            if not missing:
                for p in papers:
                    claim = d["structures"][kind][p][-1]
                    evidence = add(d,"evidence","proof"+str(len(d["rounds"]))+"-"+str(i)+p,dict(item=claim))
                    opinions.append(add(d,"opinion","op"+str(len(d["rounds"]))+"-"+str(i)+p,
                                        dict(seat=seat,structure=refs[kind],pair=pair,paper_key=p,item=claim,
                                             evidence=evidence),0))
            rows.append(("absent" if missing else "seal",dict(at=submitted,seat=seat,
                         structure=refs[kind],pair=pair,opinions=opinions)))
        rows.append(("open",dict(at=opened,pair=pair)))
        opinion = rows[2][1]["opinions"][0]
        evidence = d["objects"]["甲"+opinion["id"]+"0"]["content"]["evidence"]
        own=rows[0][1]["opinions"][0]
        suffix=str(len(d["rounds"]))
        shared=dict(seat="Claude Code",structure=refs["merged"],pair=pair)
        reply="reply-"+digest([own,opinion,evidence,pair,refs["merged"]])[:40]
        rows.append(("reply",dict(shared,id=reply,on=opinion,evidence=evidence,by_opinion=own)))
        rows.append(("revise",dict(shared,id="revision-"+suffix,reply=reply,
                                   own_opinion=own,action="narrow",scope="draft")))
        log = events(*rows)
        for event in log:
            if "seat" in event:
                event["actor"]=event["seat"]
        d["rounds"].append(log)
    d.pop("reply")
    d.pop("initial")
    for option in d["destinations"]:
        option["overlap"] = [add(d,"experiment",item,dict(name=item)) for item in option["overlap"]]
    option = add(d,"mechanism_option","option",dict(destinations=d["destinations"],mechanisms=d["mechanisms"]))
    d["decisions"] = events(*[("adopt",dict(destination=o["id"],option=option)) for o in d["destinations"]],
                            ("defer",dict(pair=pair,reason=d["follow"])))
    d["history"] = dict(before=[1,1,1],after=[1,1,1],schedule=[1,1],review_pair=pair,
                        constraints=["short","long"],reason="缺版本",last="defer",review="total",
                        draft="[待補]",added="version A",original="old",latest="current",confirmed=False)
    return d
