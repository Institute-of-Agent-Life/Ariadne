"""Synthetic S01. Derive every pipeline artifact from the declared inputs."""
from collections import Counter, defaultdict
from decimal import Decimal
from math import prod, sqrt
import re

import contracts as c
from contracts import csv_rows, equal, number, parse, require, unique
from numeric import ols, critical, variation, contrast, linear


def build(docs,argv):
    model = docs["model.json"]
    setting = dict(model["base"])
    c.shape(argv,[str,6],"manifest.json.argv")
    require(len(argv) in (6,8),"manifest.json.argv","six or eight arguments")
    require(argv[4]=="--spec" and argv[5] in model["flags"]["--spec"],"manifest.json.argv","flag reference")
    setting.update(model["flags"][argv[4]][argv[5]])
    rules = docs["levers.json"]["levers"]
    require([r["kind"] for r in rules]==["enum","option"] and rules[0]["position"]<len(argv),
            "levers.json.levers","enum position followed by option")
    definition = rules[1]["default"] if len(argv)==6 else argv[7]
    rule = argv[rules[0]["position"]]
    require(argv[6:] in ([],["--definition",definition]) and definition in rules[1]["values"]
            and rule in rules[0]["values"],"manifest.json.argv","lever")
    raw = docs["records.csv"]
    grouped = defaultdict(list)
    for r in raw:
        grouped[r["unit"],r["text"]].append(r)
    members,kept,hits = [],[],[]
    sums = defaultdict(list)
    for r in raw:
        u,key = r["unit"],r["record"]
        group = grouped[u,r["text"]]
        first = min(group,key=lambda s:int(s["seq"]))["record"]
        keep = len(group)==1 or (rule=="text" and key==first)
        why = "kept" if keep else dict(text="duplicate_text",exclude="repeated_text_excluded")[rule]
        if keep:
            sums[u].append(int(r["positive"]))
            kept.append(key)
        else:
            hits.append(dict(key=key,reason=why))
        members.append(dict(record=key,unit=u,kept=str(int(keep)),weight=str(int(keep)),reason=why,
                       reason_code=why,rule=rule,rule_version=rule+"/v1",label_version=definition,
                       in_numerator=r["positive"],group=first,representative=first))
    candidates = docs["audit.json"]["candidates"]
    products = model["products"]
    require(products["table"]=="products.csv" and products["key"]=="app" and
            setting["products"]=="original" and products["lists"]["original"]["column"]=="included",
            "model.json.products","product references")
    require(candidates==dict(table="panel.csv",key="unit",entity="app",time="month"),
            "audit.json.candidates","panel references")
    columns = docs[candidates["table"]][0].keys()
    sources = docs["audit.json"]["sources"]
    unique([s["id"] for s in sources],"audit.json.sources.id")
    for name,variable in model["variables"].items():
        where = "model.json.variables."+name
        require(variable.get("column")==name and name in columns,where+".column","same-name column required")
        require([s["table"] for s in sources if s["id"]==variable.get("source")]==[candidates["table"]],
                where+".source","registered source of the analysis table")
    listed = {r[products["key"]] for r in docs[products["table"]]
              if r[products["lists"][setting["products"]]["column"]]=="1"}
    frame,units,excluded = [],[],[]
    spec = model["design"]
    require(spec["intercept"] is False,"model.json.design.intercept","unsupported")
    require(spec["correction"]=="cluster_g","model.json.design.correction","unsupported")
    terms = unique(setting["terms"],"model.json.flags.terms")
    unique([t["name"] for t in spec["terms"]],"model.json.design.terms")
    available = {t["name"]:t["factors"] for t in spec["terms"]}
    require(set(terms)<=available.keys(),"model.json.design.terms","missing selected term")
    design = {k:available[k] for k in terms}
    manifest = docs["manifest.json"]
    target = manifest["target"]["term"]
    require(target in design and docs["study.lineage.json"]["coefficient"]["term"]==target,
            "manifest.json.target.term","not selected or lineage mismatch")
    formula = setting["outcome"]+" ~ "+" + ".join(terms)+" | "+" + ".join(setting["fixed_effects"])
    require(manifest["spec"]["model"]==formula,"manifest.json.spec.model","command formula")
    require(setting["outcome"]=="y","model.json.base.outcome","unsupported response")
    for name in [setting["outcome"],*terms]:
        require(name in model["variables"] and name in columns,"model.json.variables."+name,"panel variable")
    for term,fs in design.items():
        for f in fs:
            require(f["column"] in columns,"model.json.design."+term,"factor column")
    require(set(setting["fixed_effects"]+[setting["inference"]["cluster"]])<=columns and
            (setting["weights"] is None or setting["weights"] in columns),"model.json.base","design columns")
    for r in docs[candidates["table"]]:
        u = r[candidates["key"]]
        app,month = r[candidates["entity"]],r[candidates["time"]]
        require(u==app+"-"+month,"panel.csv.unit","candidate relationship")
        values = sums[u]
        reasons = []
        if not values:
            reasons.append("empty_unit")
        if app not in listed:
            reasons.append("not_listed")
        if any(r[model["variables"][name]["column"]]=="" for name in [setting["outcome"]]+setting["terms"]):
            reasons.append("missing_input")
        if reasons:
            excluded.append(dict(key=u,reason="|".join(reasons)))
        else:
            for term,fs in design.items():
                v = prod(number(r[f["column"]],"frame."+term)**f["power"] for f in fs)
                require(number(r[term],"frame."+term)==v,"frame."+term,"design factors")
            frame.append(r)
        units.append(dict(unit=u,app=app,month=month,in_sample=str(int(not reasons)),
                          status="computable" if values else "not_computable",
                          numerator=str(sum(values)),denominator=str(len(values)),
                          rate=str(100*sum(values)//len(values)) if values else ""))
    sample = unique([r["unit"] for r in frame],"frame.unit")
    artifacts = {"units.csv":units,"membership.csv":members,"sample.csv":[dict(unit=u) for u in sample],"frame.csv":frame}
    flow = dict(excluded=[h["key"] for h in hits],empty_unit=[u["unit"] for u in units if u["denominator"]=="0"],
                overlap=dict(Counter(r["reason"] for r in excluded)))
    return setting,design,artifacts,flow,excluded,hits


def maps(records,frame,rec,pairs):
    require(records and frame,"flow","nonempty")
    unique([r["record"] for r in rec],"record_map.record")
    unique([r["sample"] for r in pairs],"sample_map.sample")
    unique([r["unit"] for r in pairs],"sample_map.unit expansion_unsupported")
    by_record = {r["record"]:r["unit"] for r in records}
    by_unit = {r["unit"]:r["app"]+"-"+r["month"] for r in frame}
    require({r["record"] for r in rec}==by_record.keys(),"record_map","coverage")
    require({r["unit"] for r in pairs}==by_unit.keys(),"sample_map","coverage")
    return ([r["record"] for r in rec if r["unit"]!=by_record[r["record"]]]+
            [r["unit"] for r in pairs if r["sample"]!=by_unit[r["unit"]]])


def steps(artifacts,excluded,hits,split):
    members = artifacts["membership.csv"]
    records = [r["record"] for r in members]
    units = [r["unit"] for r in artifacts["units.csv"]]
    sample = [r["unit"] for r in artifacts["sample.csv"]]
    artifacts["weights.csv"] = [dict(key=r["record"],before="1",after=r["weight"]) for r in members]
    artifacts["record_map.csv"] = [{k:r[k] for k in ("record","unit","weight")} for r in members]
    artifacts["sample_map.csv"] = [dict(unit=u,sample=u) for u in sample]
    flow = []
    def add(level,key,start,end,causes,weight=None):
        require(set(start)-set(end)=={r["key"] for r in causes},"flow."+key,"exit causes")
        step = dict(id=key,rule=key,level=level,weights=weight)
        for field,data in (("in",[dict(key=k) for k in start]),("out",[dict(key=k) for k in end]),("hits",causes)):
            name = key+"-"+field+".csv"
            artifacts[name] = data
            step[field] = "out/"+name
        flow.append(step)
    add("record","dedupe",records,[r["record"] for r in members if r["kept"]=="1"],hits,"out/weights.csv")
    add("unit","panel",list(dict.fromkeys(r["unit"] for r in members)),units,[])
    if split:
        missing = [x for x in excluded if "missing_input" in x["reason"].split("|")]
        mid = [u for u in units if not any(e["key"]==u for e in missing)]
        add("sample","complete",units,mid,missing)
        excluded = [e for e in excluded if e["key"] in mid]
        units = mid
    add("sample","eligible",units,sample,excluded)
    artifacts["flow.json"] = dict(schema="ariadne.flow/v1",steps=flow,maps=[
        {"from":"record","to":"unit","file":"out/record_map.csv"},
        {"from":"unit","to":"sample","file":"out/sample_map.csv"}])


def parse_table(raw,path):
    rows = csv_rows(raw,path)
    require(raw.splitlines()[0]==b"term , estimate_A , se_A , estimate_B , se_B",path,"header")
    rows = [[s.strip(" ") for s in r.values()] for r in rows]
    require(len(rows) in (2,3) and rows[-1]==["END","-","-","-","-"] and
            rows[-2][0::2]==["N","-","-"],path,"block structure")
    if len(rows)==2:
        return None,{},rows[-2]
    data,n = rows[:2]
    result = {}
    for i,k in [(1,"A"),(3,"B")]:
        number(data[i],path+".estimate")
        number(data[i+1],path+".se")
        require(re.fullmatch("[0-9]+",n[i]),path,"N")
        result[k] = [data[i],data[i+1],n[i]]
    return data[0],result,n


def ambiguity(frame,candidates,target,design):
    names = unique([t["name"] for t in candidates],"model.json.design.candidates")
    if target not in names:
        return []
    matches = []
    for c in candidates:
        factors = c["factors"]
        where = "model.json.design.candidates."+c["name"]
        require(factors and all(type(f["power"]) is int and f["power"]>0 and
                isinstance(f["column"],str) and f["column"] in frame[0] for f in factors),where,"factors")
        if c["name"]==target:
            equal(factors,design[target],where,"target factors")
        if all(prod(number(row[f["column"]],where)**f["power"] for f in factors)==
               number(row[target],where) for row in frame):
            matches.append(c["name"])
    return sorted(matches) if len(matches)>1 else []


def derive(docs,raw,version,intervention,argv=None,outputs=None):
    c.shape(docs,c.MODEL_DOCS,"")
    c.shape(intervention,c.OPERATION,"operations.json")
    c.shape(raw,c.mapping(bytes),"inputs")
    require("old.csv" in raw,"old.csv","required reference")
    if outputs is not None:
        c.shape(outputs,c.mapping(bytes),"out")
        require("estimate.txt" in outputs,"out/estimate.txt","required output")
    m = docs["manifest.json"]
    built = build(docs,argv or m["steps"][0]["pipeline"][0])
    _,design,a,*_ = built
    result,flow = _derive(docs,raw,version,intervention,built,outputs)
    matches = ambiguity(a["frame.csv"],docs["model.json"]["design"]["candidates"],m["target"]["term"],design)
    if matches:
        result["ambiguous_in_sample"]=matches
    return result,flow


def _derive(docs,raw,version,intervention,built,outputs):
    m = docs["manifest.json"]
    target = m["target"]["term"]
    setting,design,a,flow,excluded,hits = built
    frame = a["frame.csv"]
    equal(docs["keys.csv"],a["sample.csv"],"keys.csv","sample")
    def solve(data):
        return ols(data,design,setting["fixed_effects"],setting["inference"]["cluster"],setting["weights"])
    for field in ("record","sample_swap"):
        changes = intervention[field]
        require(isinstance(changes,list) and all(type(pair) is list and len(pair)==2 and
                all(type(i) is int and 0<=i<len(a["membership.csv"] if field=="record" else frame)
                    for i in pair) for pair in changes),"operations.json."+field,"map index pairs")
    if intervention["drop"]:
        require(any(r["app"]==intervention["drop"] for r in frame),"operations.json.drop","unknown app")
    fit = solve(frame)
    info = dict(setting["inference"],groups=fit["df"]+1,df=fit["df"],level=.95,conditions=["synthetic G/(G-1)"])
    term = next((t for t in fit["terms"] if t["name"]==target),None)
    if term:
        b,se = term["estimate"],term["se"]*intervention["scale"]
        radius = critical(fit["df"])*se
        info.update(estimate=b,se=se,ci=[b-radius,b+radius])
    else:
        info.update(state="not_estimable",reason="absorbed_by_fe")
    a["model.json"] = dict(schema="ariadne.model-report/v1",term=target,
        engine=dict(name=setting["engine"],version=version,algorithm="normal_equations",precision="double",
                    missing="listwise",defaults=dict(cluster_df="G-1")),
        formula={k:setting[k] for k in ("outcome","terms","fixed_effects")},weights=setting["weights"],
        sample=intervention["sample"] or setting["sample"],products=setting["products"],n=len(frame),inference=info)
    has_fit = "out/fit.json" in m["steps"][0]["outputs"]
    bad = []
    if has_fit:
        a["fit.json"] = fit
        steps(a,excluded,hits,"out/complete-in.csv" in m["steps"][0]["outputs"])
        for name,key,source in (("record","unit","record_map.csv"),("sample_swap","sample","sample_map.csv")):
            rows = a[source]
            old = [r[key] for r in rows]
            for i,j in intervention[name]:
                rows[i][key] = old[j]
        bad = maps(docs["records.csv"],frame,a["record_map.csv"],a["sample_map.csv"])
    for name,data in [("old.csv",raw["old.csv"])]+([("estimate.txt",outputs["estimate.txt"])] if outputs else []):
        label,cells,n = parse_table(data,name)
        require(n[1]==n[3]==str(len(frame)),name+".n","frame count")
        require(label==(target if term else None),name+".term","absorbed or estimated")
        if term:
            for col,values in cells.items():
                for j,expected in enumerate([b,se]):
                    require(re.fullmatch(r"-?[0-9]+\.[0-9]{12}",values[j]) and
                            abs(Decimal(values[j])-Decimal(str(expected)))<=Decimal("1e-11"),
                            name+"."+col+"."+["estimate","se"][j],"independent QR")
    if outputs:
        require(outputs.keys()==set(a)|{"estimate.txt"},"out","artifact set")
        for name,expected in a.items():
            path = "out/"+name
            if name.endswith(".csv"):
                actual = csv_rows(outputs[name],path,empty=not expected)
                if not expected:
                    require(outputs[name]==b"key,reason\n",path,"empty hit header")
            else:
                actual = parse(outputs[name],path)
            equal(actual,expected,path,"independent reconstruction")
        if has_fit:
            observed = parse(outputs["fit.json"],"fit.json")
            for i,t in enumerate(observed["terms"]):
                equal(t["se"],sqrt(observed["vcov"][i][i]),"fit.json.se","diagonal")
        report = parse(outputs["model.json"],"model.json")
        if term:
            for k,v in zip(("estimate","se"),cells["A"]):
                require(abs(Decimal(str(report["inference"][k]))-Decimal(v))<=Decimal("1e-9"),"model."+k,"extract")
    else:
        report = a["model.json"]
    if intervention["exit"]:
        return dict(state="script_failed",reason=intervention["exit"]),flow
    if bad:
        return dict(state="flow_inconsistent",keys=bad),flow
    if setting["weights"] is not None:
        return dict(state="unsupported_model",alternative="delete_refit_proposal"),flow
    if report["sample"]!=setting["sample"]:
        return dict(state="model_mismatch",diffs=["sample"]),flow
    if not term:
        require(target in fit["absorbed"],"fit.absorbed","no estimate")
        return dict(state="structural",reason="absorbed_by_fe",estimate=None,remaining=fit["vcov_order"]),flow
    diffs = []
    for key,val in zip(("estimate","se"),cells["A"]):
        for src,v in (("report",report["inference"][key]),("extract",float(val))):
            if abs(v-term[key])>max(1e-10,abs(term[key])*1e-6):
                diffs.append(src+"."+key)
    if diffs:
        return dict(state="not_reproduced",diffs=diffs,fit_correct=has_fit),flow
    result = dict(state="verified" if has_fit else "target_only",absorbed=fit["absorbed"],
                  rank=fit["rank"],estimate=term["estimate"],se=term["se"])
    if not has_fit:
        g,n,k = info["groups"],len(frame),fit["rank"]
        corrections = dict(none=1,hc1=n/(n-k),cluster_g=g/(g-1),cluster_g_nk=g/(g-1)*(n-1)/(n-k))
        choices = [key for key,v in corrections.items() if abs(sqrt(v/corrections["cluster_g"])*term["se"]-se)<=se*1e-6]
        require(len(choices)==1,"fit.correction","unique")
        result.update(flow="no_step_evidence",correction=choices[0])
    if "complete-out.csv" in a:
        result["intermediate"] = len(a["complete-out.csv"])
    if intervention["drop"]:
        smaller = [r for r in frame if r["app"]!=intervention["drop"]]
        after = solve(smaller)
        found = next((r for r in after["terms"] if r["name"]==target),None)
        result["delete_a7"] = dict(n_after=len(smaller),rank=after["rank"],
            change=found["estimate"]-term["estimate"] if found else None,state="estimated" if found else "not_estimable")
    if intervention["variation"]:
        result["variation"] = variation(frame,["x","w","xw"],fit["vcov_order"])
    if any(f["power"]==2 for fs in design.values() for f in fs):
        from scenarios import distribution
        support = distribution([Counter(r["x"] for r in frame if r["w"]==w) for w in ("0","1")])
        require(4 in support["references"] and 5 in support["gap_positions"],"conditional","x and x0 support")
        comparisons = [contrast(fit,5,4,w) for w in (1,0)]
        delta = [x-y for x,y in zip(*(c["prediction"]["c"] for c in comparisons))]
        result["conditional"] = dict(comparisons[0],gap=linear(fit,delta))
    return result,flow
