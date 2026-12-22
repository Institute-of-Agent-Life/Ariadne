"""Synthetic S01 pipeline. Weighted normal equations, one absorbed effect."""
import argparse
from collections import Counter, defaultdict
import csv
import json
from math import fsum, prod, sqrt
from pathlib import Path
import sys


def rows(path):
    with open(path, newline="") as f:
        return list(csv.DictReader(f))


def table(name, data):
    with open("out/"+name+".csv","w",newline="") as f:
        w = csv.DictWriter(f, list(data[0]), lineterminator="\n")
        w.writeheader()
        w.writerows(data)


def write(name, data):
    Path("out/"+name+".json").write_text(json.dumps(data,allow_nan=False)+"\n")


def invert(a):
    n = len(a)
    m = [row+[int(i==j) for j in range(n)] for i,row in enumerate(a)]
    for i in range(n):
        pivot = max(range(i,n), key=lambda j:abs(m[j][i]))
        m[i],m[pivot] = m[pivot],m[i]
        m[i] = [x/m[i][i] for x in m[i]]
        for j in range(n):
            if j != i:
                m[j] = [x-m[j][i]*y for x,y in zip(m[j],m[i])]
    return [row[n:] for row in m]


def dot(a,b):
    return fsum(x*y for x,y in zip(a,b))


def fit(frame, design, weight=None):
    groups = defaultdict(list)
    for row in frame:
        groups[row["app"]].append(row)
    terms = {t["name"]:t["factors"] for t in design["terms"]}
    demeaned = []
    for app,group in groups.items():
        ws = [int(r[weight]) if weight else 1 for r in group]
        means = {k:dot(ws,[int(r[k]) for r in group])/sum(ws) for k in [*terms,"y"]}
        for w,r in zip(ws,group):
            demeaned.append((app,w,{k:int(r[k])-v for k,v in means.items()}))
    names = [k for k in terms if any(row[k] for _,_,row in demeaned)]
    k = len(names)
    g = len(groups)
    def cross(a,b):
        return fsum(w*r[a]*r[b] for _,w,r in demeaned)
    bread = invert([[cross(a,b) for b in names] for a in names])
    beta = [dot(r,[cross(a,"y") for a in names]) for r in bread]
    scores = {a:[0.]*k for a in groups}
    for app,w,r in demeaned:
        x = [r[t] for t in names]
        residual = r["y"] - dot(x,beta)
        for i,v in enumerate(x):
            scores[app][i] += w*residual*v
    influence = [[dot(b,s) for s in scores.values()] for b in bread]
    vcov = [[dot(a,b)*g/(g-1) for b in influence] for a in influence]
    estimates = []
    for i,name in enumerate(names):
        factors = terms[name]
        kind = "interaction" if len(factors)>1 else "square" if factors[0]["power"]==2 else "linear"
        estimates.append(dict(name=name,kind=kind,factors=factors,estimate=beta[i],se=sqrt(vcov[i][i])))
    return dict(schema="ariadne.fit/v1", intercept=False, terms=estimates, vcov_order=names, vcov=vcov,
                fixed_effects=[dict(name="app",levels=g,redundant=0)],n=len(frame),k=k,rank=k,df=g-1,
                correction="cluster_g",absorbed=[t for t in terms if t not in names])


def main():
    parser = argparse.ArgumentParser(allow_abbrev=False)
    parser.add_argument("rule")
    parser.add_argument("mode")
    parser.add_argument("--spec",required=True)
    parser.add_argument("--definition",default="standard")
    parser.add_argument("--preview",action="store_true")
    args = parser.parse_args()
    Path("out").mkdir(exist_ok=True)
    model = json.loads(Path("model.json").read_bytes())
    audit = json.loads(Path("audit.json").read_bytes())
    if audit["candidates"]["table"]!="panel.csv":
        sys.exit("audit.json.candidates.table: unsupported")
    tables = {s["id"]:s["table"] for s in audit["sources"]}
    if len(tables)!=len(audit["sources"]):
        sys.exit("audit.json.sources.id: duplicate")
    raw, panel = rows("records.csv"), rows("panel.csv")
    for name,variable in model["variables"].items():
        if variable.get("column")!=name or name not in panel[0]:
            sys.exit(f"model.json.variables.{name}.column: same-name column required")
        if tables.get(variable.get("source"))!="panel.csv":
            sys.exit(f"model.json.variables.{name}.source: not a registered source of panel.csv")
    target = json.loads(Path("study.lineage.json").read_bytes())["coefficient"]["term"]
    config = dict(model["base"],**model["flags"]["--spec"][args.spec])
    design = model["design"]
    if design["intercept"] is not False:
        sys.exit("model.json.design.intercept: unsupported")
    if design["correction"]!="cluster_g":
        sys.exit("model.json.design.correction: unsupported")
    terms = {t["name"]:t for t in design["terms"]}
    selected = config["terms"]
    if target not in selected:
        sys.exit("study.lineage.json target.term: not selected")
    if len(terms)!=len(design["terms"]) or len(set(selected))!=len(selected) or set(selected)-terms.keys():
        sys.exit("model.json.design.terms: duplicate or missing")
    design = dict(design,terms=[terms[name] for name in selected])
    eligible = {r["app"] for r in rows("products.csv") if r["included"]=="1"}
    counts = Counter((r["unit"],r["text"]) for r in raw)
    groups, totals = {}, defaultdict(list)
    members, hits = [], []
    for r in raw:
        key,u = r["record"],r["unit"]
        group = (u,r["text"])
        rep = groups.setdefault(group,key)
        kept = counts[group]==1 if args.rule=="exclude" else key==rep
        reason = "kept" if kept else ("duplicate_text" if args.rule=="text" else "repeated_text_excluded")
        num = int(r["positive"])
        if kept:
            totals[u].append(num)
        else:
            hits.append(dict(key=key,reason=reason))
        members.append(dict(record=key,unit=u,kept=int(kept),weight=int(kept),reason_code=reason,
                            reason=reason,in_numerator=num,group=rep,representative=rep,
                            rule=args.rule,rule_version=args.rule+"/v1",label_version=args.definition))
    units, frame, exclusions = [], [], []
    for r in panel:
        u = r["unit"]
        t = totals[u]
        reasons = []
        if not t:
            reasons.append("empty_unit")
        if r["app"] not in eligible:
            reasons.append("not_listed")
        if any(not r[k] for k in [config["outcome"],*selected]):
            reasons.append("missing_input")
        if reasons:
            exclusions.append(dict(key=u,reason="|".join(reasons)))
        else:
            row = dict(r)
            for term in design["terms"]:
                row[term["name"]] = prod(int(r[f["column"]])**f["power"] for f in term["factors"])
            frame.append(row)
        units.append(dict(unit=u,app=r["app"],month=r["month"],rate=sum(t)*100//len(t) if t else "",
                          numerator=sum(t),denominator=len(t),status="computable" if t else "not_computable",
                          in_sample=int(not reasons)))
    table("membership",members)
    table("units",units)
    table("sample",[dict(unit=r["unit"]) for r in frame])
    if args.preview:
        return
    table("frame",frame)
    if args.mode not in ("legacy","inflated_legacy"):
        steps = []
        def step(level,name,before,after,why,weights=None):
            files = {}
            for field,values in (("in",before),("out",after),("hits",why)):
                path = name+"-"+field
                if values:
                    table(path,values if field=="hits" else [dict(key=v) for v in values])
                else:
                    Path("out/"+path+".csv").write_text("key,reason\n")
                files[field] = "out/"+path+".csv"
            steps.append(dict(id=name,rule=name,level=level,weights=weights,**files))
        table("weights",[dict(key=m["record"],before=1,after=m["weight"]) for m in members])
        step("record","dedupe",[r["record"] for r in raw],[m["record"] for m in members if m["kept"]],
             hits,"out/weights.csv")
        keys = [r["unit"] for r in panel]
        step("unit","panel",list(dict.fromkeys(r["unit"] for r in raw)),keys,[])
        if args.mode=="paths":
            first = [e for e in exclusions if "missing_input" in e["reason"]]
            mid = [u for u in keys if u not in {e["key"] for e in first}]
            step("sample","complete",keys,mid,first)
            keys = mid
            exclusions = [e for e in exclusions if e not in first]
        step("sample","eligible",keys,[r["unit"] for r in frame],exclusions)
        rec = [dict(record=m["record"],unit=m["unit"],weight=m["weight"]) for m in members]
        pairs = [dict(unit=r["unit"],sample=r["unit"]) for r in frame]
        if args.mode=="broken_map":
            rec[0]["unit"] = rec[1]["unit"]
        if args.mode=="swapped":
            pairs[0]["sample"],pairs[1]["sample"] = pairs[1]["sample"],pairs[0]["sample"]
        table("record_map",rec)
        table("sample_map",pairs)
        write("flow",dict(schema="ariadne.flow/v1",steps=steps,maps=[
            {"from":"record","to":"unit","file":"out/record_map.csv"},
            {"from":"unit","to":"sample","file":"out/sample_map.csv"}]))
    result = fit(frame,design,config["weights"])
    if args.mode not in ("legacy","inflated_legacy"):
        write("fit",result)
    info = dict(se_type="cluster",cluster="app",groups=result["df"]+1,df=result["df"],
                level=.95,conditions=["synthetic G/(G-1)"])
    estimate = next((t for t in result["terms"] if t["name"]==target),None)
    if estimate:
        b,se = estimate["estimate"],estimate["se"]
        if args.mode in ("inflated","inflated_legacy"):
            se *= 1.01
        margin = 2.3646242515927844*se  # t(.975, 7) for the eight synthetic clusters
        info.update(estimate=b,se=se,ci=[b-margin,b+margin])
    else:
        info.update(state="not_estimable",reason="absorbed_by_fe")
    write("model",dict(schema="ariadne.model-report/v1",term=target,
          engine=dict(name="python",version=sys.version.split()[0],algorithm="normal_equations",
                      precision="double",missing="listwise",defaults=dict(cluster_df="G-1")),
          formula={k:config[k] for k in ("outcome","terms","fixed_effects")},weights=config["weights"],
          sample="other" if args.mode=="mismatch" else config["sample"],products=config["products"],
          n=len(frame),inference=info))
    print("term , estimate_A , se_A , estimate_B , se_B")
    if estimate:
        print(target, ", %.12f , %.12f , %.12f , %.12f"%(b,se,b,se))
    print("N ,",len(frame),", - ,",len(frame),", -")
    print("END , - , - , - , -")
    if args.mode=="script_failed":
        sys.exit("synthetic failure after fit")


if __name__=="__main__":
    main()
