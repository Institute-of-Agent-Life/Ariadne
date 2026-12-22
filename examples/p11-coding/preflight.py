"""Generator-only checks for synthetic P11 sources, before staging manifests."""
import json
from contracts import canonical, digest, integer, need, ref, utc


def raw(files,d,measure):
    for b in d["batches"]:
        need(utc(b["collected_at"],"raw.json.collected_at")<=utc(b["arrived_at"],"raw.json.arrived_at"),
             "raw.json.arrived_at","before collection")
        need(b["file"] in files and all(x in files for x in b["extra"]),"raw.json.batches","file")
    batches={b["id"]:b for b in d["batches"]}
    need(len(batches)==len(d["batches"]) and set(batches)=={"may","june","edit","cut","fail","late"} and
         d["source"]=="store" and batches["june"]["received_pages"]==[1] and
         batches["cut"]["truncated"] and batches["fail"]["failures"]==[2],"raw.json.batches","controls")
    history=measure({k:files[k] for k in ("may.csv","page2.csv")},d["schemas"][0],"2025-05-31T00:00:00Z")
    need(history["binding"]==d["frozen"] and canonical(history)+b"\n"==files["history/measurement-v1.json"],
         "raw.json.frozen","history binding")
    need(utc(batches["late"]["arrived_at"],"raw.json.late.arrived_at")>utc(d["frozen"]["as_of"],"raw.json.frozen.as_of"),
         "raw.json.late.arrived_at","must follow frozen.as_of")
    need(history["records"]["001"]["missing"]=="unknown" and d["schemas"][1]["missing_codes"]["-99"]=="not_visible",
         "raw.json.frozen","late batch and schema change")


def rules(d):
    source=d["ruleset"]
    need(source==ref("ruleset","review",1,{k:d[k] for k in ("language","labels","exclusive","steps","order")},"jia"),
         "rules.json.ruleset","version")
    for obj in d["manual"]+d["later"]+[d["locked"],d["misuse"]]+[r["scope"] for r in d["actions"]]:
        ds=obj["dataset"]
        owner=ds["study"]["id"]
        need(owner in d["studies"] and ds==ref("dataset",ds["id"],1,dict(study=owner,batch=ds["id"]),owner),
             "rules.json.dataset","binding")
    need(d["misuse"]["version"]==d["version"] and {d["misuse"]["actual"],d["misuse"]["reviewed"]}==set(d["exclusive"])
         and set(d["corrections"].values())=={"keep_original","accept_correction"},"rules.json.misuse","correction")
    need(d["accept"]==dict(mode="items",items=d["manual"]) and len(d["manual"])==2 and
         not any(x in d["later"] for x in d["manual"]),"rules.json.accept","items")
    lock=d["locked"]
    need(lock["by"]=="researcher" and lock["label"]!=d["exclusive"][0] and
         d["labels"][0] in d["comments"][lock["item"]],"rules.json.locked","conflict")
    need(len(d["adoptions"])==len(set(d["studies"])) and
         {r["study"] for r in d["adoptions"] if r["preview"] and r["ruleset"]==source}==set(d["studies"]),
         "rules.json.adoptions","approved studies")
    approvals={}
    prepared={}
    withdrawn=False
    for row in d["actions"]:
        op,study,key=row["op"],row["study"],row["intent"]
        need(row["ruleset"]==source and study in d["studies"],"rules.json.actions","source")
        if op=="approve":
            need(not withdrawn and row["scope"]["dataset"]["study"]["id"]==study,
                 "rules.json.actions","approved scope")
            approvals[study]=(row["scope"],row["effect_seq"])
        elif op=="withdraw":
            need(study==source["study"]["id"] and study in approvals and row["effect_seq"]>approvals[study][1],
                 "rules.json.actions","source effect")
            withdrawn=True
        else:
            need(op in ("prepare","commit","publish") and key and
                 approvals.get(study)==(row["scope"],row["effect_seq"]),"rules.json.actions","scope")
            if op!="publish":
                need(not withdrawn,"rules.json.actions","rule_withdrawn")
            if op=="prepare":
                prepared[key]=study
            else:
                need(prepared.get(key)==study,"rules.json.actions","prepare")
    need(withdrawn and [x["op"] for x in d["actions"]]==["approve","approve","prepare","withdraw","publish"],
         "rules.json.actions","withdrawal control")


def evidence(labels,bounds):
    need(labels["group"]["members"]==["r1","r2"] and labels["group"]["representative"]=="r1"
         and labels["group"]["version"]==1 and labels["versions"][1]["r2"] is None
         and labels["variant"]=={"r2":"undetermined"} and
         [x["state"] for x in labels["timeline"]]==["persisting","resolved"],"labels.json.group","T02")
    for j,link in zip(labels["judgments"],labels["group"]["judgments"]):
        need(j["by"]=="researcher","labels.json.by","researcher")
        need(link==ref("identity_judgment","pair",0,j) and j["answers"]["duplicate_capture"]=="yes",
             "labels.json.judgments","reference and identity")
        for x in j["evidence"]:
            need(x["version"]==labels["record_versions"][x["item"]] and
                 labels["records"][x["item"]]==x["quote"] and x["span"]==[0,len(x["quote"])],
                 "labels.json.evidence","version and quote")
    need(len(labels["judgments"])==len(labels["group"]["judgments"])==1,"labels.json.group","identity")
    for row in labels["timeline"]:
        text=labels["captures"][row["capture"]]
        need(row["basis"]==dict(span=[0,len(text)],quote=text),"labels.json.timeline","quote")
    need(bounds["versions"]==[ref("definition","witness",i,dict(label="positive",revision=i))
         for i in (1,2)],"bounds.json.versions","fixed definitions")
    need(bounds["coding"]==ref("coding","pairs",1,bounds["groups"]),"bounds.json.coding","version")
    for case in bounds["cases"]:
        for c in case["constraints"]:
            k=c["item"]
            need(c["definition"]==bounds["definitions"][k]==bounds["versions"][0] and
                 c["coding"]==bounds["coding"] and c["label"]=="positive","bounds.json.constraints","version")
            if c["kind"]=="fixed":
                row=bounds["decisions"][k]
                need(row["by"]=="researcher" and row["quote"]==bounds["text"][k] and
                     row["span"]==[0,len(row["quote"])],"bounds.json.decisions","researcher quote")
                need(c["event"]==ref("judgment_event","pairs#"+str(row["seq"]),0,row)
                     and all(row[f]==c[f] for f in ("item","label","coding","definition","value")),
                     "bounds.json.event","decision")
            else:
                need(c["basis"]=="normalized_text" and bounds["definitions"][k]==bounds["definitions"][c["other"]]
                     and bounds["text"][k]==bounds["text"][c["other"]],"bounds.json.basis","same definition")


def audit(doc,answers):
    need(doc["policy"]["high_risk"]==dict(base=1,on_raise=2),"audit.json.policy.high_risk","quota")
    for name in ("large","small","empty","pending"):
        reports=answers[name]
        expected=reports if isinstance(reports,list) else [reports]
        need(doc[name] and len(doc[name])==len(expected),"audit.json."+name,"batches")
        for b,r in zip(doc[name],expected):
            need(0<=b["english"]<=b["applied"] and len(b["candidates"])==(6 if b["applied"] else 0),
                 "audit.json.candidates","population")
            positions=[integer(x["position"],"audit.json.position") for x in b["judgments"]]
            need(positions==list(range(2 if name=="pending" else 1,r["n"]+1)) and
                 all(x["outcome"]=="correct" for x in b["judgments"]),"audit.json.judgments.position","clean control")
            for x in b["candidates"]:
                need(x["item"] in r["random"],"audit.json.candidates","overlap")
                if x["by"]=="assistant":
                    content={k:v for k,v in x.items() if k!="review"}
                    need(x["review"]==dict(decision="accept",by="researcher",candidate_sha256=digest(canonical(content))),
                         "audit.json.candidates.review","accepted")
                else:
                    need(x["by"]=="core" and x["reason"] in ("near","rare","low_confidence"),
                         "audit.json.candidates.reason","core")
    need([x["n"] for x in answers["large"]]==[40,40,40,20,40] and
         [x["action"] for x in answers["large"]]==["hold","hold","lower","raise","hold"]
         and answers["small"][-1]["action"]=="hold","audit.json.policy","five batches")


def validate(files,answers,measure,journal_answer,permutations):
    def get(name):
        d=json.loads(files[name+".json"])
        need(d.get("synthetic") is True,name+".json","synthetic")
        return d
    raw(files,get("raw"),measure)
    w=get("windows")
    need(len(set(x[2] for x in w["right"]))==len(w["right"]) and
         all(dict(w["left"])[k]==v for k,v,i in w["right"]),"windows.json.right","unique")
    need(w["tz"]=="UTC" and w["threshold"]==dict(op=">=",value=10,count_basis="post_filter",precision=0,rounding="after")
         and sorted(map(len,w["units"].values()))==[9,10,11],"windows.json.threshold","counting")
    evidence(get("labels"),get("bounds"))
    rules(get("rules"))
    need(answers["t03"]==dict(free=[256,219,28,9,-20,60],fixA=[128,120,7,1,-10,60],
         fixB=[64,42,15,7,-20,40],paired=[16,16,0,0,20,20]),"bounds.json","T03 cases")
    need(answers["rules"]["order"]==dict(original=["C"],swapped=["B"],first=1,same=False,changed=["B","C"])
         and not answers["rules"]["next_batch"] and not answers["rules"]["after_withdraw"],
         "rules.json.order","swap and withdrawal")
    need(journal_answer(get("journal"))==answers["journal"],"journal.json","replay")
    audit(get("audit"),answers["audit"])
    sample=get("sample")
    private=get("protected/draws")["draws"]
    need(len(sample["public"])==len(private)==2 and len({x["seed"] for x in private})==2 and
         len({x["salt"] for x in private})==2,"sample.json.public","separate draws")
    pools=["abc","de","fgh"]
    need(sample["seed"]==1 and sample["random_n"]==4 and sample["zero"]==[1,0,1] and
         ["".join(s["members"]) for s in sample["strata"]]==["abc","ade","fgh"] and
         sample["prior"]==["i"] and sample["translations"]=={"j":"i"} and
         sample["errors"]==list("aceh") and sample["purposive"]==["g"],"sample.json","design")
    permutations_in=permutations([[x["seed"],i,n] for x in private for i,n in enumerate([8,3,2,3])])
    for i,(row,hidden) in enumerate(zip(sample["public"],private),1):
        need(set(row)=={"names","counts","role","items_seal"} and row["role"]=="check" and
             row["counts"]==[s["n"] for s in sample["strata"]] and row["names"]==[s["id"] for s in sample["strata"]],
             "sample.json.public","projection")
        need(1005<hidden["seed"]<2**64 and len(bytes.fromhex(hidden["salt"]))==32 and
             hidden["excluded"]==answers["sample"]["excluded"],"protected/draws.json","seed, salt or exclusions")
        draws=permutations_in[4*i-4:4*i]
        selected={g[p[0]] for g,p in zip(pools,draws[1:])}|{"abcdefgh"[j] for j in draws[0][:4]}
        need(hidden["items"]==[f"held-{i}-{k}" for k in sorted(selected)],"protected/draws.json","items")
        need(row["items_seal"]==digest((hidden["salt"]+":"+",".join(hidden["items"])).encode()),
             "sample.json.public.items_seal","reopen")
    leak=get("leak")
    for row in leak["units"]:
        for field in ("prediction_at","target_at"):
            utc(row[field],"leak.json."+field)
        history=leak["history"][row["unit"]]
        need(history and leak["used"][row["unit"]]==len(history)-1,"leak.json.used","version")
        for h in history:
            for field in ("available_at","arrived_at","event_at"):
                if h[field] is not None:
                    utc(h[field],"leak.json."+field)
    need(answers["raw"]["new_share"]=="1/4" and answers["raw"]["old_share"]=="1/3","raw.json","shares")
